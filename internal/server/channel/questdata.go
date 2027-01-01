package channel

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// questBook is the game data of quests and of the items they give and take, each read when
// it is first needed. It is the script.QuestData of the quest scripts.
type questBook struct {
	quest func(name string) *data.Node  // a file of the Quest folder, nil if there is none
	item  func(itemID int32) *data.Node // the node of an item, nil if there is none
	name  func(itemID int32) string     // of a piece of equipment
	skill func(job int32) *data.Node    // a file of the Skill folder
	text  func(name string) *data.Node  // a file of the String folder, nil if there is none
	etc   func(name string) *data.Node  // a file of the Etc folder, nil if there is none
	// canName is client/Character.java canCreateChar, which needs the characters there are.
	canName func(name string) bool

	quests onceMap[int16, *questDef]
	// skillbooks is where each skill book can be had, see skillBooks.
	skillbooks onceMap[struct{}, map[int32]script.SkillBookSource]
	items      onceMap[int32, itemInfo]
	uses       onceMap[int32, itemUse]

	customs string // the customs folder, "" for none
	// npc is the data of an NPC in the Npc folder, nil if it has none.
	npc func(id int32) *data.Node
	// npcExists reports whether the Npc folder has an NPC of an id.
	npcExists func(id int32) bool

	// adminShops are the NPC shops of the customs folder, see host_adminshop.go.
	adminShops adminShops
	custom     onceMap[struct{}, *data.Node]
	// customReactors is the same for reactor-drops.json.
	customReactors onceMap[struct{}, *data.Node]
	beauty         beautyCache // player.json, see host_beauty.go

	infoNumbers onceMap[struct{}, map[int16]int16]
}

// openQuestBook reads the server's ASSETS_PATH.
func openQuestBook(dir string, log *slog.Logger) (*questBook, error) {
	providers := make(map[string]*data.Provider)
	files := make(map[string]map[string]string) // by folder and file name, with their path
	for _, name := range []string{"Quest", "Item", "Character", "String", "Skill"} {
		p, err := data.NewProvider(filepath.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("channel: quest data: %w", err)
		}
		providers[name], files[name] = p, make(map[string]string)
		for _, d := range p.Root().Subdirectories() {
			for _, f := range d.Files() {
				files[name][f.Name()] = d.Name() + "/" + f.Name()
			}
		}
	}
	read := func(folder, path string) *data.Node {
		n, err := providers[folder].GetData(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Error("could not read game data", "folder", folder, "file", path, "err", err)
		}
		return n
	}
	var roots onceMap[string, *data.Node] // every quest is in the same few files
	var texts onceMap[string, *data.Node]
	b := &questBook{
		text: func(name string) *data.Node {
			n, _ := texts.get(name, func() (*data.Node, error) { return read("String", name), nil })
			return n
		},
		customs: filepath.Join(dir, "customs"),
		quest: func(name string) *data.Node {
			n, _ := roots.get(name, func() (*data.Node, error) { return read("Quest", name), nil })
			return n
		},
		skill: func(job int32) *data.Node { return read("Skill", fmt.Sprintf("%03d.img", job)) },
	}
	b.etc = func(name string) *data.Node { // few need it, so a server may lack it
		p, err := data.NewProvider(filepath.Join(dir, "Etc"))
		if err != nil {
			log.Error("could not read game data", "folder", "Etc", "err", err)
			return nil
		}
		n, err := p.GetData(name)
		if err != nil {
			log.Error("could not read game data", "folder", "Etc", "file", name, "err", err)
		}
		return n
	}
	// Port of server/ItemInformationProvider.java getItemData.
	b.item = func(itemID int32) *data.Node {
		id := "0" + strconv.Itoa(int(itemID))
		if len(id) < 4 {
			return nil
		}
		if path, ok := files["Item"][id[:4]+".img"]; ok {
			if n := read("Item", path); n != nil {
				return n.ChildByPath(id)
			}
			return nil
		}
		if path, ok := files["Item"][id[1:]+".img"]; ok {
			return read("Item", path)
		}
		if path, ok := files["Character"][id+".img"]; ok {
			return read("Character", path)
		}
		return nil
	}
	b.name = func(itemID int32) string {
		if root := read("String", "Eqp.img"); root != nil {
			if eqp := root.ChildByPath("Eqp"); eqp != nil {
				for _, kind := range eqp.Children() {
					if n := kind.ChildByPath(strconv.Itoa(int(itemID)) + "/name"); n != nil {
						return data.GetString(n)
					}
				}
			}
		}
		return "MISSINGNO"
	}
	// Port of server/life/PlayerNPCFactory.java isExistentScriptid.
	npcFiles := sync.OnceValue(func() map[string]bool {
		found := map[string]bool{}
		for _, folder := range []string{filepath.Join(dir, "Npc"), filepath.Join(dir, "customs", "Npc")} {
			p, err := data.NewProvider(folder)
			if err != nil {
				log.Debug("no NPC data", "folder", folder, "err", err)
				continue
			}
			for _, f := range p.Root().Files() {
				found[strings.TrimSuffix(f.Name(), ".img")] = true
			}
		}
		return found
	})
	npcs := sync.OnceValues(func() (*data.Provider, error) { return data.NewProvider(filepath.Join(dir, "Npc")) })
	b.npc = func(id int32) *data.Node {
		p, err := npcs()
		if err != nil {
			log.Error("could not read game data", "folder", "Npc", "err", err)
			return nil
		}
		n, err := p.GetData(strconv.Itoa(int(id)) + ".img")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Error("could not read game data", "folder", "Npc", "npc", id, "err", err)
		}
		return n
	}
	b.npcExists = func(id int32) bool { return npcFiles()[strconv.Itoa(int(id))] }
	return b, nil
}

