package login

import (
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/server/coordinator"
)

// Login results: what getLoginFailed tells the client, except the last two.
// Port of the numbers in client/Client.java login.
const (
	loginOK            = 0
	loginBanned        = 3
	loginWrongPassword = 4
	loginUnknown       = 5 // no such account, or the lookup failed
	loginTooMany       = 6
	loginAlreadyIn     = 7
	loginBadAddress    = 14
	loginBadAccount    = 15
	loginNeedsTOS      = 23
	// The password is right but not bcrypt yet; the handler stores a new hash and goes on
	// as loginOK or loginNeedsTOS.
	loginMigrate         = -10
	loginMigrateNeedsTOS = -23
)

// noAccount is the account id once a lookup truly found nothing: unlike a failed lookup,
// that allows registering. Port of client/Client.java login (accId = -3).
const noAccount = -3

const (
	maxLoginAttempts = 4
	javaBcryptCost   = 12
	bcryptMaxLen     = 72 // bcrypt ignores the rest
)

// handleLoginPassword logs in, registering an unknown account on the way.
// Port of net/server/handlers/login/LoginPasswordHandler.java handlePacket.
func (s *session) handleLoginPassword(ctx context.Context, p *packet.Reader) error {
	if s.remoteIP == "null" {
		s.send(loginFailed(loginBadAddress))
		return nil
	}
	name := p.ReadLengthPrefixedString()
	password := p.ReadLengthPrefixedString()
	s.accountName = name
	p.Skip(6)
	hwid := strings.ToUpper(hex.EncodeToString(p.ReadBytes(4)))

	result, err := s.login(ctx, name, password, hwid)
	if err != nil {
		return err
	}
	if s.srv.cfg.AutomaticRegister && result == loginUnknown && s.accountID == noAccount {
		if err := s.register(ctx, name, password); err != nil {
			s.accountID = -1
			s.log.Error("could not register an account", "account", name, "err", err)
		}
		if result, err = s.login(ctx, name, password, hwid); err != nil {
			return err
		}
	}
	if s.srv.cfg.BcryptMigration && (result == loginMigrate || result == loginMigrateNeedsTOS) {
		if err := s.migratePassword(ctx, name, password); err != nil {
			s.log.Error("could not migrate a password", "account", name, "err", err)
		}
		if result == loginMigrate {
			result = loginOK
		} else {
			result = loginNeedsTOS
		}
	}

	if s.ipBanned(ctx) {
		s.send(loginFailed(loginBanned))
		return nil
	}
	if s.cleared { // Java's MAC check throws here, as disconnect dropped the set
		return errors.New("login on a connection that was already logged out for good")
	}
	if s.macBanned(ctx) {
		s.send(loginFailed(loginBanned))
		return nil
	}
	until, err := s.srv.store.TempBan(ctx, s.accountID)
	if err != nil {
		s.log.Error("ban check failed", "account", s.accountID, "err", err)
	} else if until.After(time.Now()) {
		s.send(banned(s.banReason(ctx), fileTime(until)))
		return nil
	}
	if result == loginBanned {
		s.send(banned(s.banReason(ctx), defaultTime))
		return nil
	}
	if result != loginOK {
		s.send(loginFailed(result))
		return nil
	}
	ok, err := s.finishLogin(ctx)
	if err != nil {
		return err
	}
	if !ok {
		s.send(loginFailed(loginAlreadyIn))
		return nil
	}
	if s.srv.cfg.CharacterAccountCheck && s.srv.cfg.KickAccount != nil {
		s.srv.cfg.KickAccount(s.accountID) // Client.java checkChar
	}
	s.sendAuthSuccess(ctx)
	s.idleSince = time.Now()
	return nil
}

// Port of client/Client.java getGReason.
func (s *session) banReason(ctx context.Context) int8 {
	reason, err := s.srv.store.BanReason(ctx, s.accountID)
	if err != nil {
		s.log.Error("could not load the ban reason", "account", s.accountID, "err", err)
	}
	return reason
}

// login checks a name and password and returns a login result. An error is where Java
// throws: the client then gets no answer.
//
// A bot account logs in with a one-use token from the BotTokens store, or gets
// loginWrongPassword. Port of BotApi.useToken in Java.
//
// Port of client/Client.java login, with SessionCoordinator.java attemptLoginSession.
func (s *session) login(ctx context.Context, name, password, hwid string) (int, error) {
	result, err := s.checkLogin(ctx, name, password, hwid)
	if err != nil || result != loginOK && result != loginWrongPassword {
		return result, err
	}
	attempt := s.srv.cfg.Coordinator.AttemptLogin(ctx, s.accountID, hwid, result == loginWrongPassword)
	if attempt != coordinator.Success {
		s.hwid = ""
		return antiMulticlientFailure(attempt), nil
	}
	return result, nil
}

// antiMulticlientFailure is the answer of client/Client.java login to a refused attempt.
func antiMulticlientFailure(r coordinator.Result) int {
	switch r {
	case coordinator.RemoteLoggedIn:
		return 17
	case coordinator.RemoteReachedLimit:
		return 13
	case coordinator.RemoteProcessing:
		return 10
	case coordinator.ManyAccountAttempts:
		return 16
	}
	return 8
}

