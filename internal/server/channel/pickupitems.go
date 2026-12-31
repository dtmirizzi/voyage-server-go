package channel

import (
	"math/rand/v2"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/data"
)

// Items that do something as they are picked up: those consumed at once, and the scripted
// ones that run. Port of client/Character.java applyConsumeOnPickup and pickupItem.

// The all cures that are for a party. Port of constants/id/ItemId.java isPartyAllCure.
const (
	dojoPartyAllCure     = 2022433
	carnivalPartyAllCure = 2022163
)

// isPartyItem is the port of constants/inventory/ItemConstants.java isPartyItem.
func isPartyItem(id int32) bool {
	return id >= 2022430 && id <= 2022433 || id >= 2022160 && id <= 2022163
}

// consumeDrop uses an item that is never in an inventory: food, cards of the monster book
// and the potions of a party. Those of a party are for all of it that is on the map.
// Port of client/Character.java applyConsumeOnPickup.
func (s *session) consumeDrop(id int32) {
	switch {
	case !isPartyItem(id):
		s.consumeEffect(id)
	case id == dojoPartyAllCure || id == carnivalPartyAllCure:
		for _, o := range s.partyHere() {
			if o.session == s {
				s.dispelDebuffs()
				continue
			}
			o.session.later(func(p *Player) { p.session.dispelDebuffs() })
		}
	default:
		for _, o := range s.partyHere() {
			if o.session == s {
				if s.player.Char.HP > 0 {
					s.consumeEffect(id)
				}
				continue
			}
			o.session.later(func(p *Player) {
				if p.Char.HP > 0 {
					p.session.consumeEffect(id)
				}
			})
		}
	}
	if isMonsterCard(id) {
		s.addCard(id)
	}
}

// partyHere returns the player's party on its map, or else the player.
// Port of client/Character.java getPartyMembersOnSameMap.
func (s *session) partyHere() (here []*member) {
	party := s.srv.party(s.player.Char.ID)
	s.srv.mu.Lock()
	s.srv.onMap(s.player, func(o *member, _ *view) {
		if slices.Contains(party, o.id) {
			here = append(here, o)
		}
	})
	s.srv.mu.Unlock()
	if len(here) == 0 {
		here = []*member{s.player.member}
	}
	return here
}

// consumeEffect is server/StatEffect.java applyTo for an item consumed on pickup.
func (s *session) consumeEffect(id int32) {
	if !s.applyItem(s.srv.book().use(id).effect) {
		return
	}
	spec := s.srv.itemSpec(id)
	if spec == nil {
		return
	}
	cp := int32(data.GetIntConvertPath("cp", spec, 0))
	nuff := int32(data.GetIntConvertPath("nuffSkill", spec, 0))
	switch {
	case cp != 0 && s.player.misc.carnival != nil:
		s.gainCP(cp)
	case nuff != 0:
		s.useNuffSkill(nuff)
	default:
		s.cureByData(id)
	}
	s.useItemBuff(id)
}

// useNuffSkill turns a skill of the Monster Carnival on the other team, on all of it or on
// one. Port of the nuffSkill part of server/StatEffect.java applyTo.
func (s *session) useNuffSkill(id int32) {
	me := s.player
	in := me.misc.carnival
	if in == nil || s.srv.party(me.Char.ID) == nil || !isCPQMap(me.Map.ID()) {
		return
	}
	d, ok := s.srv.data.(carnivalSkills)
	if !ok {
		return
	}
	k, ok := d.carnivalSkill(id)
	if !ok {
		return
	}
	sickness, sick := diseaseOfSkill(k.skill)
	var skill *MobSkill
	if book, has := s.srv.data.(mobSkillBook); has && sick {
		if skill, ok = book.mobSkillLevel(k.skill, k.level); !ok {
			return // Java fails here
		}
	}
	enemies := s.srv.onlineMembersByIDs(me.world, in.match.members[1-in.team])
	if !k.all && len(enemies) > 0 {
		enemies = []*member{enemies[rand.IntN(len(enemies))]}
		if enemies[0].now.Load().mapID != me.Map.ID() {
			return // Java looks for the one picked on the user's own map
		}
	}
	for _, o := range enemies {
		if !isCPQMap(o.now.Load().mapID) {
			continue
		}
		o.session.later(func(p *Player) {
			if sick {
				p.session.giveDebuff(sickness, skill)
			} else {
				p.session.dispelSkillBuffs()
			}
		})
	}
}

// runsOnPickup reports whether a drop is a scripted item that runs instead of going into
// the bag, and the NPC and the script it runs.
// Port of server/ItemInformationProvider.java getScriptedItemInfo.
func (srv *Server) runsOnPickup(id int32) (npc int32, script string, runs bool) {
	if id/10000 != 243 {
		return 0, "", false
	}
	n := srv.book().item(id)
	if n == nil {
		return 0, "", false
	}
	return int32(data.GetIntPathDefault("spec/npc", n, 0)), data.GetStringPathDefault("spec/script", n, ""),
		data.GetIntPathDefault("spec/runOnPickup", n, 0) == 1
}

// runPickedUp runs the script of an item, once the drop of it is gone.
// Port of scripting/item/ItemScriptManager.java runItemScript.
func (s *session) runPickedUp(npc int32, script string) {
	s.later(func(p *Player) {
		t := p.session.npcTalk()
		if t.game() == nil || !t.game().scripts.StartItem(t.client, npc, script) {
			p.session.log.Warn("item has no script that works", "npc", npc, "script", script)
		}
	})
}