// skillX returns the x of a skill's level, or 0.
func (b *questBook) skillX(id, level int32) int32 {
	if root := b.skill(id / 10000); root != nil {
		return int32(data.GetIntPathDefault(fmt.Sprintf("skill/%07d/level/%d/x", id, level), root, 0))
	}
	return 0
}

// itemInfo is an item as server/ItemInformationProvider.java knows it.
type itemInfo struct {
	known       bool
	slotMax     int16
	only        bool // isPickupRestricted: one of a kind
	quest       bool // isQuestItem
	untradeable bool // isUntradeableRestricted
	spikes      bool
	partyQuest  bool // isPartyQuestItem
	slots       int8
	stats       character.Equip
}

func (b *questBook) itemInfo(itemID int32) itemInfo {
	if b == nil { // no item data
		return itemInfo{}
	}
	info, _ := b.items.get(itemID, func() (itemInfo, error) {
		n := b.item(itemID)
		if n == nil {
			return itemInfo{}, nil
		}
		get := func(name string) int { return data.GetIntConvertPath("info/"+name, n, 0) }
		stat := func(name string) int16 { return int16(get("inc" + name)) }
		slotMax := 100
		if character.ItemInventoryType(itemID) == character.InventoryEquip {
			slotMax = 1
		}
		return itemInfo{
			known:       true,
			slotMax:     int16(data.GetIntConvertPath("info/slotMax", n, slotMax)),
			only:        get("only") == 1,
			quest:       get("quest") == 1,
			untradeable: get("tradeBlock") == 1,
			spikes:      get("fs") > 0,
			partyQuest:  get("pquest") == 1,
			slots:       int8(get("tuc")),
			stats: character.Equip{
				Str: stat("STR"), Dex: stat("DEX"), Int: stat("INT"), Luk: stat("LUK"),
				HP: stat("MHP"), MP: stat("MMP"), WAtk: stat("PAD"), MAtk: stat("MAD"), WDef: stat("PDD"), MDef: stat("MDD"),
				Acc: stat("ACC"), Avoid: stat("EVA"), Speed: stat("Speed"), Jump: stat("Jump"),
			},
		}, nil
	})
	return info
}

// newEquip makes a piece of equipment with its usual stats.
// Port of server/ItemInformationProvider.java getEquipById.
func (b *questBook) newEquip(itemID int32) *character.Item {
	info := b.itemInfo(itemID)
	it := character.NewEquip(itemID, 0, info.slots)
	e := info.stats
	e.UpgradeSlots, e.ItemLevel, e.RingID = it.Equip.UpgradeSlots, it.Equip.ItemLevel, it.Equip.RingID
	it.Equip = &e
	if info.untradeable {
		it.Flag |= character.FlagUntradeable
	} else if info.spikes {
		it.Flag |= character.FlagSpikes
	}
	return it
}

// The parts of a quest that differ between starting and completing it.
const (
	atStart = 0
	atEnd   = 1
)