func (s *session) checkLogin(ctx context.Context, name, password, hwid string) (int, error) {
	s.loginAttempts++
	if s.loginAttempts > maxLoginAttempts {
		s.loggedIn = false
		s.endSession()
		return loginTooMany, nil
	}
	account, err := s.srv.store.AccountByName(ctx, name)
	if errors.Is(err, database.ErrNotFound) {
		s.accountID = noAccount
		return loginUnknown, nil
	}
	if err != nil {
		s.log.Error("could not look an account up", "account", name, "err", err)
		return loginUnknown, nil
	}
	s.accountID = account.ID
	if account.ID <= 0 {
		s.log.Warn("login to an account with a bad id", "account", account.ID)
		return loginBadAccount, nil
	}
	s.pin = account.PIN
	s.pic = account.PIC
	s.gender = account.Gender
	s.slots = account.CharacterSlots
	if account.Banned {
		return loginBanned, nil
	}
	state, err := s.loginState(ctx)
	if err != nil {
		return 0, err
	}
	if state > database.NotLoggedIn {
		s.loggedIn = false
		return loginAlreadyIn, nil
	}

	if account.Bot {
		if s.srv.cfg.BotTokens != nil && s.srv.cfg.BotTokens.Use(account.ID, password) {
			s.hwid = hwid
			s.loginAttempts = 0
			return loginOK, nil
		}
		s.loggedIn = false
		s.hwid = hwid
		return loginWrongPassword, nil
	}
	match, err := checkPassword(account.Password, password)
	if err != nil {
		return 0, err
	}
	switch {
	case match == passwordWrong:
		s.loggedIn = false
		s.hwid = hwid
		return loginWrongPassword, nil
	case match == passwordRightOld && s.srv.cfg.BcryptMigration && account.AcceptedTOS:
		return loginMigrate, nil
	case match == passwordRightOld && s.srv.cfg.BcryptMigration:
		return loginMigrateNeedsTOS, nil
	case !account.AcceptedTOS:
		return loginNeedsTOS, nil
	}
	s.hwid = hwid
	s.loginAttempts = 0
	return loginOK, nil
}

type passwordMatch int

const (
	passwordWrong    passwordMatch = iota
	passwordRight                  // stored as bcrypt
	passwordRightOld               // stored as plain text, SHA-1 or SHA-512
)

// checkPassword compares a password with what accounts.password holds.
// Port of the password checks in client/Client.java login and of checkHash.
func checkPassword(stored, password string) (passwordMatch, error) {
	if stored == "" {
		return passwordWrong, errors.New("the account has an empty password")
	}
	if strings.HasPrefix(stored, "$2") {
		err := bcrypt.CompareHashAndPassword([]byte(stored), []byte(password))
		if err == nil {
			return passwordRight, nil
		}
		if !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return passwordWrong, fmt.Errorf("the account's password hash: %w", err)
		}
	}
	b := hashInput(password)
	sum1, sum512 := sha1.Sum(b), sha512.Sum512(b)
	if password == stored || hex.EncodeToString(sum1[:]) == stored || hex.EncodeToString(sum512[:]) == stored {
		return passwordRightOld, nil
	}
	return passwordWrong, nil
}

// hashInput returns the bytes the old hashes cover: as many as the password has
// characters, which cuts one with characters outside ASCII short.
// Port of client/Client.java checkHash and LoginPasswordHandler.java hashpwSHA512.
func hashInput(password string) []byte {
	return []byte(password)[:utf8.RuneCountInString(password)]
}

// hashBcrypt hashes a password for accounts.password. Java's hashes say $2y$ where Go's
// say $2a$; the two are the same algorithm.
// Port of tools/BCrypt.java hashpw with gensalt(12).
func (srv *Server) hashBcrypt(password string) (string, error) {
	b := []byte(password)
	hash, err := bcrypt.GenerateFromPassword(b[:min(len(b), bcryptMaxLen)], srv.bcryptCost)
	if err != nil {
		return "", err
	}
	return "$2y$" + strings.TrimPrefix(string(hash), "$2a$"), nil
}

// register makes an account. Port of LoginPasswordHandler.java handlePacket (AUTOMATIC_REGISTER).
func (s *session) register(ctx context.Context, name, password string) error {
	var hash string
	if s.srv.cfg.BcryptMigration {
		var err error
		if hash, err = s.srv.hashBcrypt(password); err != nil {
			return err
		}
	} else {
		sum := sha512.Sum512(hashInput(password))
		hash = hex.EncodeToString(sum[:])
	}
	id, err := s.srv.store.CreateAccount(ctx, name, hash)
	if err != nil {
		return err
	}
	s.accountID = id
	return nil
}

// Port of LoginPasswordHandler.java handlePacket (BCRYPT_MIGRATION).
func (s *session) migratePassword(ctx context.Context, name, password string) error {
	hash, err := s.srv.hashBcrypt(password)
	if err != nil {
		return err
	}
	return s.srv.store.SetPasswordByName(ctx, name, hash)
}
