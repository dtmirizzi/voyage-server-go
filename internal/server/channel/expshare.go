package channel

import (
	"math"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Who gets the exp of a monster: alone, or shared in a party.
// Port of distributeExperience, distributePartyExperience, distributePlayerExperience,
// giveExpToCharacter and their helpers in server/life/Monster.java, with the settings of
// config.yaml.

const (
	// EXP_SPLIT_COMMON_MOD and EXP_SPLIT_MVP_MOD.
	expCommonShare = float32(0.8)
	expBestShare   = float32(0.2)

	// Who is this many levels from the monster, or from one who hurt it, shares its exp.
	expLevelInterval = 5 // EXP_SPLIT_LEVEL_INTERVAL
	expLeechInterval = 5 // EXP_SPLIT_LEECH_INTERVAL

	partyBonusExpRate = float32(1.0) // PARTY_BONUS_EXP_RATE

	// FAMILY_REP_PER_KILL and FAMILY_REP_PER_BOSS_KILL.
	familyRepPerKill     = 4
	familyRepPerBossKill = 20

	underleveledEvery = time.Minute
)

// participant is one who hurt a monster and is still on its map.
type participant struct {
	m      *member
	level  int32
	damage int64
}

// rewardsFor shares a monster's exp among those who hurt it and are still on its map, and
// their parties there. The part of those who left is lost. srv.mu must be held.
func (srv *Server) rewardsFor(f *field, m *mob, p *Player) (rewards []reward) {
	var solo []participant
	var parties [][]participant
	partyIndex := map[int32]int{}
	entries := 0 // parties and players without one; who is gone counts as one
	for _, h := range m.hurtBy {
		found := false
		srv.onField(f.key, func(o *member, v *view) {
			if o.id != h.character {
				return
			}
			found = true
			e := participant{o, v.level, h.damage}
			id := o.party.Load()
			if id <= 0 {
				solo = append(solo, e)
				entries++
				return
			}
			i, ok := partyIndex[id]
			if !ok {
				i = len(parties)
				partyIndex[id] = i
				parties = append(parties, nil)
				entries++
			}
			parties[i] = append(parties[i], e)
		})
		if !found {
			entries++
		}
	}

	total := int64(m.info.HP) + m.healed
	expPerDamage := float32(m.info.Exp) / float32(total)
	personal := map[int32]float32{}
	var ratios []float32
	for _, e := range solo {
		ratio := float32(e.damage) / float32(total)
		personal[e.m.id] = ratio
		ratios = append(ratios, ratio)
	}
	for _, party := range parties {
		sum := float32(0)
		for _, e := range party {
			ratio := float32(e.damage) / float32(total)
			personal[e.m.id] = ratio
			sum += ratio
		}
		ratios = append(ratios, sum)
	}
	threshold := expThreshold(ratios, entries)
	white := func(id int32) bool {
		ratio, ok := personal[id]
		return ok && float64(ratio) >= threshold
	}

	showdown := m.showdown()
	rep := familyRepPerKill
	if m.info.Boss {
		rep = familyRepPerBossKill
	}
	if m.info.HP <= 1 {
		rep = 0 // trash mobs do not count
	}
	// one gives a player its part: distributePlayerExperience.
	one := func(o *member, level int32, exp, bonus float32, totalLevel int32, best, sharers bool) {
		share := float32(expCommonShare*float32(level)) / float32(totalLevel)
		if best {
			share += expBestShare
		}
		share = float32(share * exp)
		r := reward{to: o, mob: m.id, exp: share, bonus: float32(bonus * share), sharers: sharers, showdown: showdown, white: white(o.id)}
		if o == p.member {
			r.killer = p
		}
		rewards = append(rewards, r)
		rewards = append(rewards, srv.familyRepReward(o, level, rep))
	}

	for _, e := range solo {
		one(e.m, e.level, float32(float32(e.damage)*expPerDamage), 0, e.level, true, false)
	}
	for _, party := range parties {
		low, high := []int32{m.info.Level - expLevelInterval}, []int32{m.info.Level + expLevelInterval}
		best, most, damage := (*member)(nil), int64(0), int64(0)
		for _, e := range party {
			damage += e.damage
			if most < e.damage {
				most, best = e.damage, e.m
			}
			low, high = append(low, e.level-expLeechInterval), append(high, e.level+expLeechInterval)
		}
		inInterval := func(level int32) bool {
			for i := range low {
				if level >= low[i] && level <= high[i] {
					return true
				}
			}
			return false
		}

		id, first := party[0].m.party.Load(), party[0].m.now.Load()
		var sharing []participant
		totalLevel := int32(0)
		srv.onField(fieldKey{f.key.world, f.key.channel, first.mapID, first.instance}, func(o *member, v *view) {
			if o.party.Load() != id {
				return
			}
			// USE_ENFORCE_MOB_LEVEL_RANGE
			if !inInterval(v.level) {
				rewards = append(rewards, underleveledReward(o, p, m.id, m.info.Level))
				return
			}
			totalLevel += v.level
			sharing = append(sharing, participant{m: o, level: v.level})
		})

		exp := float32(float32(damage) * expPerDamage)
		sharers := len(sharing) > 1
		bonus := float32(0)
		if sharers {
			bonus = float32(0.05) * float32(len(sharing))
		}
		for _, e := range sharing {
			one(e.m, e.level, exp, bonus, totalLevel, e.m == best, sharers)
			rewards = append(rewards, srv.familyRepReward(e.m, e.level, rep)) // Java gives it twice
		}
	}
	return slices.DeleteFunc(rewards, func(r reward) bool { return r.to == nil && r.after == nil })
}

// showdown returns what Showdown adds to the monster's exp and drops, in percent.
func (m *mob) showdown() int32 {
	st, _ := m.status(statusShowdown)
	return st.x
}

// expThreshold is calcExperienceStandDevThreshold: who did at least so much sees its exp
// in white.
func expThreshold(ratios []float32, entries int) float64 {
	average, spread := float32(0), float32(0)
	for _, r := range ratios {
		average += r
	}
	average /= float32(entries)
	for _, r := range ratios {
		spread = float32(float64(spread) + math.Pow(float64(r-average), 2))
	}
	spread /= float32(len(ratios))
	return float64(average) + math.Sqrt(float64(spread))
}

// underleveledReward tells a party member that it is too far from the monster's level to
// get any of its exp. Port of client/Character.java showUnderleveledInfo.
func underleveledReward(o *member, p *Player, mobID, level int32) reward {
	warn := func(s *session) {
		me := s.player
		now := s.srv.now()
		if !me.nextWarning.Before(now) {
			return
		}
		me.nextWarning = now.Add(underleveledEvery)
		name := "MISSINGNO"
		if game := s.npcTalk().game(); game != nil {
			name = game.mobName(mobID)
		}
		s.showHint("You have gained #rno experience#k from defeating #e#b"+name+"#k#n (lv. #b"+
			decimal(level)+"#k)! Take note you must have around the same level as the mob to start earning EXP from it.", 0)
	}
	return reward{after: func() {
		if o == p.member {
			warn(p.session)
			return
		}
		o.session.post(func(pl *Player) { warn(pl.session) })
	}}
}

// showHint shows a hint over the player's head. Port of client/Client.java announceHint and
// tools/PacketCreator.java sendHint.
func (s *session) showHint(hint string, width int) {
	if width < 1 {
		width = max(len(hint)*10, 40)
	}
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_HINT)
	w.WriteMapleString(hint)
	w.WriteShort(width)
	w.WriteShort(10)
	w.WriteByteInt(1)
	s.send(w)
	s.enableActions()
}

