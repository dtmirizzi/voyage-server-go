package channel

import (
	"context"
	"slices"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// The party operations, with what each leaves of the party.
func TestPartyOperations(t *testing.T) {
	t.Parallel()
	d := newDuo(t, fakeData{}, newMobMap(1), nil)
	hub := d.social()
	party := func() (leader int32, ids []int32) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		if p := hub.parties[hub.partyByChar[200]]; p != nil {
			return p.leaderID, p.memberIDs()
		}
		return 0, nil
	}
	do := func(c *testClient, parts ...any) []string {
		t.Helper()
		return sends(c, req(opcodes.Recv_PARTY_OPERATION, parts...))
	}
	is := func(what string, leader int32, ids ...int32) {
		t.Helper()
		if l, got := party(); l != leader || !slices.Equal(got, ids) {
			t.Errorf("%s: leader %d, members %v", what, l, got)
		}
	}
	says := func(what string, got []string, status int, name string) {
		t.Helper()
		if !slices.Contains(got, wire(partyStatusMessage(status, name))) {
			t.Errorf("%s: %v", what, got)
		}
	}
	join := func() {
		t.Helper()
		do(d.evan, int8(4), "Spouse")
		said(d.spouse)
		hub.mu.Lock()
		id := hub.partyByChar[200]
		hub.mu.Unlock()
		do(d.spouse, int8(3), id)
		said(d.evan)
	}

	says("nobody of that name", do(d.evan, int8(4), "Nobody"), 19, "")
	do(d.spouse, int8(3), int32(77)) // no invitation
	do(d.evan, int8(2))              // in no party
	do(d.evan, int8(5), int32(210))
	do(d.evan, int8(6), int32(210))
	is("nothing yet", 0)

	do(d.evan, int8(4), "Spouse") // inviting makes the party
	is("invited", 200, 200)
	says("asked twice", do(d.evan, int8(4), "Spouse"), 22, "Spouse")
	d.evan.receiveAll(quietPeriod)
	sends(d.spouse, req(opcodes.Recv_DENY_PARTY_REQUEST, int8(0), "PS: Evan"))
	expired := wire(chat.ServerNotice(chat.NoticePinkText, "You couldn't join the party due to an expired invitation request."))
	hub.mu.Lock()
	refused := hub.partyByChar[200]
	hub.mu.Unlock()
	if got := do(d.spouse, int8(3), refused); !slices.Contains(got, expired) {
		t.Errorf("after denying: %v", got)
	}
	is("after denying", 200, 200)

	join()
	is("joined", 200, 200, 210)
	says("already in one", do(d.evan, int8(4), "Spouse"), 16, "")
	do(d.spouse, int8(5), int32(200)) // only the leader expels
	do(d.spouse, int8(6), int32(210))
	do(d.evan, int8(6), int32(999))
	do(d.evan, int8(5), int32(200))
	is("unchanged", 200, 200, 210)
	do(d.evan, int8(6), int32(210))
	is("handed on", 210, 200, 210)
	said(d.evan)
	do(d.spouse, int8(5), int32(200))
	hub.mu.Lock()
	still := hub.partyByChar[200]
	hub.mu.Unlock()
	if still != 0 {
		t.Error("Evan was not expelled")
	}
	said(d.evan)
	if id, err := ask(context.Background(), d.member(t, 200).session, func(p *Player) int32 { return p.Char.PartyID }); err != nil || id != -1 {
		t.Errorf("Evan's party: %d, %v", id, err)
	}
	do(d.spouse, int8(2))

	do(d.evan, int8(1))
	join()
	do(d.spouse, int8(2))
	said(d.evan)
	is("she left", 200, 200)
	join()
	do(d.evan, int8(2)) // the leader's leaving ends it
	is("disbanded", 0)
}
