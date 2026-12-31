package channel

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// What a quest asks for, and what it gives and takes. The requirements are the port of
// server/quest/requirements, the actions of server/quest/actions.

// addRequirement reads one. Unknown kinds count as met, as in Java.
// Port of server/quest/Quest.java getRequirement and QuestRequirementType.java getByWZName.
func (q *questDef) addRequirement(b *questBook, part int, n *data.Node) {
	add := func(order int, met func(t *npcTalk, npc int32) bool) {
		q.requirements[part] = append(q.requirements[part], questRequirement{order, met})
	}
	number := int32(data.GetIntDefault(n, 0))
	switch n.Name() {
	case "job":
		var jobs []character.Job
		for _, c := range n.Children() {
			jobs = append(jobs, character.Job(data.GetIntDefault(c, 0)))
		}
		add(0, func(t *npcTalk, _ int32) bool {
			return len(jobs) > 0 && t.p.Char.IsGM() || slices.Contains(jobs, t.p.Char.Job)
		})
	case "item":
		items := make([]script.ItemStack, 0, n.ChildCount())
		for _, c := range n.Children() {
			items = append(items, script.ItemStack{ID: intOf(c, "id", 0), Quantity: int16(intOf(c, "count", 0))})
		}
		q.itemCounts[part] = make(map[int32]int32)
		for _, it := range items {
			q.itemCounts[part][it.ID] = int32(it.Quantity)
		}
		add(1, func(t *npcTalk, _ int32) bool { return t.hasQuestItems(b, items) })
	case "quest":
		type need struct{ quest, status int32 }
		var needs []need
		for _, c := range n.Children() {
			needs = append(needs, need{intOf(c, "id", 0), intOf(c, "state", 0)})
		}
		add(2, func(t *npcTalk, _ int32) bool {
			return !slices.ContainsFunc(needs, func(n need) bool { return int32(t.QuestStatus(n.quest)) != n.status })
		})
	case "lvmin":
		add(3, func(t *npcTalk, _ int32) bool { return t.p.Char.Level >= number })
	case "lvmax":
		add(4, func(t *npcTalk, _ int32) bool { return t.p.Char.Level <= number })
	case "end":
		until, err := time.ParseInLocation("2006010215", data.GetStringDefault(n, ""), time.Local)
		holiday := q.id >= 28002 && q.id <= 28004 // Quest.java HOLIDAY_PQ
		add(5, func(t *npcTalk, _ int32) bool {
			return holiday && t.s.srv.cfg.game().HolidayPQ || err == nil && !until.Before(t.s.srv.now())
		})
	case "mob":
		counts := make(map[int32]int)
		for _, c := range n.Children() {
			mob := intOf(c, "id", 0)
			q.mobs = append(q.mobs, mob)
			counts[mob] = int(intOf(c, "count", 0))
		}
		if part == atEnd {
			q.mobCounts = counts
		}
		add(6, func(t *npcTalk, _ int32) bool {
			for mob, count := range counts {
				if killed, err := strconv.Atoi(t.progress(q.id, mob)); err != nil || killed < count {
					return false
				}
			}
			return true
		})
	case "npc":
		q.npcs[part] = number
		add(7, func(_ *npcTalk, npc int32) bool { return npc == number })
	case "fieldEnter":
		field := intOf(n, "0", -1)
		add(8, func(t *npcTalk, _ int32) bool { return t.MapID() == field })
	case "interval":
		q.repeatable = q.repeatable || part == atStart
		interval := int64(number) * time.Minute.Milliseconds()
		q.interval = interval
		add(9, func(t *npcTalk, _ int32) bool {
			old := t.p.quest(q.id)
			if old == nil || old.Status != questCompleted {
				return true
			}
			left := old.CompletedAt + interval - t.s.srv.now().UnixMilli()
			if left <= 0 {
				return true
			}
			t.tell(chat.NoticePinkText, "This quest will become available again in approximately "+timeLeft(left)+".")
			return false
		})
	case "startscript", "endscript":
		q.scripted[part] = data.GetStringDefault(n, "") != ""
	case "pet":
		var pets []int32
		for _, c := range n.Children() {
			pets = append(pets, intOf(c, "id", 0))
		}
		if part == atEnd {
			q.completionPets = pets
		}
		add(11, func(t *npcTalk, _ int32) bool {
			return slices.ContainsFunc(t.p.Pets[:], func(p *Pet) bool { return p != nil && slices.Contains(pets, p.ItemID) })
		})
	case "pettamenessmin":
		add(12, func(t *npcTalk, _ int32) bool {
			best := int32(0)
			for _, p := range t.p.Pets {
				if p != nil {
					best = max(best, p.Tameness)
				}
			}
			return best >= number
		})
	case "mbmin":
		add(13, func(t *npcTalk, _ int32) bool { return len(t.p.Cards) >= int(number) })
	case "infoNumber":
		q.infoNumber[part] = int16(data.GetIntConvert(n, 0))
	case "infoex":
		for _, c := range n.Children() {
			q.infoEx[part] = append(q.infoEx[part], data.GetStringPathDefault("value", c, ""))
		}
	case "questComplete":
		add(17, func(t *npcTalk, _ int32) bool {
			n := int32(0)
			for _, q := range t.p.Quests {
				if q.Status == questCompleted {
					n++
				}
			}
			return n >= number
		})
	case "money":
		add(21, func(t *npcTalk, _ int32) bool {
			if t.p.Char.Meso >= number {
				return true
			}
			t.tell(chat.NoticePinkText, "You don't have enough mesos to complete this quest.")
			return false
		})
	case "buff", "exceptbuff":
		// an item's buff goes by the item's id below 0
		source, want := -int32(data.GetIntConvert(n, 0)), n.Name() == "buff"
		add(22, func(t *npcTalk, _ int32) bool {
			return want == slices.ContainsFunc(t.p.buffs, func(b *buff) bool { return b.source == source })
		})
	}
}

