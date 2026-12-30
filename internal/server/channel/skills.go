package channel

import (
	"cmp"
	"context"
	"fmt"
	"math/bits"
	"slices"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Skills that are used and not attacked with, and the buffs that they and potions give.
//
// Ported: the stat boosts of beginners and of the first job (attack, defense, speed and the
// like, Magic Guard, Dark Sight, boosters), for skills of any job that give nothing else, and
// the same stats from items. Not ported: buffs that reach the party, what only some later job
// does (Hyper Body, combo orbs, summons, mounts, energy and the like), Recovery's healing,
// Dash, and keeping buffs across a channel change or the cash shop. Who
// comes to a map after a cast does not see the caster's Dark Sight.

// buffStat is a stat of a buff. Port of client/BuffStat.java.
type buffStat struct {
	value uint64
	first bool // in the first of the two masks
}

var (
	buffRecovery   = buffStat{value: 0x4}
	buffEcho       = buffStat{value: 0x8000}
	buffWAtk       = buffStat{value: 0x100000000}
	buffWDef       = buffStat{value: 0x200000000}
	buffMAtk       = buffStat{value: 0x400000000}
	buffMDef       = buffStat{value: 0x800000000}
	buffAcc        = buffStat{value: 0x1000000000}
	buffAvoid      = buffStat{value: 0x2000000000}
	buffSpeed      = buffStat{value: 0x8000000000}
	buffJump       = buffStat{value: 0x10000000000}
	buffMagicGuard = buffStat{value: 0x20000000000}
	buffDarkSight  = buffStat{value: 0x40000000000}
	buffBooster    = buffStat{value: 0x80000000000}
	buffSoulArrow  = buffStat{value: 0x1000000000000} // what a Mystic Door's buff shows
	// what a thawing potion gives: 1 against the cold, 2 to breathe under water
	buffMapProtection = buffStat{value: 0x2000000000000000}
)

type statup struct {
	stat  buffStat
	value int32
}

// buff is one that is in effect. It belongs to the session's goroutine.
type buff struct {
	source int32 // a skill, or an item's id below 0
	stats  []statup
	ends   time.Time
	timer  *time.Timer
}

func (b *buff) value(stat buffStat) (int32, bool) {
	i := slices.IndexFunc(b.stats, func(s statup) bool { return s.stat == stat })
	if i < 0 {
		return 0, false
	}
	return b.stats[i].value, true
}

// singleStats are those of which there is only one buff at a time. The plain ones can stack,
// and the highest counts. Port of client/Character.java isSingletonStatup.
func singleStat(stat buffStat) bool {
	switch stat {
	case buffWAtk, buffWDef, buffMAtk, buffMDef, buffAcc, buffAvoid, buffSpeed, buffJump:
		return false
	}
	return true
}

// best returns the buff whose value of a stat counts, or nil. Of equal ones it is the one
// with more stats, or else the newer. Port of the USE_BUFF_MOST_SIGNIFICANT part of
// client/Character.java registerEffect.
func (p *Player) best(stat buffStat) *buff {
	var found *buff
	var most int32
	for _, b := range p.buffs {
		if v, ok := b.value(stat); ok && (found == nil || v > most || v == most && len(b.stats) >= len(found.stats)) {
			found, most = b, v
		}
	}
	return found
}

// buffValue returns what the player's buffs make of a stat.
// Port of client/Character.java getBuffedValue.
func (p *Player) buffValue(stat buffStat) (int32, bool) {
	b := p.best(stat)
	if b == nil {
		return 0, false
	}
	v, _ := b.value(stat)
	return v, true
}

// skillsNotBuffs are the Dashes, whose stats the client reads in a way of its own.
var skillsNotBuffs = []int32{5001005, 15001003}

const skillMysticDoor = 2311002

// buffData is a GameData that says what buffs a level of a skill gives.
type buffData interface {
	// SkillBuff returns how long the buff lasts and its stats. There is none without any.
	SkillBuff(id, level int32) (time.Duration, []statup)
}

// SkillBuff has to tell buffs from attacks. Java does it from the skill's animations, see
// client/SkillFactory.java loadFromData, and by the ids it lists.
// Port of that and of server/StatEffect.java loadFromData.
func (a *Assets) SkillBuff(id, level int32) (time.Duration, []statup) {
	skill := a.skillNode(id)
	if skill == nil || level <= 0 || slices.Contains(skillsNotBuffs, id) || !isBuffSkill(id, skill) {
		return 0, nil
	}
	n := skill.ChildByPath(fmt.Sprintf("level/%d", level))
	if n == nil {
		return 0, nil
	}
	get := func(name string) int32 { return int32(data.GetIntConvertPath(name, n, 0)) }
	seconds := int32(data.GetIntConvertPath("time", n, -1))
	if seconds <= 0 {
		return 0, nil
	}
	stats := plainStats(get)
	x := get("x")
	switch {
	case id%10000000 == 1001: // Recovery
		stats = append(stats, statup{buffRecovery, x})
	case id%10000000 == 1005:
		stats = append(stats, statup{buffEcho, x})
	case id == 2001002 || id == 12001001 || id == 22111001:
		stats = append(stats, statup{buffMagicGuard, x})
	case id == 4001003 || id == 14001003:
		stats = append(stats, statup{buffDarkSight, x})
	case id == skillMysticDoor:
		stats = append(stats, statup{buffSoulArrow, x})
	case isBooster(id):
		stats = append(stats, statup{buffBooster, x})
	}
	return time.Duration(seconds) * time.Second, stats
}

// SkillBuff passes the question on to the data that conversations are added to.
func (n *NPCs) SkillBuff(id, level int32) (time.Duration, []statup) {
	if d, ok := n.GameData.(buffData); ok {
		return d.SkillBuff(id, level)
	}
	return 0, nil
}

// isBuffSkill is the port of client/SkillFactory.java loadFromData's isBuff, for the skills
// that can be told apart here.
func isBuffSkill(id int32, skill *data.Node) bool {
	if kind := skill.ChildByPath("skillType"); kind != nil {
		return data.GetInt(kind) == 2
	}
	// Recovery, Nimble Feet, Echo of Hero, Iron Body and the like are listed by id.
	switch beginner := id % 10000000; {
	case beginner == 1001, beginner == 1002, beginner == 1005,
		id == skillMysticDoor, id == 1001003, id == 11001001, id == 2001002, id == 2001003, id == 3001003, id == 4001003,
		id == 12001001, id == 12001002, id == 13001002, id == 14001003:
		return true
	}
	action := skill.ChildByPath("action")
	if action != nil && data.GetStringPathDefault("0", action, "") == "alert2" {
		return true
	}
	return skill.ChildByPath("effect") != nil && skill.ChildByPath("hit") == nil && skill.ChildByPath("ball") == nil
}

// boosters are the skills that make a weapon faster.
var boosters = []int32{
	1101004, 1101005, 1201004, 1201005, 1301004, 1301005, 2111005, 2211005, 3101002, 3201002, 4101003, 4201002,
	5101006, 5201003, 11101001, 12101004, 13101001, 14101002, 15101002, 21001003, 22141002,
}

func isBooster(id int32) bool { return slices.Contains(boosters, id) }

// plainStats reads the stats that skills and items name alike.
// Port of the addBuffStatPairToListIfNotZero calls of server/StatEffect.java loadFromData.
func plainStats(get func(string) int32) (stats []statup) {
	for _, s := range []struct {
		name string
		stat buffStat
	}{{"pad", buffWAtk}, {"pdd", buffWDef}, {"mad", buffMAtk}, {"mdd", buffMDef}, {"acc", buffAcc},
		{"eva", buffAvoid}, {"speed", buffSpeed}, {"jump", buffJump}} {
		if v := int32(int16(get(s.name))); v != 0 {
			stats = append(stats, statup{s.stat, v})
		}
	}
	return stats
}

// itemBuff returns the plain stats that an item gives for a while, and for how long.
// Port of server/ItemInformationProvider.java getItemEffect and of the item part of
// server/StatEffect.java loadFromData. It reads files, so not while holding srv.mu.
func (srv *Server) itemBuff(itemID int32) (time.Duration, []statup) {
	book := srv.book()
	if book == nil {
		return 0, nil
	}
	n := book.item(itemID)
	if n == nil {
		return 0, nil
	}
	spec := n.ChildByPath("specEx")
	if spec == nil {
		spec = n.ChildByPath("spec")
	}
	if spec == nil {
		return 0, nil
	}
	length := data.GetIntConvertPath("time", spec, -1)
	if length <= 0 {
		return 0, nil
	}
	stats := plainStats(func(name string) int32 { return int32(data.GetIntConvertPath(name, spec, 0)) })
	// Port of the thaw of server/StatEffect.java loadFromData.
	if thaw := data.GetIntConvertPath("thaw", spec, 0); thaw > 0 {
		stats = append(stats, statup{buffMapProtection, 1})
	} else if thaw < 0 {
		stats = append(stats, statup{buffMapProtection, 2})
	}
	return time.Duration(length) * time.Millisecond, stats // items have theirs in milliseconds
}

// noCancelMouse reports whether a player can't end an item's buff itself.
// Port of server/ItemInformationProvider.java noCancelMouse.
func (srv *Server) noCancelMouse(itemID int32) bool {
	book := srv.book()
	if book == nil {
		return false
	}
	n := book.item(itemID)
	return n != nil && data.GetIntConvertPath("info/noCancelMouse", n, 0) != 0
}

func (srv *Server) hasItemBuff(itemID int32) bool {
	_, stats := srv.itemBuff(itemID)
	return len(stats) > 0
}

// useItemBuff gives the buff of a potion, and reports whether the item has one.
func (s *session) useItemBuff(itemID int32) bool {
	length, stats := s.srv.itemBuff(itemID)
	if len(stats) == 0 {
		return false
	}
	// An Alchemist's potions last longer, by the y of the skill.
	// Port of server/StatEffect.java alchemistModifyVal.
	var percent int32
	switch job := s.player.Char.Job; {
	case job.IsA(character.Hermit):
		percent = s.skillEffect(4110000).Y
	case job.IsA(character.NightWalker3):
		percent = s.skillEffect(14110003).Y
	}
	if percent != 0 {
		length = length * time.Duration(percent) / 100
	}
	s.applyBuff(-itemID, length, stats)
	return true
}

// applyBuff puts a buff in effect and shows it to the player and the others. One from the same
// source is replaced, as is any with a stat of which there is only one.
//
// Port of server/StatEffect.java applyBuffEffect and of client/Character.java registerEffect.
func (s *session) applyBuff(source int32, length time.Duration, stats []statup) {
	me := s.player
	me.buffs = slices.DeleteFunc(me.buffs, func(old *buff) bool {
		same := old.source == source || slices.ContainsFunc(stats, func(n statup) bool {
			_, has := old.value(n.stat)
			return has && singleStat(n.stat)
		})
		if same {
			old.timer.Stop()
		}
		return same
	})
	b := &buff{source: source, stats: stats, ends: s.srv.now().Add(length)}
	s.send(giveBuff(source, length, stats))
	me.buffs = append(me.buffs, b)
	s.expireIn(b, length)
	if _, ok := b.value(buffDarkSight); ok {
		s.showBuffToOthers(giveForeignBuff(me.Char.ID, []statup{{buffDarkSight, 0}}))
	}
	// Where a buff that was there before is better in some stat, that one still counts.
	s.resend(func(other *buff) bool {
		return other != b && slices.ContainsFunc(stats, func(n statup) bool { return me.best(n.stat) == other })
	})
}

// resend tells the client again of the buffs for which again is true, each with the stats that
// it counts for and the time it has left. Port of server/StatEffect.java updateBuffEffect.
func (s *session) resend(again func(*buff) bool) {
	me := s.player
	for _, b := range me.buffs {
		if !again(b) {
			continue
		}
		var counting []statup
		for _, st := range b.stats {
			if me.best(st.stat) == b {
				counting = append(counting, st)
			}
		}
		if left := b.ends.Sub(s.srv.now()); left > 0 && len(counting) > 0 {
			s.send(giveBuff(b.source, left, counting))
		}
	}
}

// expireIn ends a buff after its time, on the session's goroutine.
func (s *session) expireIn(b *buff, in time.Duration) {
	b.timer = s.srv.after(in, func() {
		s.later(func(p *Player) {
			if slices.Contains(p.buffs, b) { // not replaced or canceled meanwhile
				p.session.cancelBuffs(func(o *buff) bool { return o == b })
			}
		})
	})
}

// later posts to the session, and tries again if it is too busy to take it.
func (s *session) later(do func(*Player)) {
	select {
	case <-s.leaving:
	default:
		if !s.post(do) {
			s.srv.after(100*time.Millisecond, func() { s.later(do) })
		}
	}
}

// cancelBuffs ends the buffs for which end is true. The client is told which stats are gone,
// and of the buffs that count instead.
//
// Port of client/Character.java cancelEffect, cancelInactiveBuffStats and
// propagateBuffEffectUpdates.
func (s *session) cancelBuffs(end func(*buff) bool) {
	me := s.player
	var gone []buffStat
	door := false
	me.buffs = slices.DeleteFunc(me.buffs, func(b *buff) bool {
		if !end(b) {
			return false
		}
		b.timer.Stop()
		door = door || b.source == skillMysticDoor
		for _, st := range b.stats {
			if !slices.Contains(gone, st.stat) {
				gone = append(gone, st.stat)
			}
		}
		return true
	})
	if len(gone) == 0 {
		return
	}
	kept := func(stat buffStat) bool { _, ok := me.buffValue(stat); return ok }
	left := slices.DeleteFunc(slices.Clone(gone), kept)
	if len(left) > 0 {
		s.send(cancelBuff(left))
		s.showBuffToOthers(cancelForeignBuff(me.Char.ID, left))
	}
	s.resend(func(b *buff) bool {
		return slices.ContainsFunc(gone, func(stat buffStat) bool { return me.best(stat) == b })
	})
	if door {
		s.srv.closeDoor(me)
	}
}

// cancelAllBuffs ends every buff. Port of client/Character.java cancelAllBuffs.
func (s *session) cancelAllBuffs() { s.cancelBuffs(func(*buff) bool { return true }) }

func (s *session) showBuffToOthers(w *packet.Writer) {
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.witnesses(s.player, func(o *member, _ *view) { o.send(w) })
}

// handleSpecialMove uses a skill that is not an attack: it pays for it, begins its cooldown,
// and gives its buff.
//
// Java also handles the dojo's secret skills, Monster Magnet, MP Recovery and GM skills here,
// which are not ported: they are only paid for. Nor do summoning skills summon yet.
//
// Port of net/server/channel/handlers/SpecialMoveHandler.java and of server/StatEffect.java
// applyTo.
func (s *session) handleSpecialMove(p *packet.Reader) error {
	me := s.player
	p.Skip(4) // the client's time
	id := p.ReadInt()
	claimed := int32(p.ReadSignedByte())
	skill, _ := me.Char.Skills.Get(id)
	level := int32(skill.Level)
	if kind := id % 10000000; kind >= skillSecretFirst && kind <= skillSecondLast {
		if s.npcTalk().dojoEnergy < dojoEnergyFull {
			return nil
		}
		level = 1
		s.useDojoEnergy()
	}
	effect, ok := s.srv.data.SkillEffect(id, level)
	if level == 0 || level != claimed || !ok {
		return nil // Java answers neither this nor a skill that is cooling
	}
	var length time.Duration
	var stats []statup
	if d, ok := s.srv.data.(buffData); ok {
		length, stats = d.SkillBuff(id, level)
	}
	if effect.Cooldown > 0 {
		if s.cooling(id) {
			return nil
		}
		s.addCooldown(id, effect.Cooldown)
	}
	if me.Char.HP <= 0 {
		s.send(chat.EnableActions())
		return nil
	}
	// Java's applyHpMpChange: who can't pay gets nothing, but a game master.
	hp, mp := -effect.HPCon, -effect.MPCon
	deadly := hp != 0 && me.Char.HP+hp <= 0
	if deadly || mp != 0 && me.Char.MP+mp < 0 {
		if !me.Char.IsGM() {
			s.send(chat.EnableActions())
			return nil
		}
		if deadly {
			hp = 1 - me.Char.HP
		}
	}
	if id == skillMysticDoor {
		s.castDoor(effect, hp, mp, level, length, stats)
		return nil
	}
	s.changePools(hp, mp)
	s.useOnMonsters(id, level)
	s.showBuffToOthers(skillShown(me, id, level))
	if len(stats) > 0 {
		s.applyBuff(id, length, stats)
	}
	return nil
}

// doorRecast is how long after casting a Mystic Door the next one can be cast.
// Port of client/Character.java canDoor.
const doorRecast = 5 * time.Second

// castDoor is handleSpecialMove for a Mystic Door, whose magic rock is only used up if the
// door opens. Its buff ends with the door, and the other way round.
func (s *session) castDoor(effect SkillEffect, hp, mp, level int32, length time.Duration, stats []statup) {
	defer s.send(chat.EnableActions())
	srv, me := s.srv, s.player
	srv.mu.Lock()
	old := srv.doorOf(me.world, me.Char.ID)
	srv.mu.Unlock()
	if old != nil && srv.now().Sub(old.opened) <= doorRecast {
		s.tell(chat.NoticePinkText, "Please wait 5 seconds before casting Mystic Door again.")
		return
	}
	if effect.ItemConNo > 0 && me.quantity(effect.ItemCon) < effect.ItemConNo {
		return
	}
	s.changePools(hp, mp)
	if problem := s.openDoor(); problem != "" {
		s.tell(chat.NoticePinkText, problem)
		return
	}
	if effect.ItemConNo > 0 {
		s.takeByID(character.ItemInventoryType(effect.ItemCon), effect.ItemCon, effect.ItemConNo, false)
	}
	s.showBuffToOthers(skillShown(me, skillMysticDoor, level))
	if len(stats) > 0 {
		s.applyBuff(skillMysticDoor, length, stats)
	}
}

// quantity returns how many of an item the player has, not counting what it wears.
func (p *Player) quantity(itemID int32) (n int32) {
	inv := p.Char.Inventory(character.ItemInventoryType(itemID))
	if inv == nil {
		return 0
	}
	for _, it := range inv.ListByID(itemID) {
		n += int32(it.Quantity)
	}
	return n
}

// Port of net/server/channel/handlers/CancelBuffHandler.java.
func (s *session) handleCancelBuff(p *packet.Reader) {
	id := p.ReadInt()
	switch id { // held down: the others are told that it stopped
	case 2121001, 2221001, 2321001, 3121004, 3221001, 5221004, 13111002, 22121000, 22151001:
		s.showOthers(ints(opcodes.Send_CANCEL_SKILL_EFFECT, s.player.Char.ID, id))
	default: // an item's buff is ended with CANCEL_ITEM_EFFECT, which may refuse
		s.cancelBuffs(func(b *buff) bool { return id > 0 && b.source == id })
	}
}

// Port of net/server/channel/handlers/CancelItemEffectHandler.java.
func (s *session) handleCancelItemEffect(p *packet.Reader) {
	source := p.ReadInt() // the item's id below 0
	if source >= 0 || s.srv.noCancelMouse(-source) {
		return
	}
	s.cancelBuffs(func(b *buff) bool { return b.source == source })
}

// cooling is the port of client/Character.java skillIsCooling.
func (s *session) cooling(skill int32) bool {
	now := s.srv.now().UnixMilli()
	return slices.ContainsFunc(s.player.Cooldowns, func(c Cooldown) bool { return c.SkillID == skill && now < c.Start+c.Length })
}

// addCooldown begins a skill's cooldown and tells the client.
// Port of client/Character.java addCooldown.
func (s *session) addCooldown(skill, seconds int32) {
	me := s.player
	length := time.Duration(seconds) * time.Second
	begun := Cooldown{SkillID: skill, Start: s.srv.now().UnixMilli(), Length: length.Milliseconds()}
	me.Cooldowns = append(slices.DeleteFunc(me.Cooldowns, func(c Cooldown) bool { return c.SkillID == skill }), begun)
	me.unsaved = true
	s.send(skillCooldown(skill, seconds))
	s.endCooldownIn(begun, length)
}

// endCooldownIn tells the client when a cooldown is over.
// Port of client/Character.java skillCooldownTask, which looks every 1.5 seconds.
func (s *session) endCooldownIn(c Cooldown, in time.Duration) {
	s.srv.after(in, func() {
		s.later(func(p *Player) {
			if i := slices.Index(p.Cooldowns, c); i >= 0 {
				p.Cooldowns = slices.Delete(p.Cooldowns, i, i+1)
				p.unsaved = true
				p.send(skillCooldown(c.SkillID, 0))
			}
		})
	})
}

// watchCooldowns ends the cooldowns that a player came with.
func (s *session) watchCooldowns(at time.Time) {
	const battleshipCooldown = 5221999 // it holds the ship's HP and does not end
	now := at.UnixMilli()
	for _, c := range s.player.Cooldowns {
		// one that is longer than any timer is as good as endless
		if left := c.Start + c.Length - now; c.SkillID != battleshipCooldown && left < int64(1<<31) {
			s.endCooldownIn(c, time.Duration(max(left, 0))*time.Millisecond)
		}
	}
}

// saveCooldowns replaces the stored cooldowns of a character.
// Port of the cooldowns part of client/Character.java saveCharToDB.
func saveCooldowns(ctx context.Context, tx execer, id int32, cooldowns []Cooldown) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM cooldowns WHERE charid = ?", id); err != nil {
		return fmt.Errorf("cooldowns: %w", err)
	}
	for _, c := range cooldowns {
		if _, err := tx.ExecContext(ctx, "INSERT INTO cooldowns (charid, SkillID, StartTime, length) VALUES (?, ?, ?, ?)",
			id, c.SkillID, c.Start, c.Length); err != nil {
			return fmt.Errorf("cooldown %s: %w", strconv.Itoa(int(c.SkillID)), err)
		}
	}
	return nil
}

