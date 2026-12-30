package channel

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Riding. Port of the isMonsterRiding parts of server/StatEffect.java, of client/Mount.java,
// and of the battleship of client/Character.java.

const (
	skillBattleship = 5221006
	// battleshipHPEntry is the cooldown that holds the ship's HP.
	battleshipHPEntry = 5221999
	itemBattleship    = 1932000
)

// mountSkills are those of StatEffect.java's MONSTER_RIDING case, whose Noblesse spaceship
// is 1001014 (the game data's is 10001014, which so is no mount in either server).
var mountSkills = []int32{
	1004, 10001004, 20001004, skillBattleship, 1013, 1001014,
	1017, 1018, 10001019, 10001022, 20001019, 20001022,
	1019, 10001023, 20001023, 1031, 10001031, 20001031,
}

// gearState is what a player's mount and worn equipment have only while it plays.
type gearState struct {
	// mountItem and mountSkill are what the others see it ride, Mount.java's itemid and
	// skillid.
	mountItem, mountSkill int32
	battleshipHP          int32
	pendant               pendant
}

// vehicleOf is what one that casts a mount skill rides.
func vehicleOf(skill, level, saddled int32) int32 {
	switch skill {
	case skillBattleship:
		return itemBattleship
	case 1013, 1001014:
		return itemBattleship + level
	case 1017, 10001019, 20001019:
		return 1932003
	case 1018, 10001022, 20001022:
		return 1932004
	case 1019, 10001023, 20001023:
		return 1932005
	case 1031, 10001031, 20001031:
		return 1932010
	}
	return saddled
}

// riding returns the skill that the player rides by, 0 for none.
func (p *Player) riding() int32 {
	v, _ := p.buffValue(buffMonsterRiding)
	return v
}

func (p *Player) saddled() int32 {
	if it := p.Char.Inventory(character.InventoryEquipped).Item(mountSlot); it != nil {
		return it.ItemID
	}
	return 0
}

// mountUp is what casting a mount skill does besides its buff: it sets what is ridden,
// starts the mount tiring and fills a ship that has no HP left.
func (s *session) mountUp(skill, level int32) {
	me := s.player
	me.gear.mountItem, me.gear.mountSkill = vehicleOf(skill, level, me.saddled()), skill
	s.startTiring()
	if skill == skillBattleship && me.gear.battleshipHP <= 0 {
		// Port of client/Character.java resetBattleshipHp.
		learned, _ := me.Char.Skills.Get(skillBattleship)
		me.gear.battleshipHP = 400*int32(learned.Level) + max(me.Char.Level-120, 0)*200
	}
}

// resumeMount is what a riding buff that was kept shows: what is saddled, by the job's own
// Monster Rider. Port of the Mount that client/Character.java loadCharFromDB makes.
func (s *session) resumeMount() {
	me := s.player
	me.gear.mountItem, me.gear.mountSkill = me.saddled(), monsterRider(int32(me.Char.Job))
	if me.riding() == skillBattleship {
		s.announceBattleshipHP()
	}
}

// monsterRider is the Monster Rider of a job's type.
func monsterRider(job int32) int32 { return job/1000*10000000 + 1004 }

// Port of client/Character.java announceBattleshipHp.
func (s *session) announceBattleshipHP() {
	s.send(skillCooldown(battleshipHPEntry, s.player.gear.battleshipHP))
}

// hurtBattleship takes a hit off the ship, which sinks without HP and then cools down.
// Port of client/Character.java decreaseBattleshipHp.
func (s *session) hurtBattleship(damage int32) {
	me := s.player
	if me.riding() != skillBattleship {
		return
	}
	me.gear.battleshipHP -= damage
	others := slices.DeleteFunc(me.Cooldowns, func(c Cooldown) bool { return c.SkillID == battleshipHPEntry })
	me.unsaved = true
	if me.gear.battleshipHP <= 0 {
		me.Cooldowns = others
		learned, _ := me.Char.Skills.Get(skillBattleship)
		effect, _ := s.srv.data.SkillEffect(skillBattleship, int32(learned.Level))
		s.addCooldown(skillBattleship, effect.Cooldown)
		s.cancelStat(buffMonsterRiding)
		return
	}
	s.announceBattleshipHP()
	me.Cooldowns = append(others, Cooldown{SkillID: battleshipHPEntry, Length: math.MaxInt64})
}

// ownBuffPacket is buffPacket, but for a riding buff, which names what is ridden.
func (s *session) ownBuffPacket(b *buff, ups []statup) *packet.Writer {
	if _, ok := b.value(buffMonsterRiding); ok {
		return giveRiding(s.player.gear.mountItem, b.source, ups, b.ends.Sub(s.srv.now()))
	}
	return buffPacket(b.source, b.ends.Sub(s.srv.now()), ups)
}

// giveRiding is the port of tools/PacketCreator.java giveRiding.
func giveRiding(vehicle, skill int32, ups []statup, length time.Duration) *packet.Writer {
	ups = slices.Clone(ups)
	if !slices.ContainsFunc(ups, func(u statup) bool { return u.stat == buffMonsterRiding }) {
		ups = append(ups, statup{buffMonsterRiding, 0})
	}
	w := packet.NewOpcodeWriter(opcodes.Send_GIVE_BUFF)
	writeMask(w, statsOf(ups))
	slices.SortStableFunc(ups, func(a, b statup) int { return cmp.Compare(readRank[a.stat.clientBit()], readRank[b.stat.clientBit()]) })
	for _, u := range ups {
		if u.stat.clientBit() < 82 {
			w.WriteShort(int(u.value))
			w.WriteInt(skill)
			w.WriteInt(int32(length.Milliseconds()))
		}
	}
	w.WriteByteInt(0)
	w.WriteByteInt(0)
	writeTwoState(w, vehicle, skill)
	w.WriteShort(0)
	w.WriteByteInt(0)
	return w
}

// showMonsterRiding is the port of tools/PacketCreator.java showMonsterRiding.
func showMonsterRiding(charID, vehicle, skill int32) *packet.Writer {
	w := ints(opcodes.Send_GIVE_FOREIGN_BUFF, charID)
	w.WriteLong(int64(buffMonsterRiding.value))
	w.WriteLong(0)
	w.WriteShort(0)
	w.WriteInt(vehicle)
	w.WriteInt(skill)
	w.WriteInt(0)
	w.WriteShort(0)
	w.WriteByteInt(0)
	return w
}

// tire makes the mount more tired, and takes its rider off one that is too tired.
// Port of client/Character.java runTirednessSchedule.
func (s *session) tire() {
	me := s.player
	mount := &me.Char.Mount
	mount.Tiredness++
	s.toMap(updateMount(me.Char.ID, *mount, false))
	if mount.Tiredness > 99 {
		mount.Tiredness = 99
		rider := monsterRider(int32(me.Char.Job))
		s.cancelBuffs(func(b *buff) bool { return b.source == rider })
		s.tell(chat.NoticeLightBlue, "Your mount grew tired! Treat it some revitalizer before riding it again!")
	}
}
