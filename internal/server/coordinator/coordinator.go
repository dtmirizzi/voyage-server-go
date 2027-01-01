// Package coordinator is what the login server and the channels share about the
// clients that are on: the switches DETERRED_MULTICLIENT and USE_IP_VALIDATION.
//
// Port of net/server/coordinator/session/SessionCoordinator.java, SessionDAO.java,
// HwidAssociationExpiry.java and net/server/coordinator/login/LoginStorage.java, and
// of the characters in transition of net/server/Server.java.
package coordinator

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/database"
)

// Store is the hwidaccounts table. *database.DB implements it.
type Store interface {
	HWIDsOfAccount(ctx context.Context, accountID int32) ([]database.HWIDRelevance, error)
	RegisterHWID(ctx context.Context, accountID int32, hwid string, expiry time.Time) error
	TouchHWID(ctx context.Context, accountID int32, hwid string, expiry time.Time, relevance int) error
	DeleteExpiredHWIDs(ctx context.Context) error
}

var _ Store = (*database.DB)(nil)

// Options are config.yaml's.
type Options struct {
	DeterredMulticlient   bool          // DETERRED_MULTICLIENT
	IPValidation          bool          // USE_IP_VALIDATION
	MaxAllowedAccountHWID int           // MAX_ALLOWED_ACCOUNT_HWID
	MaxLoginAttempts      int           // MAX_ACCOUNT_LOGIN_ATTEMPT
	LoginAttemptDuration  time.Duration // LOGIN_ATTEMPT_DURATION, which Java counts in milliseconds
}

// Result is coordinator.session.AntiMulticlientResult.
type Result int

// The results of a login or game session attempt.
const (
	Success Result = iota
	RemoteLoggedIn
	RemoteReachedLimit
	RemoteProcessing
	ManyAccountAttempts
	CoordinatorError
)

// Coordinator is safe for concurrent use. A nil Coordinator lets everything through.
type Coordinator struct {
	opts  Options
	store Store
	now   func() time.Time
	log   *slog.Logger

	mu          sync.Mutex
	onlineHWIDs map[string]bool
	loginHosts  map[string]bool
	hostHWID    map[string]cachedHWID
	attempts    map[int32][]time.Time
	transition  map[string]int32 // the character each address is moving with
}

type cachedHWID struct {
	hwid    string
	expires time.Time
}

// New returns a coordinator. store is only used with DeterredMulticlient.
func New(opts Options, store Store, log *slog.Logger) *Coordinator {
	return &Coordinator{opts: opts, store: store, now: time.Now, log: log,
		onlineHWIDs: map[string]bool{}, loginHosts: map[string]bool{}, hostHWID: map[string]cachedHWID{},
		attempts: map[int32][]time.Time{}, transition: map[string]int32{}}
}

func (c *Coordinator) deterred() bool { return c != nil && c.opts.DeterredMulticlient }

// CanStartLogin is canStartLoginSession: one login connection to a machine.
func (c *Coordinator) CanStartLogin(ip string) bool {
	if !c.deterred() {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if known, ok := c.hostHWID[ip]; ok && c.onlineHWIDs[known.hwid] {
		return false
	}
	if c.loginHosts[ip] {
		return false
	}
	c.loginHosts[ip] = true
	return true
}

// CloseLogin is closeLoginSession, for a connection to the login server that has ended.
// hwid is "" if it gave none.
func (c *Coordinator) CloseLogin(ip, hwid string) {
	if !c.deterred() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.loginHosts, ip)
	if hwid != "" {
		delete(c.loginHosts, ip+"-"+hwid)
		delete(c.onlineHWIDs, hwid)
	}
}

// AttemptLogin is attemptLoginSession: after the right password, or with routineCheck a
// wrong one.
func (c *Coordinator) AttemptLogin(ctx context.Context, accountID int32, hwid string, routineCheck bool) Result {
	if !c.deterred() {
		return Success
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case !c.registerLogin(accountID):
		return ManyAccountAttempts
	case routineCheck && !c.accountAccess(ctx, accountID, hwid, true):
		return RemoteReachedLimit
	case c.onlineHWIDs[hwid]:
		return RemoteLoggedIn
	case !c.accountAccess(ctx, accountID, hwid, routineCheck):
		return RemoteReachedLimit
	}
	c.onlineHWIDs[hwid] = true
	return Success
}

// AttemptGame is attemptGameSession: a character was chosen on the machine that gives
// hwid. Java stores that id as the client's before the check, so it cannot differ from
// the login's here, as REMOTE_NO_MATCH would need.
func (c *Coordinator) AttemptGame(ctx context.Context, ip string, accountID int32, hwid string) Result {
	if c == nil {
		return Success
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := cachedHWID{hwid, c.now().Add(7 * 24 * time.Hour)}
	if !c.opts.DeterredMulticlient {
		c.hostHWID[ip] = entry
		return Success
	}
	c.onlineHWIDs[hwid] = true
	c.hostHWID[ip+"-"+hwid] = entry
	c.hostHWID[ip] = entry
	c.associate(ctx, accountID, hwid)
	return Success
}

// CloseGame is closeSession for a client with a machine: it is no longer on.
func (c *Coordinator) CloseGame(hwid string) {
	if !c.deterred() || hwid == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.onlineHWIDs, hwid)
}