// guard is how much of a hit Magic Guard takes from MP instead of HP.
// Port of that part of net/server/channel/handlers/TakeDamageHandler.java.
func (p *Player) guard(damage int32) (hp, mp int32) {
	percent, ok := p.buffValue(buffMagicGuard)
	if !ok {
		return damage, 0
	}
	mp = int32(float64(damage) * (float64(percent) / 100))
	hp = damage - mp
	if have := p.Char.MP; mp > have {
		hp, mp = hp+mp-have, have
	}
	return hp, mp
}

// The packets.

// clientBit is where the client has a stat in its masks. Port of tools/PacketCreator.java
// clientBuffBit.
func (b buffStat) clientBit() int {
	i := bits.TrailingZeros64(b.value)
	switch {
	case b.first && i >= 32:
		return i + 32
	case b.first:
		return i + 96
	case i >= 32:
		return i - 32
	}
	return i + 32
}

// readRank is the order in which the client reads the stats' fields.
// Port of tools/PacketCreator.java BUFF_READ_RANK.
var readRank = func() (rank [128]int) {
	var order []int
	span := func(from, to int) {
		for b := from; b <= to; b++ {
			order = append(order, b)
		}
	}
	span(0, 33)
	order = append(order, 49)
	span(34, 47)
	order = append(order, 50, 62, 51, 48, 52, 53, 54, 55, 56, 59, 60, 61)
	span(63, 74)
	order = append(order, 57, 58)
	span(75, 127)
	for r, b := range order {
		rank[b] = r
	}
	return rank
}()

