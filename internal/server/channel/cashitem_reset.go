package channel

import (
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// AP and SP resets (cash items 505xxxx).
// Port of the 505 of net/server/channel/handlers/UseCashItemHandler.java.

const itemAPReset = 5050000

// spReset moves a skill point, and reports whether the item is used up. Java uses it up
// even if nothing could be moved.
func (s *session) spReset(p *packet.Reader) bool {
	c, to := s.player.Char, p.ReadInt()
	// Port of canSPAssign in client/processor/stat/AssignSPProcessor.java.
	if slices.Contains(hiddenAranSkills, to) {
		return false
	}
	if !isPartyQuestSkillMap(s.player.Map.ID()) && isPartyQuestSkill(to) || !c.IsGM() && (isGMSkill(to) || !inJobTree(to, c.Job)) {
		s.hangUp("SP for a skill it can't have", "skill", to)
		return false
	}
	from := p.ReadInt()
	most := s.srv.data.SkillLevels(to)
	if most == 0 || s.srv.data.SkillLevels(from) == 0 { // Java fails on an unknown skill
		return false
	}
	gets, _ := c.Skills.Get(to)
	gives, _ := c.Skills.Get(from)
	if int32(gets.Level) >= most || gives.Level <= 0 {
		return true
	}
	gives.Level--
	gives.Expiration = -1
	s.changeSkill(from, gives)
	gets, _ = c.Skills.Get(to) // the same skill may give and get
	gets.Level++
	gets.Expiration = -1
	s.changeSkill(to, gets)
	if gives.Level == 0 {
		s.forgetInMacros(from)
	}
	return true
}

// forgetInMacros takes a skill that has no level left out of the macros.
func (s *session) forgetInMacros(skill int32) {
	c, updated := s.player.Char, false
	for i, m := range c.Macros {
		if m == nil || m.Skill1 != skill && m.Skill2 != skill && m.Skill3 != skill {
			continue
		}
		next := *m // a save may still read the old one
		for _, id := range []*int32{&next.Skill1, &next.Skill2, &next.Skill3} {
			if *id == skill {
				*id = 0
			}
		}
		c.Macros[i], updated = &next, true
	}
	if updated {
		s.player.unsaved = true
		s.send(macros(c.Macros))
	}
}

// apReset takes an ability point from somewhere and puts it elsewhere, and reports whether
// the item is used up.
// Port of APResetAction in client/processor/stat/AssignAPProcessor.java, with
// USE_ENFORCE_HPMP_SWAP and USE_FIXED_RATIO_HPMP_UPDATE off.
func (s *session) apReset(p *packet.Reader) bool {
	to, from := character.Stat(p.ReadInt()), character.Stat(p.ReadInt())
	c := s.player.Char
	refuse := func(why string) bool {
		s.tell(chat.NoticePinkText, why)
		return false
	}
	switch from {
	case character.StatStr, character.StatDex, character.StatInt, character.StatLuk:
		have, name := c.Str, "STR"
		var str, dex, int_, luk int32
		switch from {
		case character.StatStr:
			str = -1
		case character.StatDex:
			have, name, dex = c.Dex, "DEX", -1
		case character.StatInt:
			have, name, int_ = c.Int, "INT", -1
		default:
			have, name, luk = c.Luk, "LUK", -1
		}
		if have < 5 {
			return refuse("You don't have the minimum " + name + " required to swap.")
		}
		if !s.assignStats(str, dex, int_, luk) {
			return refuse("Couldn't execute AP reset operation.")
		}
	case character.StatMaxHP, character.StatMaxMP:
		if c.HPMPAPUsed < 1 {
			return refuse("You don't have enough HPMP stat points to spend on AP Reset.")
		}
		hp := from == character.StatMaxHP
		pool, most, least, name := &c.HP, &c.MaxHP, minHP(c.Job, c.Level), "HP"
		lose := takeHP(c.Job)
		if !hp {
			pool, most, least, name, lose = &c.MP, &c.MaxMP, minMP(c.Job, c.Level), "MP", takeMP(c.Job)
		}
		if *most-lose < least {
			return refuse("You don't have the minimum " + name + " pool required to swap.")
		}
		now := *pool
		if *most < maxPool {
			*most -= lose
			c.RemainingAP++
			c.HPMPAPUsed--
		}
		if hp {
			*pool = max(1, now-lose)
		} else {
			*pool = max(0, now-lose)
		}
		s.player.clampPools()
		s.player.publishPosition()
		s.send(statChanged(s.player, true, append(abilities(c),
			statValue{character.StatMaxHP, c.ClientMaxHP()}, statValue{character.StatMaxMP, c.ClientMaxMP()},
			statValue{character.StatHP, c.HP}, statValue{character.StatMP, c.MP})...))
	default:
		s.send(statChanged(s.player, true))
		return false
	}
	s.resetInto(to)
	return true
}

// resetInto puts the freed point where the player wants it. Java uses the item up even if
// this fails.
// Port of addStat in client/processor/stat/AssignAPProcessor.java.
func (s *session) resetInto(to character.Stat) {
	c, ok := s.player.Char, false
	switch to {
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
			s.growPools(resetHP(c.Job), 0)
		}
	case character.StatMaxMP:
		if ok = c.RemainingAP > 0 && c.MaxMP < maxPool; ok {
			s.growPools(0, resetMP(c.Job))
		}
	default:
		s.send(statChanged(s.player, true))
		return
	}
	if !ok {
		s.tell(chat.NoticePinkText, "Couldn't execute AP assign operation.")
	}
}

