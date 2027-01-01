package channel

import (
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// noteActionRequest builds a NOTE_ACTION packet.
func noteActionRequest(action int8, args ...any) *packet.Writer {
	w := request(opcodes.Recv_NOTE_ACTION)
	w.WriteByteInt(int(action))
	switch action {
	case 0:
		w.WriteMapleString(args[0].(string)) // charname
		w.WriteMapleString(args[1].(string)) // message
	case 1:
		num := args[0].(int)
		w.WriteByteInt(num)
		w.WriteByteInt(0) // unknown
		w.WriteByteInt(0) // unknown
		for i := 0; i < num; i++ {
			id := args[1+2*i].(int32)
			typ := args[2+2*i].(int8)
			w.WriteInt(id)
			w.WriteByteInt(int(typ))
			if typ == 3 {
				w.WriteInt(0) // wedding invitation number
			}
		}
	}
	return w
}

// ringActionRequest builds a RING_ACTION packet.
func ringActionRequest(mode int8, args ...any) *packet.Writer {
	w := request(opcodes.Recv_RING_ACTION)
	w.WriteByteInt(int(mode))
	switch mode {
	case 0:
		w.WriteMapleString(args[0].(string)) // name
		w.WriteInt(args[1].(int32))          // itemID
	case 1:
		// cancel proposal: no args beyond mode
	case 2:
		accepted := args[0].(bool)
		if accepted {
			w.WriteByteInt(1)
		} else {
			w.WriteByteInt(0)
		}
		w.WriteMapleString(args[1].(string)) // name
		w.WriteInt(args[2].(int32))          // id
	case 3:
		w.WriteInt(args[0].(int32)) // wItemID
	case 5:
		w.WriteMapleString(args[0].(string)) // name
		w.WriteInt(args[1].(int32))          // marriageId
		w.WriteByteInt(args[2].(int))        // slot
	case 6:
		w.WriteInt(int32(args[0].(int))) // slot
		w.WriteInt(args[1].(int32))      // invitationID
	}
	return w
}

// strangeDataRequest builds a STRANGE_DATA packet (no-op).
func strangeDataRequest() *packet.Writer {
	return request(opcodes.Recv_STRANGE_DATA)
}

func TestStrangeDataNoOp(t *testing.T) {
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, nil)
	c, _ := ts.enter(t, 1, 1)
	c.send(strangeDataRequest())
	// Should not crash or produce any output.
	packets, closed := c.receiveAll(quietPeriod)
	if closed {
		t.Fatal("connection closed after STRANGE_DATA")
	}
	// STRANGE_DATA should produce no response (no-op).
	for _, p := range packets {
		op := nrOpcodeOf(p)
		if op == opcodes.Send_STAT_CHANGED || op == opcodes.Send_SHOW_STATUS_INFO {
			continue // enable actions is fine
		}
		t.Errorf("unexpected packet opcode %d: %s", op, hex.EncodeToString(p))
	}
}

func TestNoteActionDiscard(t *testing.T) {
	store := newFakeStore()
	// Add a note for Evan to discard.
	store.notes["Evan"] = []Note{
		{ID: 100, From: "Admin", Message: "Hello!", SentAt: 1700000000000, Fame: 1},
	}
	ts := startServer(t, store, testMaps, fakeData{}, nil)
	c, _ := ts.enter(t, 20, 200)
	c.receiveAll(quietPeriod)

	// Discard the note.
	c.send(noteActionRequest(1, 1, int32(100), int8(1)))
	packets, closed := c.receiveAll(quietPeriod)
	if closed {
		t.Fatal("connection closed after note discard")
	}
	// Fame should have increased. The note should be gone.
	if len(store.notes["Evan"]) != 0 {
		t.Errorf("note not deleted: %d remaining", len(store.notes["Evan"]))
	}
	_ = packets
}

