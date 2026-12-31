package script

// A player's record in a party quest, shown in the quest log: how often it was tried (try)
// and cleared (cmp), the fastest clear (min, sec) and its day (date), whether its item was
// ever had (have, or have0 and on), the share of tries cleared (CR) and the rank. It is
// kept as the quest's info, "key=value;key=value". The quest is in progress from the first
// try on.
//
// Port of client/PartyQuestRecord.java.

import (
	"strconv"
	"strings"
	"time"
)

// PartyQuestData is what a record needs of Quest.wz. Without it in the QuestData there are
// no records.
type PartyQuestData interface {
	// PartyQuestRanks are the ranks of a party quest in PQuest.img, the best first.
	PartyQuestRanks(quest int32) []PartyQuestRank
	// StartNPC is server/quest/Quest.java getNpcRequirement(false).
	StartNPC(quest int32) int32
}

// PartyQuestRank is a rank and what it asks of the record.
type PartyQuestRank struct {
	Name       string
	Conditions []PartyQuestCondition
}

// PartyQuestCondition asks a value of the record to be at most ("less"), at least ("more")
// or just Value.
type PartyQuestCondition struct {
	Kind, Key string
	Value     int
}

const lordPirate, poisonHaze = 1204, 1206

// The records of the matches count wins, losses, draws and matches given up in place of
// clears and times; VR is the share of tries won.
const (
	QuestAriant             = 1300
	QuestMonsterCarnival    = 1301
	QuestMonsterCarnival2   = 1302
)

func isMatchRecord(quest int32) bool {
	return quest == QuestAriant || quest == QuestMonsterCarnival || quest == QuestMonsterCarnival2
}

// recordItem is an item that a record keeps an eye on.
type recordItem struct {
	item, quest int32
	key         string
}

var recordItems = []recordItem{
	{1002798, 1200, "have"}, {1072369, 1201, "have"}, {1022073, 1202, "have"}, {1082232, 1203, "have"},
	{1002571, lordPirate, "have0"}, {1002572, lordPirate, "have1"}, {1002573, lordPirate, "have2"},
	{1002574, lordPirate, "have3"}, {1122010, 1205, "have"}, {1032060, poisonHaze, "have0"},
	{1032061, poisonHaze, "have1"},
	{3010018, QuestAriant, "have"}, {1122007, QuestMonsterCarnival, "have"}, {1122058, QuestMonsterCarnival2, "have"},
}

type partyQuestRecord struct {
	data   PartyQuestData
	p      Player
	quest  int32
	keys   []string // in the order they are kept
	values map[string]string
}

// record reads a player's record, or returns nil if there is no data for records.
func (m *Manager) record(p Player, quest int32) *partyQuestRecord {
	data, ok := m.quests.(PartyQuestData)
	if !ok {
		return nil
	}
	r := &partyQuestRecord{data: data, p: p, quest: quest, values: map[string]string{}}
	if !isMatchRecord(quest) {
		r.put("min", "0")
		r.put("sec", "0")
		r.put("date", "0000-00-00")
	}
	for _, item := range recordItems {
		if item.quest == quest {
			r.put(item.key, "0")
		}
	}
	r.put("rank", "F")
	keys := []string{"try", "cmp", "CR", "VR"}
	if isMatchRecord(quest) {
		keys = []string{"try", "gvup", "vic", "lose", "draw", "VR"}
	}
	for _, key := range keys {
		r.put(key, "0")
	}
	for part := range strings.SplitSeq(p.GetAreaInfo(int16(quest)), ";") {
		if key, value, ok := strings.Cut(part, "="); ok && key != "" {
			r.put(key, value)
		}
	}
	return r
}

func (r *partyQuestRecord) put(key, value string) {
	if _, ok := r.values[key]; !ok {
		r.keys = append(r.keys, key)
	}
	r.values[key] = value
}

func (r *partyQuestRecord) number(key string) int {
	n, err := strconv.ParseInt(r.values[key], 10, 32)
	if err != nil {
		return 0
	}
	return int(n)
}

