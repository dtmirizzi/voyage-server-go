package channel

import (
	"slices"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

func familyEntry(s *socialServer, id int32) (e socialFamilyEntry, ok bool) {
	hub := s.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	p := hub.familyByChar[id]
	if p == nil {
		return e, false
	}
	return *p, true
}

func familyMsg(typ, mesos int32) string { return wire(familyMessagePacket(typ, mesos)) }

// adopt has senior invite a junior, and the junior answer.
func adopt(t *testing.T, s *socialServer, senior, junior *testClient, seniorID int32, name string, accept int8) []string {
	t.Helper()
	sends(senior, req(opcodes.Recv_ADD_FAMILY, name))
	said(junior)
	return sends(junior, req(opcodes.Recv_ACCEPT_FAMILY, seniorID, "x", accept))
}

func TestFamilyJoining(t *testing.T) {
	t.Parallel()
	s := newSocialServer(t)
	add := func(name string) []string { return sends(s.alice, req(opcodes.Recv_ADD_FAMILY, name)) }
	expect := func(what string, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %v want %v", what, got, want)
		}
	}
	expect("nobody", add("Nobody"), familyMsg(65, 0))
	expect("oneself", add("Alice"), enabled)
	s.change(t, bob, func(p *Player) { p.Char.Level = 10 })
	expect("too young", add("Bob"), familyMsg(77, 0))
	s.change(t, bob, func(p *Player) { p.Char.Level = 51 })
	expect("too far in level", add("Bob"), familyMsg(72, 0))
	s.change(t, bob, func(p *Player) { p.Char.Level = 25 })

	sends(s.alice, req(opcodes.Recv_ADD_FAMILY, "Bob"))
	expect("invitation", said(s.bob), wire(familyInvitePacket(alice, "Alice")))
	expect("still asked", add("Bob"), familyMsg(73, 0))
	expect("someone else's invitation", sends(s.bob, req(opcodes.Recv_ACCEPT_FAMILY, int32(carol), "x", int8(1))))
	expect("an inviter who is not there", sends(s.bob, req(opcodes.Recv_ACCEPT_FAMILY, int32(1), "x", int8(1))), familyMsg(0, 0))
	expect("declining", sends(s.bob, req(opcodes.Recv_ACCEPT_FAMILY, int32(alice), "x", int8(0))), familyMsg(0, 0))
	expect("told", said(s.alice), wire(familyJoinResponsePacket(false, "Bob")))
	if _, ok := familyEntry(s, bob); ok {
		t.Fatal("Bob joined although he declined")
	}

	got := adopt(t, s, s.alice, s.bob, alice, "Bob", 1)
	if !slices.Contains(got, wire(familySeniorMessagePacket("Alice"))) {
		t.Errorf("joining: %v", got)
	}
	e, _ := familyEntry(s, bob)
	a, _ := familyEntry(s, alice)
	if e.seniorID != alice || a.juniorCount() != 1 || e.familyID != a.familyID {
		t.Errorf("bob %+v alice %+v", e, a)
	}
	said(s.alice)
	expect("already family", add("Bob"), enabled)

	// a senior has two juniors at most
	adopt(t, s, s.alice, s.carol, alice, "Carol", 1)
	said(s.alice)
	hub := s.social()
	hub.mu.Lock()
	delete(hub.familyByChar, carol)
	hub.mu.Unlock()
	got = adopt(t, s, s.alice, s.carol, alice, "Carol", 1)
	expect("no room", got)
	expect("no room, told", said(s.alice), familyMsg(1, 0))
}