// questDef is a quest of the game data. Port of the fields of server/quest/Quest.java.
type questDef struct {
	id                         int16
	autoStart, autoPreComplete bool
	autoComplete, repeatable   bool
	interval                   int64 // of the interval requirement, in milliseconds
	timeLimit                  int32 // seconds, 0 for none
	timeLimit2                 int64 // milliseconds, 0 for none
	medal                      bool
	mobs                       []int32            // that count for it
	mobCounts                  map[int32]int      // how many of them complete it
	itemCounts                 [2]map[int32]int32 // that it asks for
	requirements               [2][]questRequirement
	npcs                       [2]int32 // whom they ask for, 0 for none
	actions                    [2][]questAction
	scripted                   [2]bool
	infoNumber                 [2]int16
	infoEx                     [2][]string
	hasNext                    bool
	startItems                 []questItem
	completionPets             []int32 // one of which must be out to complete it
}

// questRequirement tells whether a player meets it. npc is the NPC asked.
type questRequirement struct {
	order int // of server/quest/QuestRequirementType.java, in which an EnumMap goes
	met   func(t *npcTalk, npc int32) bool
}

// questAction is a reward or a price. check may be nil.
type questAction struct {
	order int // of server/quest/QuestActionType.java
	check func(t *npcTalk, selection int32) bool
	run   func(t *npcTalk, selection int32)
}

// HasScriptRequirement is the port of server/quest/Quest.java hasScriptRequirement.
func (b *questBook) HasScriptRequirement(quest int16, checkEnd bool) bool {
	if checkEnd {
		return b.def(quest).scripted[atEnd]
	}
	return b.def(quest).scripted[atStart]
}

// IsAutoComplete is the port of server/quest/Quest.java isAutoComplete.
func (b *questBook) IsAutoComplete(quest int16) bool {
	q := b.def(quest)
	return q.autoPreComplete || q.autoComplete
}

// IsMedalQuest is the port of constants/game/GameConstants.java isMedalQuest.
func (b *questBook) IsMedalQuest(quest int16) bool { return b.def(quest).medal }

// infoFor returns what decides a quest's info number and texts for a status.
// Port of server/quest/Quest.java getInfoNumber and getInfoEx.
func (q *questDef) infoFor(status int32) (number int16, ex []string) {
	part := atStart
	if status == questStarted {
		part = atEnd
	}
	return q.infoNumber[part], q.infoEx[part]
}

// def returns a quest, an empty one if the game data has none.
// Port of the constructor of server/quest/Quest.java.
func (b *questBook) def(id int16) *questDef {
	def, _ := b.quests.get(id, func() (*questDef, error) {
		q, key := &questDef{id: id}, strconv.Itoa(int(id))
		child := func(file string) *data.Node {
			if root := b.quest(file); root != nil {
				return root.ChildByPath(key)
			}
			return nil
		}
		check := child("Check.img")
		if check == nil {
			return q, nil
		}
		if info := child("QuestInfo.img"); info != nil {
			get := func(name string) int { return data.GetIntPathDefault(name, info, 0) }
			q.timeLimit, q.timeLimit2 = int32(get("timeLimit")), int64(get("timeLimit2"))
			q.autoStart, q.autoPreComplete, q.autoComplete = get("autoStart") == 1, get("autoPreComplete") == 1, get("autoComplete") == 1
			q.medal = get("viewMedalItem") != 0
		}
		for part := range q.requirements {
			if n := check.ChildByPath(strconv.Itoa(part)); n != nil {
				for _, req := range n.Children() {
					q.addRequirement(b, part, req)
				}
			}
			slices.SortStableFunc(q.requirements[part], func(a, b questRequirement) int { return cmp.Compare(a.order, b.order) })
		}
		act := child("Act.img")
		if act == nil {
			return q, nil
		}
		for part := range q.actions {
			if n := act.ChildByPath(strconv.Itoa(part)); n != nil {
				for _, a := range n.Children() {
					q.addAction(b, part, a)
				}
			}
			slices.SortStableFunc(q.actions[part], func(a, b questAction) int { return cmp.Compare(a.order, b.order) })
		}
		return q, nil
	})
	return def
}

// intOf returns a child's number, or def if there is none.
func intOf(n *data.Node, name string, def int32) int32 {
	return int32(data.GetIntPathDefault(name, n, int(def)))
}
