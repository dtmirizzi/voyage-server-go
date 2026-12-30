package channel

import (
	"context"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	ringBox     = 2240000 // the moonstone engagement box
	engageItems = `{
		"2240000": {"info": {}},
		"4031357": {"info": {}},
		"4031358": {"info": {}},
		"4031377": {"info": {}},
		"4000000": {"info": {}}
	}`
)

// courting has Evan, of level 50 with a ring box, and Spouse of level 50 and the other
// gender on one map.
func courting(t *testing.T) *duo {
	t.Helper()
	return newDuo(t, withWeddingEvent(t, miscGame(t, "testdata", engageItems)), newMobMap(1), func(p *Player) {
		p.Char.Level = 50
		p.Char.PartnerID, p.Char.MarriageItemID, p.RelationshipID, p.MarriageRing = 0, 0, 0, nil
		for _, kind := range []character.InventoryType{character.InventoryUse, character.InventoryEtc} {
			inv := p.Char.Inventory(kind)
			for _, it := range inv.Items() {
				inv.RemoveSlot(it.Position)
			}
		}
		worn := p.Char.Inventory(character.InventoryEquipped)
		for _, ring := range weddingRings {
			if it := worn.FindByID(ring); it != nil {
				worn.RemoveSlot(it.Position)
			}
		}
		if p.Char.ID == 200 {
			p.Char.Gender = 0
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(ringBox, 1, 1))
		} else {
			p.Char.Gender = 1
		}
	})
}

// read returns something of a player, as its own session sees it.
func read[T any](t *testing.T, ts *testServer, id int32, f func(*Player) T) (v T) {
	t.Helper()
	ts.change(t, id, func(p *Player) { v = f(p) })
	return v
}

func popupText(s string) string {
	return hex.EncodeToString(chat.ServerNotice(chat.NoticePopup, s).Bytes())
}

var canceled = hex.EncodeToString(marriageCanceled().Bytes())

func said(c *testClient) []string {
	got, _ := c.receiveAll(quietPeriod)
	return hexes(got)
}

func holds(t *testing.T, d *duo, who, item int32) int {
	t.Helper()
	return read(t, d.testServer, who, func(p *Player) int {
		return len(p.Char.Inventory(character.ItemInventoryType(item)).ListByID(item))
	})
}

type engagement struct{ partner, token, marriage int32 }

func engagementOf(t *testing.T, d *duo, who int32) engagement {
	t.Helper()
	return read(t, d.testServer, who, func(p *Player) engagement {
		return engagement{p.Char.PartnerID, p.Char.MarriageItemID, p.RelationshipID}
	})
}

