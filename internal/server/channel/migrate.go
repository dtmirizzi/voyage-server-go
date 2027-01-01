package channel

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	// handoffExpiry is how long a machine is remembered after choosing a character.
	// Port of net/server/coordinator/session/HostHwid.java.
	handoffExpiry = 7 * 24 * time.Hour
	// transitionTimeout is how long an account may take to reach a channel server.
	transitionTimeout = 30 * time.Second
)

// Handoff remembers the hardware id of the machines that chose a character at the login
// server, by address, until they reach a channel. A client from an address that is not
// there is turned away. The zero value is ready to use.
// Port of net/server/coordinator/session/HostHwidCache.java.
type Handoff struct {
	mu    sync.Mutex
	hosts map[string]machine
	// the channel each character was last sent to, see fleet.go
	routes map[int32]channelKey
}

type machine struct {
	hwid    string
	expires time.Time
}

// Put adds a machine. It replaces another one behind the same address, as in Java.
func (h *Handoff) Put(remoteIP, hwid string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	for ip, m := range h.hosts {
		if now.After(m.expires) {
			delete(h.hosts, ip)
		}
	}
	if h.hosts == nil {
		h.hosts = make(map[string]machine)
	}
	h.hosts[remoteIP] = machine{hwid, now.Add(handoffExpiry)}
}

// Take removes and returns the hardware id of the machine at an address.
// Port of SessionCoordinator.java pickLoginSessionHwid.
func (h *Handoff) Take(remoteIP string) (hwid string, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, ok := h.hosts[remoteIP]
	delete(h.hosts, remoteIP)
	return m.hwid, ok && time.Now().Before(m.expires)
}

// handleLoggedIn is the first packet of a client coming from the login server: the
// character that was chosen there. The checks, in Java's order:
//
//   - the client must come from a machine that chose a character (unless the character is
//     online, which the login state then stops),
//   - the character must exist,
//   - nobody else may be checking the same account's state (reason 10), and
//   - that state must be the one the login server left, for up to 30 seconds (reason 7).
//
// Any character of any account that is on its way is let in, as in Java.
//
// Java calls Client.disconnect for the refusals without an answer. For a client without a
// player that does nothing one could see: the connection stays open, and the client may
// try again.
//
// Port of net/server/channel/handlers/PlayerLoggedinHandler.java handlePacket, up to where
// the player is added to the channel (line 228).
func (s *session) handleLoggedIn(ctx context.Context, r *packet.Reader) error {
	id := r.ReadInt()
	if s.routed && !s.routeTo(id) {
		s.log.Info("refused a character that was sent to no channel here", "character", id)
		s.close()
		return nil
	}
	s.srv.mu.Lock()
	online := s.srv.player(s.world, id)
	s.srv.mu.Unlock()

	var p *Player
	var account int32
	if online != nil {
		account = online.account
	} else {
		hwid, ok := s.srv.handoff.Take(s.remoteIP)
		if !ok {
			s.log.Info("refused a client that did not come from the login server", "character", id)
			return nil
		}
		var err error
		if p, err = s.srv.store.Player(ctx, id); err != nil {
			if errors.Is(err, database.ErrNotFound) {
				s.log.Info("refused a character that does not exist", "character", id)
				return nil
			}
			return err
		}
		if err := s.prepare(p); err != nil {
			return err
		}
		p.sendExclusions() // Character.java:7050, so even a client refused below gets it
		account = p.Char.AccountID
		s.hwid = hwid
		s.log.Debug("client came from the login server", "character", id, "hwid", hwid)
	}

	if !s.srv.cfg.Coordinator.ValidateTransition(s.remoteIP, id) {
		s.log.Info("refused a character that was not chosen at this address", "character", id)
		return nil
	}
	if _, busy := s.srv.attempting.LoadOrStore(account, nil); busy {
		s.send(afterLoginError(10))
		return nil
	}
	defer s.srv.attempting.Delete(account)
	state, err := s.loginState(ctx, account)
	if err != nil {
		return err
	}
	if state != database.ServerTransition {
		s.log.Info("refused an account that is not on its way here", "character", id, "state", int(state))
		if state != database.LoggedIn {
			s.send(afterLoginError(7))
		}
		return nil
	}
	if online != nil { // only changing the channel can lead here, which is still to come
		s.send(afterLoginError(7))
		return nil
	}
	s.setLoginState(ctx, account, database.LoggedIn)
	s.enterWorld(ctx, p)
	s.recallEvent() // PlayerLoggedinHandler.java:436, not under enterWorld's lock
	return nil
}

// loginState reads an account's login state. One seen moving to a channel server is set
// to logged out, though still reported as moving, so it gets in once.
// Port of client/Client.java getLoginState.
func (s *session) loginState(ctx context.Context, account int32) (database.LoginState, error) {
	state, last, err := s.srv.store.AccountLoginState(ctx, account)
	if err != nil {
		return 0, fmt.Errorf("login state of account %d: %w", account, err)
	}
	if state != database.ServerTransition {
		return state, nil
	}
	if !last.Valid {
		return 0, fmt.Errorf("account %d is in transition without a lastlogin", account)
	}
	if s.srv.now().Sub(last.Time) > transitionTimeout {
		s.setLoginState(ctx, account, database.NotLoggedIn)
		return database.NotLoggedIn, nil
	}
	if err := s.srv.store.ClearLoginState(ctx, account); err != nil {
		return 0, fmt.Errorf("login state of account %d: %w", account, err)
	}
	return state, nil
}

// setLoginState stores an account's login state. A failure is only logged, as in Java.
// Port of client/Client.java updateLoginState.
func (s *session) setLoginState(ctx context.Context, account int32, state database.LoginState) {
	if err := s.srv.store.SetLoginState(ctx, account, state, s.srv.now()); err != nil {
		s.log.Error("could not store the login state", "account", account, "state", int(state), "err", err)
	}
}
