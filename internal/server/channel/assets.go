package channel

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/data"
)

// Assets reads GameData from the game's data files, each when it is first needed.
// A file that can't be read is logged and counts as empty.
type Assets struct {
	log        *slog.Logger
	dir        string            // ASSETS_PATH
	equipPaths map[string]string // by file name
	character  *data.Provider
	quest      *data.Provider
	skill      *data.Provider
	mob        *data.Provider
	bossGauges func() *data.Node // the bosses that have an HP bar, nil if it can't be read

	equips       onceMap[int32, EquipInfo]
	skills       onceMap[int32, *data.Node] // by job
	mobs         onceMap[int32, MobInfo]
	reactors     onceMap[int32, *reactorInfo]
	reactorFiles func() (*data.Provider, error)

	quests func() (check, info *data.Node)
	oxQuiz func() *data.Node // Etc/OXQuiz.img, nil if it can't be read
	book   func() *questBook // of the items, nil if it can't be opened
}

// OpenAssets indexes the files below dir, the server's ASSETS_PATH.
func OpenAssets(dir string, log *slog.Logger) (*Assets, error) {
	a := &Assets{log: log, dir: dir, equipPaths: make(map[string]string)}
	for name, p := range map[string]**data.Provider{"Character": &a.character, "Quest": &a.quest, "Skill": &a.skill, "Mob": &a.mob} {
		provider, err := data.NewProvider(filepath.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("channel: game data (is ASSETS_PATH right?): %w", err)
		}
		*p = provider
	}
	for _, d := range a.character.Root().Subdirectories() {
		for _, f := range d.Files() {
			a.equipPaths[f.Name()] = d.Name() + "/" + f.Name()
		}
	}
	a.quests = sync.OnceValues(func() (check, info *data.Node) {
		return a.read(a.quest, "Check.img"), a.read(a.quest, "QuestInfo.img")
	})
	a.bossGauges = sync.OnceValue(func() *data.Node {
		ui, err := data.NewProvider(filepath.Join(dir, "UI"))
		if err != nil {
			log.Error("bosses will have no HP bars", "err", err)
			return nil
		}
		if n := a.read(ui, "UIWindow.img"); n != nil {
			return n.ChildByPath("MobGage/Mob")
		}
		return nil
	})
	a.oxQuiz = sync.OnceValue(func() *data.Node {
		etc, err := data.NewProvider(filepath.Join(dir, "Etc"))
		if err != nil {
			log.Error("there is no Ox quiz", "err", err)
			return nil
		}
		return a.read(etc, "OXQuiz.img")
	})
	a.reactorFiles = sync.OnceValues(func() (*data.Provider, error) {
		p, err := data.NewProvider(filepath.Join(dir, "Reactor"))
		if err != nil {
			log.Error("maps have no reactors", "err", err)
		}
		return p, err
	})
	a.book = sync.OnceValue(func() *questBook {
		b, err := openQuestBook(dir, log)
		if err != nil {
			log.Error("items can't be used", "err", err)
		}
		return b
	})
	return a, nil
}

func (a *Assets) read(p *data.Provider, path string) *data.Node {
	n, err := p.GetData(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		a.log.Error("could not read game data", "file", path, "err", err)
	}
	return n
}

// Equip returns a piece of equipment's info.
// Port of server/ItemInformationProvider.java getItemData, getEquipStats and
// getEquipLevelReq.
func (a *Assets) Equip(itemID int32) EquipInfo {
	info, _ := a.equips.get(itemID, func() (EquipInfo, error) {
		path, ok := a.equipPaths["0"+strconv.Itoa(int(itemID))+".img"]
		if !ok {
			return EquipInfo{}, nil
		}
		root := a.read(a.character, path)
		if root == nil {
			return EquipInfo{}, nil
		}
		n := root.ChildByPath("info")
		if n == nil {
			return EquipInfo{}, nil
		}
		get := func(name string) int32 { return int32(data.GetIntPathDefault(name, n, 0)) }
		return EquipInfo{
			Cash:     get("cash") == 1,
			ReqLevel: get("reqLevel"),
			ReqStr:   get("reqSTR"),
			ReqDex:   get("reqDEX"),
			ReqInt:   get("reqINT"),
			ReqLuk:   get("reqLUK"),
			ReqFame:  get("reqPOP"),
		}, nil
	})
	return info
}

// Quest returns a quest's info.
// Port of the constructor and getInfoNumber (for a started quest) of server/quest/Quest.java.
func (a *Assets) Quest(id int16) QuestInfo {
	check, infos := a.quests()
	key := strconv.Itoa(int(id))
	if check == nil {
		return QuestInfo{}
	}
	reqs := check.ChildByPath(key)
	if reqs == nil {
		return QuestInfo{}
	}
	var q QuestInfo
	if n := reqs.ChildByPath("1/infoNumber"); n != nil {
		q.InfoNumber = int16(data.GetIntConvert(n, 0))
	}
	if infos != nil {
		if n := infos.ChildByPath(key); n != nil {
			q.TimeLimit = int32(data.GetIntPathDefault("timeLimit", n, 0))
		}
	}
	return q
}

// SkillExists reports whether a skill is in the game data.
// Port of client/SkillFactory.java loadAllSkills and getSkill.
func (a *Assets) SkillExists(id int32) bool { return a.skillNode(id) != nil }

// SkillEffect returns what a skill's level does.
// Port of server/StatEffect.java loadFromData.
func (a *Assets) SkillEffect(id, level int32) (SkillEffect, bool) {
	skill := a.skillNode(id)
	if skill == nil || level <= 0 {
		return SkillEffect{}, false
	}
	n := skill.ChildByPath(fmt.Sprintf("level/%d", level))
	if n == nil {
		return SkillEffect{}, false
	}
	get := func(name string, def int) int32 { return int32(data.GetIntConvertPath(name, n, def)) }
	return SkillEffect{
		HPCon: get("hpCon", 0), MPCon: get("mpCon", 0), ItemCon: get("itemCon", 0), ItemConNo: get("itemConNo", 0),
		MoneyCon: get("moneyCon", 0), MobCount: get("mobCount", 1),
		BulletCount: get("bulletCount", 1), AttackCount: get("attackCount", 1), BulletConsume: get("bulletConsume", 0),
		Damage: get("damage", 100), FixDamage: get("fixdamage", -1), Cooldown: get("cooltime", 0),
		Mastery: get("mastery", 0), X: get("x", 0), Y: get("y", 0),
		HP: get("hp", 0), WAtk: get("pad", 0), MAtk: get("mad", 0),
	}, true
}

// SkillLevels returns how many levels a skill has. Port of client/Skill.java getMaxLevel.
func (a *Assets) SkillLevels(id int32) int32 {
	if skill := a.skillNode(id); skill != nil {
		if levels := skill.ChildByPath("level"); levels != nil {
			return int32(len(levels.Children()))
		}
	}
	return 0
}

func (a *Assets) skillNode(id int32) *data.Node {
	n, _ := a.skills.get(id/10000, func() (*data.Node, error) {
		return a.read(a.skill, fmt.Sprintf("%03d.img", id/10000)), nil
	})
	if n == nil {
		return nil
	}
	return n.ChildByPath(fmt.Sprintf("skill/%07d", id))
}