func TestProposalRefused(t *testing.T) {
	t.Parallel()
	d := courting(t)
	// Each case spoils one precondition, and puts it right afterwards.
	for _, tt := range []struct {
		name, target, want string
		item               int32
		who                int32
		spoil, mend        func(*Player)
	}{
		{name: "nobody", target: "Nobody", want: popupText("Unable to find Nobody on this channel.")},
		{name: "oneself", target: "Evan", want: popupText("You can't engage yourself.")},
		{name: "holding a box", want: popupText("You're already engaging someone!"), who: 200,
			spoil: func(p *Player) { p.Char.MarriageItemID = ringBox }, mend: func(p *Player) { p.Char.MarriageItemID = 0 }},
		{name: "engaged", want: popupText("You're already engaged!"), who: 200,
			spoil: func(p *Player) { p.Char.PartnerID = 3 }, mend: func(p *Player) { p.Char.PartnerID = 0 }},
		{name: "married", want: popupText("You're already married!"), who: 200,
			spoil: func(p *Player) { p.Char.PartnerID, p.MarriageRing = 3, &Ring{} },
			mend:  func(p *Player) { p.Char.PartnerID, p.MarriageRing = 0, nil }},
		{name: "young", want: popupText("You can only propose being level 50 or higher."), who: 200,
			spoil: func(p *Player) { p.Char.Level = 49 }, mend: func(p *Player) { p.Char.Level = 50 }},
		{name: "the other young", want: popupText("You can only propose to someone level 50 or higher."), who: 210,
			spoil: func(p *Player) { p.Char.Level = 49 }, mend: func(p *Player) { p.Char.Level = 50 }},
		{name: "no box", item: 2240001},
		{name: "not a box", item: 4000000},
		{name: "taken", want: popupText("The player is already engaged!"), who: 210,
			spoil: func(p *Player) { p.Char.PartnerID = 3 }, mend: func(p *Player) { p.Char.PartnerID = 0 }},
		{name: "the other married", want: popupText("The player is already married!"), who: 210,
			spoil: func(p *Player) { p.Char.PartnerID, p.MarriageRing = 3, &Ring{} },
			mend:  func(p *Player) { p.Char.PartnerID, p.MarriageRing = 0, nil }},
		{name: "the other has a ring", want: popupText("The player already holds a marriage ring..."), who: 210,
			spoil: func(p *Player) {
				p.Char.Inventory(character.InventoryEquip).AddItemFromDB(character.NewEquip(weddingRingMoonstone, 90, 0))
			},
			mend: func(p *Player) { p.Char.Inventory(character.InventoryEquip).RemoveSlot(90) }},
		{name: "has a ring", want: popupText("You can't propose while holding a marriage ring!"), who: 200,
			spoil: func(p *Player) {
				p.Char.Inventory(character.InventoryEquip).AddItemFromDB(character.NewEquip(weddingRingMoonstone, 90, 0))
			},
			mend: func(p *Player) { p.Char.Inventory(character.InventoryEquip).RemoveSlot(90) }},
		{name: "same gender", want: popupText("You may only propose to a female!"), who: 210,
			spoil: func(p *Player) { p.Char.Gender = 0 }, mend: func(p *Player) { p.Char.Gender = 1 }},
	} {
		if tt.spoil != nil {
			d.change(t, tt.who, tt.spoil)
		}
		if tt.target == "" {
			tt.target = "Spouse"
		}
		if tt.item == 0 {
			tt.item = ringBox
		}
		d.evan.send(ringActionRequest(0, tt.target, tt.item))
		want := []string{tt.want, canceled, enabled}
		if tt.want == "" {
			want = want[1:]
		}
		if got := said(d.evan); !slices.Equal(got, want) {
			t.Errorf("%s: got %v want %v", tt.name, got, want)
		}
		if tt.mend != nil {
			d.change(t, tt.who, tt.mend)
		}
	}
	if got := read(t, d.testServer, 200, func(p *Player) int32 { return p.Char.MarriageItemID }); got != 0 {
		t.Error("a refused proposal stays", got)
	}
	d.spouse.expectSilence()
}

// propose has Evan propose to Spouse and checks the request that Spouse sees.
func propose(t *testing.T, d *duo) {
	t.Helper()
	d.evan.send(ringActionRequest(0, "Spouse", int32(ringBox)))
	if got := said(d.evan); !slices.Equal(got, []string{enabled}) {
		t.Fatalf("proposing: %v", got)
	}
	// opcode, mode 0, name, id
	opcode := hex.EncodeToString(packet.NewOpcodeWriter(opcodes.Send_MARRIAGE_REQUEST).Bytes())
	want := opcode + "00" + mapleString("Evan") + evanID
	if got := said(d.spouse); !slices.Equal(got, []string{want}) {
		t.Fatalf("request: got %v want %v", got, want)
	}
}

