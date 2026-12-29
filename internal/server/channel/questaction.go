package channel

import (
	"math"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The kinds of QUEST_ACTION.
const (
	questRestoreItem = iota
	questStart
	questComplete
	questForfeit
	questScriptStart
	questScriptEnd
)

// cannotScript is what scripts can ask for and the channel cannot do. See
// script.Manager.QuestGaps.
var cannotScript = []string{"warpMap", "saveLocation", "getSavedLocation", "blockPortal", "unblockPortal"}

// handleQuestAction is what the player does in the quest book or picks from an NPC's quests.
// The client itself knows which quests an NPC has, and asks for one of them: an NPC_TALK
// never opens a quest. As in Java, one that can't be started or completed gets no answer.
//
// A quest with something the server can't do yet is refused before anything changes.
//
// Port of net/server/channel/handlers/QuestActionHandler.java.
func (s *session) handleQuestAction(p *packet.Reader) {
	action, id := p.ReadSignedByte(), p.ReadShort()
	t := s.npcTalk()
	game := t.game()
	if game == nil {
		s.send(chat.EnableActions())
		return
	}
	q := game.book.def(id)
	switch action {
	case questRestoreItem:
		for n := p.ReadInt(); n > 0 && p.Available() >= 4; n-- {
			t.restoreLostItem(game.book, id, p.ReadInt())
		}
	case questStart:
		npc := p.ReadInt()
		if t.isNear(p, q, npc, !q.autoStart && !q.autoComplete) && t.canStart(q, npc) && t.supports(q, atStart) {
			t.start(q, npc)
		}
	case questComplete:
		npc := p.ReadInt()
		if t.isNear(p, q, npc, !q.autoStart && !q.autoComplete) && t.canComplete(q, npc) && t.supports(q, atEnd) {
			selection := int32(-1)
			if p.Available() >= 4 {
				selection = p.ReadInt()
			}
			t.complete(q, npc, selection)
		}
	case questForfeit:
		t.forfeit(q)
	case questScriptStart:
		npc := p.ReadInt()
		if t.isNear(p, q, npc, true) && t.canStart(q, npc) && t.supportsScript(id) {
			game.scripts.StartQuest(t.client, id, npc)
		}
	case questScriptEnd:
		npc := p.ReadInt()
		if t.isNear(p, q, npc, true) && t.canComplete(q, npc) && t.supportsScript(id) {
			game.scripts.EndQuest(t.client, id, npc)
		}
	}
}

func (t *npcTalk) supports(q *questDef, part int) bool {
	missing := q.unsupported[part]
	if missing == "" {
		return true
	}
	t.s.log.Warn("quest needs something that is not ported", "quest", q.id, "needs", missing)
	t.tell(chat.NoticePinkText, cannotYet)
	t.s.send(chat.EnableActions())
	return false
}

func (t *npcTalk) supportsScript(quest int16) bool {
	gaps := t.game().scripts.QuestGaps(t.client, quest, cannotScript...)
	if len(gaps) == 0 {
		return true
	}
	t.s.log.Warn("quest script needs something that is not ported", "quest", quest, "needs", gaps)
	t.tell(chat.NoticePinkText, cannotYet)
	t.s.send(chat.EnableActions())
	return false
}

// isNear tells whether the player is close enough to a quest's NPC. The position it sends
// is taken if it is not far from where the server has it.
// Port of isNpcNearby in net/server/channel/handlers/QuestActionHandler.java.
func (t *npcTalk) isNear(p *packet.Reader, q *questDef, npc int32, hasPosition bool) bool {
	at := t.p.Position
	if hasPosition && p.Available() >= 4 {
		if sent := p.ReadPos(); math.Hypot(float64(sent.X-at.X), float64(sent.Y-at.Y)) <= 1000 {
			at = sent
		}
	}
	if q.autoStart || q.autoPreComplete || q.autoComplete {
		return true
	}
	npcs := t.s.npcsHere()
	i := slices.IndexFunc(npcs, func(n mapNPC) bool { return n.id == npc })
	if i < 0 {
		return false
	}
	if dx, dy := npcs[i].x-int(at.X), npcs[i].y-int(at.Y); max(dx, -dx) > 1200 || max(dy, -dy) > 800 {
		t.tell(chat.NoticePinkText, "Approach the NPC to fulfill this quest operation.")
		return false
	}
	return true
}