// movesYou reports whether a stat changes how one moves. Port of tools/PacketCreator.java
// movesYou.
func (b buffStat) movesYou() bool {
	switch b.clientBit() {
	case 7, 8, 17, 30, 32, 33, 35, 39, 49, 83, 84, 85:
		return true
	}
	return false
}

func writeMask(w *packet.Writer, stats []buffStat) {
	var first, second uint64
	for _, s := range stats {
		if s.first {
			first |= s.value
		} else {
			second |= s.value
		}
	}
	w.WriteLong(int64(first))
	w.WriteLong(int64(second))
}

func statsOf(ups []statup) (stats []buffStat) {
	for _, u := range ups {
		stats = append(stats, u.stat)
	}
	return stats
}

// giveBuff is the port of tools/PacketCreator.java giveBuff, for plain stats.
func giveBuff(source int32, length time.Duration, ups []statup) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GIVE_BUFF)
	writeMask(w, statsOf(ups))
	ordered := slices.Clone(ups)
	slices.SortStableFunc(ordered, func(a, b statup) int { return cmp.Compare(readRank[a.stat.clientBit()], readRank[b.stat.clientBit()]) })
	moves := false
	for _, u := range ordered {
		moves = moves || u.stat.movesYou()
		w.WriteShort(int(u.value))
		w.WriteInt(source)
		w.WriteInt(int32(length.Milliseconds()))
	}
	w.WriteByteInt(0)
	w.WriteByteInt(0)
	w.WriteShort(0)
	if moves {
		w.WriteByteInt(0)
	}
	return w
}

