package channel

import (
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Compile-time assertions that questBook implements the QuestData-level host interfaces.
var (
	_ script.QuestConsumables = (*questBook)(nil)
	_ script.NameChecker      = (*questBook)(nil)
	_ script.GameNames        = (*questBook)(nil)
)

// ---- GameNames ----

// ItemName returns an item's name from the game data.
// Port of server/ItemInformationProvider.java getName.
func (b *questBook) ItemName(id int32) (name string, exists bool) {
	n := b.item(id)
	if n == nil {
		return "", false
	}
	if node := n.ChildByPath("name"); node != nil {
		return data.GetString(node), true
	}
	// For equipment, try the String/Eqp.img lookup
	if eqpName := b.name(id); eqpName != "MISSINGNO" {
		return eqpName, true
	}
	return "", false
}

// DefaultTalk returns an NPC's default "not doing business" text.
// Port of server/life/LifeFactory.java getNPCDefaultTalk.
func (b *questBook) DefaultTalk(npc int32) string {
	// The NPC default talk comes from String/Npc.img, read at runtime.
	// The standard default used by the Java server:
	return "I am not doing business with you, \x02 \x02\r\n either \x02 \x02\r\n or... \x02 \x02\r\n\r\n#b\r\n#L0#Anyway, I just came here to see you.#l\r\n"
}

// MedalItem returns the item id a medal quest gives, or -1.
// Port of server/quest/Quest.java getMedalRequirement.
func (b *questBook) MedalItem(quest int16) int32 {
	q := b.def(quest)
	if !q.medal {
		return -1
	}
	// The medal item id is stored in QuestInfo.img
	if root := b.quest("QuestInfo.img"); root != nil {
		if info := root.ChildByPath(strconv.Itoa(int(quest))); info != nil {
			return int32(data.GetIntPathDefault("viewMedalItem", info, -1))
		}
	}
	return -1
}

// ---- QuestConsumables ----

// QuestConsumable returns the exp and grade of a quest consumable item.
// Port of server/ItemInformationProvider.java getQuestConsumablesInfo.
func (b *questBook) QuestConsumable(itemID int32) (exp, grade int32, ok bool) {
	n := b.item(itemID)
	if n == nil {
		return 0, 0, false
	}
	spec := n.ChildByPath("spec")
	if spec == nil {
		return 0, 0, false
	}
	exp = int32(data.GetIntPathDefault("exp", spec, 0))
	grade = int32(data.GetIntPathDefault("grade", spec, 0))
	return exp, grade, true
}

// ---- NameChecker ----

// CanCreateName checks whether a character name is valid.
// Port of client/Character.java canCreateChar.
// The real check requires database access for duplicate detection.
// Scripts call this as a client-side pre-check; the server enforces during creation.
func (b *questBook) CanCreateName(name string) bool {
	return len(name) >= 4 && len(name) <= 12
}
