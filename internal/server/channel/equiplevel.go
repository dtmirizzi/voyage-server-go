package channel

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Equipment that levels up with what its wearer learns, and the Pendant of the Spirit.
// Port of client/inventory/Equip.java gainItemExp and gainLevel, and of
// client/Character.java increaseEquipExp and equipPendantOfSpirit.

const (
	effectEquipLevel    = 15
	pendantOfTheSpirit  = 1122017
	pendantEvery        = time.Hour
	pendantMost         = 3
	mostEquipLevel      = 30
	levelupStatChance   = 9 // in 10, of each stat that the data of a level names
	levelupSlotChance   = 1 // in 10
	elementalEquipShare = float32(0.85)
	plainEquipShare     = float32(0.6)
)

// levelData is the info/level/info of an equipment, nil without.
func (b *questBook) levelData(itemID int32) *data.Node {
	if n := b.item(itemID); n != nil {
		return n.ChildByPath("info/level/info")
	}
	return nil
}

// elemental reports whether an equipment leveled up in the original game, and most is how
// far its data goes. Port of server/ItemInformationProvider.java getEquipLevel.
func (b *questBook) equipLevels(itemID int32) (elemental bool, most int32) {
	most = 1
	levels := b.levelData(itemID)
	if levels == nil {
		return false, most
	}
	if one := levels.Child("1"); one != nil && one.ChildCount() > 1 {
		elemental = true
	}
	for {
		next := levels.Child(strconv.Itoa(int(most)))
		if next == nil || next.ChildCount() <= 1 {
			return elemental, most
		}
		most++
	}
}

// upgradeable is the port of ItemInformationProvider.java isUpgradeable.
func (b *questBook) upgradeable(itemID int32) bool {
	info := b.itemInfo(itemID)
	return info.slots > 0 || info.stats != (character.Equip{})
}

// normalizedMasteryExp is the port of Equip.java normalizedMasteryExp.
func normalizedMasteryExp(reqLevel int32) float64 {
	r := float64(reqLevel)
	switch {
	case reqLevel < 5:
		return 42
	case reqLevel >= 78:
		return max(10413.648*math.Exp(r*0.03275), 15)
	case reqLevel >= 38:
		return max(4985.818*math.Exp(r*0.02007), 15)
	case reqLevel >= 18:
		return max(248.219*math.Exp(r*0.11093), 15)
	}
	return max(1334.564*math.Log(r)-1731.976, 15)
}

// increaseEquipExp gives what is worn a share of the exp of a monster.
// Port of client/Character.java increaseEquipExp.
func (s *session) increaseEquipExp(gain int32) {
	me, book := s.player, s.srv.book()
	// allowExpGain: not after @toggleexp
	if book == nil || me.chat.expDisabled {
		return
	}
	if gain < 0 {
		gain = math.MaxInt32
	}
	for _, it := range me.Char.Inventory(character.InventoryEquipped).Items() {
		if it.Equip == nil || !s.srv.cfg.game().UseEquipmentLvlupCash && s.srv.isCash(it.ItemID) {
			continue
		}
		s.gainItemExp(book, it, gain)
	}
}

// gainItemExp is the port of client/inventory/Equip.java gainItemExp.
func (s *session) gainItemExp(book *questBook, it *character.Item, gain int32) {
	if !book.upgradeable(it.ItemID) {
		return
	}
	game, e := s.srv.cfg.game(), it.Equip
	elemental, most := book.equipLevels(it.ItemID)
	most = min(mostEquipLevel, max(most, int32(game.UseEquipmentLvlup)))
	if int32(e.ItemLevel) >= most {
		return
	}
	reqLevel := s.srv.data.Equip(it.ItemID).ReqLevel
	mastery := float32(game.EquipExpRate*float64(character.ExpNeededForLevel(1))) / float32(normalizedMasteryExp(reqLevel))
	share := plainEquipShare
	if elemental {
		share = elementalEquipShare
	}
	s.player.unsaved = true
	e.ItemExp += float32(float32(gain)*share) * mastery
	for need := character.EquipExpNeededForLevel(int32(e.ItemLevel)); e.ItemExp >= float32(need); need = character.EquipExpNeededForLevel(int32(e.ItemLevel)) {
		e.ItemExp -= float32(need)
		s.levelEquip(book, it, elemental)
		if int32(e.ItemLevel) >= most {
			e.ItemExp = 0
			break
		}
	}
	s.refresh(it)
}

