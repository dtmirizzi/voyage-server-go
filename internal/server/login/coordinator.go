package login

import (
	"sync"
	"time"
)

// kickWait bounds the wait for another session to log its account out, so that two
// sessions taking each other's account cannot wait forever.
const kickWait = 5 * time.Second

// onlineClients knows the session that each logged in account is on.
// Port of net/server/coordinator/session/SessionCoordinator.java onlineClients. The
// rest of that class only matters with DETERRED_MULTICLIENT on or to channel servers.
type onlineClients struct {
	mu       sync.Mutex
	sessions map[int32]*session
}

// replace puts s online for an account, after logging out the session that was.
// Port of SessionCoordinator.java updateOnlineClient.
func (o *onlineClients) replace(accountID int32, s *session) {
	o.mu.Lock()
	old := o.sessions[accountID]
	o.mu.Unlock()
	if old != nil && old != s {
		old.forceDisconnect()
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.sessions == nil {
		o.sessions = make(map[int32]*session)
	}
	o.sessions[accountID] = s
}

// remove takes an account offline. With only set, it does so only if that session is
// the one online.
func (o *onlineClients) remove(accountID int32, only *session) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if only == nil || o.sessions[accountID] == only {
		delete(o.sessions, accountID)
	}
}

type bypassKey struct {
	hwid      string
	accountID int32
}

type bypassEntry struct {
	pic     bool
	expires time.Time
}

// Bypass remembers machines that recently gave an account's PIN or PIC, so they
// aren't asked again. Java's cleanup task removes expired entries; here they are
// ignored, and dropped when next looked at.
// Port of net/server/coordinator/login/LoginBypassCoordinator.java.
type Bypass struct {
	fly     sync.Map // the accounts that may fly, which the channel's !fly says
	mu      sync.Mutex
	entries map[bypassKey]bypassEntry
}

// CanFly and SetFly keep who has turned !fly on, until the server stops.
// Port of net/server/Server.java canFly and changeFly.
func (l *Bypass) CanFly(accountID int32) bool {
	_, on := l.fly.Load(accountID)
	return on
}

// SetFly turns it on or off for an account.
func (l *Bypass) SetFly(accountID int32, on bool) {
	if on {
		l.fly.Store(accountID, true)
	} else {
		l.fly.Delete(accountID)
	}
}

// LoginBypass is the server's list of who need not give a PIN or PIC again.
func (s *Server) LoginBypass() *Bypass { return &s.bypass }

// Forget drops a machine's entry for an account. Port of LoginBypassCoordinator.java
// unregisterLoginBypassEntry.
func (l *Bypass) Forget(hwid string, accountID int32) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, bypassKey{hwid, accountID})
}

// allowed reports whether the PIN (or, with pic, the PIC) may be skipped.
// Port of LoginBypassCoordinator.java canLoginBypass.
func (l *Bypass) allowed(hwid string, accountID int32, pic bool) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := bypassKey{hwid, accountID}
	e, ok := l.entries[key]
	if ok && time.Now().After(e.expires) {
		delete(l.entries, key)
		ok = false
	}
	return ok && (!pic || e.pic)
}

// register adds or extends an entry. Port of LoginBypassCoordinator.java registerLoginBypassEntry.
func (l *Bypass) register(hwid string, accountID int32, pic bool, valid time.Duration) {
	if valid <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	key := bypassKey{hwid, accountID}
	e := bypassEntry{pic: pic, expires: time.Now().Add(valid)}
	if old, ok := l.entries[key]; ok {
		e.pic = e.pic || old.pic
		if old.expires.After(e.expires) {
			e.expires = old.expires
		}
	}
	if l.entries == nil {
		l.entries = make(map[bypassKey]bypassEntry)
	}
	l.entries[key] = e
}
