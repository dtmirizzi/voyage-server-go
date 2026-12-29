package channel

import (
	"context"
	"slices"
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

var (
	_ script.RemovalHolder    = (*npcTalk)(nil)
	_ script.QuestRecorder    = (*npcTalk)(nil)
	_ script.SkillBookStudent = (*npcTalk)(nil)
	_ script.ItemEffects      = (*npcTalk)(nil)
	_ script.SkillEffects     = (*npcTalk)(nil)

	_ script.RemovalHolder = remoteTalk{}
	_ script.QuestRecorder = remoteTalk{}
	_ script.ItemEffects   = remoteTalk{}
	_ script.SkillEffects  = remoteTalk{}
)

// CanHoldAllAfterRemoving is the port of scripting/AbstractPlayerInteraction.java
// canHoldAllAfterRemoving.
func (t *npcTalk) CanHoldAllAfterRemoving(add, remove []script.ItemStack) bool {
	return t.canHoldAfterRemoving(add, remove)
}

// RecordQuest is the port of client/Character.java getQuestNAdd.
func (t *npcTalk) RecordQuest(quest int32) {
	if t.p.quest(int16(quest)) == nil {
		t.p.Quests = append(t.p.Quests, t.newQuest(int16(quest), 0, 0))
		t.p.unsaved = true
	}
}

// QuestCustomData is client/QuestStatus.java getCustomData.
func (t *npcTalk) QuestCustomData(quest int32) *string {
	if q := t.p.quest(int16(quest)); q != nil {
		return q.custom
	}
	return nil
}

// SetQuestCustomData is client/QuestStatus.java setCustomData. As in Java, it is not
// stored with the character.
func (t *npcTalk) SetQuestCustomData(quest int32, data *string) {
	if q := t.p.quest(int16(quest)); q != nil {
		q.custom = data
	}
}

// HasItemEffect reports whether ItemInformationProvider.java getItemEffect finds the item.
func (t *npcTalk) HasItemEffect(item int32) bool {
	book := t.s.srv.book()
	return book != nil && book.item(item) != nil
}

// ApplySkillEffect applies a skill that the player need not have: what it costs and heals,
// and its buff. As when a skill is cast, see handleSpecialMove, buffs do not reach the
// party and nothing is summoned.
// Port of server/StatEffect.java applyTo, as
// scripting/event/EventInstanceManager.java applyEventPlayersSkillBuff calls it.
func (t *npcTalk) ApplySkillEffect(id, level int32) {
	s, me, game := t.s, t.p, t.s.srv.data
	if !game.SkillExists(id) {
		return
	}
	level = min(level, game.SkillLevels(id))
	effect, ok := game.SkillEffect(id, level)
	if !ok {
		return
	}
	if effect.ItemConNo > 0 && me.quantity(effect.ItemCon) < effect.ItemConNo {
		s.enableActions()
		return
	}
	maxHP, _ := me.maxPools()
	hp, mp := maxHP*effect.HP/100-effect.HPCon, -effect.MPCon
	deadly := hp != 0 && me.Char.HP+hp <= 0
	if deadly || mp != 0 && me.Char.MP+mp < 0 {
		if !me.Char.IsGM() {
			s.enableActions()
			return
		}
		if deadly {
			hp = 1 - me.Char.HP
		}
	}
	if effect.ItemConNo > 0 {
		s.takeByID(character.ItemInventoryType(effect.ItemCon), effect.ItemCon, effect.ItemConNo, false)
	}
	s.changePools(hp, mp)
	if d, ok := game.(buffData); ok {
		if length, stats := d.SkillBuff(id, level); len(stats) > 0 {
			s.applyBuff(id, length, stats)
		}
	}
}

// ---- skill books ----

// The items that are skill books, the last excluded.
// Port of the constants of server/quest/SkillbookInformationProvider.java.
const (
	skillbookFirst = 2280000
	skillbookEnd   = 2300000
)

// SkillbookStore answers what skill books ask of the database.
type SkillbookStore interface {
	// Droppers returns the monsters that drop an item, at most 50 rows.
	Droppers(ctx context.Context, itemID int32) ([]int32, error)
	// ReactorSkillBooks returns the skill books that reactors drop.
	ReactorSkillBooks(ctx context.Context) ([]int32, error)
}

var _ SkillbookStore = (*DB)(nil)

// Droppers is the query of server/ItemInformationProvider.java getWhoDrops.
func (d *DB) Droppers(ctx context.Context, itemID int32) ([]int32, error) {
	return d.ids(ctx, "SELECT dropperid FROM drop_data WHERE itemid = ? LIMIT 50", itemID)
}

// ReactorSkillBooks is the query of fetchSkillbooksFromReactors of
// server/quest/SkillbookInformationProvider.java.
func (d *DB) ReactorSkillBooks(ctx context.Context) ([]int32, error) {
	return d.ids(ctx, "SELECT itemid FROM reactordrops WHERE itemid >= ? AND itemid < ?", skillbookFirst, skillbookEnd)
}

func (d *DB) ids(ctx context.Context, query string, args ...any) (ids []int32, err error) {
	err = d.each(ctx, func(row character.Row) error {
		var id int32
		err := row.Scan(&id)
		ids = append(ids, id)
		return err
	}, query, args...)
	return ids, err
}

// skillBooks says where each skill book can be had, and under the negated id of a skill,
// which quest teaches it. It is read once.
//
// Java also searches the scripts folder, for SCRIPT entries, but only files whose name is
// ".js" as a whole (Path.endsWith compares names), so that it never finds one.
//
// Port of server/quest/SkillbookInformationProvider.java loadAllSkillbookInformation.
func (srv *Server) skillBooks() map[int32]script.SkillBookSource {
	book := srv.book()
	if book == nil {
		return nil
	}
	found, err := book.skillbooks.get(struct{}{}, func() (map[int32]script.SkillBookSource, error) {
		all := book.questSkillBooks()
		if store, ok := srv.store.(SkillbookStore); ok {
			ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
			defer cancel()
			ids, err := store.ReactorSkillBooks(ctx)
			if err != nil {
				return nil, err
			}
			for _, id := range ids {
				all[id] = script.SkillBookReactor
			}
		}
		return all, nil
	})
	if err != nil {
		srv.log.Error("could not load where skill books are", "err", err)
	}
	return found
}

// questSkillBooks is fetchSkillbooksFromQuests of SkillbookInformationProvider.java.
func (b *questBook) questSkillBooks() map[int32]script.SkillBookSource {
	found := map[int32]script.SkillBookSource{}
	acts, checks := b.quest("Act.img"), b.quest("Check.img")
	if acts == nil {
		return found
	}
	for _, quest := range acts.Children() {
		for _, status := range quest.Children() {
			for _, node := range status.Children() {
				switch node.Name() {
				case "item":
					for _, item := range node.Children() {
						id, count := intOf(item, "id", 0), intOf(item, "count", 0)
						if id >= skillbookFirst && id < skillbookEnd && count > 0 {
							source := script.SkillBookQuest
							if fromQuestBook(checks, quest.Name(), map[string]bool{}) {
								source = script.SkillBookQuestBook
							}
							found[id] = source
						}
					}
				case "skill":
					for _, skill := range node.Children() {
						if id := intOf(skill, "id", 0); id/10000%10 == 2 { // of a 4th job
							source := script.SkillBookQuestReward
							if fromQuestBook(checks, quest.Name(), map[string]bool{}) {
								source = script.SkillBookQuestBook
							}
							found[-id] = source
						}
					}
				}
			}
		}
	}
	return found
}

// fromQuestBook reports whether a quest, or one that it needs, starts with a quest book.
// Port of fetchQuestbook of SkillbookInformationProvider.java.
func fromQuestBook(checks *data.Node, quest string, seen map[string]bool) bool {
	if checks == nil || seen[quest] {
		return false
	}
	seen[quest] = true
	start := checks.ChildByPath(quest + "/0")
	if start == nil {
		return false
	}
	if items := start.ChildByPath("item"); items != nil {
		for _, item := range items.Children() {
			id := intOf(item, "id", 0)
			if id >= 4001107 && id <= 4001114 || id >= 4161015 && id <= 4161023 {
				return true
			}
		}
	}
	if quests := start.ChildByPath("quest"); quests != nil {
		for _, other := range quests.Children() {
			if id := intOf(other, "id", 0); id > 0 && fromQuestBook(checks, strconv.Itoa(int(id)), seen) {
				return true
			}
		}
	}
	return false
}

// SkillBookSource is getSkillbookAvailability of SkillbookInformationProvider.java.
func (t *npcTalk) SkillBookSource(id int32) script.SkillBookSource { return t.s.srv.skillBooks()[id] }

// AvailableSkillBooks is the port of scripting/npc/NPCConversationManager.java
// getAvailableSkillBooks: usableSkillBooks of ItemInformationProvider.java, and
// getTeachableSkills of SkillbookInformationProvider.java.
func (t *npcTalk) AvailableSkillBooks() []int32 {
	books := t.usableBooks(2280000, 2280019)
	var skills []int32
	for id := range t.s.srv.skillBooks() {
		if id >= 0 || -id/10000 != int32(t.p.Char.Job) {
			continue
		}
		if skill, _ := t.p.Char.Skills.Get(-id); skill.MasterLevel == 0 {
			skills = append(skills, id)
		}
	}
	slices.Sort(skills)
	return append(books, skills...)
}

// DroppersOf is the port of server/ItemInformationProvider.java getWhoDrops.
func (t *npcTalk) DroppersOf(item int32) (names []string) {
	store, ok := t.s.srv.store.(SkillbookStore)
	game := t.game()
	if !ok || game == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	ids, err := store.Droppers(ctx, item)
	if err != nil {
		t.s.log.Error("could not load who drops an item", "item", item, "err", err)
		return nil
	}
	for _, id := range ids {
		// Port of server/life/MonsterInformationProvider.java getMobNameFromId.
		name := data.GetStringPathDefault(strconv.Itoa(int(id))+"/name", game.mobs(), "")
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}
