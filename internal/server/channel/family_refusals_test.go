package channel

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// FamilyUseHandler.java, AcceptFamilyHandler.java: what is refused.
func TestFamilyUseAndJoinRefusals(t *testing.T) {
	t.Parallel()
	s := newSocialServer(t)
	adopt(t, s, s.alice, s.bob, alice, "Bob", 1)
	said(s.alice)
	hub := s.social()
	hub.mu.Lock()
	hub.familyByChar[alice].reputation = 10_000
	hub.mu.Unlock()
	use := func(idx int32, name string) []string { return sends(s.alice, req(opcodes.Recv_USE_FAMILY, idx, name)) }
	info := wire(s.familyInfo(alice))

	// someone who is not of the family, then someone who has a summons to answer already
	if got := use(entitlementSummon, "Carol"); !slices.Equal(got, []string{info, familyMsg(67, 0)}) {
		t.Errorf("no kin: %v", got)
	}
	hub.mu.Lock()
	hub.summonInvites[bob] = socialSummonInvite{fromID: carol}
	hub.mu.Unlock()
	if got := use(entitlementSummon, "Bob"); !slices.Equal(got, []string{info, familyMsg(74, 0)}) {
		t.Errorf("busy: %v", got)
	}
	if got := use(entitlementReunion, "Alice"); !slices.Equal(got, []string{info}) {
		t.Errorf("oneself: %v", got)
	}
	// from an event's map there is no leaving for the other
	s.change(t, bob, func(p *Player) { p.instance = 7 })
	s.change(t, alice, func(p *Player) { p.instance = 7 })
	hub.mu.Lock()
	delete(hub.summonInvites, bob)
	hub.mu.Unlock()
	for _, idx := range []int32{entitlementReunion, entitlementSummon} {
		if got := use(idx, "Bob"); !slices.Equal(got, []string{info, familyMsg(75, 0)}) {
			t.Errorf("entitlement %d in an event: %v", idx, got)
		}
	}
	s.change(t, bob, func(p *Player) { p.instance = 0 })
	s.change(t, alice, func(p *Player) { p.instance = 0 })

	// a family too deep to be taken in
	sends(s.bob, req(opcodes.Recv_SEPARATE_FAMILY_BY_JUNIOR))
	said(s.alice)
	sends(s.alice, req(opcodes.Recv_ADD_FAMILY, "Bob"))
	said(s.bob)
	hub.mu.Lock()
	for _, f := range hub.families {
		f.generations = shippedGame.FamilyMaxGenerations
	}
	hub.mu.Unlock()
	got := sends(s.bob, req(opcodes.Recv_ACCEPT_FAMILY, int32(alice), "x", int8(1)))
	if !slices.Equal(got, []string{familyMsg(76, 0)}) || !slices.Equal(said(s.alice), []string{familyMsg(76, 0)}) {
		t.Errorf("too deep: %v", got)
	}

	// an invitation is stale once the inviter is in the invited one's family
	hub.mu.Lock()
	for _, f := range hub.families {
		f.generations = 1
	}
	hub.familyInvites[bob] = socialInvite{fromID: alice}
	mine, theirs := hub.familyByChar[bob], hub.familyByChar[alice]
	hub.joinFamily(theirs, mine)
	hub.mu.Unlock()
	if got := sends(s.bob, req(opcodes.Recv_ACCEPT_FAMILY, int32(alice), "x", int8(1))); len(got) != 0 {
		t.Errorf("a family tied to itself: %v", got)
	}
}

type failingSaves struct{ *fakeStore }

func (failingSaves) SaveCharacter(context.Context, CharacterUpdate) error {
	return errors.New("no")
}

// Character.java writeToDB: reputation that did not get written is saved again.
func TestFamilyReputationOfAFailedSave(t *testing.T) {
	t.Parallel()
	store := failingSaves{storeOn(130020000, nil)}
	ts := startServer(t, store, testMaps, fakeData{}, nil)
	ts.enter(t, 20, 200)
	hub := ts.social()
	hub.mu.Lock()
	f := hub.newFamily(0)
	e := newFamilyEntry(f.id, 200, "Evan", 10, 0)
	hub.addFamilyEntry(f, e)
	e.repChanged = true
	hub.mu.Unlock()
	if err := ts.saveNow(t.Context(), ts.member(t, 200)); err == nil {
		t.Fatal("saved")
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if !e.repChanged {
		t.Error("forgotten")
	}
}
