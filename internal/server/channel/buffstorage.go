package channel

import (
	"slices"
	"time"
)

// Buffs go along to another channel and to the cash shop and back: they are kept here while
// their owner is away, and put back without telling its client, which still has them.
// Port of net/server/PlayerBuffStorage.java, of client/Character.java getAllBuffs and
// silentGiveBuffs, and of server/StatEffect.java silentApplyBuff.

type keptBuff struct {
	source int32
	stats  []statup
	ends   time.Time
}

type buffKey struct {
	world int
	id    int32
}

// keepBuffs is called on the session's goroutine of one that leaves to come back.
func (srv *Server) keepBuffs(p *Player) {
	var kept []keptBuff
	for _, b := range p.buffs {
		kept = append(kept, keptBuff{b.source, slices.Clone(b.stats), b.ends})
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.keptBuffs == nil {
		srv.keptBuffs = map[buffKey][]keptBuff{}
	}
	srv.keptBuffs[buffKey{p.world, p.Char.ID}] = kept
}

// giveBackBuffs puts the kept buffs of one that enters the world in effect again, with the
// time that is left of them. It comes before the map is entered, so that a summon is there.
func (s *session) giveBackBuffs() {
	me := s.player
	key := buffKey{me.world, me.Char.ID}
	s.srv.mu.Lock()
	kept := s.srv.keptBuffs[key]
	delete(s.srv.keptBuffs, key)
	s.srv.mu.Unlock()
	for _, k := range kept {
		left := k.ends.Sub(s.srv.now())
		if left <= 0 {
			continue
		}
		b := &buff{source: k.source, stats: k.stats, ends: k.ends}
		me.buffs = append(me.buffs, b)
		s.expireIn(b, left)
		s.resumeBuff(b)
	}
}

// resumeBuff starts again what a buff does over time, and brings back its summon.
func (s *session) resumeBuff(b *buff) {
	s.tickBuff(b)
	if b.card = s.srv.cardOf(b.source); b.card != nil {
		b.inactive = !s.cardActive(b.card)
	}
	if _, ok := b.value(buffMonsterRiding); ok {
		s.resumeMount()
	}
	moves := summonMovement(b.source)
	if b.source <= 0 || moves == summonNone || moves == summonStationary {
		return
	}
	learned, _ := s.player.Char.Skills.Get(b.source)
	d, ok := s.srv.data.(spellData)
	if learned.Level <= 0 || !ok {
		return
	}
	sp, ok := d.Spell(b.source, int32(learned.Level))
	if !ok {
		return
	}
	me := s.player
	hp := sp.x
	if b.source == skillBeholder {
		hp++
	}
	me.misc.summons = append(me.misc.summons, &summon{skill: b.source, level: int32(learned.Level), hp: hp, moves: moves})
}