// cancelBuff is the port of tools/PacketCreator.java cancelBuff.
func cancelBuff(stats []buffStat) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CANCEL_BUFF)
	writeMask(w, stats)
	if slices.ContainsFunc(stats, buffStat.movesYou) {
		w.WriteByteInt(1)
	}
	return w
}

// giveForeignBuff is the port of tools/PacketCreator.java giveForeignBuff.
func giveForeignBuff(charID int32, ups []statup) *packet.Writer {
	w := ints(opcodes.Send_GIVE_FOREIGN_BUFF, charID)
	writeMask(w, statsOf(ups))
	for _, u := range ups {
		w.WriteShort(int(u.value))
	}
	w.WriteInt(0)
	w.WriteShort(0)
	return w
}

// cancelForeignBuff is the port of tools/PacketCreator.java cancelForeignBuff.
func cancelForeignBuff(charID int32, stats []buffStat) *packet.Writer {
	w := ints(opcodes.Send_CANCEL_FOREIGN_BUFF, charID)
	writeMask(w, stats)
	return w
}

// skillShown shows the others that a player used a skill. Port of tools/PacketCreator.java
// showForeignSkillUse.
func skillShown(p *Player, skill, level int32) *packet.Writer {
	w := ints(opcodes.Send_SHOW_FOREIGN_EFFECT, p.Char.ID)
	w.WriteByteInt(1)
	w.WriteInt(skill)
	w.WriteByteInt(int(p.Char.Level))
	w.WriteByteInt(int(level))
	return w
}