func (r *partyQuestRecord) save() {
	tries, rate := r.number("try"), 0
	if tries != 0 {
		won := "cmp"
		if isMatchRecord(r.quest) {
			won = "vic"
		}
		rate = r.number(won) * 100 / tries
	}
	if isMatchRecord(r.quest) {
		r.put("VR", strconv.Itoa(rate))
	} else {
		r.put("CR", strconv.Itoa(rate))
	}
	r.put("rank", r.rank())
	parts := make([]string, len(r.keys))
	for i, key := range r.keys {
		parts[i] = key + "=" + r.values[key]
	}
	if r.p.QuestStatus(r.quest) == QuestNotStarted {
		r.p.ForceStartQuest(r.quest, r.data.StartNPC(r.quest))
	}
	r.p.UpdateAreaInfo(int16(r.quest), strings.Join(parts, ";"))
}

// rank is the first from the best down whose conditions all hold; the last asks nothing.
func (r *partyQuestRecord) rank() string {
	ranks := r.data.PartyQuestRanks(r.quest)
	if len(ranks) == 0 {
		return r.values["rank"]
	}
	for _, rank := range ranks[:len(ranks)-1] {
		if r.holds(rank) {
			return rank.Name
		}
	}
	return ranks[len(ranks)-1].Name
}

func (r *partyQuestRecord) holds(rank PartyQuestRank) bool {
	for _, c := range rank.Conditions {
		has := r.number(c.Key)
		switch {
		case c.Kind == "less" && has > c.Value, c.Kind == "more" && has < c.Value,
			c.Kind != "less" && c.Kind != "more" && has != c.Value:
			return false
		}
	}
	return true
}

// tried notes that a party quest is entered.
func (m *Manager) tried(p Player, quest int32) {
	r := m.record(p, quest)
	if r == nil {
		return
	}
	for _, item := range recordItems { // one had from before there were records
		if item.quest == quest && p.HaveItemWithID(item.item, true) {
			r.put(item.key, "1")
		}
	}
	r.put("try", strconv.Itoa(r.number("try")+1))
	r.save()
}

// cleared notes that a party quest is cleared, this long after it was entered.
func (m *Manager) cleared(p Player, quest int32, took time.Duration) {
	r := m.record(p, quest)
	if r == nil {
		return
	}
	seconds, clears := int(took/time.Second), r.number("cmp")
	if clears == 0 || seconds < r.number("min")*60+r.number("sec") {
		r.put("min", strconv.Itoa(seconds/60))
		r.put("sec", strconv.Itoa(seconds%60))
		r.put("date", m.now().Format("2006-01-02"))
	}
	r.put("cmp", strconv.Itoa(clears+1))
	r.save()
}

func (m *Manager) clears(p Player, quest int32) int {
	if r := m.record(p, quest); r != nil {
		return r.number("cmp")
	}
	return 0
}

// MatchTried notes that a match is entered: client/PartyQuestRecord.java tried.
func (m *Manager) MatchTried(p Player, quest int32) { m.tried(p, quest) }

// MatchEnded counts "vic", "lose", "draw" or, for a match left before its end, "gvup".
// Port of client/PartyQuestRecord.java matchEnded and forfeited.
func (m *Manager) MatchEnded(p Player, quest int32, result string) {
	if r := m.record(p, quest); r != nil {
		r.put(result, strconv.Itoa(r.number(result)+1))
		r.save()
	}
}

// partyQuestRecord is EventHooks.Record.
func (m *Manager) partyQuestRecord(c *Client, quest int32, cleared bool, took time.Duration) bool {
	if cleared {
		m.cleared(c.Player, quest, took)
		return false
	}
	before := m.clears(c.Player, quest) > 0
	m.tried(c.Player, quest)
	return before
}

// partyQuestRecordClass is the Java class client.PartyQuestRecord.
func partyQuestRecordClass(env javaEnv) javaClass {
	var ported bool
	if env.m != nil {
		_, ported = env.m.quests.(PartyQuestData)
	}
	m := env.m
	return javaClass{statics: methods{
		"tried": static(ported, func(c charRef, quest int32) { m.tried(c.Player, quest) }),
		"cleared": static(ported, func(c charRef, quest int32, millis int64) {
			m.cleared(c.Player, quest, time.Duration(millis)*time.Millisecond)
		}),
		"getClears": static(ported, func(c charRef, quest int32) int32 { return int32(m.clears(c.Player, quest)) }),
		"getRewardsDue": static(ported, func(c charRef, quest, clearsEach int32) int32 {
			r := m.record(c.Player, quest)
			return int32(r.number("cmp"))/clearsEach - int32(r.number("paid"))
		}),
		"rewardPaid": static(ported, func(c charRef, quest int32) {
			r := m.record(c.Player, quest)
			r.put("paid", strconv.Itoa(r.number("paid")+1))
			r.save()
		}),
	}}
}
