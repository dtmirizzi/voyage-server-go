package channel

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Players hurting monsters, and what they get for killing them.
//
// Not ported yet: parties, events, families, monsters that give a buff or belong to
// Zakum or Horntail, and equipment that gains exp, which config.yaml has off for all but a
// few pieces.

const (
	// The shares of a kill's exp: EXP_SPLIT_COMMON_MOD and EXP_SPLIT_MVP_MOD in config.yaml.
	expCommonShare = float32(0.8)
	expBestShare   = float32(0.2)

	bossBarHold = 5 * time.Second // how long one boss keeps the bar from others
)

// hurt is how much a player has hurt a monster.
type hurt struct {
	character int32
	damage    int64
}

// reward is what a player gets for a dead monster.
type reward struct {
	to       *member
	killer   *Player // the player itself if it is the one whose attack it was, or else nil
	mob, exp int32
	share    float32 // of exp, before the player's level is looked at
	white    bool    // the exp is shown in white: it did a good part of the work
	loot     *loot   // what the monster drops, instead of all that but killer
	after    func()  // what its event hears, instead of all of that
}

// hitMobs hurts the monsters of an attack that are on the map, and returns what those who
// died are worth. Before each one is hurt, hit is told its most HP and the damage so far.
// Port of the loop in applyAttack of
// net/server/channel/handlers/AbstractDealDamageHandler.java.
func (srv *Server) hitMobs(p *Player, a *attack, hit func(mobMaxHP int32, total int64)) (rewards []reward) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f := srv.fields[p.field()]
	if f == nil {
		return nil
	}
	total := int64(0)
	for _, t := range a.targets {
		m := f.mob(t.oid)
		if m == nil {
			continue // someone else was faster
		}
		if a.skill == skillShadowMeso {
			srv.debuff(f, m, a.skill)
		}
		damage := dojoDamage(a.skill, m, immune(m, a.kind, t))
		total += int64(damage)
		srv.provoke(f, m, p.member, damage)
		hit(m.info.HP, total)
		srv.affect(f, m, p, a.strike, damage)
		rewards = append(rewards, srv.hurtMob(f, m, p, damage, t.delay)...)
		rewards = append(rewards, srv.reflected(m, p, a.kind)...)
	}
	return rewards
}

// hurtMob takes HP from a monster and kills it if none is left.
// Port of server/maps/MapleMap.java damageMonster, and of applyDamage and
// broadcastMobHpBar in server/life/Monster.java.
func (srv *Server) hurtMob(f *field, m *mob, p *Player, damage int32, delay int16) []reward {
	if damage <= 0 || m.hp <= 0 || f.shielded(m) {
		return nil
	}
	damage = min(damage, m.hp)
	if !m.hpHeld {
		m.hp -= damage
	}
	m.addHurt(p.Char.ID, int64(damage))
	if m.fight != nil {
		m.fight.partDamaged(m, p, damage)
	}
	srv.horntailHurt(f, m, p, damage)
	switch {
	case m.hasBossBar():
		p.member.boss, p.member.bossAt = m, srv.now()
		srv.showBossHP(f, m)
	case !m.info.Boss:
		p.send(mobHP(m.oid, max(1, int(float32(m.hp)*100/float32(m.info.HP)))))
	}
	switch {
	case m.info.SelfDestructs && m.hp <= m.info.SelfDestructHP:
		return srv.killMobBy(f, m, p, m.info.SelfDestructPlays, delay)
	case m.hp <= 0:
		return srv.killMobBy(f, m, p, 1, delay)
	}
	return nil
}

func (m *mob) addHurt(character int32, damage int64) {
	for i := range m.hurtBy {
		if m.hurtBy[i].character == character {
			m.hurtBy[i].damage += damage
			return
		}
	}
	m.hurtBy = append(m.hurtBy, hurt{character, damage})
}

