package channel

import (
	"math"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Damage source values sent by the client in Recv_TAKE_DAMAGE (0x30).
// Ported from net/server/channel/handlers/TakeDamageHandler.java.
const (
	damageFromMobTouch int8 = -1 // body contact with a monster
	damageFromMapMin   int8 = -2 // -2, -3, -4 are map/obstacle/environment damage (no mob fields)
)

// handleTakeDamage handles Recv_TAKE_DAMAGE (0x30): mob touch damage, mob
// attack damage, and map/obstacle damage, updating HP/MP, broadcasting
// Send_DAMAGE_PLAYER to other players on the map, and running the death path
// when HP reaches 0.
//
// In v83 the client computes touch/attack damage locally and reports it to the
// server; the server validates the attacking monster on the player's current
// map, applies HP/MP changes, and syncs STAT_CHANGED back to the client.
// When HP drops to 0, the client shows the tombstone/revive dialog upon
// receiving STAT_CHANGED(HP=0) and sends Recv_CHANGE_MAP, which
// changemap.go:respawn handles (warp to ReturnMap + restore HP to 50).
//
// Power Guard, Combo Barrier, Achilles, High Defense, Meso Guard and Magic Guard are applied,
// see buffcombat.go, and so is what a monster's attack does besides damage (diseases, MP
// burn, deadly attacks). Body Pressure and Mana Reflection are in buffstatus.go, and the
// battleship's HP in mounts.go.
//
// Port of net/server/channel/handlers/TakeDamageHandler.java:handlePacket.
func (s *session) handleTakeDamage(p *packet.Reader) error {
	me := s.player
	_ = p.ReadInt() // client timestamp
	damageFrom := p.ReadSignedByte()
	element := p.ReadSignedByte()
	damage := p.ReadInt()

	var (
		monsterID int32
		oid       int32
		direction int8
		fake      int32
		spared    bool
		mpAttack  int32
	)

	if damageFrom > damageFromMapMin {
		// Monster blow (touch -1, or attack index >= 0): validate living mob on current field.
		monsterID = p.ReadInt()
		oid = p.ReadInt()

		var (
			found     bool
			mobAttack bool
		)
		s.srv.mu.Lock()
		if f := s.srv.fields[me.field()]; f != nil {
			if m := f.mob(oid); m != nil && m.id == monsterID {
				found = true
				if damageFrom >= 0 {
					mobAttack = true
					if idx := int(damageFrom); idx < len(m.info.AttackMP) && m.info.AttackMP[idx] > 0 {
						m.mp = max(0, m.mp-m.info.AttackMP[idx])
					}
				}
			}
		}
		s.srv.mu.Unlock()

		if !found {
			// Stale mob from a previous map or already dead: ignore (TakeDamageHandler.java:81-137).
			return nil
		}

		direction = p.ReadSignedByte()

		if mobAttack {
			mpAttack, spared = s.mobHits(oid, int(damageFrom), damage)
			s.manaReflection(oid, damage)
		}
		if damage > 0 {
			s.knockOutItems(oid) // after the blow has done its work
		}
	} else {
		// Map/obstacle/environment damage (-2, -3, -4): no monster fields follow.
		s.log.Debug("map/obstacle damage disease hooks not yet ported",
			"character", me.Char.ID, "from", damageFrom, "damage", damage)
	}

	if damage == -1 {
		// Shadow Shifter fake dodge skill ID (TakeDamageHandler.java:181-183).
		fake = 4020002 + (int32(me.Char.Job)/10-40)*100000
	}

	if spared { // in the dojo there are no potions
		damage, mpAttack = 0, 0
	}

	if damage > 0 && !me.chat.hidden {
		if element != 0 {
			s.log.Debug("elemental damage resistance hooks not yet ported",
				"character", me.Char.ID, "element", element, "damage", damage)
		}
		if damageFrom > damageFromMapMin {
			damage = s.reduceFromMob(damageFrom, oid, damage)
		}
		if damageFrom == damageFromMobTouch {
			s.bodyPressure(oid)
		}
		damage = s.reducePassive(damageFrom, damage)
		hp, mp := damage, mpAttack
		if guarded, ok := s.mesoGuard(damage); ok {
			damage, hp = guarded, guarded
		} else {
			if _, guarded := me.buffValue(buffMagicGuard); !guarded || mpAttack != 0 {
				s.hurtBattleship(damage)
			}
			if mpAttack == 0 {
				hp, mp = me.guard(damage) // Magic Guard
			}
		}
		s.applyDamageHPMP(-hp, -mp)
	}

	// Broadcast DAMAGE_PLAYER to other players on the map (repeatToSource = false).
	// Port of TakeDamageHandler.java:279-283.
	w := damagePlayer(damageFrom, monsterID, me.Char.ID, damage, fake, direction)
	s.srv.mu.Lock()
	if !me.chat.hidden {
		s.srv.othersOnMap(me, func(o *member, _ *view) { o.send(w) })
	} else {
		s.srv.othersOnMap(me, func(o *member, _ *view) {
			if o.gmLevel.Load() > 1 {
				o.send(w)
			}
		})
	}
	s.srv.mu.Unlock()
	s.gainDojoEnergy(s.srv.cfg.game().DojoEnergyHurt)
	return nil
}

// clampPoolValue reproduces AbstractCharacterObject.calcStatPoolNode + setHp/setMp:
// clamps v to [-32767, 32767] first, then to [0, limit].
func clampPoolValue(v, limit int32) int32 {
	v = min(max(v, -math.MaxInt16), math.MaxInt16)
	return min(max(v, 0), limit)
}

// applyDamageHPMP applies an HP/MP delta, sends STAT_CHANGED(enableActions=true,
// HP, MP), and invokes onPlayerDead when HP transitions from > 0 to 0.
// Port of client/AbstractCharacterObject.java:addMPHP, changeStatPool, setHp, setMp
// and client/Character.java:hpChangeAction.
func (s *session) applyDamageHPMP(hpDelta, mpDelta int32) {
	me := s.player
	c := me.Char
	maxHP, maxMP := me.maxPools()

	oldHP := c.HP
	c.HP = clampPoolValue(c.HP+hpDelta, maxHP)
	c.MP = clampPoolValue(c.MP+mpDelta, maxMP)

	s.send(statChanged(me, true,
		statValue{character.StatHP, c.HP},
		statValue{character.StatMP, c.MP},
	))

	if c.HP <= 0 && oldHP > c.HP {
		s.onPlayerDead()
	}
}

// onPlayerDead executes the server-side death rules when HP reaches 0:
// marks the player's published view as dead, applies EXP loss (unless Beginner,
// Safety Charm, or FieldLimitNoExpDecrease), ends the buffs, and
// sends EnableActions. The client displays the tombstone/revive modal and sends
// Recv_CHANGE_MAP to trigger changemap.go:respawn (warp to ReturnMap + HP=50).
//
// Port of client/Character.java:playerDead.
func (s *session) onPlayerDead() {
	me := s.player
	c := me.Char

	// Publish dead=true in member.now so mob controller handoff skips this player.
	me.publishPosition()

	if s.carnivalDeath() { // nothing else is lost there
		return
	}

	s.cancelAllBuffs()
	s.dispelDebuffs()
	if in := s.eventInstance(); in != nil {
		in.PlayerKilled(s.npcTalk().client)
	}

	// EXP loss on death (Character.java:7532-7553):
	// Beginners lose 0 EXP; maps with FieldLimitNoExpDecrease lose 0 EXP;
	// towns lose 1%; field maps lose 10% (LUK < 50) or 5% (LUK >= 50), clamped to curExp.
	if !s.useSafetyCharm() && c.Job != character.Beginner {
		m := mapData(me.Map)
		if m == nil || !m.HasFieldLimit(gamemap.FieldLimitNoExpDecrease) {
			loss := character.ExpNeededForLevel(c.Level)
			switch {
			case m != nil && m.Town:
				loss /= 100
			case c.Luk < 50:
				loss /= 10
			default:
				loss /= 20
			}
			loss = min(loss, c.Exp)
			if loss > 0 {
				c.Exp -= loss
				s.send(statChanged(me, false, statValue{character.StatExp, c.Exp}))
			}
		}
	}

	s.standUp()
	s.send(chat.EnableActions())
}

// damagePlayer builds Send_DAMAGE_PLAYER (0x00C0), broadcast to other players on
// the map when a player takes damage or dodges via Shadow Shifter.
// Port of tools/PacketCreator.java:damagePlayer.
func damagePlayer(skill int8, monsterID, charID, damage, fake int32, direction int8) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_DAMAGE_PLAYER)
	w.WriteInt(charID)
	w.WriteByteInt(int(skill))
	w.WriteInt(damage)
	if skill > damageFromMapMin {
		w.WriteInt(monsterID)
		w.WriteByteInt(int(direction))
		w.WriteShort(0) // !pgmr (Power Guard / Mana Reflection inactive)
		w.WriteInt(damage)
		if fake > 0 {
			w.WriteInt(fake)
		}
	} else {
		w.WriteInt(damage)
	}
	return w
}

// mobHits is what a monster's attack does besides damage: it may give a disease, burn MP or
// take all of it. It returns the MP to take.
// Port of the MobAttackInfo part of TakeDamageHandler.java. spared is a deadly attack in
// the dojo with USE_DEADLY_DOJO off, which then does nothing.
func (s *session) mobHits(oid int32, attack int, damage int32) (mp int32, spared bool) {
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	f := s.srv.fields[s.player.field()]
	if f == nil {
		return 0, false
	}
	m := f.mob(oid)
	if m == nil || attack >= len(m.info.Hits) {
		return 0, false
	}
	hit := m.info.Hits[attack]
	if hit.Deadly {
		mp = s.player.Char.MP - 1
	}
	mp += hit.MPBurn
	if hit.Skill != nil && damage > 0 {
		s.srv.applyMobSkill(f, m, hit.Skill, s.player.member, false)
	}
	return mp, hit.Deadly && isDojo(s.player.Map.ID()) && !s.srv.cfg.game().DeadlyDojo
}
