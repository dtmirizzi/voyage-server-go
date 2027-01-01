package channel

import (
	"context"
	"fmt"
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

// stringsOf returns a file of the String folder, or nil.
func (b *questBook) stringsOf(name string) *data.Node {
	if b.text == nil {
		return nil
	}
	return b.text(name)
}

// ItemName returns an item's name from the game data.
// Port of server/ItemInformationProvider.java getName and getStringData.
func (b *questBook) ItemName(id int32) (name string, exists bool) {
	if id < 40000 && isOwnStyle(id) { // these come and go while the server runs
		all, _ := b.beautyOffered()
		name, exists = all.names[id]
		return name, exists
	}
	file, category := itemStrings(id)
	if file == "" {
		return "", false
	}
	root := b.stringsOf(file)
	if root == nil {
		return "", false
	}
	node := root.ChildByPath(category + strconv.Itoa(int(id)) + "/name")
	if node == nil {
		return "", false
	}
	return data.GetString(node), true
}

// itemStrings is the file of the String folder that names an item, and the path in it.
// Port of server/ItemInformationProvider.java getStringData.
func itemStrings(id int32) (file, category string) {
	in := func(low, high int32) bool { return id >= low && id < high }
	switch {
	case id >= 5010000:
		return "Cash.img", ""
	case in(2000000, 3000000):
		return "Consume.img", ""
	case in(1010000, 1040000), in(1122000, 1123000), in(1132000, 1133000), in(1142000, 1143000):
		return "Eqp.img", "Eqp/Accessory/"
	case in(1000000, 1010000):
		return "Eqp.img", "Eqp/Cap/"
	case in(1102000, 1103000):
		return "Eqp.img", "Eqp/Cape/"
	case in(1040000, 1050000):
		return "Eqp.img", "Eqp/Coat/"
	case in(20000, 30000): // ItemConstants.isFace
		return "Eqp.img", "Eqp/Face/"
	case in(1080000, 1090000):
		return "Eqp.img", "Eqp/Glove/"
	case in(30000, 40000): // ItemConstants.isHair
		return "Eqp.img", "Eqp/Hair/"
	case in(1050000, 1060000):
		return "Eqp.img", "Eqp/Longcoat/"
	case in(1060000, 1070000):
		return "Eqp.img", "Eqp/Pants/"
	case in(1802000, 1842000):
		return "Eqp.img", "Eqp/PetEquip/"
	case in(1112000, 1120000):
		return "Eqp.img", "Eqp/Ring/"
	case in(1092000, 1100000):
		return "Eqp.img", "Eqp/Shield/"
	case in(1070000, 1080000):
		return "Eqp.img", "Eqp/Shoes/"
	case in(1900000, 2000000):
		return "Eqp.img", "Eqp/Taming/"
	case in(1300000, 1800000):
		return "Eqp.img", "Eqp/Weapon/"
	case in(4000000, 5000000):
		return "Etc.img", "Etc/"
	case in(3000000, 4000000):
		return "Ins.img", ""
	case in(5000000, 5001000): // ItemConstants.isPet
		return "Pet.img", ""
	}
	return "", ""
}

// skillNames are the names of the entries of String/Skill.img, which are skill ids.
func (b *questBook) skillNames() []string {
	root := b.stringsOf("Skill.img")
	if root == nil {
		return nil
	}
	var names []string
	for _, n := range root.Children() {
		names = append(names, n.Name())
	}
	return names
}

// DefaultTalk returns what an NPC says that has nothing to say.
// Port of server/life/LifeFactory.java getNPCDefaultTalk.
func (b *questBook) DefaultTalk(npc int32) string {
	if root := b.stringsOf("Npc.img"); root != nil {
		if n := root.ChildByPath(strconv.Itoa(int(npc)) + "/d0"); n != nil {
			return data.GetString(n)
		}
	}
	return "(...)"
}

// MedalItem returns the item id a medal quest gives, or -1.
// Port of server/quest/Quest.java getMedalRequirement.
func (b *questBook) MedalItem(quest int16) int32 {
	if !b.def(quest).medal {
		return -1
	}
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
	info := n.ChildByPath("info")
	if info == nil || info.ChildByPath("uiData") == nil {
		return 0, 0, false
	}
	return int32(data.GetIntPathDefault("exp", info, 0)), int32(data.GetIntPathDefault("grade", info, 0)), true
}

// ---- NameChecker ----

// CanCreateName reports whether a new character may have a name.
// Port of client/Character.java canCreateChar.
func (b *questBook) CanCreateName(name string) bool {
	if b.canName == nil {
		panic("there is no server to ask for names")
	}
	return b.canName(name)
}

func (srv *Server) scriptCanName(name string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	ok, err := srv.canName(ctx, name)
	if err != nil {
		panic(fmt.Sprintf("could not look for the name %q: %v", name, err))
	}
	return ok
}