// registerLogin is LoginStorage.registerLogin. c.mu is held.
func (c *Coordinator) registerLogin(accountID int32) bool {
	attempts := c.attempts[accountID]
	expiry := c.now().Add(c.opts.LoginAttemptDuration)
	if len(attempts) > c.opts.MaxLoginAttempts {
		for i := range attempts {
			attempts[i] = expiry
		}
		return false
	}
	c.attempts[accountID] = append(attempts, expiry)
	return true
}

// accountAccess is attemptAccountAccess. c.mu is held.
func (c *Coordinator) accountAccess(ctx context.Context, accountID int32, hwid string, routineCheck bool) bool {
	known, err := c.store.HWIDsOfAccount(ctx, accountID)
	if err != nil {
		c.log.Warn("could not check the account's machines", "account", accountID, "err", err)
		return false
	}
	for _, k := range known {
		if !strings.HasSuffix(k.HWID, hwid) {
			continue
		}
		if !routineCheck {
			relevance := k.Relevance
			if relevance < 127 {
				relevance++
			}
			if err := c.store.TouchHWID(ctx, accountID, hwid, c.expiry(k.Relevance), relevance); err != nil {
				c.log.Warn("could not update a machine", "account", accountID, "err", err)
				return false
			}
		}
		return true
	}
	return len(known) < c.opts.MaxAllowedAccountHWID
}

// associate is associateHwidAccountIfAbsent. c.mu is held.
func (c *Coordinator) associate(ctx context.Context, accountID int32, hwid string) {
	known, err := c.store.HWIDsOfAccount(ctx, accountID)
	if err == nil && !slices.ContainsFunc(known, func(k database.HWIDRelevance) bool { return k.HWID == hwid }) &&
		len(known) < c.opts.MaxAllowedAccountHWID {
		err = c.store.RegisterHWID(ctx, accountID, hwid, c.expiry(0))
	}
	if err != nil {
		c.log.Warn("could not remember a machine", "account", accountID, "err", err)
	}
}

// expiry is HwidAssociationExpiry.getHwidAccountExpiry.
func (c *Coordinator) expiry(relevance int) time.Time {
	degree := 1
	for relevance >= 5*degree {
		relevance -= 5 * degree
		degree++
	}
	degree--
	hours := []int{2, 24, 24 * 7}
	base := 24 * 70
	if degree < len(hours) {
		base = hours[degree]
	}
	return c.now().Add(time.Duration(base+min(3*degree+1, 10)) * time.Hour)
}

// SetTransition is Server.setCharacteridInTransition.
func (c *Coordinator) SetTransition(ip string, characterID int32) {
	if c == nil || !c.opts.IPValidation {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.transition[ip] = characterID
}

// ValidateTransition is Server.validateCharacteridInTransition: the address is the one
// that chose the character. It is so once.
func (c *Coordinator) ValidateTransition(ip string, characterID int32) bool {
	if c == nil || !c.opts.IPValidation {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	id, ok := c.transition[ip]
	delete(c.transition, ip)
	return ok && id == characterID
}

// HasTransition is Server.hasCharacteridInTransition.
func (c *Coordinator) HasTransition(ip string) bool {
	if c == nil || !c.opts.IPValidation {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.transition[ip]
	return ok
}

// Run is LoginCoordinatorTask, every hour, and LoginStorageTask, every 2 minutes, until
// ctx is done.
func (c *Coordinator) Run(ctx context.Context) {
	if c == nil {
		return
	}
	history := time.NewTicker(time.Hour)
	defer history.Stop()
	attempts := time.NewTicker(2 * time.Minute)
	defer attempts.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-history.C:
			c.clearExpiredHWIDs(ctx)
		case <-attempts.C:
			c.clearExpiredAttempts()
		}
	}
}

// clearExpiredHWIDs is HostHwidCache.clearExpired.
func (c *Coordinator) clearExpiredHWIDs(ctx context.Context) {
	if c.store != nil {
		if err := c.store.DeleteExpiredHWIDs(ctx); err != nil {
			c.log.Warn("could not delete expired machines", "err", err)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for host, h := range c.hostHWID {
		if now.After(h.expires) {
			delete(c.hostHWID, host)
		}
	}
}

// clearExpiredAttempts is LoginStorage.clearExpiredAttempts.
func (c *Coordinator) clearExpiredAttempts() {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for id, attempts := range c.attempts {
		attempts = slices.DeleteFunc(attempts, func(t time.Time) bool { return t.Before(now) })
		if len(attempts) == 0 {
			delete(c.attempts, id)
		} else {
			c.attempts[id] = attempts
		}
	}
}