// Port of getIntervalTimeLeft in server/quest/requirements/IntervalRequirement.java.
func timeLeft(ms int64) string {
	text := fmt.Sprintf("%d seconds", ms/1000%60)
	if ms >= time.Minute.Milliseconds() {
		text = fmt.Sprintf("%d minutes, %s", ms/time.Minute.Milliseconds()%60, text)
	}
	if ms >= time.Hour.Milliseconds() {
		text = fmt.Sprintf("%d hours, %s", ms/time.Hour.Milliseconds(), text)
	}
	return text
}

// Port of server/quest/requirements/ItemRequirement.java check.
func (t *npcTalk) hasQuestItems(b *questBook, items []script.ItemStack) bool {
	for _, it := range items {
		kind := character.ItemInventoryType(it.ID)
		if kind == character.InventoryUndefined {
			return false
		}
		need, count := int32(it.Quantity), t.ItemQuantity(it.ID, false)
		if medal := it.ID >= 1140000 && it.ID < 1143000; kind == character.InventoryEquip && !medal {
			worn := t.ItemQuantity(it.ID, true) - count
			if t.p.Char.IsGM() {
				count += worn
			} else if count < need && count+worn >= need {
				t.tell(chat.NoticePinkText, "Unequip the required "+b.name(it.ID)+" before trying this quest operation.")
				return false
			}
		}
		if count < need || need <= 0 && count > 0 {
			return false
		}
	}
	return true
}

