package channel

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// What the storage refuses, and that it moves nothing when it does.
func TestStorageRefusals(t *testing.T) {
	t.Parallel()
	d := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level, p.Char.Meso = 15, 150
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4000000, 1, 10))
		}
	})
	do := func(parts ...any) []string { return sends(d.evan, req(opcodes.Recv_STORAGE, parts...)) }
	refused := func(what string, got []string, code int) {
		t.Helper()
		want := wire(storageCode(code))
		if !slices.Contains(got, want) {
			t.Errorf("%s: %v", what, got)
		}
	}
	held := func() (n int, meso int32) {
		n = inspectPlayer(t, d.testServer, 200, func(p *Player) int { return p.Char.Inventory(character.InventoryEtc).CountByID(4000000) })
		return n, inspectPlayer(t, d.testServer, 200, func(p *Player) int32 { return p.Char.Meso })
	}
	do(int8(4), int8(character.InventoryEtc), int8(0)) // no window was opened
	d.change(t, 200, func(p *Player) { p.session.storage() })
	refused("nothing there", do(int8(4), int8(character.InventoryEtc), int8(0)), storageRefused)
	store := func(slot int16, id int32, n int16) []string { return do(int8(5), slot, id, n) }
	refused("none of it", store(1, 4000000, 0), storageRefused)
	refused("too many", store(1, 4000000, 11), storageRefused)
	refused("another thing", store(1, 4000001, 1), storageRefused)
	refused("no mesos to take", do(int8(7), int32(0)), storageRefused)
	refused("more than held", do(int8(7), int32(-151)), storageNoMesos)
	// arranging an empty storage is answered with what it holds (USE_STORAGE_ITEM_SORT)
	if got := do(int8(6)); len(got) == 0 || !strings.HasPrefix(got[0], pkt(opcodes.Send_STORAGE, "0f")) {
		t.Errorf("arrange: %v", got)
	}
	if n, meso := held(); n != 10 || meso != 150 {
		t.Fatalf("refusals moved things: %d, %d", n, meso)
	}
	store(1, 4000000, 4)
	if n, meso := held(); n != 6 || meso != 50 {
		t.Errorf("after storing: %d items, %d mesos", n, meso)
	}
	refused("no fee", store(1, 4000000, 1), storageNoMesos)
	do(int8(4), int8(character.InventoryEtc), int8(0))
	if n, _ := held(); n != 10 {
		t.Errorf("after taking out: %d", n)
	}
	do(int8(8))
}

// Duey sends nothing that it should not, and takes nothing when it refuses.
func TestDueyRefusesParcels(t *testing.T) {
	db := openTestDB(t)
	_, sender := addThrowaway(t, db)
	_, receiver := addThrowaway(t, db)
	var name, own string
	for id, into := range map[int32]*string{receiver: &name, sender: &own} {
		if err := db.sql.QueryRowContext(t.Context(), "SELECT name FROM characters WHERE id = ?", id).Scan(into); err != nil {
			t.Fatal(err)
		}
	}
	var account int32
	if err := db.sql.QueryRowContext(t.Context(), "SELECT accountid FROM characters WHERE id = ?", sender).Scan(&account); err != nil {
		t.Fatal(err)
	}
	d := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Meso = 100_000
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4000000, 1, 10))
		}
	})
	hub := misc2Of(d.Server)
	hub.db = db.sql
	t.Cleanup(func() {
		all, _ := hub.parcels(context.Background(), receiver, 0)
		for _, p := range all {
			_, _ = hub.removeParcel(context.Background(), receiver, p.id)
		}
	})
	d.change(t, 200, func(p *Player) { p.Char.ID, p.Char.AccountID = sender, account })
	send := func(kind int8, slot, n int16, meso int32, to string) []string {
		return sends(d.evan, req(opcodes.Recv_DUEY_ACTION, int8(dueySend), kind, slot, n, meso, to, int8(0)))
	}
	answered := func(what string, got []string, code int) {
		t.Helper()
		if !slices.Contains(got, wire(dueyMsg(code))) {
			t.Errorf("%s: %v", what, got)
		}
	}
	etc := int8(character.InventoryEtc)
	answered("too dear", send(0, 0, 0, 1_000_000, name), dueyNoMesos)
	answered("no such name", send(0, 0, 0, 500, "zzNobody0000"), dueyNoName)
	answered("her own account", send(0, 0, 0, 500, own), dueySameAcc)
	answered("an empty slot", send(etc, 9, 1, 0, name), dueyBad)
	answered("too many", send(etc, 1, 11, 0, name), dueyBad)
	d.change(t, 200, func(p *Player) {
		p.Char.SetGMLevel(2)
	})
	got := send(0, 0, 0, 500, name)
	answered("a GM", got, dueyBad)
	if !slices.Contains(got, wire(chat.ServerNotice(chat.NoticePinkText, "You cannot use Duey to send items at your GM level."))) {
		t.Errorf("a GM is told nothing: %s", strings.Join(got, " "))
	}
	if all, err := hub.parcels(t.Context(), receiver, 0); err != nil || len(all) != 0 {
		t.Errorf("parcels %v, %v", all, err)
	}
	meso := inspectPlayer(t, d.testServer, 200, func(p *Player) int32 { return p.Char.Meso })
	if meso != 100_000 {
		t.Errorf("mesos taken: %d", meso)
	}
}

// An item that gives one of several things gives it, and is used up.
func TestItemReward(t *testing.T) {
	t.Parallel()
	d := newDuo(t, miscGame(t, "testdata", `{
		"2022700": {"reward": {"0": {"item": 4000001, "count": 3, "prob": 1, "worldMsg": "lucky!"}}},
		"2022701": {"reward": {"0": {"item": 4000001, "count": 3, "prob": 0}}},
		"2022702": {"info": {}}
	}`), newMobMap(1), func(p *Player) {
		if p.Char.ID != 200 {
			return
		}
		use := p.Char.Inventory(character.InventoryUse)
		for _, it := range use.Items() {
			use.RemoveSlot(it.Position)
		}
		for i := range int16(3) {
			use.AddItemFromDB(item(2022700+int32(i), i+1, 1))
		}
	})
	count := func(kind character.InventoryType, id int32) int {
		return inspectPlayer(t, d.testServer, 200, func(p *Player) int { return p.Char.Inventory(kind).CountByID(id) })
	}
	open := func(slot int16, id int32) { sends(d.evan, req(opcodes.Recv_USE_ITEM_REWARD, slot, id)) }
	before := count(character.InventoryEtc, 4000001)
	open(2, 2022701)
	open(3, 2022702)
	open(1, 2022799) // not what is in the slot
	if n := count(character.InventoryEtc, 4000001); n != before {
		t.Fatalf("something came of nothing: %d", n-before)
	}
	said(d.spouse)
	open(1, 2022700)
	if n := count(character.InventoryEtc, 4000001); n != before+3 {
		t.Errorf("won %d", n-before)
	}
	if count(character.InventoryUse, 2022700) != 0 {
		t.Error("the box stays")
	}
	if got := said(d.spouse); !slices.Contains(got, wire(chat.ServerNotice(chat.NoticeLightBlue, "lucky!"))) {
		t.Errorf("the world hears %v", got)
	}
}

func storageCode(code int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_STORAGE)
	w.WriteByteInt(code)
	return w
}
