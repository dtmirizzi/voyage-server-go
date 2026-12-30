package channel

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The Maker skill.

const (
	makerCrystal     = 3
	makerDisassemble = 4
)

type itemCount struct{ id, n int32 }

// makerRecipe is what making something takes and gives. Port of MakerItemCreateEntry.
type makerRecipe struct {
	level, makerLevel int32 // level < 0 for no recipe
	cost, stimulant   int32 // stimulant: the item, 0 for none
	need, gain        []itemCount
}

// recipe reads a recipe of the database. Port of getMakerItemEntry.
func (h *misc2Hub) recipe(ctx context.Context, itemID int32) (makerRecipe, error) {
	h.mu.Lock()
	r, ok := h.recipes[itemID]
	h.mu.Unlock()
	if ok || h.db == nil {
		if !ok {
			r.level = -1
		}
		return r, nil
	}
	r = makerRecipe{level: -1}
	var quantity int32
	err := h.db.QueryRowContext(ctx, "SELECT req_level, req_maker_level, req_meso, quantity, catalyst FROM makercreatedata WHERE itemid = ?",
		itemID).Scan(&r.level, &r.makerLevel, &r.cost, &quantity, &r.stimulant)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	r.gain = []itemCount{{itemID, quantity}}
	rows, err := h.db.QueryContext(ctx, "SELECT req_item, count FROM makerrecipedata WHERE itemid = ?", itemID)
	if err != nil {
		return r, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var c itemCount
		if err := rows.Scan(&c.id, &c.n); err != nil {
			return r, err
		}
		r.need = append(r.need, c)
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	h.mu.Lock()
	h.recipes[itemID] = r
	h.mu.Unlock()
	return r, nil
}

// crystalFor is the Monster Crystal of a level. Port of getCrystalForLevel.
func crystalFor(level int32) int32 {
	return 4260000 + min(max((level-1)/10-4, 0), 8)
}

// makerFee is what a stimulant (reagentLevel 0) or a reagent adds to the price of making
// equipment, with USE_MAKER_FEE_HEURISTICS on. Port of server/maker/MakerItemFactory.java.
func makerFee(itemID, level, reagentLevel int32) float64 {
	// a and b of a*e^(b*level), for a stimulant and for a reagent
	f := [4]float64{4313.581428, 0.03147837094, 4538.650247, 0.0371980303} // weapons
	switch itemID / 10000 {
	case 100:
		f = [4]float64{1145.736246, 0.03336832546, 5592.01613, 0.02914576018}
	case 104:
		f = [4]float64{1770.630579, 0.03359768677, 2955.89017, 0.0339948456}
	case 105:
		f = [4]float64{2117.469118, 0.03355349137, 3405.23441, 0.03413001038}
	case 106:
		f = [4]float64{1442.98837, 0.03444783295, 1774.722181, 0.03854321409}
	case 107:
		f = [4]float64{1218.624674, 0.0342266043, 2115.697484, 0.0354881705}
	case 108:
		f = [4]float64{2129.531152, 0.03421778102, 4684.040894, 0.03166500585}
	case 109:
		f = [4]float64{6312.40136, 0.0237929527, 12014.11296, 0.02185471162}
	}
	if reagentLevel == 0 {
		return f[0] * math.Exp(f[1]*float64(level))
	}
	return f[2] * math.Exp(f[3]*float64(level)) * float64(reagentLevel)
}

func isMakerReagent(id int32) bool { return id/10000 == 425 }

func isWeapon(id int32) bool { return id >= 1302000 && id < 1493000 }

// pickReagents keeps one of each kind of gem, the better one. Attack gems are only for
// weapons. Port of removeOddMakerReagents.
func pickReagents(itemID int32, chosen []int32) (kept []int32, ok bool) {
	for _, id := range chosen {
		if id/100 < 42502 && !isWeapon(itemID) {
			return nil, false
		}
		i := slices.IndexFunc(kept, func(k int32) bool { return k/100 == id/100 })
		switch {
		case i < 0:
			kept = append(kept, id)
		case kept[i] < id:
			kept[i] = id
		}
	}
	return kept, true
}

// makerRoom reports whether what is made fits once what it takes is gone
// (canHoldAllAfterRemoving).
func (s *session) makerRoom(r makerRecipe) bool {
	stacks := func(counts []itemCount) []script.ItemStack {
		out := make([]script.ItemStack, len(counts))
		for i, c := range counts {
			out[i] = script.ItemStack{ID: c.id, Quantity: int16(c.n)}
		}
		return out
	}
	return s.npcTalk().canHoldAfterRemoving(stacks(r.gain), stacks(r.need))
}

// withCommas is GameConstants.java numberWithCommas, for the mesos of a refusal.
func withCommas(n int32) string {
	digits := strconv.Itoa(int(n))
	for i := len(digits) - 3; i > 0 && digits[i-1] != '-'; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}

func makerReply(values ...int32) *packet.Writer { return ints(opcodes.Send_MAKER_RESULT, values...) }

// handleMaker makes equipment and crystals, and takes equipment apart.
// Port of client/processor/action/MakerProcessor.java.
func (s *session) handleMaker(ctx context.Context, p *packet.Reader) error {
	me, hub, book := s.player, misc2Of(s.srv), s.srv.book()
	c := me.Char
	kind, id := p.ReadInt(), p.ReadInt()
	refuse := func(why string) error {
		if why != "" {
			s.popup(why)
		}
		s.send(makerReply(0, 0, 0, 0))
		return nil
	}
	if book == nil {
		return refuse("")
	}
	name := func(item int32) string {
		n, _ := book.ItemName(item)
		return n
	}
	var r makerRecipe
	var reagents []int32
	stimulant, pos := int32(0), int16(0)
	switch kind {
	case makerCrystal: // from 100 of what a monster leaves
		crystal := int32(-1)
		if hub.db != nil {
			var mob int32
			err := hub.db.QueryRowContext(ctx, "SELECT dropperid FROM drop_data WHERE itemid = ? ORDER BY dropperid LIMIT 1", id).Scan(&mob)
			if err == nil {
				if info, ok := s.srv.data.Mob(mob); ok {
					crystal = crystalFor(info.Level)
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if crystal < 0 {
			return refuse(name(id) + " is unavailable for Monster Crystal conversion.")
		}
		r = makerRecipe{makerLevel: 1, need: []itemCount{{id, 100}}, gain: []itemCount{{crystal, 1}}}
	case makerDisassemble:
		p.Skip(4) // the inventory
		pos = int16(p.ReadInt())
		if it := c.Inventory(character.InventoryEquip).Item(pos); it == nil || it.ItemID != id {
			return refuse("An unknown error occurred when trying to apply that item for disassembly.")
		}
		full, err := hub.recipe(ctx, id)
		if err != nil {
			return err
		}
		var gain []itemCount
		for _, n := range full.need {
			if n.id >= 4260000 && n.id < 4270000 {
				gain = append(gain, itemCount{n.id, n.n / 2}) // half of the crystals come back
			}
		}
		if full.level < 0 || len(gain) == 0 {
			return refuse(name(id) + " is unavailable for Monster Crystal disassembly.")
		}
		// Java works out a fee of 13.6% of the recipe's price but never asks it: a
		// MakerItemCreateEntry's cost is 0 until trimCost, which only making an item calls.
		r = makerRecipe{makerLevel: 1, need: []itemCount{{id, 1}}, gain: gain}
	default:
		wantStimulant, count := false, int32(0)
		if character.ItemInventoryType(id) == character.InventoryEquip {
			wantStimulant = p.ReadSignedByte() != 0
			count = p.ReadInt()
		}
		var err error
		if r, err = hub.recipe(ctx, id); err != nil {
			return err
		}
		level := s.srv.data.Equip(id).ReqLevel
		slots := int32(1)
		if level >= 108 {
			slots = 3
		} else if level >= 78 {
			slots = 2
		}
		var chosen []int32
		for range max(min(count, slots), 0) {
			gem := p.ReadInt()
			// only as many as it has
			have := c.Inventory(character.ItemInventoryType(gem))
			if isMakerReagent(gem) && have != nil && have.CountByID(gem) > 0 {
				chosen = append(chosen, gem)
			}
		}
		var ok bool
		if reagents, ok = pickReagents(id, chosen); !ok {
			return refuse("You can only use WATK and MATK Strengthening Gems on weapon items.")
		}
		if wantStimulant && r.stimulant > 0 && s.has(r.stimulant) {
			stimulant = r.stimulant
		}
		if r.level >= 0 {
			cost := float64(r.cost)
			if stimulant != 0 {
				cost += makerFee(id, level, 0)
			}
			for _, gem := range reagents {
				cost += makerFee(id, level, gem%10+1)
			}
			r.cost = int32(cost/1000) * 1000
		}
	}

	skill, _ := c.Skills.Get(int32(c.Job)/1000*10000000 + 1007)
	lacks := slices.ContainsFunc(r.need, func(n itemCount) bool {
		inv := c.Inventory(character.ItemInventoryType(n.id))
		return inv == nil || int32(inv.CountByID(n.id)) < n.n
	})
	switch {
	case r.level < 0:
		return refuse("The requested item could not be crafted on this operation.")
	case lacks:
		return refuse("You don't have all required items in your inventory to make " + name(id) + ".")
	case c.Meso < r.cost:
		return refuse("You don't have enough mesos (" + withCommas(r.cost) + ") to complete this operation.")
	case c.Level < r.level:
		return refuse("You don't have enough level to complete this operation.")
	case int32(skill.Level) < r.makerLevel:
		return refuse("You don't have enough Maker level to complete this operation.")
	case !s.makerRoom(r):
		return refuse("Your inventory is full.")
	}

	if kind == makerDisassemble {
		inv := c.Inventory(character.InventoryEquip)
		s.take(inv, inv.Item(pos), 1, false)
	} else {
		for _, n := range r.need {
			s.takeByID(character.ItemInventoryType(n.id), n.id, n.n, false)
		}
	}
	for _, used := range append(slices.Clone(reagents), stimulant) {
		if used != 0 {
			s.takeByID(character.ItemInventoryType(used), used, 1, false)
		}
	}
	if r.cost > 0 {
		s.addMeso(-r.cost, false, false)
	}
	made := true
	if stimulant == 0 && len(reagents) == 0 {
		for _, g := range r.gain {
			if g.n > 0 {
				s.give(g.id, int16(g.n))
			}
		}
	} else {
		var err error
		if made, err = s.makeBoosted(ctx, hub, r.gain[0].id, stimulant != 0, reagents); err != nil {
			return err
		}
	}

	switch kind {
	case makerCrystal:
		s.send(makerReply(0, 3, r.gain[0].id, r.need[0].id))
	case makerDisassemble:
		w := makerReply(0, 4, id, int32(len(r.gain)))
		for _, g := range r.gain {
			w.WriteInt(g.id)
			w.WriteInt(g.n)
		}
		w.WriteInt(r.cost)
		s.send(w)
	default:
		w := makerReply(int32(btoi(!made)), 1)
		w.WriteBool(!made)
		if made {
			w.WriteInt(r.gain[0].id)
			w.WriteInt(r.gain[0].n)
		}
		w.WriteInt(int32(len(r.need)))
		for _, n := range r.need {
			w.WriteInt(n.id)
			w.WriteInt(n.n)
		}
		w.WriteInt(int32(len(reagents)))
		for _, gem := range reagents {
			w.WriteInt(gem)
		}
		w.WriteBool(stimulant != 0)
		if stimulant != 0 {
			w.WriteInt(stimulant)
		}
		w.WriteInt(r.cost)
		s.send(w)
	}

	own := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	own.WriteByteInt(16)
	own.WriteInt(int32(btoi(!made)))
	s.send(own)
	shown := ints(opcodes.Send_SHOW_FOREIGN_EFFECT, c.ID)
	shown.WriteByteInt(16)
	shown.WriteInt(int32(btoi(!made)))
	s.showOthers(shown)

	// the quest of making a first Monster Crystal
	if t := s.npcTalk(); kind == makerCrystal && r.gain[0].id == 4260003 && t.QuestStatus(6033) == script.QuestStarted {
		t.SetQuestProgress(6033, 0, "1")
	}
	return nil
}

// makeBoosted makes equipment with gems in it. With a stimulant one in ten fails, and the
// rest come out a little better. USE_ENHANCED_CRAFTING is off.
// Port of addBoostedMakerItem.
func (s *session) makeBoosted(ctx context.Context, hub *misc2Hub, id int32, stimulant bool, reagents []int32) (bool, error) {
	if stimulant && s.random(100) >= 90 {
		return false, nil
	}
	it := s.srv.book().newEquip(id)
	e := it.Equip
	if id >= 1110000 && id < 1140000 && e.UpgradeSlots <= 0 {
		e.UpgradeSlots = 3
	}
	stats := []*int16{&e.Str, &e.Dex, &e.Int, &e.Luk, &e.Acc, &e.Avoid} // the first six
	options := []*int16{&e.WAtk, &e.WDef, &e.MAtk, &e.MDef, &e.Speed, &e.Jump, &e.HP, &e.MP}
	clamp := func(v int32) int16 { return int16(min(max(v, 0), math.MaxInt16)) }
	named := map[string]*int16{
		"STR": &e.Str, "DEX": &e.Dex, "INT": &e.Int, "LUK": &e.Luk, "ACC": &e.Acc, "EVA": &e.Avoid,
		"PAD": &e.WAtk, "PDD": &e.WDef, "MAD": &e.MAtk, "MDD": &e.MDef, "Speed": &e.Speed, "Jump": &e.Jump,
		"MaxHP": &e.HP, "MaxMP": &e.MP,
	}
	var chaos []func()
	roll := func(fields []*int16, by int32) {
		chaos = append(chaos, func() {
			for _, f := range fields {
				if *f > 0 {
					*f = clamp(int32(*f) + s.between(-by, by))
				}
			}
		})
	}
	for _, gem := range reagents {
		if hub.db == nil {
			break
		}
		var stat string
		var value int32
		err := hub.db.QueryRowContext(ctx, "SELECT stat, value FROM makerreagentdata WHERE itemid = ? LIMIT 1", gem).Scan(&stat, &value)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return false, err
		case stat == "randStat":
			roll(stats, value)
		case len(stat) >= 4 && stat[:4] == "rand":
			roll(options, value)
		case len(stat) > 3 && named[stat[3:]] != nil: // "incSTR" and so on
			f := named[stat[3:]]
			*f = clamp(int32(*f) + value)
		}
	}
	for _, do := range chaos {
		do()
	}
	if stimulant {
		for _, f := range append(slices.Clone(stats), options...) {
			by := int32(2)
			if f == &e.WDef || f == &e.MDef || f == &e.HP || f == &e.MP {
				by = 5
			}
			if *f > 0 && f != &e.Speed {
				*f = clamp(int32(*f) + s.between(0, by))
			}
		}
	}
	s.addFromDrop(it)
	return true, nil
}