func TestProposalAnswered(t *testing.T) {
	t.Parallel()
	d := courting(t)
	propose(t, d)
	d.spouse.send(ringActionRequest(2, true, "Evan", int32(200)))
	evan, spouse := said(d.evan), said(d.spouse)

	if got := engagementOf(t, d, 200); got != (engagement{210, 4031357, 77}) {
		t.Errorf("proposer: %+v", got)
	}
	if got := engagementOf(t, d, 210); got != (engagement{200, 4031358, 77}) {
		t.Errorf("proposed: %+v", got)
	}
	if holds(t, d, 200, ringBox) != 0 || holds(t, d, 200, 4031357) != 1 || holds(t, d, 210, 4031358) != 1 {
		t.Error("the box was not exchanged for the tokens")
	}
	window := hex.EncodeToString(engaged(77, 200, 210, "Evan", "Spouse").Bytes())
	for who, got := range map[string][]string{"proposer": evan, "proposed": spouse} {
		if !slices.Contains(got, window) {
			t.Errorf("%s saw no engagement window: %v", who, got)
		}
	}
	// mode 11, marriage, groom, bride, 1, the two rings, two names of 13 bytes
	if want := "0b4d000000c8000000d20000000100"; window[4:4+len(want)] != want || len(window) != 2*(2+1+12+2+8+26) {
		t.Errorf("window %s", window)
	}
	d.evan.send(ringActionRequest(3, int32(4031357)))
	said(d.evan)
	if got := engagementOf(t, d, 200); got.partner != -1 || got.token != -1 || got.marriage != -1 {
		t.Errorf("after breaking it off: %+v", got)
	}
	said(d.spouse)
	if got := engagementOf(t, d, 210); got.partner != -1 || holds(t, d, 210, 4031358) != 0 {
		t.Errorf("the other after breaking off: %+v", got)
	}
}

func TestProposalDeclined(t *testing.T) {
	t.Parallel()
	d := courting(t)
	propose(t, d)
	d.spouse.send(ringActionRequest(2, false, "Evan", int32(200)))
	want := []string{popupText("She has politely declined your engagement request."), canceled}
	if got := said(d.evan); !slices.Equal(got, want) {
		t.Errorf("proposer: got %v want %v", got, want)
	}
	if got := said(d.spouse); !slices.Equal(got, []string{enabled}) {
		t.Errorf("proposed: %v", got)
	}
	if got := engagementOf(t, d, 200); got != (engagement{0, -1, 0}) || holds(t, d, 200, ringBox) != 1 {
		t.Errorf("proposer keeps the box and is free again: %+v", got)
	}
}

func TestProposalAnswerIgnored(t *testing.T) {
	t.Parallel()
	d := courting(t)
	propose(t, d)
	answer := func(name string, id int32) {
		t.Helper()
		d.spouse.send(ringActionRequest(2, true, name, id))
		if got := said(d.spouse); !slices.Equal(got, []string{enabled}) {
			t.Errorf("answer %s %d: %v", name, id, got)
		}
		if got := engagementOf(t, d, 210); got.partner != 0 {
			t.Errorf("engaged after answering %s %d", name, id)
		}
	}
	answer("Nobody", 200)
	answer("Evan", 1)
	d.change(t, 200, func(p *Player) { p.Char.HP = 0 })
	answer("Evan", 200)
	d.change(t, 200, func(p *Player) {
		p.Char.HP = 50
		p.Char.Inventory(character.InventoryUse).RemoveSlot(1) // the box is gone
	})
	answer("Evan", 200)
	d.evan.expectSilence()
	// canceling takes the proposal back, so a late answer finds none
	d.evan.send(ringActionRequest(1))
	said(d.evan)
	if got := engagementOf(t, d, 200); got.token != -1 {
		t.Errorf("canceled: %+v", got)
	}
}

