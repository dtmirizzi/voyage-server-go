package channel

import (
	"context"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const bagItems = `{
	"2000000": {"info": {"price": 50, "slotMax": 100}, "spec": {"hp": 50}},
	"2000005": {"info": {"slotMax": 100}, "spec": {"hpR": 50, "mpR": 50}},
	"2002000": {"info": {"slotMax": 100}, "spec": {"pad": 5, "time": 60000}},
	"2210000": {"info": {"slotMax": 100}, "spec": {"morph": 1, "time": 60000}},
	"2050004": {"info": {"slotMax": 100}, "spec": {"poison": 1}},
	"2030000": {"info": {"slotMax": 100}, "spec": {"moveTo": 999999999}},
	"2030001": {"info": {"slotMax": 100}, "spec": {"moveTo": 104000000}},
	"2060000": {"info": {"slotMax": 1000, "incPAD": 0}}, "2060001": {"info": {"slotMax": 1000, "incPAD": 1}},
	"2070000": {"info": {"price": 500, "slotMax": 500, "unitPrice": 0.3, "incPAD": 15}},
	"2070006": {"info": {"price": 500, "slotMax": 800, "unitPrice": 1, "incPAD": 27}},
	"2040000": {"info": {"slotMax": 100, "success": 60, "incPDD": 2, "incMHP": 5}},
	"2040001": {"info": {"slotMax": 100, "success": 30, "cursed": 50, "incPDD": 3}},
	"2040727": {"info": {"slotMax": 100, "success": 10}},
	"2043000": {"info": {"slotMax": 100, "success": 100, "incPAD": 1}},
	"2049000": {"info": {"slotMax": 100, "success": 100}},
	"2049100": {"info": {"slotMax": 100, "success": 100}},
	"2340000": {"info": {"slotMax": 100}},
	"2280000": {"info": {"slotMax": 1, "success": 70, "masterLevel": 10, "skill": {"0": 1121000, "1": 1221000}}},
	"2120000": {"info": {"slotMax": 100}}, "2260000": {"info": {"slotMax": 100}},
	"2270002": {"info": {"slotMax": 100}}, "4031868": {"info": {"slotMax": 100}},
	"4000000": {"info": {"slotMax": 200, "price": 3}}, "4000100": {"info": {"slotMax": 100, "tradeBlock": 1}},
	"4000101": {"info": {"slotMax": 100, "only": 1}}, "4000102": {"info": {"slotMax": 100, "quest": 1}},
	"4310000": {"info": {"slotMax": 100}},
	"1002001": {"info": {"islot": "Cp", "tuc": 7, "price": 100, "tradeAvailable": 1}},
	"1072001": {"info": {"islot": "So", "tuc": 5}},
	"1040002": {"info": {"islot": "Ma", "tuc": 7}}, "1060002": {"info": {"islot": "Pn", "tuc": 7}},
	"1050000": {"info": {"islot": "MaPn", "tuc": 10}},
	"1302000": {"info": {"islot": "Wp", "tuc": 7}}, "1402001": {"info": {"islot": "WpSi", "tuc": 7}},
	"1092000": {"info": {"islot": "Si", "tuc": 7}}, "1002002": {"info": {"islot": "Cp", "tuc": 7, "equipTradeBlock": 1}},
	"5000000": {"info": {"cash": 1}}, "5200000": {"info": {"meso": 1000000, "cash": 1}}, "5071000": {"info": {"cash": 1}},
	"5072000": {"info": {"cash": 1}}, "5570000": {"info": {"cash": 1}}, "5520000": {"info": {"cash": 1}},
	"5061000": {"info": {"cash": 1}}, "5170000": {"info": {"cash": 1}}, "5370000": {"info": {"cash": 1}},
	"5610000": {"info": {"cash": 1}}, "5040000": {"info": {"cash": 1}}, "5041000": {"info": {"cash": 1}},
	"5240000": {"info": {"cash": 1}, "spec": {"inc": 2, "0": 5000000}}, "5060000": {"info": {"cash": 1}},
	"2380000": {"info": {"slotMax": 1}, "spec": {"consumeOnPickup": 1}},
	"4031865": {"info": {"slotMax": 1}}
}`

// bagBook has the items above, and the quests of testBook.
func bagBook(t *testing.T) *questBook {
	t.Helper()
	items, err := data.Parse([]byte(bagItems), "items")
	if err != nil {
		t.Fatal(err)
	}
	b := testBook(t)
	b.item = func(id int32) *data.Node { return items.ChildByPath(strconv.Itoa(int(id))) }
	return b
}

// bagGame has those items and no luck: every number it draws is luck.
func bagGame(t *testing.T, luck *int32) *NPCs {
	game := questGame(t, t.TempDir())
	game.book = bagBook(t)
	game.random = func(n int32) int32 { return min(*luck, n-1) }
	return game
}

type bagger struct {
	quester
	luck *int32
}

// newBagger is a player on no field whose handlers run in the test.
func newBagger(t *testing.T, change func(*Player)) bagger {
	t.Helper()
	q, luck := newQuester(t, change), new(int32)
	q.s.srv.data = bagGame(t, luck)
	return bagger{q, luck}
}

// ask handles a packet and checks the answers. The clock moves on, as most requests may only
// come every so often.
func (b bagger) ask(w *packet.Writer, want ...string) {
	b.t.Helper()
	now := b.s.srv.now().Add(5 * time.Second)
	b.s.srv.now = func() time.Time { return now }
	b.s.dispatch(context.Background(), w.Bytes())
	b.sent(want...)
}

func (b bagger) put(kind character.InventoryType, slot int16, id int32, quantity int16) *character.Item {
	it := character.NewItem(id, slot, quantity)
	if kind == character.InventoryEquip || kind == character.InventoryEquipped {
		it = b.s.srv.book().newEquip(id)
		it.Position = slot
	}
	b.p.Char.Inventory(kind).AddItemFromDB(it)
	return it
}

// bag is what an inventory holds: slot:id*quantity.
func (b bagger) bag(kind character.InventoryType) string {
	var all []string
	for _, it := range bySlot(b.p.Char.Inventory(kind)) {
		s := strconv.Itoa(int(it.Position)) + ":" + strconv.Itoa(int(it.ItemID))
		if it.Equip == nil {
			s += "*" + strconv.Itoa(int(it.Quantity))
		}
		all = append(all, s)
	}
	return strings.Join(all, " ")
}

func (b bagger) holds(kind character.InventoryType, want string) {
	b.t.Helper()
	if got := b.bag(kind); got != want {
		b.t.Errorf("holds %s, want %s", got, want)
	}
}

func moveItem(kind int, from, to, quantity int) *packet.Writer {
	w := request(opcodes.Recv_ITEM_MOVE)
	w.WriteInt(0)
	w.WriteByteInt(kind)
	w.WriteShort(from)
	w.WriteShort(to)
	w.WriteShort(quantity)
	return w
}

// useItem is what a request for the item in a slot looks like after its time.
func useItem(op opcodes.RecvOpcode, slot int, id int32) *packet.Writer {
	w := request(op)
	w.WriteInt(0)
	w.WriteShort(slot)
	w.WriteInt(id)
	return w
}

func useCash(slot int, id int32) *packet.Writer {
	w := request(opcodes.Recv_USE_CASH_ITEM)
	w.WriteShort(slot)
	w.WriteInt(id)
	return w
}

func sortRequest(op opcodes.RecvOpcode, kind int) *packet.Writer {
	w := request(op)
	w.WriteInt(0)
	w.WriteByteInt(kind)
	return w
}

// changes is INVENTORY_OPERATION that lets the client go on.
func changes(n int, mods string) string { return "1d0001" + le8(n) + mods }

const full = "1d000100"

func TestMoveItems(t *testing.T) {
	b := newBagger(t, nil)
	etc := character.InventoryEtc
	b.put(etc, 1, 4000000, 150)
	b.put(etc, 2, 4000000, 100)
	b.put(etc, 3, 4000101, 1)
	b.ask(moveItem(4, 1, 5, 150), changes(1, "0204"+"0100"+"0500"))
	b.ask(moveItem(4, 2, 5, 100), changes(2, "0104"+"0200"+"3200"+"0104"+"0500"+"c800")) // 50 stay
	b.ask(moveItem(4, 3, 2, 1), changes(1, "0204"+"0300"+"0200"))                        // they swap
	b.holds(etc, "2:4000101*1 3:4000000*50 5:4000000*200")
	b.p.Char.Inventory(etc).Item(5).Quantity = 100
	b.ask(moveItem(4, 3, 5, 50), changes(2, "0304"+"0300"+"0104"+"0500"+"9600"))
	b.holds(etc, "2:4000101*1 5:4000000*150")
	for _, w := range []*packet.Writer{moveItem(4, 9, 1, 1), moveItem(4, 5, 200, 1), moveItem(0, 1, 2, 1), moveItem(-1, 1, 2, 1), moveItem(4, 5, 5, 1)} {
		b.ask(w, enabled)
	}
	// Two moves at once are one too many.
	b.s.dispatch(context.Background(), moveItem(4, 5, 1, 1).Bytes())
	b.sent(enabled)
}

func TestWearItems(t *testing.T) {
	b := newBagger(t, nil)
	bag, worn := character.InventoryEquip, character.InventoryEquipped
	b.put(worn, -5, 1040002, 1)
	b.put(worn, -6, 1060002, 1)
	b.put(worn, -10, 1092000, 1)
	b.put(bag, 1, 1050000, 1)
	b.put(bag, 2, 1402001, 1)
	b.put(bag, 3, 1002001, 1)

	b.ask(moveItem(1, 3, -5, 1), enabled) // a hat is no coat
	b.ask(moveItem(1, 3, -1, 1), changes(1, "0201"+"0300"+"ffff"+"02"))
	// An overall takes the place of the coat, and the pants go to the next free slot.
	b.ask(moveItem(1, 1, -5, 1), changes(1, "0201"+"faff"+"0300"+"01"), changes(1, "0201"+"0100"+"fbff"+"02"))
	b.holds(bag, "1:1040002 2:1402001 3:1060002")
	// A weapon for both hands leaves none for the shield.
	b.p.Char.Level = 10
	b.ask(moveItem(1, 2, -11, 1), changes(1, "0201"+"f6ff"+"0400"+"01"), changes(1, "0201"+"0200"+"f5ff"+"02"))
	b.holds(worn, "-11:1402001 -5:1050000 -1:1002001")
	// Taking off needs a free slot.
	b.ask(moveItem(1, -1, 1, 1), full)
	b.ask(moveItem(1, -1, 5, 1), changes(1, "0201"+"ffff"+"0500"+"01"))
	b.ask(moveItem(1, -1, 6, 1), enabled)
	b.ask(moveItem(1, -5, 200, 1), enabled)

	// Pants take off the overall; without room for it nothing happens.
	b.p.Char.Inventory(bag).SetSlotLimit(5)
	b.put(bag, 2, 1302000, 1)
	b.ask(moveItem(1, 3, -6, 1), full, "270000ff")

	// What becomes untradeable when worn is drawn anew.
	hat := b.put(bag, 2, 1002002, 1)
	b.p.Char.Inventory(bag).RemoveSlot(2)
	b.p.Char.Inventory(bag).AddItemFromDB(hat)
	now := b.s.srv.now().Add(time.Second)
	b.s.srv.now = func() time.Time { return now }
	b.s.dispatch(context.Background(), moveItem(1, 2, -1, 1).Bytes())
	got := hex.EncodeToString(<-b.s.out)
	if !strings.HasPrefix(got, "1d000103"+"03010200"+"00010200") || !strings.HasSuffix(got, "0201"+"0200"+"ffff"+"02") {
		t.Errorf("got %s", got)
	}
	if hat.Flag&character.FlagUntradeable == 0 || hat.Position != -1 {
		t.Errorf("%+v", hat)
	}
}

// What is worn can bring HP down with it.
func TestTakeOffLowersHP(t *testing.T) {
	b := newBagger(t, nil)
	hat := b.put(character.InventoryEquipped, -1, 1002001, 1)
	hat.Equip.HP = 100
	b.s.srv.publish(b.p)
	b.p.Char.HP = 150
	b.ask(moveItem(1, -1, 1, 1), changes(1, "0201"+"ffff"+"0100"+"01"), stats("01", le32(0x1400), le16(50)+le16(int(b.p.Char.MP))))
}

func TestMergeItems(t *testing.T) {
	b := newBagger(t, nil)
	etc := character.InventoryEtc
	b.put(etc, 2, 4000000, 150)
	b.put(etc, 4, 4000101, 1)
	b.put(etc, 7, 4000000, 80)
	b.ask(sortRequest(opcodes.Recv_ITEM_SORT, 4),
		changes(2, "0104"+"0700"+"1e00"+"0104"+"0200"+"c800"),
		changes(1, "0204"+"0200"+"0100"), changes(1, "0204"+"0400"+"0200"), changes(1, "0204"+"0700"+"0300"),
		"3400"+"0004", enabled)
	b.holds(etc, "1:4000000*200 2:4000101*1 3:4000000*30")
	b.ask(sortRequest(opcodes.Recv_ITEM_SORT, 2), "3400"+"0002", enabled)
}

func TestSortItems(t *testing.T) {
	b := newBagger(t, nil)
	use := character.InventoryUse
	b.put(use, 1, 2070006, 800)
	b.put(use, 3, 2060000, 10)
	b.put(use, 4, 2000000, 30)
	b.put(use, 5, 2070000, 500)
	b.put(use, 6, 2060001, 10)
	b.put(use, 9, 2000000, 20)
	now := b.s.srv.now()
	b.s.dispatch(context.Background(), sortRequest(opcodes.Recv_ITEM_SORT2, 2).Bytes())
	got := hex.EncodeToString(<-b.s.out)
	if !strings.HasPrefix(got, changes(12, "03020100"+"03020300"+"03020400"+"03020500"+"03020600"+"03020900"+"00020100")) {
		t.Errorf("got %s", got)
	}
	b.sent("3500"+"0002", enabled)
	b.holds(use, "1:2000000*20 2:2000000*30 3:2060001*10 4:2060000*10 5:2070006*800 6:2070000*500")
	if !b.s.srv.now().Equal(now) {
		t.Error("the clock moved")
	}

	// It sorts equipment by its level.
	bag := character.InventoryEquip
	b.put(bag, 1, 1302000, 1).Equip.Level = 3
	b.put(bag, 2, 1302000, 1).Equip.Level = 1
	b.put(bag, 5, 1002001, 1).Equip.Level = 2
	b.s.handleItemSort(packet.NewReader([]byte{0, 0, 0, 0, 1}))
	var levels []int
	for _, it := range bySlot(b.p.Char.Inventory(bag)) {
		levels = append(levels, int(it.Equip.Level))
	}
	if !slices.Equal(levels, []int{2, 1, 3}) {
		t.Errorf("levels %v", levels)
	}
}

func TestUseItem(t *testing.T) {
	b := newBagger(t, func(p *Player) { p.Char.HP, p.Char.MaxHP, p.Char.MP, p.Char.MaxMP = 20, 200, 10, 100 })
	use := character.InventoryUse
	b.put(use, 1, 2000000, 2)
	b.put(use, 2, 2000005, 1)
	b.put(use, 3, 2002000, 1)
	b.put(use, 4, 2050004, 1)
	hpMP := func(hp, mp int) string { return stats("01", le32(0x1400), le16(hp)+le16(mp)) }
	taken := func(slot, left int) string { return "1d0000" + "01" + "0102" + le16(slot) + le16(left) }
	gone := func(slot int) string { return "1d0000" + "01" + "0302" + le16(slot) }
	potion := func(slot int, id int32) *packet.Writer { return useItem(opcodes.Recv_USE_ITEM, slot, id) }

	b.ask(potion(1, 2000000), taken(1, 1), enabled, hpMP(70, 10))
	b.ask(potion(1, 2000000), gone(1), enabled, hpMP(120, 10))
	b.ask(potion(2, 2000005), gone(2), enabled, hpMP(200, 60))
	b.ask(potion(4, 2050004), gone(4), enabled)
	b.ask(potion(1, 2000000), enabled) // it is gone
	b.ask(potion(3, 2000000), enabled) // something else is there
	// One with a plain stat buffs, until canceled.
	b.put(use, 5, 2210000, 1)
	b.ask(potion(3, 2002000), gone(3), enabled, hpMP(200, 60),
		give("0000000001000000", false, buffField(5, -2002000, time.Minute)))
	b.ask(req(opcodes.Recv_CANCEL_ITEM_EFFECT, int32(-2002000)), "2100"+noFirstMask+"0000000001000000")
	b.p.Char.HP = 0
	b.ask(potion(5, 2210000), enabled)
	b.holds(use, "5:2210000*1")
	// A morph potion turns into its shape.
	b.p.Char.HP = 200
	now := b.s.srv.now().Add(5 * time.Second)
	b.s.srv.now = func() time.Time { return now }
	b.s.dispatch(context.Background(), potion(5, 2210000).Bytes())
	for len(b.s.out) > 0 {
		<-b.s.out
	}
	b.holds(use, "")
	if v, ok := b.p.buffValue(buffMorph); !ok || v != 1 {
		t.Errorf("morph %d %t", v, ok)
	}
}

func scrollRequest(scroll, slot, white int) *packet.Writer {
	w := request(opcodes.Recv_USE_UPGRADE_SCROLL)
	w.WriteInt(0)
	w.WriteShort(scroll)
	w.WriteShort(slot)
	w.WriteShort(white)
	w.WriteByteInt(0)
	return w
}

func TestScrolls(t *testing.T) {
	b := newBagger(t, nil)
	b.p.Map = newMobMap(1) // where everyone sees it
	b.s.srv.players = append(b.s.srv.players, b.p.member)
	b.s.srv.publish(b.p)
	use, worn := character.InventoryUse, character.InventoryEquipped
	hat := b.put(worn, -1, 1002001, 1)
	b.put(use, 1, 2040000, 9)
	b.put(use, 2, 2040001, 9)
	b.put(use, 3, 2340000, 9)
	b.put(use, 4, 2043000, 9)
	b.put(use, 5, 2049000, 9)
	b.put(use, 6, 2040727, 9)
	b.put(use, 7, 2049100, 9)
	left := func(slot, n int) string { return "1d0000" + "01" + "0102" + le16(slot) + le16(n) }
	effect := func(what string) string { return "a700" + le32(b.p.Char.ID) + what }
	scroll := func(w *packet.Writer, luck int32, want ...string) {
		t.Helper()
		*b.luck = luck
		b.s.dispatch(context.Background(), w.Bytes())
		var got []string
		for len(b.s.out) > 0 {
			h := hex.EncodeToString(<-b.s.out)
			if strings.HasPrefix(h, "1d00010203") { // the hat, drawn anew
				h = "drawn"
			}
			got = append(got, h)
		}
		if !slices.Equal(got, want) {
			t.Errorf("\n got %q\nwant %q", got, want)
		}
	}
	state := func(slots, level int8, def, hp int16) {
		t.Helper()
		if e := hat.Equip; e.UpgradeSlots != slots || e.Level != level || e.WDef != def || e.HP != hp {
			t.Errorf("%+v", *e)
		}
	}
	scroll(scrollRequest(1, -1, 0), 40, left(1, 8), "drawn", effect("01000000"))
	state(6, 1, 2, 5)
	scroll(scrollRequest(1, -1, 0), 39, left(1, 7), "drawn", effect("00000000"))
	state(5, 1, 2, 5)
	scroll(scrollRequest(1, -1, 2), 39, left(3, 8), left(1, 6), "drawn", effect("00000001")) // a White Scroll
	state(5, 1, 2, 5)
	scroll(scrollRequest(4, -1, 0), 99, full) // it is for swords
	scroll(scrollRequest(5, -1, 0), 99, left(5, 8), "drawn", effect("01000000"))
	state(6, 1, 2, 5)
	scroll(scrollRequest(5, -1, 0), 99, full) // nothing is lost now
	scroll(scrollRequest(6, -1, 0), 99, full)
	// a Clean Slate is refused where no slot is left, though one was lost
	hat.Equip.UpgradeSlots = 0
	scroll(scrollRequest(5, -1, 0), 99, full)
	hat.Equip.UpgradeSlots = 6
	shoes := b.put(worn, -7, 1072001, 1)
	scroll(scrollRequest(6, -7, 0), 99, left(6, 8), "drawn", effect("01000000"))
	if shoes.Flag&character.FlagSpikes == 0 || shoes.Equip.UpgradeSlots != 5 {
		t.Errorf("%x %+v", shoes.Flag, *shoes.Equip)
	}
	*b.luck = 99
	hat.Equip.WDef = 9
	scroll(scrollRequest(7, -1, 0), 99, left(7, 8), "drawn", effect("01000000")) // 5 more of each
	state(5, 2, 14, 10)
	scroll(scrollRequest(9, -1, 0), 99, enabled)
	scroll(scrollRequest(1, -5, 0), 99, enabled)
	scroll(scrollRequest(1, 3, 0), 99, enabled)
	hat.Equip.UpgradeSlots = 0
	scroll(scrollRequest(1, -1, 0), 99, full)
	hat.Equip.UpgradeSlots = 1
	scroll(scrollRequest(2, -1, 0), 10, left(2, 8), changes(1, "0301"+"ffff"+"02"), effect("00010000"))
	b.holds(worn, "-7:1072001")

	// Legendary Spirit works on what is not worn.
	b.p.Char.Skills.Change(1003, character.Skill{Level: 1, Expiration: -1})
	hat = b.put(character.InventoryEquip, 3, 1002001, 1)
	scroll(scrollRequest(1, 3, 0), 99, left(1, 5), "drawn", effect("01000100"))
	scroll(scrollRequest(4, 3, 0), 99, effect("00000000"))
}

func TestSkillBook(t *testing.T) {
	b := newBagger(t, func(p *Player) { p.Char.Job = 112 })
	b.p.Map = newMobMap(1)
	b.s.srv.players = append(b.s.srv.players, b.p.member)
	b.s.srv.publish(b.p)
	for slot := range int16(3) {
		b.put(character.InventoryUse, slot+1, 2280000, 1)
	}
	gone := func(slot int) string { return "1d0000" + "01" + "0302" + le16(slot) }
	result := func(usable, learned string) string {
		return le16(int(opcodes.Send_SKILL_LEARN_ITEM_RESULT)) + le32(b.p.Char.ID) + "00" + le32(0) + le32(0) + usable + learned
	}
	*b.luck = 29
	b.ask(useItem(opcodes.Recv_USE_SKILL_BOOK, 1, 2280000), gone(1), result("01", "00"))
	*b.luck = 30
	b.ask(useItem(opcodes.Recv_USE_SKILL_BOOK, 2, 2280000), gone(2),
		hex.EncodeToString(updateSkill(1121000, character.Skill{MasterLevel: 10, Expiration: -1}).Bytes()), result("01", "01"))
	b.ask(useItem(opcodes.Recv_USE_SKILL_BOOK, 3, 2280000), result("00", "00")) // it knows that
	b.ask(useItem(opcodes.Recv_USE_SKILL_BOOK, 9, 2280000), enabled)
	if s, _ := b.p.Char.Skills.Get(1121000); s.MasterLevel != 10 {
		t.Errorf("%+v", s)
	}
}

func TestFood(t *testing.T) {
	b := newBagger(t, func(p *Player) {
		p.Char.Mount = character.Mount{Level: 1, Exp: 20, Tiredness: 40}
		p.Pets[0] = &Pet{ID: 7, ItemID: 5000000, Name: "A", Level: 1, Fullness: 90, Summoned: true}
		p.Pets[1] = &Pet{ID: 8, ItemID: 5000000, Name: "B", Level: 1, Fullness: 60, Summoned: true}
	})
	b.p.Map = newMobMap(1)
	b.s.srv.players = append(b.s.srv.players, b.p.member)
	b.s.srv.publish(b.p)
	b.put(character.InventoryUse, 1, 2120000, 3)
	b.put(character.InventoryUse, 2, 2260000, 3)

	b.ask(useItem(opcodes.Recv_USE_MOUNT_FOOD, 2, 2260000), changes(1, "0102"+"0200"+"0200"),
		hex.EncodeToString(updateMount(5, character.Mount{Level: 2, Exp: 28, Tiredness: 10}, true).Bytes()))
	b.ask(useItem(opcodes.Recv_USE_MOUNT_FOOD, 1, 2260000), enabled)

	fed := func(index, liked string) string {
		return le16(int(opcodes.Send_PET_COMMAND)) + le32(5) + index + "01" + liked + "00"
	}
	left := func(n int) string { return "1d0000" + "01" + "0102" + "0100" + le16(n) }
	b.ask(useItem(opcodes.Recv_PET_FOOD, 1, 2120000), levelUp(1), levelUpShown(5, 1), fed("01", "01"), left(2))
	if pet := b.p.Pets[1]; pet.Fullness != 90 || pet.Tameness != 1 || pet.Level != 2 {
		t.Errorf("%+v", *pet)
	}
	b.p.Pets[0].Fullness, b.p.Pets[1].Fullness = 100, 100
	b.ask(useItem(opcodes.Recv_PET_FOOD, 1, 2120000), fed("00", "00"), left(1))
	b.ask(useItem(opcodes.Recv_PET_FOOD, 2, 2260000), enabled)
}

func levelUp(index int) string {
	return le16(int(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)) + "0400" + le8(index)
}

func levelUpShown(id int32, index int) string {
	return le16(int(opcodes.Send_SHOW_FOREIGN_EFFECT)) + le32(id) + "0400" + le8(index)
}

// shopStore has a shop, what a snail drops, and what is stored at once.
type shopStore struct {
	*fakeStore
	drops  []MobDrop
	global []GlobalDrop
	nx     map[int32]int32
}

func (*shopStore) Shop(_ context.Context, id int32, _ bool) (*Shop, error) {
	if id != 11000 {
		return nil, nil
	}
	return &Shop{ID: 1, NPC: 11000, Items: []ShopItem{
		{2000000, 50, 0}, {1002001, 200, 0}, {2070000, 500, 0}, {2060000, 0, 3},
	}}, nil
}

func (s *shopStore) MobDrops(_ context.Context, id int32) ([]MobDrop, error) {
	if id != 100100 {
		return nil, nil
	}
	return s.drops, nil
}

func (s *shopStore) GlobalDrops(context.Context) ([]GlobalDrop, error) { return s.global, nil }
func (*shopStore) SavePet(context.Context, Pet) error                  { return nil }

func (s *shopStore) AddNX(_ context.Context, account, amount int32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nx == nil {
		s.nx = map[int32]int32{}
	}
	s.nx[account] += amount
	return nil
}

func TestShop(t *testing.T) {
	b := newBagger(t, nil)
	b.s.srv.store = &shopStore{fakeStore: newFakeStore()}
	trade := func(mode, slot int, id int32, quantity int) *packet.Writer {
		w := request(opcodes.Recv_NPC_SHOP)
		w.WriteByteInt(mode)
		w.WriteShort(slot)
		if mode < 2 {
			w.WriteInt(id)
			w.WriteShort(quantity)
		}
		return w
	}
	b.ask(trade(0, 0, 2000000, 1), enabled) // no shop is open
	b.p.Map = mapWithNPCs{fakeMap{id: 1}, []mapNPC{{oid: 77, id: 11000}}}
	b.s.dispatch(context.Background(), click(77).Bytes())
	window := hex.EncodeToString(<-b.s.out)
	n := 4 + len(rechargeables) - 1
	if want := "3101" + le32(11000) + le16(n) +
		le32(2000000) + le32(50) + le32(0) + le32(0) + le32(0) + le16(1) + le16(100) +
		le32(1002001) + le32(200) + le32(0) + le32(0) + le32(0) + le16(1) + le16(1) +
		le32(2070000) + le32(500) + le32(0) + le32(0) + le32(0) + "000000000000d43f" + le16(500) +
		le32(2060000) + le32(0) + le32(3); !strings.HasPrefix(window, want) {
		t.Errorf("\n got %s\nwant %s", window, want)
	}

	meso := func(enable string, n int) string { return stats(enable, le32(0x40000), le32(int32(n))) }
	const starsEnd = "0200000054000034"
	answer := func(code string) string { return "3201" + code }
	b.ask(trade(0, 0, 2000000, 3), newStack(2, 1, 2000000, 3), meso("00", 850), answer("00"))
	b.ask(trade(0, 1, 2000000, 1), answer("06")) // not in that slot
	b.ask(trade(0, 0, 2000000, 100), answer("02"))
	b.ask(trade(0, 3, 2060000, 1), answer("0d"))
	b.put(character.InventoryEtc, 1, 4310000, 7)
	b.ask(trade(0, 3, 2060000, 2), newStack(2, 2, 2060000, 2), "1d0000"+"01"+"0104"+"0100"+"0100", answer("00"))
	b.ask(trade(0, 2, 2070000, 1), newStack(2, 3, 2070000, 500)+starsEnd, meso("00", 350), answer("00"))
	b.ask(trade(1, 1, 2000000, 2), "1d0000"+"01"+"0102"+"0100"+"0100", meso("00", 450), answer("08"))
	b.ask(trade(1, 1, 2000000, 2), answer("05"))
	b.ask(trade(1, 1, 2000000, -2), answer("06"))

	stars := b.p.Char.Inventory(character.InventoryUse).Item(3)
	stars.Quantity = 100
	b.ask(trade(2, 3, 0, 0), changes(2, "0302"+"0300"+strings.TrimPrefix(newStack(2, 3, 2070000, 500)+starsEnd, "1d000101")), meso("01", 325), answer("08"))
	b.ask(trade(2, 3, 0, 0), answer("06"))
	b.ask(trade(1, 3, 2070000, 500), "1d0000"+"01"+"0302"+"0300", meso("00", 325+500+157), answer("08"))
	b.p.Char.Inventory(character.InventoryEquip).SetSlotLimit(0)
	b.ask(trade(0, 1, 1002001, 1), answer("03"))
	b.ask(trade(3, 0, 0, 0))
	b.ask(trade(0, 0, 2000000, 1), enabled)
}

func TestUnitPrice(t *testing.T) {
	for in, want := range map[float64]float64{0.3: 0.3125, 1: 1, 0.5: 0.5, 0.25: 0.25, 1.1: 1.09375} {
		if got := roundedUnitPrice(in, 5); got != want {
			t.Errorf("%v: %v, want %v", in, got, want)
		}
	}
}

func TestCashItems(t *testing.T) {
	b := newBagger(t, func(p *Player) {
		p.Char.Name, p.Char.Level = "Kim", 9
		p.Pets[0] = &Pet{ID: 7, ItemID: 5000000, Name: "A", Level: 1, Fullness: 50, Summoned: true}
	})
	b.p.Map = newMobMap(1)
	b.s.channel, b.p.channel = 1, 1
	b.p.member = newMember(b.p)
	b.s.srv.players = append(b.s.srv.players, b.p.member)
	b.s.srv.publish(b.p)
	cash := character.InventoryCash
	for i, id := range []int32{5200000, 5071000, 5072000, 5570000, 5520000, 5061000, 5170000, 5370000, 5240000, 5060000, 5040000} {
		b.put(cash, int16(i+1), id, 2)
	}
	left := func(slot int) string { return changes(1, "0105"+le16(slot)+"0100") }
	ints := func(w *packet.Writer, all ...int32) *packet.Writer {
		for _, n := range all {
			w.WriteInt(n)
		}
		return w
	}
	text := func(w *packet.Writer, s string) *packet.Writer { w.WriteMapleString(s); return w }

	b.ask(useCash(1, 5200000), stats("00", le32(0x40000), le32(1001000)), left(1), enabled, "d100"+le32(1000000))
	b.s.dispatch(context.Background(), useCash(1, 5200000).Bytes())
	b.sent(popup("You have used a cash item recently. Wait a moment, then try again."), enabled)
	b.ask(useCash(30, 5999999), enabled)

	b.ask(text(useCash(2, 5071000), "hi"), popup("You may not use this until you're level 10."), enabled)
	b.p.Char.Level = 10
	b.ask(text(useCash(2, 5071000), "hi"), "440002"+mapleString("Kim : hi"), left(2), enabled)
	loud := text(useCash(3, 5072000), "hi")
	loud.WriteByteInt(1)
	b.ask(loud, "440003"+mapleString("Kim : hi")+"0001", left(3), enabled)

	hat := b.put(character.InventoryEquip, 1, 1002001, 1)
	drawn := func() string {
		return hex.EncodeToString(b.s.srv.inventoryChanges(b.p, true, change(inventoryRemove, hat, 0), change(inventoryAdd, hat, 0)).Bytes())
	}
	after := func(change func()) string { // how the hat looks once it is changed
		was, e := *hat, *hat.Equip
		change()
		defer func() { *hat.Equip, hat.Flag, hat.Expiration, hat.Owner = e, was.Flag, was.Expiration, was.Owner }()
		return drawn()
	}
	hammered := after(func() { hat.Equip.Vicious, hat.Equip.UpgradeSlots = 1, 8 })
	b.ask(ints(useCash(4, 5570000), 1, 1, 0), le16(int(opcodes.Send_VICIOUS_HAMMER))+"39"+le32(0)+le32(1), hammered, left(4), enabled)
	hat.Flag = character.FlagUntradeable
	free := after(func() { hat.Flag = character.FlagKarmaEquip })
	b.ask(ints(useCash(5, 5520000), 1, 1), free, left(5), enabled)
	b.ask(ints(useCash(5, 5520000), 1, 1), enabled) // once is enough
	b.ask(ints(useCash(6, 5061000), 1, 9), enabled)
	week := b.s.srv.now().Add(5*time.Second).UnixMilli() + 7*24*3600*1000
	locked := after(func() { hat.Flag |= character.FlagLock; hat.Expiration = week })
	b.ask(ints(useCash(6, 5061000), 1, 1, 0), locked, left(6), enabled)

	b.ask(text(useCash(7, 5170000), "Rex"), le16(int(opcodes.Send_PET_NAMECHANGE))+le32(5)+"00"+mapleString("Rex")+"00", left(7), enabled)
	b.ask(text(useCash(8, 5370000), "shop"), le16(int(opcodes.Send_CHALKBOARD))+le32(5)+"01"+mapleString("shop"), enabled)
	b.ask(useCash(9, 5240000), levelUp(0), levelUpShown(5, 0), le16(int(opcodes.Send_PET_COMMAND))+le32(5)+"00010100", left(9), enabled)
	tag := useCash(10, 5060000)
	tag.WriteShort(-1)
	b.ask(tag, enabled) // nothing is worn there
	far := useCash(11, 5040000)
	far.WriteByteInt(0)
	far.WriteInt(200000000)
	b.ask(far, popup("You cannot teleport between continents with this teleport rock."), enabled)
	if pet := b.p.Pets[0]; pet.Name != "Rex" || pet.Fullness != 100 || pet.Tameness != 2 {
		t.Errorf("%+v", *pet)
	}
}

// With Vega's Spell a 10% scroll has a better chance, and the client sees it work first.
func TestVegasSpell(t *testing.T) {
	b := newBagger(t, nil)
	hat := b.put(character.InventoryEquip, 1, 1002001, 1)
	b.put(character.InventoryUse, 1, 2040000, 2)
	b.put(character.InventoryCash, 1, 5610000, 2)
	spell := func(slots ...int32) *packet.Writer {
		w := useCash(1, 5610000)
		for _, n := range slots {
			w.WriteInt(n)
		}
		return w
	}
	*b.luck = 99
	b.ask(spell(1, 1, 2, 1), "660140", "660141", "1d0000"+"01"+"0102"+"0100"+"0100", changes(1, "0105"+"0100"+"0100"), enabled)
	if hat.Equip.WDef != 2 || hat.Equip.UpgradeSlots != 6 {
		t.Errorf("%+v", *hat.Equip)
	}
	b.ask(spell(1, 9, 2, 1), enabled)
	b.ask(spell(3), enabled)
}