func TestFamilyMessagesSummonsAndSeparation(t *testing.T) {
	t.Parallel()
	s := newSocialServer(t)
	adopt(t, s, s.alice, s.bob, alice, "Bob", 1)
	said(s.alice)
	adopt(t, s, s.bob, s.carol, bob, "Carol", 1)
	said(s.bob)
	said(s.alice)

	// only the head of the family sets its precepts
	sends(s.bob, req(opcodes.Recv_CHANGE_FAMILY_MESSAGE, "mine"))
	sends(s.alice, req(opcodes.Recv_CHANGE_FAMILY_MESSAGE, strings.Repeat("x", 201)))
	sends(s.alice, req(opcodes.Recv_CHANGE_FAMILY_MESSAGE, "be kind"))
	hub := s.social()
	a, _ := familyEntry(s, alice)
	hub.mu.Lock()
	message := hub.families[a.familyID].message
	hub.mu.Unlock()
	if message != "be kind" {
		t.Errorf("precepts %q", message)
	}

	got := sends(s.carol, req(opcodes.Recv_OPEN_FAMILY_PEDIGREE, "Alice"))
	if len(got) != 1 || !strings.Contains(got[0], mapleString("Alice")[4:]) {
		t.Errorf("pedigree %v", got)
	}

	reputation := func(n int32) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hub.familyByChar[alice].reputation = n
	}
	use := func(idx int32, name string) []string {
		parts := []any{idx}
		if name != "" {
			parts = append(parts, name)
		}
		return sends(s.alice, req(opcodes.Recv_USE_FAMILY, parts...))
	}
	if got := use(1, "Carol"); len(got) != 0 {
		t.Errorf("without reputation: %v", got)
	}
	reputation(100_000)
	use(1, "Carol")
	want := wire(familySummonRequestPacket("Alice", "Alice"))
	if got := said(s.carol); !slices.Equal(got, []string{want}) {
		t.Fatalf("summons: got %v want %v", got, want)
	}
	if e, _ := familyEntry(s, alice); !e.used[1] || e.reputation != 100_000-familyEntitlements[1].cost {
		t.Errorf("not paid for: %+v", e)
	}
	// refusing gives the summons back
	said(s.alice)
	sends(s.carol, req(opcodes.Recv_FAMILY_SUMMON_RESPONSE, "Alice", int8(0)))
	if e, _ := familyEntry(s, alice); e.used[1] || e.reputation != 100_000 {
		t.Errorf("not refunded: %+v", e)
	}
	denied := wire(chat.ServerNotice(chat.NoticePinkText, "Carol has denied the summon request."))
	if got := said(s.alice); !slices.Contains(got, denied) {
		t.Errorf("alice was not told: %v", got)
	}
	if got := sends(s.carol, req(opcodes.Recv_FAMILY_SUMMON_RESPONSE, "Alice", int8(1))); len(got) != 0 {
		t.Errorf("answering twice: %v", got)
	}

	// Java does nothing for the rate buffs, and takes nothing for them
	use(2, "")
	if e, _ := familyEntry(s, alice); e.used[2] || e.reputation != 100_000 {
		t.Errorf("buff: %+v", e)
	}

	// parting costs mesos by the difference in level
	separate := func(c *testClient, parts ...any) []string {
		w := request(opcodes.Recv_SEPARATE_FAMILY_BY_JUNIOR)
		if len(parts) > 0 {
			w = request(opcodes.Recv_SEPARATE_FAMILY_BY_SENIOR)
			w.WriteInt(parts[0].(int32))
		}
		return sends(c, w)
	}
	said(s.bob)
	s.change(t, carol, func(p *Player) { p.Char.Meso = 0 })
	cost := int32(2500*5 + 25) // Carol is 30, Bob 25
	if got := separate(s.carol); !slices.Equal(got, []string{familyMsg(80, cost)}) {
		t.Errorf("too poor to leave: %v", got)
	}
	if got := separate(s.bob, int32(alice)); len(got) != 0 {
		t.Errorf("Alice is no junior of Bob: %v", got)
	}
	s.change(t, carol, func(p *Player) { p.Char.Meso = 100_000 })
	// whoever leaves heads a family of their own
	separate(s.carol)
	alices, _ := familyEntry(s, alice)
	if e, _ := familyEntry(s, carol); e.familyID == alices.familyID || e.seniorID != 0 {
		t.Errorf("Carol is still of the family: %+v", e)
	}
	if got := read(t, s.testServer, carol, func(p *Player) int32 { return p.Char.Meso }); got != 100_000-cost {
		t.Errorf("carol has %d", got)
	}
	if got := said(s.bob); !slices.Contains(got, pinkText("Carol has left the family.")) {
		t.Errorf("bob was not told: %v", got)
	}
	// Alice gave half of the 660 Carol cost Bob, as his senior, and pays (25/20+10)*25*2 for Bob
	separate(s.alice, int32(bob))
	a, _ = familyEntry(s, alice)
	b, _ := familyEntry(s, bob)
	if b.familyID == a.familyID || a.juniorCount() != 0 || a.reputation != 100_000-330-550 {
		t.Errorf("bob %+v alice %+v", b, a)
	}
}
