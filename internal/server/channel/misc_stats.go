package channel

import (
	"fmt"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const maxStat = 32767 // MAX_AP in config.yaml

// handleAP spends one AP on what the player clicked.
// Port of net/server/channel/handlers/DistributeAPHandler.java, and of APAssignAction and
// addStat in client/processor/stat/AssignAPProcessor.java.
func (s *session) handleAP(p *packet.Reader) {
	p.ReadInt()
	c, ok := s.player.Char, false
	switch stat := p.ReadInt(); character.Stat(stat) {
	case character.StatStr:
		ok = s.assignStats(1, 0, 0, 0)
	case character.StatDex:
		ok = s.assignStats(0, 1, 0, 0)
	case character.StatInt:
		ok = s.assignStats(0, 0, 1, 0)
	case character.StatLuk:
		ok = s.assignStats(0, 0, 0, 1)
	case character.StatMaxHP:
		if ok = c.RemainingAP > 0 && c.MaxHP < maxPool; ok {
			s.growPools(s.hpPerAP(), 0)
		}
	case character.StatMaxMP:
		if ok = c.RemainingAP > 0 && c.MaxMP < maxPool; ok {
			s.growPools(0, s.mpPerAP())
		}
	default:
		s.send(chat.EnableActions())
		return
	}
	if !ok {
		s.tell(chat.NoticePinkText, "Couldn't execute AP assign operation.")
		s.send(chat.EnableActions())
	}
}

// assignStats spends AP on abilities, all of it or none.
// Port of assignStrDexIntLuk in client/AbstractCharacterObject.java.
func (s *session) assignStats(str, dex, int_, luk int32) bool {
	c := s.player.Char
	cost := int64(str) + int64(dex) + int64(int_) + int64(luk)
	if cost > int64(c.RemainingAP) {
		return false
	}
	for have, more := range map[*int32]int32{&c.Str: str, &c.Dex: dex, &c.Int: int_, &c.Luk: luk} {
		if next := int64(*have) + int64(more); next < 4 || next > maxStat {
			return false
		}
	}
	c.Str, c.Dex, c.Int, c.Luk, c.RemainingAP = c.Str+str, c.Dex+dex, c.Int+int_, c.Luk+luk, c.RemainingAP-int32(cost)
	s.srv.publish(s.player) // what it may wear depends on them
	s.send(statChanged(s.player, true, abilities(c)...))
	return true
}

func abilities(c *character.Character) []statValue {
	return []statValue{
		{character.StatStr, c.Str}, {character.StatDex, c.Dex}, {character.StatInt, c.Int}, {character.StatLuk, c.Luk},
		{character.StatAvailableAP, c.RemainingAP},
	}
}

// growPools spends an AP on the most HP or MP.
// Port of assignHP and assignMP in client/AbstractCharacterObject.java.
func (s *session) growPools(hp, mp int32) {
	c := s.player.Char
	c.MaxHP, c.MaxMP = min(c.MaxHP+hp, maxPool), min(c.MaxMP+mp, maxPool)
	c.RemainingAP--
	c.HPMPAPUsed++
	s.player.clampPools()
	s.send(statChanged(s.player, true, append(abilities(c),
		statValue{character.StatMaxHP, c.ClientMaxHP()}, statValue{character.StatMaxMP, c.ClientMaxMP()},
		statValue{character.StatHP, c.HP}, statValue{character.StatMP, c.MP})...))
}

// hpPerAP rolls how much an AP adds to the most HP.
// Port of calcHpChange in client/processor/stat/AssignAPProcessor.java, without AP resets.
func (s *session) hpPerAP() int32 {
	job := s.player.Char.Job
	switch {
	case job.IsA(character.Warrior):
		return s.skillEffect(1000001).Y + s.between(18, 22)
	case job.IsA(character.DawnWarrior1):
		return s.skillEffect(11000000).Y + s.between(18, 22)
	case job.IsA(character.Aran1):
		return s.between(26, 30)
	case job.IsA(character.Magician), job.IsA(character.BlazeWizard1):
		return s.between(5, 9)
	case job.IsA(character.Thief), job.IsA(character.NightWalker1), job.IsA(character.Bowman), job.IsA(character.WindArcher1):
		return s.between(14, 18)
	case job.IsA(character.Pirate):
		return s.skillEffect(5100000).Y + s.between(16, 20)
	case job.IsA(character.ThunderBreaker1):
		return s.skillEffect(15100000).Y + s.between(16, 20)
	}
	return s.between(8, 12)
}

// mpPerAP is hpPerAP for MP. Port of calcMpChange.
func (s *session) mpPerAP() int32 {
	c := s.player.Char
	job := c.Job
	switch {
	case job.IsA(character.Warrior), job.IsA(character.DawnWarrior1), job.IsA(character.Aran1):
		return s.between(2, 4) + c.Int/10
	case job.IsA(character.Magician):
		return s.skillEffect(2000001).Y + s.between(12, 16) + c.Int/20
	case job.IsA(character.BlazeWizard1):
		return s.skillEffect(12000000).Y + s.between(12, 16) + c.Int/20
	case job.IsA(character.Bowman), job.IsA(character.WindArcher1), job.IsA(character.Thief), job.IsA(character.NightWalker1):
		return s.between(6, 8) + c.Int/10
	case job.IsA(character.Pirate), job.IsA(character.ThunderBreaker1):
		return s.between(7, 9) + c.Int/10
	}
	return s.between(4, 6) + c.Int/10
}

// handleAutoAP spends AP the way the client's button works it out, which counts as
// USE_SERVER_AUTOASSIGNER is off in config.yaml.
// Port of APAutoAssignAction in client/processor/stat/AssignAPProcessor.java.
func (s *session) handleAutoAP(p *packet.Reader) {
	if s.player.Char.RemainingAP < 1 {
		s.send(chat.EnableActions())
		return
	}
	p.Skip(4)
	c, pairs := s.player.Char, int(p.ReadInt())
	if pairs < 0 || pairs > 4 || p.Available() < 8*pairs {
		s.autobanAlert(abPacketEdit, "Didn't send full packet for Auto Assign.")
		s.hangUp("a broken packet for spending AP")
		return
	}
	var str, dex, int_, luk int32
	total := int64(0)
	for range pairs {
		stat, n := p.ReadInt(), p.ReadInt()
		if total += int64(n); n < 0 || total > int64(c.RemainingAP) {
			s.send(chat.EnableActions())
			return
		}
		add := func(to *int32, have int32) { *to += min(n, max(maxStat-have-*to, 0)) }
		kind, _ := character.StatBy5ByteEncoding(stat)
		switch kind {
		case character.StatStr:
			add(&str, c.Str)
		case character.StatDex:
			add(&dex, c.Dex)
		case character.StatInt:
			add(&int_, c.Int)
		case character.StatLuk:
			add(&luk, c.Luk)
		}
	}
	s.assignStats(str, dex, int_, luk)
	s.send(chat.EnableActions())
}

// handleSP raises a skill by a level.
// Port of net/server/channel/handlers/DistributeSPHandler.java and
// client/processor/stat/AssignSPProcessor.java.
func (s *session) handleSP(p *packet.Reader) {
	p.ReadInt()
	c, id := s.player.Char, p.ReadInt()
	if slices.Contains(hiddenAranSkills, id) {
		s.send(chat.EnableActions())
		return
	}
	if !isPartyQuestSkillMap(s.player.Map.ID()) && isPartyQuestSkill(id) || !c.IsGM() && (isGMSkill(id) || !inJobTree(id, c.Job)) {
		s.autobanAlert(abPacketEdit, "tried to packet edit in distributing sp.")
		s.hangUp("SP for a skill it can't have", "skill", id)
		return
	}
	book := character.SkillJob(id).SkillBook()
	left := c.RemainingSP[book]
	base := id % 10000000
	free := base >= 1000 && base <= 1002 // a beginner's, which have points of their own
	if free {
		left = min(c.Level-1, 6)
		for i := range int32(3) {
			skill, _ := c.Skills.Get(c.Job.Type()*10000000 + 1000 + i)
			left -= int32(skill.Level)
		}
	}
	skill, known := c.Skills.Get(id)
	if !known {
		skill.Expiration = -1
	}
	limit := s.srv.data.SkillLevels(id)
	if character.IsFourthJobSkill(id) {
		limit = skill.MasterLevel
	}
	if left <= 0 || int32(skill.Level) >= limit {
		s.send(chat.EnableActions())
		return
	}
	if free {
		s.send(chat.EnableActions())
	} else {
		c.RemainingSP[book]--
		s.send(statChanged(s.player, true, statValue{character.StatAvailableSP, c.RemainingSP[book]}))
	}
	skill.Level++
	c.Skills.Change(id, skill)
	s.player.unsaved = true
	s.send(updateSkill(id, skill))
	switch id { // the client does not know of these
	case skillFullSwing:
		c.Skills.Change(hiddenAranSkills[0], skill)
		c.Skills.Change(hiddenAranSkills[1], skill)
	case skillOverSwing:
		c.Skills.Change(hiddenAranSkills[2], skill)
		c.Skills.Change(hiddenAranSkills[3], skill)
	}
}

const restInterval = 1500 * time.Millisecond

// handleRest gives a player HP and MP for standing still. The client says how much.
// Port of net/server/channel/handlers/HealOvertimeHandler.java.
func (s *session) handleRest(p *packet.Reader) {
	me, now := s.player, s.srv.now()
	p.Skip(8)
	if hp := int32(p.ReadShort()); hp != 0 {
		s.setTimestamp(stampHP, 28)
		if now.Sub(me.misc.healedHP) < restInterval {
			s.autobanPoint(abFastHPHealing, "Fast hp healing")
		}
		recovery := float32(1)
		if m := mapData(me.Map); m != nil {
			recovery = m.Recovery
		}
		if most := int32(77 * float64(recovery) * 1.5); hp < 0 || hp > most {
			s.log.Warn("healed too much", "character", me.Char.ID, "hp", hp, "most", most)
			if hp > most {
				s.autobanNow(abHighHPHealing, fmt.Sprintf("Healing: %d; Max is %d.", hp, most))
			}
			return
		}
		if me.Char.HP > 0 {
			s.changePool(character.StatHP, hp)
		}
		w := ints(opcodes.Send_SHOW_FOREIGN_EFFECT, me.Char.ID)
		w.WriteByteInt(0x0A)
		w.WriteByteInt(int(hp))
		s.showOthers(w)
		me.misc.healedHP = now
	}
	if mp := int32(p.ReadShort()); mp > 0 && mp < 1000 {
		s.setTimestamp(stampMP, 28)
		if now.Sub(me.misc.healedMP) < restInterval {
			s.autobanPoint(abFastMPHealing, "Fast mp healing")
			return
		}
		s.changePool(character.StatMP, mp)
		me.misc.healedMP = now
	}
}

// changePool adds to the HP or the MP alone.
// Port of addHP and addMP in client/AbstractCharacterObject.java.
func (s *session) changePool(stat character.Stat, n int32) {
	c := s.player.Char
	pool := &c.HP
	if stat == character.StatMP {
		pool = &c.MP
	}
	*pool = min(max(*pool+n, 0), maxPool)
	s.player.clampPools()
	s.player.publishPosition()
	s.send(statChanged(s.player, true, statValue{stat, *pool}))
}

// handleGachaExp turns the exp that was won into real exp: up to the next level, and
// through all of one more if there is enough.
// Port of net/server/channel/handlers/UseGachaExpHandler.java and of gainGachaExp in
// client/Character.java.
func (s *session) handleGachaExp() {
	c := s.player.Char
	if c.GachaExp <= 0 {
		s.autobanNow(abGachaExp, "Player tried to redeem GachaEXP, but had none to redeem.")
	}
	gain, left := int64(0), int64(c.GachaExp)
	if need := int64(character.ExpNeededForLevel(c.Level)); left+int64(c.Exp) >= need {
		gain = need - int64(c.Exp)
		left -= gain
		if next := int64(character.ExpNeededForLevel(c.Level + 1)); left >= next {
			gain, left = gain+next, left-next
		}
	} else {
		gain, left = left, 0
	}
	c.GachaExp = int32(left)
	s.npcTalk().gainExpSilently(int32(gain))
	s.send(statChanged(s.player, false, statValue{character.StatGachaExp, c.GachaExp}))
	s.send(chat.EnableActions())
}
