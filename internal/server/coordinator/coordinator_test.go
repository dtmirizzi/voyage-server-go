package coordinator

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/database"
)

type rows struct {
	of     map[int32][]database.HWIDRelevance
	expiry time.Time
	err    error
}

func (r *rows) HWIDsOfAccount(_ context.Context, id int32) ([]database.HWIDRelevance, error) {
	return r.of[id], r.err
}

func (r *rows) RegisterHWID(_ context.Context, id int32, hwid string, expiry time.Time) error {
	r.of[id], r.expiry = append(r.of[id], database.HWIDRelevance{HWID: hwid}), expiry
	return nil
}

func (r *rows) TouchHWID(_ context.Context, id int32, hwid string, expiry time.Time, relevance int) error {
	for i := range r.of[id] {
		if r.of[id][i].HWID == hwid {
			r.of[id][i].Relevance = relevance
		}
	}
	r.expiry = expiry
	return nil
}

func (r *rows) DeleteExpiredHWIDs(context.Context) error { return r.err }

var at = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

func deterring(store Store, maxHWID int) *Coordinator {
	c := New(Options{DeterredMulticlient: true, IPValidation: true, MaxAllowedAccountHWID: maxHWID,
		MaxLoginAttempts: 2, LoginAttemptDuration: time.Minute}, store, slog.New(slog.DiscardHandler))
	c.now = func() time.Time { return at }
	return c
}

func TestNothingIsRefusedWhenOff(t *testing.T) {
	for _, c := range []*Coordinator{nil, New(Options{}, nil, slog.Default())} {
		c.CloseLogin("a", "h")
		c.CloseGame("h")
		c.SetTransition("a", 1)
		if first, second := c.CanStartLogin("a"), c.CanStartLogin("a"); !first || !second || c.AttemptLogin(t.Context(), 1, "h", false) != Success ||
			c.AttemptGame(t.Context(), "a", 1, "h") != Success || !c.ValidateTransition("a", 9) || !c.HasTransition("a") {
			t.Errorf("%v refuses", c)
		}
	}
	var c *Coordinator
	c.Run(t.Context())
}

func TestOneClientToAMachine(t *testing.T) {
	store := &rows{of: map[int32][]database.HWIDRelevance{}}
	c := deterring(store, 2)
	ctx := t.Context()
	if !c.CanStartLogin("a") || c.CanStartLogin("a") {
		t.Fatal("one login connection to an address")
	}
	if got := c.AttemptLogin(ctx, 1, "h1", false); got != Success {
		t.Fatal(got)
	}
	if got := c.AttemptLogin(ctx, 2, "h1", false); got != RemoteLoggedIn {
		t.Error("the machine is on:", got)
	}
	c.CloseLogin("a", "h1")
	if !c.CanStartLogin("a") {
		t.Error("closed, it may connect again")
	}
	if got := c.AttemptGame(ctx, "a", 1, "h1"); got != Success || len(store.of[1]) != 1 {
		t.Fatal(got, store.of)
	}
	if c.CanStartLogin("a") {
		t.Error("its machine is in the game")
	}
	c.CloseGame("h1")
	if got := c.AttemptLogin(ctx, 1, "h1", false); got != Success || store.of[1][0].Relevance != 1 {
		t.Error("a known machine counts its use:", got, store.of)
	}
}

func TestMachinesAndAttemptsOfAnAccount(t *testing.T) {
	store := &rows{of: map[int32][]database.HWIDRelevance{1: {{HWID: "other", Relevance: 0}}}}
	c := deterring(store, 1)
	ctx := t.Context()
	if got := c.AttemptLogin(ctx, 1, "new", true); got != RemoteReachedLimit {
		t.Error("a second machine:", got)
	}
	if got := c.AttemptLogin(ctx, 1, "new", false); got != RemoteReachedLimit {
		t.Error("a second machine:", got)
	}
	c.AttemptLogin(ctx, 1, "other", true)
	if got := c.AttemptLogin(ctx, 1, "other", true); got != ManyAccountAttempts {
		t.Error("too many attempts:", got)
	}
	c.CloseGame("other")
	c.now = func() time.Time { return at.Add(time.Hour) }
	c.clearExpiredAttempts()
	if got := c.AttemptLogin(ctx, 1, "other", true); got != Success {
		t.Error("after a while:", got)
	}
	store.err = errors.New("no database")
	if got := c.AttemptLogin(ctx, 2, "x", false); got != RemoteReachedLimit {
		t.Error("unreadable machines:", got)
	}
	c.clearExpiredHWIDs(ctx)
}

func TestExpiry(t *testing.T) {
	c := deterring(nil, 1)
	for relevance, hours := range map[int]int{0: 3, 4: 3, 5: 28, 15: 175, 30: 1690, 127: 1690} {
		if got := c.expiry(relevance).Sub(at); got != time.Duration(hours)*time.Hour {
			t.Errorf("relevance %d: %v", relevance, got)
		}
	}
}

func TestTransitionIsOnceAndTheSameAddress(t *testing.T) {
	c := deterring(nil, 1)
	c.SetTransition("a", 7)
	if !c.HasTransition("a") || c.ValidateTransition("b", 7) || !c.ValidateTransition("a", 7) || c.ValidateTransition("a", 7) {
		t.Error("an address moves with the character it chose, once")
	}
	c.SetTransition("a", 7)
	if c.ValidateTransition("a", 8) {
		t.Error("another character")
	}
}

func TestRunEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	deterring(nil, 1).Run(ctx)
}