// statRaise is one stat that a level raises, as Equip.java's StatUpgrade.
type statRaise struct {
	stat string
	by   int32
}

// equipStat returns the stat of a StatUpgrade's name, nil for one that is none.
func equipStat(e *character.Equip, name string) *int16 {
	switch name {
	case "incDEX":
		return &e.Dex
	case "incSTR":
		return &e.Str
	case "incINT":
		return &e.Int
	case "incLUK":
		return &e.Luk
	case "incMHP":
		return &e.HP
	case "incMMP":
		return &e.MP
	case "incPAD":
		return &e.WAtk
	case "incMAD":
		return &e.MAtk
	case "incPDD":
		return &e.WDef
	case "incMDD":
		return &e.MDef
	case "incEVA":
		return &e.Avoid
	case "incACC":
		return &e.Acc
	case "incSpeed":
		return &e.Speed
	case "incJump":
		return &e.Jump
	}
	return nil
}

var statWords = map[string]string{
	"incDEX": "DEX", "incSTR": "STR", "incINT": "INT", "incLUK": "LUK", "incMHP": "HP", "incMMP": "MP",
	"incPAD": "WATK", "incMAD": "MATK", "incPDD": "WDEF", "incMDD": "MDEF", "incEVA": "AVOID", "incACC": "ACC",
	"incSpeed": "SPEED", "incJump": "JUMP",
}

// levelupStats is what the data of a level says that it raises.
// Port of server/ItemInformationProvider.java getItemLevelupStats.
func (srv *Server) levelupStats(book *questBook, itemID, level int32) (raises []statRaise) {
	levels := book.levelData(itemID)
	if levels == nil {
		return nil
	}
	n := levels.Child(strconv.Itoa(int(level)))
	if n == nil {
		return nil
	}
	for _, c := range n.Children() {
		if srv.random(10) >= levelupStatChance {
			continue
		}
		stat, ok := strings.CutSuffix(c.Name(), "Min")
		if !ok || statWords[stat] == "" {
			continue
		}
		low, high := int32(data.GetIntConvert(c, 0)), int32(data.GetIntConvertPath(stat+"Max", n, 0))
		if by := low + srv.random(high-low+1); by > 0 { // Randomizer.java rand
			raises = append(raises, statRaise{stat, by})
		}
	}
	return raises
}

// randomizeStatUpgrade is the port of Equip.java randomizeStatUpgrade.
func (srv *Server) randomizeStatUpgrade(top int32) int32 {
	limit := int64(min(top, int32(srv.cfg.game().MaxEquipmentLvlupUp)))
	pool := int32(min(limit*(limit+1)/2+limit, math.MaxInt32-1))
	rnd := srv.random(pool + 1)
	if int64(rnd) < limit {
		return 0
	}
	rnd -= int32(limit)
	return 1 + int32(math.Floor((-1+math.Sqrt(float64(8*rnd+1)))/2))
}

// defaultRaises is what an equipment whose data says nothing raises: a little of what it
// has. can is false if it has nothing. Port of Equip.java improveDefaultStats.
func (srv *Server) defaultRaises(book *questBook, it *character.Item) (raises []statRaise, can bool) {
	e := it.Equip
	physical := func() bool { s := book.itemInfo(it.ItemID).stats; return s.WAtk >= s.MAtk }
	add := func(name string, attribute bool) {
		can = true
		// getStatModifier
		power, modifier := srv.cfg.game().UseEquipmentLvlupPow, 16
		switch {
		case attribute && power:
			modifier = 2
		case attribute || power:
			modifier = 4
		}
		factor := 1.0
		if isWeapon(it.ItemID) && (name == "incPAD" && !physical() || name == "incMAD" && physical()) {
			factor = 2.7
		}
		top := int32(1 + float64(*equipStat(e, name))/(float64(modifier)*factor))
		if by := srv.randomizeStatUpgrade(top); by != 0 {
			raises = append(raises, statRaise{name, by})
		}
	}
	for _, name := range []string{"incDEX", "incSTR", "incINT", "incLUK"} {
		if *equipStat(e, name) > 0 {
			add(name, true)
		}
	}
	for _, name := range []string{"incMHP", "incMMP"} {
		if *equipStat(e, name) > 0 {
			add(name, false)
		}
	}
	if e.WAtk > 0 {
		add("incPAD", false)
		add("incMAD", false)
	}
	for _, name := range []string{"incPDD", "incMDD", "incEVA", "incACC", "incSpeed", "incJump"} {
		if *equipStat(e, name) > 0 {
			add(name, false)
		}
	}
	return raises, can
}

