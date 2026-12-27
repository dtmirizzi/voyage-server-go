package database

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// LoginState is accounts.loggedin.
// Port of client/Client.java LOGIN_NOTLOGGEDIN, LOGIN_SERVER_TRANSITION, LOGIN_LOGGEDIN.
type LoginState int

// The values of accounts.loggedin.
const (
	NotLoggedIn      LoginState = 0
	ServerTransition LoginState = 1
	LoggedIn         LoginState = 2
)

// The dates a new account gets. Port of client/DefaultDates.java.
const (
	defaultBirthday = "2005-05-11"
	defaultTempBan  = "2005-05-11 00:00:00"
)

// Account is what the login query reads.
type Account struct {
	ID             int32
	Password       string // a hash, or plain text on very old accounts
	Gender         int8   // 0 male, 1 female, 10 not chosen yet
	Banned         bool
	PIN, PIC       string
	CharacterSlots int8
	AcceptedTOS    bool
	Bot            bool
}

// AccountByName looks an account up; the column's collation ignores case.
// It returns ErrNotFound when there is none.
// Port of client/Client.java login.
func (d *DB) AccountByName(ctx context.Context, name string) (*Account, error) {
	var a Account
	var banned, tos, bot int
	err := d.scanOne(ctx,
		"SELECT id, password, gender, banned, pin, pic, characterslots, tos, bot FROM accounts WHERE name = ?",
		[]any{name},
		&a.ID, &a.Password, &a.Gender, &banned, &a.PIN, &a.PIC, &a.CharacterSlots, &tos, &bot)
	if err != nil {
		return nil, err
	}
	a.Banned = banned == 1
	a.AcceptedTOS = tos != 0
	a.Bot = bot == 1
	return &a, nil
}

// CreateAccount inserts an account and returns its id.
// Port of net/server/handlers/login/LoginPasswordHandler.java handlePacket (AUTOMATIC_REGISTER).
func (d *DB) CreateAccount(ctx context.Context, name, passwordHash string) (int32, error) {
	res, err := d.sql.ExecContext(ctx,
		"INSERT INTO accounts (name, password, birthday, tempban) VALUES (?, ?, ?, ?)",
		name, passwordHash, defaultBirthday, defaultTempBan)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	return int32(id), err
}

// SetPasswordByName replaces a password hash.
// Port of LoginPasswordHandler.java handlePacket (BCRYPT_MIGRATION).
func (d *DB) SetPasswordByName(ctx context.Context, name, passwordHash string) error {
	return d.exec(ctx, "UPDATE accounts SET password = ? WHERE name = ?", passwordHash, name)
}

// AccountLoginState returns the login state and when it last changed.
// Port of the query in client/Client.java getLoginState.
func (d *DB) AccountLoginState(ctx context.Context, id int32) (LoginState, sql.NullTime, error) {
	var state LoginState
	var last sql.NullTime
	err := d.scanOne(ctx, "SELECT loggedin, lastlogin FROM accounts WHERE id = ?", []any{id}, &state, &last)
	return state, last, err
}

// SetLoginState stores a login state and its time.
// Port of client/Client.java updateLoginState.
func (d *DB) SetLoginState(ctx context.Context, id int32, state LoginState, at time.Time) error {
	return d.exec(ctx, "UPDATE accounts SET loggedin = ?, lastlogin = ? WHERE id = ?", int(state), at, id)
}

// ClearLoginState sets the state to NotLoggedIn and leaves lastlogin alone.
// Port of the second query in client/Client.java getLoginState.
func (d *DB) ClearLoginState(ctx context.Context, id int32) error {
	return d.exec(ctx, "UPDATE accounts SET loggedin = 0 WHERE id = ?", id)
}

// SetPIN stores an account's PIN. Port of client/Client.java setPin.
func (d *DB) SetPIN(ctx context.Context, id int32, pin string) error {
	return d.exec(ctx, "UPDATE accounts SET pin = ? WHERE id = ?", pin, id)
}