// addAction reads one. Port of server/quest/Quest.java getAction and QuestActionType.java
// getByWZName.
func (q *questDef) addAction(b *questBook, part int, n *data.Node) {
	add := func(order int, run func(t *npcTalk, selection int32)) {
		q.actions[part] = append(q.actions[part], questAction{order: order, run: run})
	}
	number := int32(data.GetIntDefault(n, 0))
	switch n.Name() {
	case "exp":
		add(0, func(t *npcTalk, _ int32) { t.gainExp(number * t.QuestExpRate()) })
	case "item":
		items := readQuestItems(n)
		if part == atStart {
			q.startItems = items
		}
		q.actions[part] = append(q.actions[part], questAction{
			order: 1,
			check: func(t *npcTalk, selection int32) bool { return t.canTradeQuestItems(b, items, selection) },
			run:   func(t *npcTalk, selection int32) { t.tradeQuestItems(b, items, selection) },
		})
	case "nextQuest":
		q.hasNext = q.hasNext || part == atEnd
		add(2, func(t *npcTalk, _ int32) { t.s.send(questDone(q.id, t.p.questNPC(q.id), int16(number))) })
	case "money":
		add(3, func(t *npcTalk, _ int32) {
			if number < 0 {
				t.gainMeso(number)
			} else {
				t.gainMeso(number * t.QuestMesoRate())
			}
		})
	case "quest":
		add(4, func(t *npcTalk, _ int32) {
			for _, c := range n.Children() {
				t.updateQuest(t.newQuest(int16(intOf(c, "id", 0)), intOf(c, "state", 0), 0))
			}
		})
	case "skill":
		add(5, func(t *npcTalk, _ int32) {
			for _, c := range n.Children() {
				t.learnQuestSkill(c)
			}
		})
	case "pop":
		add(6, func(t *npcTalk, _ int32) { t.gainFame(number) })
	case "info":
		add(16, func(t *npcTalk, _ int32) { t.setProgress(int32(q.id), 0, data.GetStringDefault(n, "")) })
	case "buffItemID":
		add(7, func(t *npcTalk, _ int32) {
			t.ApplyItemEffect(number)
			t.s.cureByData(number)
		})
	case "petskill":
		// It only goes through for a quest that was forfeited and is not started, and with
		// a pet out. The flag it sets on the pet is neither saved nor shown, in Java too.
		q.actions[part] = append(q.actions[part], questAction{
			order: 8,
			check: func(t *npcTalk, _ int32) bool {
				old := t.p.quest(q.id)
				return old != nil && old.Status != questStarted && old.Status != questCompleted && old.Forfeited > 0 && t.p.Pets[0] != nil
			},
			run: func(*npcTalk, int32) {},
		})
	case "pettameness": // only the pet that leads
		add(14, func(t *npcTalk, _ int32) {
			if t.p.Pets[0] != nil {
				t.s.feedPet(0, number, 0, false)
			}
		})
	case "petspeed":
		add(15, func(t *npcTalk, _ int32) { t.s.givePetOwnerSpeed() })
	}
}

// Port of server/quest/actions/SkillAction.java run.
func (t *npcTalk) learnQuestSkill(n *data.Node) {
	id := intOf(n, "id", 0)
	if !t.s.srv.data.SkillExists(id) {
		return
	}
	allowed := character.IsBeginnerSkill(id)
	if jobs := n.ChildByPath("job"); jobs != nil {
		for _, c := range jobs.Children() {
			allowed = allowed || character.Job(data.GetIntDefault(c, 0)) == t.p.Char.Job
		}
	}
	if !allowed {
		return
	}
	old, _ := t.p.Char.Skills.Get(id)
	s := character.Skill{
		Level:       max(int8(intOf(n, "skillLevel", 0)), old.Level),
		MasterLevel: max(intOf(n, "masterLevel", 0), old.MasterLevel),
		Expiration:  -1,
	}
	t.p.Char.Skills.Change(id, s)
	t.p.unsaved = true
	if !character.IsHiddenSkill(id) {
		t.s.send(updateSkill(id, s))
	}
}

// questItem is what a quest gives, or takes if count is negative.
// Port of ItemData in server/quest/actions/ItemAction.java.
type questItem struct {
	order, id, count, period int32
	job, gender              int32
	chance                   int32
	kind                     int
}