// levelEquip raises an equipment by a level. Port of client/inventory/Equip.java gainLevel
// and gainStats.
func (s *session) levelEquip(book *questBook, it *character.Item, elemental bool) {
	me, e, game := s.player, it.Equip, s.srv.cfg.game()
	var raises []statRaise
	if elemental {
		raises = s.srv.levelupStats(book, it.ItemID, int32(e.ItemLevel))
	}
	// the chances of a slot, and of a use of the vicious hammer
	bonus := func() {
		if !game.UseEquipmentLvlupSlot {
			return
		}
		if e.Vicious > 0 && s.srv.random(10) < levelupSlotChance {
			raises = append(raises, statRaise{"incVicious", 1})
		}
		if s.srv.random(10) < levelupSlotChance {
			raises = append(raises, statRaise{"incSlot", 1})
		}
	}
	if len(raises) > 0 {
		bonus()
	} else {
		found, can := s.srv.defaultRaises(book, it)
		raises = found
		bonus()
		for can && len(raises) == 0 {
			raises, _ = s.srv.defaultRaises(book, it)
			bonus()
		}
	}
	e.ItemLevel++

	name, _ := book.ItemName(it.ItemID)
	level := strconv.Itoa(int(e.ItemLevel))
	told := "'" + name + "' is now level " + level + "! "
	shown := "#e'" + name + "'#b is now #elevel #r" + level + "#k#b!"
	var slot, vicious bool
	for _, r := range raises {
		switch r.stat {
		case "incVicious":
			e.Vicious -= int16(r.by)
			vicious = true
		case "incSlot":
			e.UpgradeSlots += int8(r.by)
			slot = true
		default:
			have := equipStat(e, r.stat)
			by := min(r.by, int32(game.MaxEquipmentStat)-int32(*have))
			*have += int16(by)
			told += "+" + strconv.Itoa(int(by)) + statWords[r.stat] + " "
		}
	}
	if vicious {
		told += "+VICIOUS "
	}
	if slot {
		told += "+UPGSLOT "
	}

	s.equipChanged()
	s.showHint(shown, 300)
	s.tell(chat.NoticeLightBlue, told)
	s.send(showEffect(effectEquipLevel))
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_FOREIGN_EFFECT)
	w.WriteInt(me.Char.ID)
	w.WriteByteInt(effectEquipLevel)
	s.srv.mu.Lock()
	s.srv.othersOnMap(me, func(o *member, _ *view) { o.send(w) })
	s.srv.mu.Unlock()
	s.refresh(it)
}

// The Pendant of the Spirit.

// pendant is how long it has been worn: exp is the tenths of a monster's exp that it adds.
type pendant struct {
	exp   int32
	timer *time.Timer
}

// pendantChanged starts or stops counting the hours of the pendant as what is worn changes.
// Port of client/Character.java equipPendantOfSpirit and unequipPendantOfSpirit.
func (s *session) pendantChanged() {
	p := &s.player.gear.pendant
	if s.player.Char.Inventory(character.InventoryEquipped).FindByID(pendantOfTheSpirit) == nil {
		if p.timer != nil {
			p.timer.Stop()
		}
		*p = pendant{}
		return
	}
	if p.timer == nil {
		s.countPendant()
	}
}

func (s *session) countPendant() {
	var timer *time.Timer
	timer = s.srv.after(pendantEvery, func() {
		s.later(func(player *Player) {
			p := &player.gear.pendant
			if p.timer != timer || p.exp >= pendantMost {
				return // taken off meanwhile, or counted out
			}
			p.exp++
			n := strconv.Itoa(int(p.exp))
			player.session.tell(chat.NoticePinkText, "Pendant of the Spirit has been equipped for "+n+
				" hour(s), you will now receive "+n+"0% bonus exp.")
			player.session.countPendant()
		})
	})
	s.player.gear.pendant.timer = timer
}

// pendantBonus is the exp that the pendant adds to a gain.
func (p *Player) pendantBonus(gain int32) int32 {
	return int32(min(int64(gain/10)*int64(p.gear.pendant.exp), math.MaxInt32))
}