// SetPIC stores an account's PIC. Port of client/Client.java setPic.
func (d *DB) SetPIC(ctx context.Context, id int32, pic string) error {
	return d.exec(ctx, "UPDATE accounts SET pic = ? WHERE id = ?", pic, id)
}

// SetGender stores an account's gender. Port of client/Client.java setGender.
func (d *DB) SetGender(ctx context.Context, id int32, gender int8) error {
	return d.exec(ctx, "UPDATE accounts SET gender = ? WHERE id = ?", gender, id)
}

// SetHWID stores the account's last hardware id. Port of client/Client.java updateHwid.
func (d *DB) SetHWID(ctx context.Context, id int32, hwid string) error {
	return d.exec(ctx, "UPDATE accounts SET hwid = ? WHERE id = ?", hwid, id)
}

// SetMACs stores the account's MAC addresses. Port of client/Client.java updateMacs.
func (d *DB) SetMACs(ctx context.Context, id int32, macs string) error {
	return d.exec(ctx, "UPDATE accounts SET macs = ? WHERE id = ?", macs, id)
}

// AcceptTOS marks the terms of service accepted and reports whether they already
// were. That answer holds even when the update after it fails.
// Port of client/Client.java acceptToS.
func (d *DB) AcceptTOS(ctx context.Context, id int32) (already bool, err error) {
	var tos int
	err = d.scanOne(ctx, "SELECT tos FROM accounts WHERE id = ?", []any{id}, &tos)
	if err != nil && err != ErrNotFound {
		return false, err
	}
	return tos == 1, d.exec(ctx, "UPDATE accounts SET tos = 1 WHERE id = ?", id)
}

// TempBan returns the end of an account's temporary ban, or the zero time if the
// account is missing or has the default date. The end may be in the past.
// Port of client/Client.java getTempBanCalendarFromDB.
func (d *DB) TempBan(ctx context.Context, id int32) (time.Time, error) {
	var until time.Time
	err := d.scanOne(ctx, "SELECT tempban FROM accounts WHERE id = ?", []any{id}, &until)
	if err == ErrNotFound {
		return time.Time{}, nil
	}
	if err != nil || until.Format(time.DateTime) == defaultTempBan {
		return time.Time{}, err
	}
	return until, nil
}

// BanReason returns accounts.greason, or 0 without an account.
// Port of client/Client.java getGReason.
func (d *DB) BanReason(ctx context.Context, id int32) (int8, error) {
	var reason int8
	err := d.scanOne(ctx, "SELECT greason FROM accounts WHERE id = ?", []any{id}, &reason)
	if err == ErrNotFound {
		return 0, nil
	}
	return reason, err
}

func (d *DB) anyRows(ctx context.Context, countQuery string, args ...any) (bool, error) {
	var n int
	err := d.scanOne(ctx, countQuery, args, &n)
	return n > 0, err
}

// IPBanned reports whether an ipbans row is a prefix of ip.
// Port of client/Client.java hasBannedIP.
func (d *DB) IPBanned(ctx context.Context, ip string) (bool, error) {
	return d.anyRows(ctx, "SELECT COUNT(*) FROM ipbans WHERE ? LIKE CONCAT(ip, '%')", ip)
}

// HWIDBanned reports whether a hardware id is banned.
// Port of client/Client.java hasBannedHWID.
func (d *DB) HWIDBanned(ctx context.Context, hwid string) (bool, error) {
	return d.anyRows(ctx, "SELECT COUNT(*) FROM hwidbans WHERE hwid LIKE ?", hwid)
}

// MACBanned reports whether any of macs is banned.
// Port of client/Client.java hasBannedMac.
func (d *DB) MACBanned(ctx context.Context, macs []string) (bool, error) {
	if len(macs) == 0 {
		return false, nil
	}
	args := make([]any, len(macs))
	for i, mac := range macs {
		args[i] = mac
	}
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(macs)), ", ")
	return d.anyRows(ctx, "SELECT COUNT(*) FROM macbans WHERE mac IN ("+marks+")", args...)
}
