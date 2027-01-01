package channel

import (
	"math"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// handlePetAutoPot drinks as many potions as it takes to fill up, as
// USE_COMPULSORY_AUTOPOT is on.
//
// Port of net/server/channel/handlers/PetAutoPotHandler.java and
// client/processor/action/PetAutopotProcessor.java.
func (s *session) handlePetAutoPot(p *packet.Reader) {
	p.Skip(1 + 8 + 4)
	slot, id := p.ReadShort(), p.ReadInt()
	defer s.enableActions()
	c, book := s.player.Char, s.srv.book()
	inv := c.Inventory(character.InventoryUse)
	it := inv.Item(slot)
	if c.HP <= 0 || book == nil || it == nil || it.ItemID != id {
		return
	}
	e := book.use(id).effect
	maxHP, maxMP := s.player.maxPools()
	wanted := func(flat int16, rate float64, cur, most int32) int {
		gain := float64(flat)
		if gain <= 0 {
			gain = math.Ceil(float64(most) * rate)
		}
		if missing := autopotRatio*float64(most) - float64(cur); gain > 0 && missing > 0 {
			return int(math.Ceil(missing / gain))
		}
		return 0
	}
	count, used := max(wanted(e.hp, e.hpR, c.HP, maxHP), wanted(e.mp, e.mpR, c.MP, maxMP)), 0
	for count > 0 && it != nil {
		n := min(count, int(it.Quantity))
		if n <= 0 {
			break
		}
		s.take(inv, it, int16(n), false)
		count, used = count-n, used+n
		it = inv.FindByID(id) // the next stack, if this one is empty
	}
	for range used {
		s.applyItem(e)
	}
}

// ignores reports whether a pet is told to leave an item alone. math.MaxInt32 is for mesos.
func (p *Player) ignores(item int32) bool {
	if p.Char.Inventory(character.InventoryEquipped).FindByID(itemPetIgnore) == nil {
		return false
	}
	return slices.ContainsFunc(p.Exclusions, func(e PetExclusion) bool { return slices.Contains(e.Items, item) })
}

// handlePetLoot has a pet pick something up.
//
// Java does not look at how far away it is. Here it must be in reach of the pet or its
// owner, as for one's own picking up.
//
// Port of net/server/channel/handlers/PetLootHandler.java and pickupItem in
// client/Character.java.
func (s *session) handlePetLoot(p *packet.Reader) {
	defer s.enableActions()
	srv, me := s.srv, s.player
	index := me.petIndex(p.ReadInt())
	if index < 0 || srv.book() == nil {
		return
	}
	p.Skip(13)
	oid := p.ReadInt()
	pet, key := me.Pets[index], me.field()
	worn := me.Char.Inventory(character.InventoryEquipped)
	near := func(a, b packet.Point) bool {
		return max(a.X-b.X, b.X-a.X) <= pickupReachX && max(a.Y-b.Y, b.Y-a.Y) <= pickupReachY
	}
	members := srv.party(me.Char.ID)
	party := srv.partyOf(me.Char.ID)
	var d *drop
	func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		f := srv.fields[key]
		if f == nil {
			return
		}
		found, now := f.drop(oid), srv.now()
		if found == nil || found.taken || now.Sub(found.since) < pickupAfter || !found.claim(me.Char.ID, party, members, found.free(now)) {
			return
		}
		if !near(me.Position, found.at) && !near(pet.Position, found.at) {
			return
		}
		d, found.taken = found, true
	}()
	if d == nil {
		return
	}
	got := false
	defer func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		d.taken = false
		if f := srv.fields[key]; got && f != nil {
			w := dropRemoved(d.oid, 5, me.Char.ID)
			w.WriteByteInt(index)
			srv.removeDrop(f, d, w)
		}
	}()
	needs, ignored := int32(itemPouch), d.id
	if d.item == nil {
		needs, ignored = itemMesoMagnet, math.MaxInt32
	}
	if worn.FindByID(needs) == nil || me.ignores(ignored) {
		return
	}
	got = s.pickUp(d)
}
