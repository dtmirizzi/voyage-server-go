package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Nett's pyramid, as far as the Java server has it: one can enter and be given the score.
// What would count kills and move on from stage to stage is commented out there
// (server/life/Monster.java), or is never called (Pyramid.java timer), and the gauge that
// the latter starts is missing when the players are warped in.
//
// Port of server/partyquest/Pyramid.java and PartyQuest.java, and of createPyramid in
// scripting/npc/NPCConversationManager.java.

var (
	_ script.PyramidHost = (*npcTalk)(nil)
	_ script.Pyramid     = (*pyramid)(nil)
)

// From constants/id/MapId.java.
const (
	pyramidSoloBase  = 926010100
	pyramidPartyStep = 10000
)

// pyramidModes is Pyramid.java PyramidMode.
var pyramidModes = map[string]int32{"EASY": 0, "NORMAL": 1, "HARD": 2, "HELL": 3}

// pyramid is a player's part in the pyramid. Its owner's alone.
type pyramid struct {
	mode, stage, kill, cool int32
	exp                     int32
	rank                    byte
}

// score works out the rank and the exp, once. Port of the start of Pyramid.java sendScore.
func (p *pyramid) score() (rank byte, exp int32) {
	if p.exp == 0 {
		kills := p.kill + p.cool
		p.rank = 4
		switch {
		case p.stage == 5 && kills >= 3000:
			p.rank = 0
		case p.stage == 5 && kills >= 2000:
			p.rank = 1
		case p.stage == 5 && kills >= 1500:
			p.rank = 2
		case p.stage == 5 && kills >= 500, p.stage != 5 && kills >= 2000:
			p.rank = 3
		}
		switch p.rank {
		case 0:
			p.exp = 60500 + 5500*p.mode
		case 1:
			p.exp = 55000 + 5000*p.mode
		case 2:
			p.exp = 46750 + 4250*p.mode
		case 3:
			p.exp = 22000 + 2000*p.mode
		}
		p.exp += p.kill*2 + p.cool*10
	}
	return p.rank, p.exp
}

// SendScore is Pyramid.java sendScore.
func (p *pyramid) SendScore(c *script.Client) {
	s := sessionOf(c)
	if s == nil {
		return
	}
	rank, exp := p.score()
	w := packet.NewOpcodeWriter(opcodes.Send_PYRAMID_SCORE)
	w.WriteByteInt(int(rank))
	w.WriteInt(exp)
	s.send(w)
	s.npcTalk().gainExp(exp)
}

// Pyramid is AbstractPlayerInteraction.java getPyramid.
func (t *npcTalk) Pyramid() script.Pyramid {
	if t.pyramid == nil {
		return nil
	}
	return t.pyramid
}

// CreatePyramid is NPCConversationManager.java createPyramid.
func (t *npcTalk) CreatePyramid(name string, party bool) bool {
	mode, ok := pyramidModes[name]
	if !ok {
		panic("there is no pyramid mode " + name)
	}
	srv, where := t.s.srv, t.here()
	mapID := int32(pyramidSoloBase) + 1000*mode
	var others []*member
	if party {
		mapID += pyramidPartyStep
		_, leader, members := srv.partyRoster(t.p.Char.ID)
		if members == nil {
			panic("there is no party") // Java fails
		}
		// Those of the party who are with its leader take part.
		on := int32(0)
		for _, m := range members {
			if m.id == leader {
				on = m.mapID
			}
		}
		if o, v := srv.findOnlineByID(where.world, leader); o != nil {
			on = v.mapID
		}
		for _, m := range srv.partyHere(where, members) {
			if m.now.Load().mapID == on {
				others = append(others, m)
			}
		}
	} else {
		others = []*member{t.p.member}
	}
	if to, err := srv.maps.Map(mapID); err != nil || to == nil {
		srv.log.Error("no pyramid", "map", mapID, "error", err)
		return false
	}
	t.pyramid = &pyramid{mode: mode}
	for _, m := range others {
		if m == t.p.member {
			if err := t.s.changeMap(mapID, portalByID(0)); err != nil {
				panic(err)
			}
			continue
		}
		srv.changeMember(m, func(n *npcTalk) {
			if err := n.s.changeMap(mapID, portalByID(0)); err != nil {
				panic(err)
			}
		})
	}
	return true
}