// byClass picks by the class of a job, in the order in which AssignAPProcessor.java asks.
// Aran is taken with the warriors.
func byClass(job character.Job, warrior, magician, thief, bowman, pirate, other int32) int32 {
	switch {
	case job.IsA(character.Warrior), job.IsA(character.DawnWarrior1), job.IsA(character.Aran1):
		return warrior
	case job.IsA(character.Magician), job.IsA(character.BlazeWizard1):
		return magician
	case job.IsA(character.Thief), job.IsA(character.NightWalker1):
		return thief
	case job.IsA(character.Bowman), job.IsA(character.WindArcher1):
		return bowman
	case job.IsA(character.Pirate), job.IsA(character.ThunderBreaker1):
		return pirate
	}
	return other
}

// What a reset gives: calcHpChange and calcMpChange with usedAPReset. takeHp and takeMp.
func resetHP(job character.Job) int32 { return byClass(job, 20, 6, 16, 16, 18, 8) }
func resetMP(job character.Job) int32 { return byClass(job, 2, 18, 10, 10, 14, 6) }
func takeHP(job character.Job) int32  { return byClass(job, 54, 10, 20, 20, 42, 12) }
func takeMP(job character.Job) int32  { return byClass(job, 4, 31, 12, 12, 16, 8) }

// jobPool is a smallest pool: so much a level, and so much more.
type jobPool struct{ perLevel, plus int32 }

// minHP is getMinHp of AssignAPProcessor.java.
func minHP(job character.Job, level int32) int32 {
	isA := func(jobs ...character.Job) bool { return slices.ContainsFunc(jobs, job.IsA) }
	is := func(jobs ...character.Job) bool { return slices.Contains(jobs, job) }
	var p jobPool
	switch {
	case is(character.Warrior, character.DawnWarrior1, character.Aran1) || isA(character.Page, character.Spearman):
		p = jobPool{24, 118}
	case isA(character.Fighter, character.DawnWarrior2, character.Aran2):
		p = jobPool{24, 418}
	case isA(character.Magician, character.BlazeWizard1):
		p = jobPool{10, 54}
	case is(character.Bowman, character.Thief, character.WindArcher1, character.NightWalker1):
		p = jobPool{20, 58}
	case isA(character.Hunter, character.Crossbowman, character.Assassin, character.Bandit, character.WindArcher2, character.NightWalker2):
		p = jobPool{20, 358}
	case is(character.Pirate, character.ThunderBreaker1):
		p = jobPool{22, 38}
	case isA(character.Brawler, character.Gunslinger, character.ThunderBreaker2):
		p = jobPool{22, 338}
	case is(character.Beginner, character.Noblesse):
		p = jobPool{12, 38}
	}
	return p.perLevel*level + p.plus
}

// minMP is getMinMp of AssignAPProcessor.java.
func minMP(job character.Job, level int32) int32 {
	isA := func(jobs ...character.Job) bool { return slices.ContainsFunc(jobs, job.IsA) }
	is := func(jobs ...character.Job) bool { return slices.Contains(jobs, job) }
	var p jobPool
	switch {
	case job == character.Warrior || isA(character.Fighter, character.DawnWarrior1, character.Aran1):
		p = jobPool{4, 55}
	case isA(character.Page, character.Spearman):
		p = jobPool{4, 155}
	case is(character.Magician, character.BlazeWizard1):
		p = jobPool{22, -1}
	case isA(character.FPWizard, character.ILWizard, character.Cleric, character.BlazeWizard2):
		p = jobPool{22, 449}
	case is(character.Bowman, character.Thief, character.WindArcher1, character.NightWalker1):
		p = jobPool{14, -15}
	case isA(character.Hunter, character.Crossbowman, character.Assassin, character.Bandit, character.WindArcher2, character.NightWalker2):
		p = jobPool{14, 135}
	case is(character.Pirate, character.ThunderBreaker1):
		p = jobPool{18, -55}
	case isA(character.Brawler, character.Gunslinger, character.ThunderBreaker2):
		p = jobPool{18, 95}
	case is(character.Beginner, character.Noblesse):
		p = jobPool{10, -5}
	}
	return p.perLevel*level + p.plus
}