const (
	itemAlways = iota
	itemRandom // one of these, by chance
	itemChosen // one of these, which the player picks
)

func readQuestItems(n *data.Node) []questItem {
	var items []questItem
	for _, c := range n.Children() {
		order, err := strconv.Atoi(c.Name())
		if err != nil {
			continue
		}
		it := questItem{
			order: int32(order), id: intOf(c, "id", 0), count: intOf(c, "count", 1), period: intOf(c, "period", 0),
			job: intOf(c, "job", -1), gender: intOf(c, "gender", 2),
		}
		if c.ChildByPath("prop") != nil {
			it.kind, it.chance = itemRandom, intOf(c, "prop", 0)
			if it.chance < 0 {
				it.kind = itemChosen
			}
		}
		items = append(items, it)
	}
	slices.SortStableFunc(items, func(a, b questItem) int { return cmp.Compare(a.order, b.order) })
	return items
}

// jobBits is which kinds of job a quest's item is for.
// Port of server/quest/actions/AbstractQuestAction.java getJobBy5ByteEncoding.
var jobBits = []struct {
	bit  int32
	jobs []character.Job
}{
	{0x1, []character.Job{0}}, {0x2, []character.Job{100}}, {0x4, []character.Job{200}}, {0x8, []character.Job{300}},
	{0x10, []character.Job{400}}, {0x20, []character.Job{500}}, {0x400, []character.Job{1000}}, {0x800, []character.Job{1100}},
	{0x1000, []character.Job{1200}}, {0x2000, []character.Job{1300}}, {0x4000, []character.Job{1400}}, {0x8000, []character.Job{1500}},
	{0x20000, []character.Job{2001, 2200}}, {0x100000, []character.Job{2000, 2001}}, {0x200000, []character.Job{2100}},
	{0x400000, []character.Job{2001, 2200}}, {0x40000000, []character.Job{3000, 3200, 3300, 3500}},
}

// Port of canGetItem in server/quest/actions/ItemAction.java.
func (it questItem) isFor(c *character.Character) bool {
	if it.gender != 2 && it.gender != c.Gender {
		return false
	}
	if it.job <= 0 {
		return true
	}
	for _, b := range jobBits {
		if it.job&b.bit != 0 && slices.ContainsFunc(b.jobs, func(j character.Job) bool { return j/100 == c.Job/100 }) {
			return true
		}
	}
	return false
}

// itemsFor leaves out what is not for the player.
func (t *npcTalk) itemsFor(items []questItem) []questItem {
	return slices.DeleteFunc(slices.Clone(items), func(it questItem) bool { return !it.isFor(t.p.Char) })
}

// canTradeQuestItems tells whether the player has what is taken and space for what is given.
// Port of check in server/quest/actions/ItemAction.java.
func (t *npcTalk) canTradeQuestItems(b *questBook, items []questItem, selection int32) bool {
	var trade, chosen, random []questItem
	used := make(map[character.InventoryType]int)
	for _, it := range t.itemsFor(items) {
		switch it.kind {
		case itemChosen:
			chosen = append(chosen, it)
		case itemRandom:
			random = append(random, it)
		default:
			trade = append(trade, it)
			if it.count >= 0 {
				continue
			}
			kind := character.ItemInventoryType(it.id)
			freed := t.p.Char.Inventory(kind).FreeSlotCountByID(it.id, int(-it.count))
			if freed >= 0 {
				used[kind] -= freed
			} else if kind != character.InventoryEquip || t.wornCount(it.id) <= -it.count {
				t.noSpaceFor(b, it.id)
				return false
			}
		}
	}
	before := make(map[character.InventoryType]int)
	for kind, n := range used {
		before[kind] = n
	}
	for _, it := range random {
		kind := character.ItemInventoryType(it.id)
		slots, ok := t.space(t.p.Char.Inventory(kind), script.ItemStack{ID: it.id, Quantity: int16(it.count)}, before[kind])
		if !ok {
			t.noSpaceFor(b, it.id)
			return false
		}
		used[kind] = max(used[kind], slots)
	}
	if len(chosen) > 0 {
		if selection < 0 || int(selection) >= len(chosen) { // an exception in Java
			return false
		}
		trade = append(trade, chosen[selection])
	}
	var add, remove []script.ItemStack
	ids := make([]int32, 0, len(trade))
	for _, it := range trade {
		ids = append(ids, it.id)
		if it.count > 0 {
			add = append(add, script.ItemStack{ID: it.id, Quantity: int16(it.count)})
		} else {
			remove = append(remove, script.ItemStack{ID: it.id, Quantity: int16(-it.count)})
		}
	}
	if !t.canHoldAfterRemoving(add, remove) {
		t.noSpaceFor(b, ids...)
		return false
	}
	return true
}

