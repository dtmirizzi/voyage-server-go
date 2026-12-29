package channel

// What the records of party quests need of Quest.wz, see script/partyquest.go.

import (
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

var _ script.PartyQuestData = (*questBook)(nil)

// PartyQuestRanks are the ranks of a party quest in PQuest.img, the best first.
// Port of the ranks of client/PartyQuestRecord.java.
func (b *questBook) PartyQuestRanks(quest int32) (ranks []script.PartyQuestRank) {
	root := b.quest("PQuest.img")
	if root == nil {
		return nil
	}
	all := root.ChildByPath(strconv.Itoa(int(quest)) + "/rank")
	if all == nil {
		return nil
	}
	for _, rank := range all.Children() {
		r := script.PartyQuestRank{Name: rank.Name()}
		for _, kind := range rank.Children() {
			for _, c := range kind.Children() {
				r.Conditions = append(r.Conditions, script.PartyQuestCondition{
					Kind: kind.Name(), Key: c.Name(), Value: data.GetIntConvert(c, 0),
				})
			}
		}
		ranks = append(ranks, r)
	}
	return ranks
}

// StartNPC is server/quest/Quest.java getNpcRequirement(false): who starts it, or -1.
func (b *questBook) StartNPC(quest int32) int32 {
	if root := b.quest("Check.img"); root != nil {
		return int32(data.GetIntPathDefault(strconv.Itoa(int(quest))+"/0/npc", root, -1))
	}
	return -1
}
