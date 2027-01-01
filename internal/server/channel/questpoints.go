package channel

// Quest points, which QUEST_POINT_REQUIREMENT turns into fame.
// Port of client/Character.java awardQuestPoint and of isSameDayRepeatable and
// isExploitableQuest of server/quest/Quest.java.

import (
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/script"
)

var (
	_ script.ClearRewarded = (*npcTalk)(nil)
	_ script.ClearRewarded = (*eventPlayer)(nil)
)

// exploitableQuests give no quest points.
var exploitableQuests = []int16{2338, 3637, 3714, 21752}

// questPointsFor gives the points of a completed quest.
func (t *npcTalk) questPointsFor(id int16) {
	game := t.s.srv.cfg.game()
	if game.QuestPointRequirement < 1 || slices.Contains(exploitableQuests, id) {
		return
	}
	if scripts := t.game(); scripts != nil {
		soon := time.Duration(game.QuestPointRepeatableInterval) * time.Hour
		if def := scripts.book.def(id); def.repeatable && def.interval < soon.Milliseconds() {
			return
		}
	}
	t.awardQuestPoints(game.QuestPointPerQuest)
}

// awardQuestPoints adds points, and gives a fame for every QUEST_POINT_REQUIREMENT of them.
func (t *npcTalk) awardQuestPoints(points int32) {
	need := t.s.srv.cfg.game().QuestPointRequirement
	if need < 1 || points < 1 {
		return
	}
	c := t.p.Char
	c.QuestFame += points
	fame := c.QuestFame / need
	c.QuestFame %= need
	t.p.unsaved = true
	if fame > 0 {
		t.gainFame(fame)
	}
}

// EventCleared gives the points of a won event.
func (t *npcTalk) EventCleared() { t.awardQuestPoints(t.s.srv.cfg.game().QuestPointPerEventClear) }

// EventCleared has the player's own goroutine do so.
func (e *eventPlayer) EventCleared() {
	e.do(func(t *npcTalk) { t.EventCleared() })
}
