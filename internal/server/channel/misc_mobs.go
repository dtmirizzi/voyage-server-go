package channel

import (
	"fmt"
	"math"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// onMob calls f with a monster of the player's map, if it is there, holding srv.mu.
func (s *session) onMob(oid int32, f func(*field, *mob)) {
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	if fl := s.srv.fields[s.player.field()]; fl != nil {
		if m := fl.mob(oid); m != nil {
			f(fl, m)
		}
	}
}

// handleAutoAggro is for a monster that attacks whoever comes near.
// Port of net/server/channel/handlers/AutoAggroHandler.java, and of aggroAutoAggroUpdate in
// server/life/Monster.java. USE_AUTOAGGRO_NEARBY is off in config.yaml.
func (s *session) handleAutoAggro(p *packet.Reader) {
	me := s.player
	if me.chat.hidden {
		return
	}
	s.onMob(p.ReadInt(), func(_ *field, m *mob) {
		switch m.controller {
		case nil:
			m.control(me.member, true)
		case me.member:
			m.angry = true
			s.send(controlMob(m))
		}
	})
}

// The monsters that explode. Port of constants/id/MobId.java.
const (
	highDarkstar = 8500003
	lowDarkstar  = 8500004
)

// Port of net/server/channel/handlers/MonsterBombHandler.java.
func (s *session) handleMobBomb(p *packet.Reader) {
	if s.player.Char.HP <= 0 {
		return
	}
	s.onMob(p.ReadInt(), func(f *field, m *mob) {
		if m.id != highDarkstar && m.id != lowDarkstar {
			return
		}
		w := killMob(m.oid, 4)
		s.srv.onField(f.key, func(o *member, _ *view) { o.send(w) })
		f.take(m, s.srv.now())
		m.release()
	})
}

// handleBanish has a monster send the player away. Like Java it goes to a portal of the
// map that it is on, and not of the one that the monster's data names.
// Port of net/server/channel/handlers/MobBanishPlayerHandler.java and of changeMapBanish in
// client/Character.java.
func (s *session) handleBanish(p *packet.Reader) error {
	id := p.ReadInt()
	var ban *Banish
	s.srv.mu.Lock()
	if f := s.srv.fields[s.player.field()]; f != nil {
		for _, m := range f.mobs {
			if m.id == id {
				ban = m.info.Banish
				break
			}
		}
	}
	s.srv.mu.Unlock()
	if ban == nil {
		return nil
	}
	return s.banish(ban)
}

// banish sends the player where a monster's data says.
// Port of client/Character.java changeMapBanish.
func (s *session) banish(ban *Banish) error {
	if ban.Msg != "" {
		s.tell(chat.NoticePinkText, ban.Msg)
	}
	return s.changeMap(s.player.Map.ID(), func(m *gamemap.Map) *gamemap.Portal {
		if portal := m.PortalByName(ban.Portal); portal != nil {
			return portal
		}
		return randomSpawnPoint(m)
	})
}

// handleMobHitsMob is for a hypnotized monster, which hits others for the player.
// Port of net/server/channel/handlers/MobDamageMobHandler.java, without statuses.
func (s *session) handleMobHitsMob(p *packet.Reader) {
	from := p.ReadInt()
	p.Skip(4)
	to, magic, damage := p.ReadInt(), p.ReadSignedByte() == 0, p.ReadInt()
	var rewards []reward
	s.onMob(from, func(f *field, attacker *mob) {
		m := f.mob(to)
		if m == nil {
			return
		}
		if most := mostMobDamage(&attacker.info, &m.info, magic); damage > most {
			s.log.Warn("too much damage by a monster", "character", s.player.Char.ID, "monster", attacker.id, "to", m.id,
				"damage", damage, "most", most)
			s.autobanAlert(abDamageHack, "Possible packet editing hypnotize damage exploit.")
			damage = most
		}
		rewards = s.srv.hurtMob(f, m, s.player, damage, 0)
		w := damageMob(to, 0, damage, 0, 0)
		s.srv.othersOnMap(s.player, func(o *member, _ *view) { o.send(w) })
	})
	for _, r := range rewards {
		r.give()
	}
}

// Port of calcMaxDamage in net/server/channel/handlers/MobDamageMobHandler.java.
func mostMobDamage(by, to *MobInfo, magic bool) int32 {
	attack, defense, base := float64(by.PADamage), float64(to.PDDamage), 17.0
	if magic {
		attack, defense, base = float64(by.MADamage), float64(to.MDDamage), 12
	}
	d := (attack*(1.15+0.025*float64(by.Level)) - 0.75*defense) * (math.Log(math.Abs(defense-attack)) / math.Log(base))
	switch { // as Java converts them
	case math.IsNaN(d):
		return 0
	case d >= math.MaxInt32:
		return math.MaxInt32
	case d <= math.MinInt32:
		return math.MinInt32
	}
	return int32(d)
}

// friendlyDeaths is what is said when a monster that players protect dies.
// Port of net/server/channel/handlers/MobDamageMobFriendlyHandler.java.
var friendlyDeaths = map[int32]string{
	9300102: "The Watch Hog has been injured by the aliens. Better luck next time...",
	9300061: "The Moon Bunny went home because he was sick.",
	9300093: "Tylus has fallen by the overwhelming forces of the ambush.",
	9300137: "Juliet has fainted in the middle of the combat.",
	9300138: "Romeo has fainted in the middle of the combat.",
	9400322: snowmanDeath, 9400327: snowmanDeath, 9400332: snowmanDeath,
	9300162: "Delli vanished after the ambush, sheets still laying on the ground...",
}

const snowmanDeath = "The Snowman has melted on the heat of the battle."

// handleMobHitsFriend is for a monster that hits one that players protect.
// Port of net/server/channel/handlers/MobDamageMobFriendlyHandler.java.
func (s *session) handleMobHitsFriend(p *packet.Reader) {
	attacker := p.ReadInt()
	p.Skip(4)
	to := p.ReadInt()
	var rewards []reward
	s.onMob(to, func(f *field, m *mob) {
		if f.mob(attacker) == nil {
			return
		}
		defer s.send(chat.EnableActions())
		damage := s.random((m.info.HP/13+m.info.PADamage*10)*2+500) / 10
		everyone := func(w *packet.Writer) { s.srv.onField(f.key, func(o *member, _ *view) { o.send(w) }) }
		left := max(m.hp-damage, 0)
		if left < 1 {
			if text := friendlyDeaths[m.id]; text != "" {
				everyone(chat.ServerNotice(chat.NoticeLightBlue, text))
			}
			// it drops nothing
			rewards = slices.DeleteFunc(s.srv.killMobBy(f, m, s.player, 1, 0), func(r reward) bool { return r.loot != nil })
		} else {
			m.hp = left
			if m.dropEvery > 0 { // Monster.java restartItemDrop
				m.nextDrop = s.srv.now().Add(m.dropEvery)
			}
			if hear := s.srv.eventHears(f, m, (*script.Manager).FriendlyDamaged); hear != nil {
				rewards = append(rewards, reward{after: hear})
			}
		}
		everyone(damageMob(to, 1, damage, left, m.info.HP))
	})
	for _, r := range rewards {
		r.give()
	}
}

// Port of tools/PacketCreator.java damageMonster and MobDamageMobFriendly.
func damageMob(oid int32, kind int, damage, hp, maxHP int32) *packet.Writer {
	w := ints(opcodes.Send_DAMAGE_MONSTER, oid)
	w.WriteByteInt(kind)
	w.WriteInt(damage)
	w.WriteInt(hp)
	w.WriteInt(maxHP)
	return w
}

// summonMobs puts monsters on the ground below the player.
// Port of server/maps/MapleMap.java spawnMonsterOnGroundBelow.
func (s *session) summonMobs(id int32, n int) error {
	return s.summonChanged(id, n, nil)
}

// summonChanged is summonMobs, with a change to what each of them is.
func (s *session) summonChanged(id int32, n int, change func(*MobInfo)) error {
	me := s.player
	info, ok := s.srv.data.Mob(id)
	if !ok {
		return fmt.Errorf("channel: no monster %d to summon", id)
	}
	if change != nil {
		change(&info)
	}
	at := standing(me.Position, 0)
	if m := mapData(me.Map); m != nil {
		if below, ok := m.CalcPointBelow(data.Point{X: int(me.Position.X), Y: int(me.Position.Y) - 1}); ok {
			at.X, at.Y = int32(below.X), int32(below.Y)-1
		}
	}
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	f := s.srv.fields[me.field()]
	if f == nil {
		return nil
	}
	for range n {
		m := &mob{id: id, info: info, at: at}
		if !f.add(m) {
			return nil // the map is full
		}
		s.srv.showNewMob(f, m)
	}
	return nil
}