// gainFromMob gives a player its share: giveExpToCharacter.
func (s *session) gainFromMob(r reward) {
	if s.player.Char.HP <= 0 {
		return
	}
	status := func(v float32) float32 {
		if x, ok := s.player.buffValue(buffHolySymbol); ok {
			// USE_FULL_HOLY_SYMBOL is off: alone it gives a fifth.
			over := float64(500)
			if r.sharers {
				over = 100
			}
			v = float32(float64(v) * (1 + float64(x)/over))
		}
		return v
	}
	multiplier := status(1)
	if r.showdown != 0 {
		multiplier = float32(float64(multiplier) * (1 + float64(r.showdown)/100))
	}
	rate := float32(s.ch.World().Rates().Exp)
	personal := float32(float32(r.exp*multiplier) * rate)
	if x, ok := s.player.buffValue(buffExpIncrease); ok {
		personal += float32(x)
	}
	party := float32(float32(float32(r.bonus*multiplier)*rate) * partyBonusExpRate)
	s.npcTalk().gainExpParty(roundExp(personal), roundExp(party), false, r.white)
	s.countForQuests(r.mob)
}

// roundExp is Monster.java expValueToInteger.
func roundExp(exp float32) int32 {
	return int32(max(min(math.Floor(float64(exp)+0.5), math.MaxInt32), math.MinInt32))
}
