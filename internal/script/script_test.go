package script

import (
	"cmp"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// game is a player, their connection and the quest data. It records, in one list, the
// packets that scripts send and the changes they make.
type game struct {
	t      *testing.T
	m      *Manager
	c      *Client
	clock  time.Time
	log    strings.Builder
	events []string

	job, meso, mapID int32
	full             bool
	items            map[int32]int32
	equipped         map[int32]int32
	quests           map[int32]QuestStatus
	progress         string
	unscripted       bool
	npcOnMap         bool
	medal            bool
	maps             map[int32]*fakeMap
	storage          *Storage
	event            *EventInstance
	managers         map[string]*EventManager
	party            *Party
	vars             map[int32]int32
	level            int32 // 0 for 30
	partyLeader      bool  // controls IsPartyLeader
}

func newGame(t *testing.T, loader Loader) *game {
	g := &game{
		t: t, clock: time.UnixMilli(1_000_000), mapID: 104000000,
		items: map[int32]int32{}, equipped: map[int32]int32{}, quests: map[int32]QuestStatus{},
	}
	g.m = NewManager(loader, g, slog.New(slog.NewTextHandler(&g.log, nil)))
	g.m.now = func() time.Time { return g.clock }
	g.c = &Client{Player: g, Sink: g}
	return g
}

// fixtures loads the scripts copied from the Java server.
func fixtures() Loader {
	return Loader{ScriptsDir: "testdata/scripts"}
}

// inline loads scripts given as path and source.
func inline(t *testing.T, files map[string]string) Loader {
	t.Helper()
	dir := t.TempDir()
	for path, src := range files {
		writeFile(t, filepath.Join(dir, path), src)
	}
	return Loader{ScriptsDir: dir}
}

func writeFile(t *testing.T, path, src string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (g *game) note(format string, args ...any) {
	g.events = append(g.events, fmt.Sprintf(format, args...))
}

// expect checks and clears the events, and lets enough time pass for the next click.
func (g *game) expect(want ...string) {
	g.t.Helper()
	if !slices.Equal(g.events, want) {
		g.t.Fatalf("events:\n  %s\nwant:\n  %s\nlog: %s",
			strings.Join(g.events, "\n  "), strings.Join(want, "\n  "), g.log.String())
	}
	g.events = nil
	g.clock = g.clock.Add(time.Second)
}

func (g *game) SendPacket(p []byte)     { g.note("%x", p) }
func (g *game) BroadcastToMap(p []byte) { g.note("map %x", p) }

func (g *game) ID() int32            { return 7 }
func (g *game) Name() string         { return "Tester" }
func (g *game) Gender() int32        { return 1 }
func (g *game) Level() int32         { return cmp.Or(g.level, 30) }
func (g *game) JobID() int32         { return g.job }
func (g *game) GainExp(n int32)      { g.note("exp %d", n) }
func (g *game) GainFame(n int32)     { g.note("fame %d", n) }
func (g *game) QuestExpRate() int32  { return 10 }
func (g *game) QuestMesoRate() int32 { return 3 }
func (g *game) IsPartyLeader() bool  { return g.partyLeader }

func (g *game) ChangeMap(id int32)                                { g.mapID = id; g.note("warp %d", id) }
func (g *game) ChangeMapToPortal(id, portal int32)                { g.mapID = id; g.note("warp %d %d", id, portal) }
func (g *game) ChangeMapToPortalName(id int32, p string)          { g.mapID = id; g.note("warp %d %q", id, p) }
func (g *game) WarpEveryone(id int32)                             { g.note("warp all %d", id) }
func (g *game) Meso() int32                                       { return g.meso }
func (g *game) GainMeso(n int32)                                  { g.meso += n; g.note("meso %d", n) }
func (g *game) CanHoldAll(items []ItemStack) bool                 { return !g.full && len(items) > 0 }
func (g *game) HaveItemWithID(id int32, worn bool) bool           { return g.ItemQuantity(id, worn) > 0 }
func (g *game) RemoveItem(id, n int32)                            { g.items[id] -= n; g.note("remove %d x%d", id, n) }
func (g *game) RemoveEquipped(id, n int32)                        { g.note("unequip %d x%d", id, n) }
func (g *game) CanHoldAfterRemoving(ItemStack, int32, int32) bool { return true }

func (g *game) ItemQuantity(id int32, worn bool) int32 {
	n := g.items[id]
	if worn {
		n += g.equipped[id]
	}
	return n
}

func (g *game) AddItem(item ItemStack, randomStats bool, expires int64) bool {
	if g.full {
		return false
	}
	g.items[item.ID] += int32(item.Quantity)
	g.note("add %d x%d %v %d", item.ID, item.Quantity, randomStats, expires)
	return true
}

func (g *game) QuestStatus(id int32) QuestStatus          { return g.quests[id] }
func (g *game) QuestProgress(_, _ int32) string           { return g.progress }
func (g *game) SetQuestProgress(id, info int32, p string) { g.note("progress %d/%d %q", id, info, p) }
func (g *game) QuestNoRecord(id int32) QuestStatus        { return g.quests[id] }
func (g *game) ResetAllQuestProgress(id int32)            { g.note("resetAll %d", id) }
func (g *game) ResetQuestProgress(id, info int32)         { g.note("resetProgress %d/%d", id, info) }
func (g *game) ContainsAreaInfo(int16, string) bool       { return false }
func (g *game) GetAreaInfo(int16) string                  { return "" }
func (g *game) UpdateAreaInfo(area int16, info string)    { g.note("area %d %q", area, info) }

func (g *game) ForceStartQuest(id, npc int32) bool {
	g.quests[id] = QuestStarted
	g.note("start quest %d npc %d", id, npc)
	return true
}

func (g *game) ForceCompleteQuest(id, npc int32) bool {
	g.quests[id] = QuestCompleted
	g.note("complete quest %d npc %d", id, npc)
	return true
}

func (g *game) MapID() int32               { return g.mapID }
func (g *game) MapContainsNPC(int32) bool  { return g.npcOnMap }
func (g *game) PlayerCount(int32) int32    { return 4 }
func (g *game) BlockPortal(s string)       { g.note("block %s", s) }
func (g *game) UnblockPortal(s string)     { g.note("unblock %s", s) }
func (g *game) SaveLocation(s string)      { g.note("save %s", s) }
func (g *game) SavedLocation(string) int32 { return -1 }
func (g *game) SetCS(on bool)              { g.note("cs %v", on) }
func (g *game) SetNPCCooldown(at time.Time) {
	g.note("cooldown %d", at.UnixMilli()-g.clock.UnixMilli())
}
func (g *game) FlushDelayedQuestUpdates() { g.note("flush") }

func (g *game) HasScriptRequirement(int16, bool) bool { return !g.unscripted }
func (g *game) IsAutoComplete(int16) bool             { return false }
func (g *game) IsMedalQuest(int16) bool               { return g.medal }
func (g *game) RaiseQuestMobCount(mobID int32)        { g.note("raiseMob %d", mobID) }

// ---- Social interface stubs ----

// HasMerchant implements script.Merchant.
func (g *game) HasMerchant() bool {
	g.note("hasMerchant")
	return false
}

// HasMerchantItems implements script.Merchant.
func (g *game) HasMerchantItems() bool {
	g.note("hasMerchantItems")
	return false
}

// ShowFredrick implements script.Merchant.
func (g *game) ShowFredrick() {
	g.note("showFredrick")
}

// LogLeaf implements script.LeafLogger.
func (g *game) LogLeaf(prize string) {
	g.note("logLeaf %s", prize)
}

// Alliance implements script.Allianced.
func (g *game) Alliance() *Alliance {
	return nil
}

// CanBeUsedAllianceName implements script.Allianced.
func (g *game) CanBeUsedAllianceName(name string) bool {
	g.note("canBeUsedAllianceName %s", name)
	return true
}

// CreateAlliance implements script.Allianced.
func (g *game) CreateAlliance(name string) *Alliance {
	g.note("createAlliance %s", name)
	return &Alliance{ID: 1, Name: name, Capacity: 5}
}

// DisbandAlliance implements script.Allianced.
func (g *game) DisbandAlliance(allianceID int32) {
	g.note("disbandAlliance %d", allianceID)
}

// UpgradeAlliance implements script.Allianced.
func (g *game) UpgradeAlliance() {
	g.note("upgradeAlliance")
}

// SendMarriageWishlist implements script.WeddingHost.
func (g *game) SendMarriageWishlist(groom bool) {
	g.note("sendMarriageWishlist %v", groom)
}

// CreateMarriageWishlist implements script.WeddingHost.
func (g *game) CreateMarriageWishlist() bool {
	g.note("createMarriageWishlist")
	return true
}

// The packets below are spelled out from tools/PacketCreator.java, without net/packet.

// enable is enableActions: STAT_CHANGED (0x1F), true, no stats.
const enable = "1f000100000000"

// portalSound is playPortalSound: SHOW_ITEM_GAIN_INCHAT (0xCE), effect 7.
const portalSound = "ce0007"

func le32(n int) string {
	return hex.EncodeToString(binary.LittleEndian.AppendUint32(nil, uint32(n)))
}

func str(s string) string {
	return hex.EncodeToString(binary.LittleEndian.AppendUint16(nil, uint16(len(s)))) + hex.EncodeToString([]byte(s))
}

// talk is getNPCTalk: NPC_TALK (0x130), 4, npc, type, speaker, text, buttons.
func talk(npc int, kind, speaker, text, buttons string) string {
	return "300104" + le32(npc) + kind + speaker + str(text) + buttons
}

func next(npc int, text string) string     { return talk(npc, "00", "00", text, "0001") }
func nextPrev(npc int, text string) string { return talk(npc, "00", "00", text, "0101") }
func yesNo(npc int, text string) string    { return talk(npc, "01", "00", text, "") }
func simple(npc int, text string) string   { return talk(npc, "04", "00", text, "") }

func itemGain(id, n int) string { return "ce000301" + le32(id) + le32(n) }

func notice(kind, text string) string { return "4400" + kind + str(text) }

// npcEnd is what disposing an NPC conversation does, but for the packet.
var npcEnd = []string{"cs false", "cooldown 0", "flush"}

// questEnd is the same for a quest, which sends no packet.
var questEnd = []string{"cooldown 0", "flush"}

func seq(parts ...any) []string {
	var all []string
	for _, part := range parts {
		switch p := part.(type) {
		case string:
			all = append(all, p)
		case []string:
			all = append(all, p...)
		}
	}
	return all
}