func TestWeddingInvitations(t *testing.T) {
	t.Parallel()
	d := courting(t)
	d.change(t, 200, func(p *Player) {
		p.Char.PartnerID = 210
		etc := p.Char.Inventory(character.InventoryEtc)
		etc.AddItemFromDB(character.NewItem(invitationChapel, 1, 2))
		etc.AddItemFromDB(character.NewItem(4000000, 2, 1))
	})
	invite := func(name string, slot int) []string {
		d.evan.send(ringActionRequest(5, name, int32(1), slot))
		return said(d.evan)
	}
	// an empty slot and a thing that is no invitation
	for _, slot := range []int{9, 2} {
		if got := invite("Spouse", slot); !slices.Equal(got, []string{enabled}) {
			t.Errorf("slot %d: %v", slot, got)
		}
	}
	// Java leaves the client waiting when there is no such guest
	if got := invite("Nobody", 1); !slices.Equal(got, []string{pinkText("Unable to find Nobody!")}) {
		t.Errorf("nobody: %v", got)
	}
	d.store.mu.Lock()
	notes := len(d.store.notes["Spouse"])
	d.store.mu.Unlock()
	// no wedding is reserved, so none is sent, and the invitation is used up all the same
	got := invite("Spouse", 1)
	refused := pinkText("Invitation was not sent to 'Spouse'. Either the time for your marriage reservation already came or it was not found.")
	if len(got) != 3 || got[0] != refused || got[2] != enabled {
		t.Errorf("invite: %v", got)
	}
	if n := read(t, d.testServer, 200, func(p *Player) int16 {
		return p.Char.Inventory(character.InventoryEtc).Item(1).Quantity
	}); n != 1 {
		t.Error("invitations left", n)
	}
	d.store.mu.Lock()
	defer d.store.mu.Unlock()
	if len(d.store.notes["Spouse"]) != notes {
		t.Error("a note promised a wedding that is not reserved")
	}
	// opening one shows nothing
	d.evan.send(ringActionRequest(6, 1, int32(receivedInvitationChapel)))
	if got := said(d.evan); !slices.Equal(got, []string{enabled}) {
		t.Errorf("open: %v", got)
	}
}

func TestWeddingWishlist(t *testing.T) {
	t.Parallel()
	d := courting(t)
	wish := func(c *testClient, wishes ...string) {
		t.Helper()
		parts := []any{int8(9), int16(len(wishes))}
		for _, w := range wishes {
			parts = append(parts, w)
		}
		c.send(req(opcodes.Recv_RING_ACTION, parts...))
		if got := said(c); !slices.Equal(got, []string{enabled}) {
			t.Errorf("wish: %v", got)
		}
	}
	wish(d.evan, "too early")
	in := d.startWedding(t, 200, 210, 200, 210)
	wishes := func(key string) string {
		if value := in.Property(key); value != nil {
			return *value
		}
		return ""
	}
	many := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}
	wish(d.evan, many...)
	wish(d.evan, "a second list")
	wish(d.spouse, "a pony")
	if got := wishes("groomWishlist"); got != strings.Join(many[:10], "\r\n")+"\r\n" {
		t.Errorf("groom wishes %q", got)
	}
	if got := wishes("brideWishlist"); got != "a pony\r\n" {
		t.Errorf("bride wishes %q", got)
	}
}

func TestCreateRelationship(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, groom := addThrowaway(t, db)
	_, bride := addThrowaway(t, db)
	id, err := db.CreateRelationship(ctx, groom, bride)
	if err != nil || id <= 0 {
		t.Fatal(id, err)
	}
	t.Cleanup(func() { _ = db.EndRelationship(context.Background(), id) })
	p := NewPlayer(character.New())
	p.Char.ID, p.Char.PartnerID = bride, groom
	if err := db.loadMarriage(ctx, p); err != nil || p.RelationshipID != id || p.PartnerName == "" {
		t.Errorf("loaded %d %q %v", p.RelationshipID, p.PartnerName, err)
	}
	if err := db.EndRelationship(ctx, id); err != nil {
		t.Fatal(err)
	}
	p.Char.PartnerID = groom
	if err := db.loadMarriage(ctx, p); err != nil || p.Char.PartnerID != -1 {
		t.Errorf("still married after the end: %d %v", p.Char.PartnerID, err)
	}
}