// killMobBy takes a monster off the map that a player has killed. Unlike Java, which gives
// the exp first, it leaves the rewards to the caller: a player may only be changed by its own
// session, and without the lock. delay is until what it drops falls, see drops.go.
// Port of server/maps/MapleMap.java killMonster.
func (srv *Server) killMobBy(f *field, m *mob, p *Player, animation int, delay int16) []reward {
	m.hp = -1 // what the bar of a dead boss shows
	f.take(m, srv.now())
	srv.showBossHP(f, m)
	srv.onField(f.key, func(o *member, _ *view) {
		if o.boss == m {
			endBossBar(o)
		}
	})
	rewards := srv.rewardsFor(f, m, p)
	if cp := m.info.CP; cp > 0 && isCPQMap(f.key.mapID) {
		rewards = append(rewards, reward{after: func() { p.session.gainCP(cp) }})
	}
	if hear := srv.eventMonsterGone(f, m, p); hear != nil {
		rewards = append(rewards, reward{after: hear})
	}
	srv.reviveLater(f, m, p)
	m.release()
	w := killMob(m.oid, animation)
	srv.onField(f.key, func(o *member, _ *view) { o.send(w) })
	srv.armKilled(f, m)
	if f.noDrops || m.noDrops {
		return rewards
	}
	return append(rewards, reward{killer: p, loot: srv.lootOf(f, m, p, delay)})
}

// rewardsFor shares a monster's exp among those who hurt it and are still on its map, each
// for its part of the damage. The part of those who left is lost.
// Port of server/life/Monster.java distributeExperience, isWhiteExpGain and
// calcExperienceStandDevThreshold for players without a party.
func (srv *Server) rewardsFor(f *field, m *mob, p *Player) (rewards []reward) {
	expPerDamage := float32(m.info.Exp) / float32(int64(m.info.HP)+m.healed)
	var ratios []float32
	for _, h := range m.hurtBy {
		srv.onField(f.key, func(o *member, _ *view) {
			if o.id != h.character {
				return
			}
			r := reward{to: o, mob: m.id, exp: m.info.Exp, share: float32(h.damage) * expPerDamage}
			if o == p.member {
				r.killer = p
			}
			rewards = append(rewards, r)
			ratios = append(ratios, float32(h.damage)/float32(int64(m.info.HP)+m.healed))
		})
	}
	average, spread := float32(0), float32(0)
	for _, r := range ratios {
		average += r
	}
	average /= float32(len(m.hurtBy))
	for _, r := range ratios {
		spread = float32(float64(spread) + math.Pow(float64(r-average), 2))
	}
	threshold := float64(average) + math.Sqrt(float64(spread/float32(len(ratios))))
	for i, r := range ratios {
		rewards[i].white = float64(r) >= threshold
	}
	return rewards
}

// give gives a player its reward, in its own time if it is not the one that is calling.
// srv.mu must not be held.
func (r reward) give() {
	if r.after != nil {
		r.after()
		return
	}
	if r.loot != nil {
		r.loot.drop(r.killer)
		return
	}
	if r.killer != nil {
		r.killer.session.gainFromMob(r)
		return
	}
	r.to.session.post(func(p *Player) { p.session.gainFromMob(r) })
}

// gainFromMob is the port of distributePlayerExperience and giveExpToCharacter in
// server/life/Monster.java.
func (s *session) gainFromMob(r reward) {
	c := s.player.Char
	defer s.familyKillRep(r.mob) // after the EXP, dead or alive
	if c.HP <= 0 {
		return
	}
	level := float32(c.Level)
	exp := expCommonShare * level / level // not always 0.8, as Java rounds too
	exp += expBestShare
	exp *= r.share
	exp *= float32(s.ch.World().Rates().Exp)
	s.npcTalk().gainExpShown(int32(min(math.Floor(float64(exp)+0.5), math.MaxInt32)), false, r.white)
	s.countForQuests(r.mob)
}

// questMobs are monsters that count for quests as another one too, which is not in the game.
// Port of constants/id/MobId.java.
var questMobs = map[int32]int32{
	1110100: 9101000, 1110130: 9101000, // green mushrooms
	2230101: 9101001, 2230131: 9101001, // zombie mushrooms
	1140100: 9101002, 1140130: 9101002, // ghost stumps
}