// Port of announceInventoryLimit in server/quest/actions/ItemAction.java.
func (t *npcTalk) noSpaceFor(b *questBook, ids ...int32) {
	for _, id := range ids {
		if b.itemInfo(id).only && t.HaveItemWithID(id, true) {
			t.tell(chat.NoticePopup, "Please check if you already have a similar one-of-a-kind item in your inventory.")
			return
		}
	}
	t.tell(chat.NoticePopup, "Please check if you have enough space in your inventory.")
}

// tradeQuestItems takes and then gives. Port of run in server/quest/actions/ItemAction.java.
func (t *npcTalk) tradeQuestItems(b *questBook, items []questItem, selection int32) {
	items = t.itemsFor(items)
	total := int32(0)
	for _, it := range items {
		if it.kind == itemRandom {
			total += it.chance
		}
	}
	roll := int32(0)
	if total > 0 {
		roll = t.game().random(total)
	}
	var take, give []questItem
	choice, sum, found := int32(0), int32(0), false
	for _, it := range items {
		switch it.kind {
		case itemChosen:
			choice++
			if selection != choice-1 {
				continue
			}
		case itemRandom:
			sum += it.chance
			if found || sum <= roll {
				continue
			}
			found = true
		}
		if it.count < 0 {
			take = append(take, it)
		} else {
			give = append(give, it)
		}
	}
	for _, it := range take { // first, to make space
		kind := character.ItemInventoryType(it.id)
		if kind == character.InventoryEquip && t.ItemQuantity(it.id, false) < -it.count && t.wornCount(it.id) > -it.count {
			kind = character.InventoryEquipped
		}
		t.remove(kind, it.id, -it.count)
		t.s.send(showItemGain(it.id, it.count))
	}
	for _, it := range give {
		expires := int64(-1)
		if it.period > 0 {
			expires = t.s.srv.now().UnixMilli() + int64(it.period)*time.Minute.Milliseconds()
		}
		t.addByID(b, it.id, int16(it.count), expires)
		t.s.send(showItemGain(it.id, it.count))
	}
}

func (t *npcTalk) wornCount(itemID int32) int32 {
	return int32(t.p.Char.Inventory(character.InventoryEquipped).CountByID(itemID))
}

// restoreLostItem gives back what the player lost of the items a started quest gave.
// Port of restoreLostItem in server/quest/Quest.java and server/quest/actions/ItemAction.java.
func (t *npcTalk) restoreLostItem(b *questBook, quest int16, itemID int32) {
	if t.QuestStatus(int32(quest)) != script.QuestStarted || !b.itemInfo(itemID).quest {
		return
	}
	for _, it := range b.def(quest).startItems {
		if it.id != itemID {
			continue
		}
		missing := it.count - t.ItemQuantity(itemID, false)
		if missing > 0 && missing <= math.MaxInt16 {
			if !t.canHold([]script.ItemStack{{ID: itemID, Quantity: int16(missing)}}) {
				t.tell(chat.NoticePopup, "Please check if you have enough space in your inventory.")
				return
			}
			t.addByID(b, itemID, int16(missing), -1)
		}
		return
	}
}