func TestNoteActionSend(t *testing.T) {
	store := newFakeStore()
	ts := startServer(t, store, testMaps, fakeData{}, nil)
	c, _ := ts.enter(t, 20, 200)
	c.receiveAll(quietPeriod)

	// NoteActionHandler.java: only one who has had a gift may answer it with a note.
	c.send(noteActionRequest(0, "Admin", "unasked"))
	c.receiveAll(quietPeriod)
	ts.change(t, 200, func(p *Player) { p.giftNotes = 1 })
	if len(store.notes["Admin"]) != 0 {
		t.Fatal("a note without a gift")
	}

	// Send a note reply.
	ts.change(t, 200, func(p *Player) { p.chat.inCashShop = true })
	c.send(noteActionRequest(0, "Admin", "Thanks!"))
	packets, closed := c.receiveAll(quietPeriod)
	// NoteActionHandler.java shows the locker again to one in the cash shop
	want := wire(showCashInventoryPacket(nil, 20, 4, 3))[:6]
	if !slices.ContainsFunc(hexes(packets), func(h string) bool { return strings.HasPrefix(h, want) }) {
		t.Errorf("no locker in %v", hexes(packets))
	}
	ts.change(t, 200, func(p *Player) { p.chat.inCashShop = false })
	if closed {
		t.Fatal("connection closed after note send")
	}
	// Check the note was sent to Admin.
	adminNotes, ok := store.notes["Admin"]
	if !ok || len(adminNotes) == 0 {
		t.Fatal("note not sent to Admin")
	}
	if adminNotes[len(adminNotes)-1].Message != "Thanks!" {
		t.Errorf("note message = %q, want Thanks!", adminNotes[len(adminNotes)-1].Message)
	}
	if adminNotes[len(adminNotes)-1].Fame != 1 {
		t.Errorf("note fame = %d, want 1", adminNotes[len(adminNotes)-1].Fame)
	}
	_ = packets
}

func TestRingActionCancelProposal(t *testing.T) {
	store := newFakeStore()
	// Give Evan a marriage item id.
	for id, load := range store.players {
		store.players[id] = func() *Player {
			p := load()
			if p.Char.ID == 200 {
				p.Char.MarriageItemID = 4030000
			}
			return p
		}
		break
	}
	ts := startServer(t, store, testMaps, fakeData{}, nil)
	c, _ := ts.enter(t, 20, 200)
	c.receiveAll(quietPeriod)

	// Cancel proposal (mode 1).
	c.send(ringActionRequest(1))
	packets, closed := c.receiveAll(quietPeriod)
	if closed {
		t.Fatal("connection closed after cancel proposal")
	}
	_ = packets
}

func TestRingActionEngageAccept(t *testing.T) {
	store := newFakeStore()
	ts := startServer(t, store, testMaps, fakeData{}, nil)

	// Both need to be level 50+.
	for id, load := range store.players {
		store.players[id] = func() *Player {
			p := load()
			p.Char.Level = 50
			if p.Char.Gender == 10 { // unset
				p.Char.Gender = 0
			}
			return p
		}
	}
	// Give Evan a wedding ring.
	eternalRing := int32(1112803) // weddingRingMoonstone
	for id, load := range store.players {
		store.players[id] = func() *Player {
			p := load()
			if p.Char.ID == 200 {
				p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(eternalRing, 1, 1))
			}
			return p
		}
		break
	}

	// Evan proposes to spouse.
	ce, _ := ts.enter(t, 20, 200)
	ce.receiveAll(quietPeriod)
	cs, _ := ts.enter(t, 21, 210)
	cs.receiveAll(quietPeriod)

	// Evan sends proposal to spouse.
	ce.send(ringActionRequest(0, "Spouse", eternalRing))
	ce.receiveAll(quietPeriod)

	// Spouse accepts.
	cs.receiveAll(quietPeriod)
	cs.send(ringActionRequest(2, true, "Evan", int32(200)))
	cs.receiveAll(quietPeriod)
	ce.receiveAll(quietPeriod)
}

func nrOpcodeOf(packet []byte) opcodes.SendOpcode {
	if len(packet) < 2 {
		return 0
	}
	return opcodes.SendOpcode(int(packet[0]) | int(packet[1])<<8)
}