// countForQuests counts a dead monster for the quests that want it.
// Port of client/Character.java raiseQuestMobCount and client/QuestStatus.java progress.
func (s *session) countForQuests(mobID int32) {
	t := s.npcTalk()
	if t.game() == nil {
		return
	}
	if other, ok := questMobs[mobID]; ok {
		s.countForQuests(other)
	}
	for _, q := range s.player.Quests {
		def := t.game().book.def(q.ID)
		killed, err := strconv.Atoi(t.progress(q.ID, mobID))
		if err != nil || q.Status == questCompleted || killed >= def.mobCounts[mobID] || t.canComplete(def, 0) {
			continue
		}
		q.SetProgress(mobID, fmt.Sprintf("%03d", killed+1))
		s.player.unsaved = true
		t.announceQuest(q)
	}
}

// reviveLater has the monsters come that take a dead one's place, once it has died. They go
// to who controlled it. Port of server/life/Monster.java killBy.
func (srv *Server) reviveLater(f *field, dead *mob, killer *Player) {
	if len(dead.info.Revives) == 0 {
		return
	}
	controller, angry := dead.controller, dead.angry
	// A monster of the hour is announced. Port of the timeMob part of killBy.
	if m := f.land; m != nil && m.TimeMob != nil && slices.Contains(dead.info.Revives, int32(m.TimeMob.ID)) {
		notice := chat.ServerNotice(chat.NoticeLightBlue, m.TimeMob.Message)
		srv.onField(f.key, func(o *member, _ *view) { o.send(notice) })
	}
	time.AfterFunc(dead.info.DeathTime, func() {
		for _, id := range dead.info.Revives {
			info, ok := srv.data.Mob(id)
			if !ok {
				srv.log.Error("no such monster", "map", f.key.mapID, "monster", id)
				continue
			}
			m := &mob{id: id, info: info, at: dead.at}
			m.noDrops = dead.noDrops
			m.at.Stance = mobStance
			var hear func()
			srv.mu.Lock()
			if f.add(m) {
				hear = srv.eventHears(f, m, (*script.Manager).ReviveMonster)
				srv.showNewMob(f, m)
				srv.onField(f.key, func(o *member, _ *view) {
					if o == controller {
						m.control(o, angry)
					}
				})
			}
			srv.mu.Unlock()
			if hear != nil {
				hear()
			}
			srv.horntailRevived(f, m, killer)
		}
	})
}

// hasBossBar is the port of server/life/Monster.java hasBossHPBar.
func (m *mob) hasBossBar() bool { return !m.barHidden && m.info.Boss && m.info.TagColor > 0 }

// showBossHP shows a boss's HP to everyone on the map, except those who saw another boss's a
// moment ago. The scrolling message at the top, which is in the way, is hidden.
// Port of server/maps/MapleMap.java broadcastBossHpMessage and client/Client.java
// announceBossHpBar.
func (srv *Server) showBossHP(f *field, m *mob) {
	if !m.hasBossBar() {
		return
	}
	now, w := srv.now(), bossHP(m)
	srv.onField(f.key, func(o *member, _ *view) {
		if o.boss != m && now.Sub(o.bossAt) < bossBarHold {
			return
		}
		o.boss, o.bossAt = m, now
		hideServerMessage(o)
		o.send(w)
	})
}

// mobHP shows whoever hit a monster how much it has left, in percent.
// Port of tools/PacketCreator.java showMonsterHP.
func mobHP(oid int32, percent int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_MONSTER_HP)
	w.WriteInt(oid)
	w.WriteByteInt(percent)
	return w
}

// Port of tools/PacketCreator.java showBossHP.
func bossHP(m *mob) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FIELD_EFFECT)
	w.WriteByteInt(5)
	w.WriteInt(m.id)
	w.WriteInt(m.hp)
	w.WriteInt(m.info.HP)
	w.WriteBytes([]byte{m.info.TagColor, m.info.TagBackground})
	return w
}
