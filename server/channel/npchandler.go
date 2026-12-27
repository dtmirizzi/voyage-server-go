package channel

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/chat"
	"github.com/dtmirizzi/voyage-go/data"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
	"github.com/dtmirizzi/voyage-go/script"
)

const (
	// npcCooldown is how long after a conversation the next one can start.
	// Port of BLOCK_NPC_RACE_CONDT in config.yaml.
	npcCooldown = 500 * time.Millisecond

	// firstObjectID is the first id that getUsableOID in server/maps/MapleMap.java gives.
	firstObjectID = 1000000002

	// Port of constants/id/NpcId.java.
	npcDuey        = 9010009
	npcGachaponMin = 9100100
	npcGachaponMax = 9100117
)

// NPCs is a GameData with NPC conversations. A server whose GameData is anything else
// shows the NPCs, but they do not talk.
type NPCs struct {
	GameData
	scripts *script.Manager
	names   func() *data.Node // String/Npc.img, nil if it can't be read
}

// WithNPCs adds the conversations in scriptsDir, the Java server's scripts folder, to the
// game data. assetsDir is the server's ASSETS_PATH.
func WithNPCs(game GameData, assetsDir, scriptsDir string, log *slog.Logger) (*NPCs, error) {
	if info, err := os.Stat(filepath.Join(scriptsDir, "npc")); err != nil {
		return nil, fmt.Errorf("channel: NPC scripts: %w", err)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("channel: NPC scripts: %s has no npc folder", scriptsDir)
	}
	strs, err := data.NewProvider(filepath.Join(assetsDir, "String"))
	if err != nil {
		return nil, fmt.Errorf("channel: NPC names: %w", err)
	}
	loader := script.Loader{CustomsDir: filepath.Join(assetsDir, "customs"), ScriptsDir: scriptsDir}
	return &NPCs{
		GameData: game,
		scripts:  script.NewManager(loader, noQuestScripts{}, log),
		names: sync.OnceValue(func() *data.Node {
			n, err := strs.GetData("Npc.img")
			if err != nil {
				log.Error("could not read the NPC names", "err", err)
			}
			return n
		}),
	}, nil
}

// name returns an NPC's name. Port of server/life/LifeFactory.java getNPC.
func (n *NPCs) name(id int32) string {
	return data.GetStringPathDefault(strconv.Itoa(int(id))+"/name", n.names(), "MISSINGNO")
}

// noQuestScripts lets no scripted quest start: QUEST_ACTION is not handled yet.
type noQuestScripts struct{}

func (noQuestScripts) HasScriptRequirement(int16, bool) bool { return false }
func (noQuestScripts) IsAutoComplete(int16) bool             { return false }
func (noQuestScripts) IsMedalQuest(int16) bool               { return false }

// mapNPC is an NPC on a map. Port of the fields of server/life/NPC.java that are sent.
type mapNPC struct {
	oid, id             int32
	x, cy, fh, rx0, rx1 int
	facesRight          bool // the f of the map data is 1
}

// npcMap is a MapHandle that has NPCs.
type npcMap interface{ npcs() []mapNPC }

// npcs returns the NPCs in the order of the map data. Nothing adds or removes any, so
// their object ids follow from that. Those that the map data hides are among them, as
// sendSpawnData in server/life/NPC.java does not look at that.
// Port of server/maps/MapFactory.java loadLifeFromWz, without the plife table.
func (g gameMap) npcs() []mapNPC {
	list := make([]mapNPC, len(g.m.NPCSpawns))
	for i, n := range g.m.NPCSpawns {
		list[i] = mapNPC{
			oid: firstObjectID + int32(i), id: int32(n.ID),
			x: n.Pos.X, cy: n.Cy, fh: n.Foothold, rx0: n.Rx0, rx1: n.Rx1, facesRight: n.F == 1,
		}
	}
	return list
}

// Port of tools/PacketCreator.java spawnNPC.
func spawnNPC(n mapNPC) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_NPC)
	w.WriteInt(n.oid)
	w.WriteInt(n.id)
	w.WriteShort(n.x)
	w.WriteShort(n.cy)
	w.WriteBool(!n.facesRight)
	w.WriteShort(n.fh)
	w.WriteShort(n.rx0)
	w.WriteShort(n.rx1)
	w.WriteByteInt(1)
	return w
}

// npcsHere returns the NPCs on the player's map.
func (s *session) npcsHere() []mapNPC {
	if m, ok := s.player.Map.(npcMap); ok {
		return m.npcs()
	}
	return nil
}

// showNPCs shows the client the NPCs on its map. Java does it in the middle of entering
// the map, before RESET_FORCED_STAT; here it comes after everything else. No client is
// made an NPC's controller, so NPCs stand still: NPC_ACTION is not handled yet.
// Port of server/maps/MapleMap.java sendObjectPlacement and server/life/NPC.java
// sendSpawnData.
func (s *session) showNPCs() {
	for _, n := range s.npcsHere() {
		s.send(spawnNPC(n))
	}
}

// npcTalk is a session's side of its conversations. It belongs to the session's goroutine,
// like the player, and scripts run there too, so reading the player takes no lock.
//
// It is the script.Player of the conversations. Scripts can look at the player and talk,
// but not change anything yet: those methods end the conversation with refuse.
type npcTalk struct {
	s        *session
	p        *Player
	client   *script.Client
	cooldown time.Time // when the last conversation ended
}

func (s *session) npcTalk() *npcTalk {
	if s.npc == nil {
		s.npc = &npcTalk{s: s, p: s.player}
		s.npc.client = &script.Client{Player: s.npc, Sink: s.npc}
	}
	return s.npc
}

// endNPCTalk ends the player's conversation when it leaves.
// Port of client/Client.java closePlayerScriptInteractions.
func (s *session) endNPCTalk() {
	if game, ok := s.srv.data.(*NPCs); ok && s.npc != nil {
		game.scripts.Close(s.npc.client)
	}
	s.npc = nil
}

// handleNPCTalk starts a conversation with the NPC that was clicked. The NPC must be on
// the player's map; like Java, it does not check how far away the player is.
//
// Not ported: Duey, shops (the customs folder's too) and player NPCs. Java sends nothing
// for an NPC with neither a script nor a shop; here the client is always let go on.
//
// Port of net/server/channel/handlers/NPCTalkHandler.java.
func (s *session) handleNPCTalk(p *packet.Reader) {
	talk := s.npcTalk()
	game, ok := s.srv.data.(*NPCs)
	if !ok || !talk.alive() || s.srv.now().Sub(talk.cooldown) < npcCooldown {
		s.send(chat.EnableActions())
		return
	}
	oid := p.ReadInt()
	var id int32
	for _, n := range s.npcsHere() {
		if n.oid == oid {
			id = n.id
		}
	}
	if id == 0 {
		return
	}
	if id == npcDuey || game.scripts.NPCConversation(talk.client) != nil || game.scripts.QuestConversation(talk.client) != nil {
		s.send(chat.EnableActions())
		return
	}
	started := false
	switch {
	case id >= npcGachaponMin && id <= npcGachaponMax:
		started = game.scripts.StartNPC(talk.client, id, -1, "gachapon")
	case strings.HasSuffix(game.name(id), "Maple TV"):
		started = game.scripts.StartNPC(talk.client, id, -1, "mapleTV")
	default:
		started = game.scripts.StartNPC(talk.client, id, oid, "")
	}
	if !started {
		s.log.Warn("NPC has no script that works", "npc", id, "name", game.name(id))
		s.send(chat.EnableActions())
	}
}

// The kinds of dialog whose answer is not a mode and a selection.
const (
	answerText      = 2
	answerQuiz      = 5
	answerSpeedQuiz = 6
)

// handleNPCTalkMore gives the script the answer to its last dialog.
// Port of net/server/channel/handlers/NPCMoreTalkHandler.java.
func (s *session) handleNPCTalkMore(p *packet.Reader) {
	game, ok := s.srv.data.(*NPCs)
	if !ok {
		return
	}
	c := s.npcTalk().client
	cm, qm := game.scripts.NPCConversation(c), game.scripts.QuestConversation(c)
	if qm != nil { // it comes first
		cm = qm.Conversation
	}
	answer := func(mode, kind int8, selection int32) {
		switch {
		case cm == nil: // nobody is talking
		case qm == nil:
			game.scripts.NPCAction(c, mode, kind, selection)
		case qm.IsStart():
			game.scripts.StartQuestAction(c, mode, kind, selection)
		default:
			game.scripts.EndQuestAction(c, mode, kind, selection)
		}
	}
	setText := func(text string) {
		if cm != nil {
			cm.SetGetText(text)
		}
	}

	kind := p.ReadSignedByte()
	if kind == answerQuiz || kind == answerSpeedQuiz {
		setText(p.ReadLengthPrefixedString())
		answer(1, kind, -1)
		return
	}
	mode := p.ReadSignedByte()
	if kind == answerText {
		if mode != 0 {
			setText(p.ReadLengthPrefixedString())
			answer(mode, kind, -1)
		} else if cm != nil {
			cm.Dispose()
		}
		return
	}
	selection := int32(-1)
	if p.Available() >= 4 {
		selection = p.ReadInt()
	} else if p.Available() > 0 {
		selection = int32(p.ReadUnsignedByte())
	}
	answer(mode, kind, selection)
}

// SendPacket sends what a script has for its player.
func (t *npcTalk) SendPacket(payload []byte) { t.s.send(rawPacket(payload)) }

func rawPacket(payload []byte) *packet.Writer {
	w := packet.NewWriter()
	w.WriteBytes(payload)
	return w
}

var errNoChanges = errors.New("scripts cannot change the player yet")

// refuse ends the conversation, by failing the script, and tells the player why. It is for
// everything that would change the player or its map. Those parts are missing or, like
// items and quests, would not be saved. If only some of them worked, a script could take
// the player's mesos and then fail to give what they were for.
func (t *npcTalk) refuse() {
	t.s.send(chat.ServerNotice(chat.NoticePinkText, "This NPC can't do that yet."))
	t.s.send(chat.EnableActions())
	panic(errNoChanges)
}

func (t *npcTalk) alive() bool {
	return t.p.Char.HP > 0
}

// The methods of script.Player that only read.

// ID returns the character's id.
func (t *npcTalk) ID() int32 { return t.p.Char.ID }

// Name returns the character's name.
func (t *npcTalk) Name() string {
	return t.p.Char.Name
}

// Gender returns 0 for male and 1 for female.
func (t *npcTalk) Gender() int32 {
	return int32(t.p.Char.Gender)
}

// Level returns the character's level.
func (t *npcTalk) Level() int32 {
	return int32(t.p.Char.Level)
}

// JobID returns the id of the character's job.
func (t *npcTalk) JobID() int32 {
	return int32(t.p.Char.Job)
}

// Meso returns the character's money.
func (t *npcTalk) Meso() int32 {
	return t.p.Char.Meso
}

// IsPartyLeader is false, as there are no parties yet.
func (t *npcTalk) IsPartyLeader() bool { return false }

// QuestExpRate is not used while GainExp is refused.
func (t *npcTalk) QuestExpRate() int32 { return 1 }

// QuestMesoRate is not used while GainMeso is refused.
func (t *npcTalk) QuestMesoRate() int32 { return 1 }

// ItemQuantity is the port of client/Character.java getItemQuantity.
func (t *npcTalk) ItemQuantity(itemID int32, checkEquipped bool) int32 {
	n := 0
	if inv := t.p.Char.Inventory(character.ItemInventoryType(itemID)); inv != nil {
		n = inv.CountByID(itemID)
	}
	if checkEquipped {
		n += t.p.Char.Inventory(character.InventoryEquipped).CountByID(itemID)
	}
	return int32(n)
}

// HaveItemWithID is the port of client/Character.java haveItemWithId.
func (t *npcTalk) HaveItemWithID(itemID int32, checkEquipped bool) bool {
	inv := t.p.Char.Inventory(character.ItemInventoryType(itemID))
	return inv != nil && inv.FindByID(itemID) != nil ||
		checkEquipped && t.p.Char.Inventory(character.InventoryEquipped).FindByID(itemID) != nil
}

// questNow returns the status of a quest and a part of its progress.
func (t *npcTalk) questNow(quest, progress int32) (status script.QuestStatus, text string) {
	q := t.p.quest(int16(quest))
	if q == nil {
		return script.QuestNotStarted, ""
	}
	for _, p := range q.progress {
		if p.id == progress {
			text = p.text
		}
	}
	return script.QuestStatus(q.Status), text
}

// QuestStatus is the port of client/Character.java getQuestStatus.
func (t *npcTalk) QuestStatus(quest int32) script.QuestStatus {
	status, _ := t.questNow(quest, 0)
	return status
}

// QuestProgress is the port of scripting/AbstractPlayerInteraction.java getQuestProgress.
// The info number is known only for started quests.
func (t *npcTalk) QuestProgress(quest, infoNumber int32) string {
	status, text := t.questNow(quest, infoNumber)
	if infoNumber > 0 && status == script.QuestStarted && int32(t.s.srv.data.Quest(int16(quest)).InfoNumber) == infoNumber {
		_, text = t.questNow(infoNumber, 0)
	}
	return text
}

// ContainsAreaInfo is the port of client/Character.java containsAreaInfo.
func (t *npcTalk) ContainsAreaInfo(area int16, info string) bool {
	for _, a := range t.p.Areas {
		if a.Area == area {
			return strings.Contains(a.Info, info)
		}
	}
	return false
}

// MapID returns the id of the map the player is on.
func (t *npcTalk) MapID() int32 {
	return t.p.Map.ID()
}

// MapContainsNPC is the port of server/maps/MapleMap.java containsNPC.
func (t *npcTalk) MapContainsNPC(npc int32) bool {
	for _, n := range t.s.npcsHere() {
		if n.id == npc {
			return true
		}
	}
	return false
}

// BroadcastToMap is the port of server/maps/MapleMap.java broadcastMessage(Packet).
func (t *npcTalk) BroadcastToMap(payload []byte) {
	w := rawPacket(payload)
	t.s.srv.mu.Lock()
	defer t.s.srv.mu.Unlock()
	t.s.srv.onMap(t.p, func(o *member, _ *view) { o.send(w) })
}

// PlayerCount is the port of scripting/AbstractPlayerInteraction.java getPlayerCount.
func (t *npcTalk) PlayerCount(mapID int32) int32 {
	t.s.srv.mu.Lock()
	defer t.s.srv.mu.Unlock()
	n := int32(0)
	for _, o := range t.s.srv.players {
		if o.world == t.p.world && o.channel == t.p.channel && o.now.Load().mapID == mapID {
			n++
		}
	}
	return n
}

// SetNPCCooldown is told when a conversation ends.
func (t *npcTalk) SetNPCCooldown(at time.Time) { t.cooldown = at }

// SetCS does nothing: there is no crafting to end.
func (t *npcTalk) SetCS(bool) {}

// FlushDelayedQuestUpdates does nothing: no quest changes during a conversation.
func (t *npcTalk) FlushDelayedQuestUpdates() {}

// The methods of script.Player that would change something. See refuse.

// GainExp is not ported yet.
func (t *npcTalk) GainExp(int32) { t.refuse() }

// GainFame is not ported yet.
func (t *npcTalk) GainFame(int32) { t.refuse() }

// GainMeso is not ported yet.
func (t *npcTalk) GainMeso(int32) { t.refuse() }

// ChangeMap is not ported yet.
func (t *npcTalk) ChangeMap(int32) { t.refuse() }

// ChangeMapToPortal is not ported yet.
func (t *npcTalk) ChangeMapToPortal(int32, int32) { t.refuse() }

// ChangeMapToPortalName is not ported yet.
func (t *npcTalk) ChangeMapToPortalName(int32, string) { t.refuse() }

// WarpEveryone is not ported yet.
func (t *npcTalk) WarpEveryone(int32) { t.refuse() }

// CanHoldAll is not ported yet. Scripts ask it before they give items.
func (t *npcTalk) CanHoldAll([]script.ItemStack) bool { t.refuse(); return false }

// CanHoldAfterRemoving is not ported yet.
func (t *npcTalk) CanHoldAfterRemoving(script.ItemStack, int32, int32) bool {
	t.refuse()
	return false
}

// AddItem is not ported yet.
func (t *npcTalk) AddItem(script.ItemStack, bool, int64) bool { t.refuse(); return false }

// RemoveItem is not ported yet.
func (t *npcTalk) RemoveItem(int32, int32) { t.refuse() }

// RemoveEquipped is not ported yet.
func (t *npcTalk) RemoveEquipped(int32, int32) { t.refuse() }

// SetQuestProgress is not ported yet.
func (t *npcTalk) SetQuestProgress(int32, int32, string) { t.refuse() }

// ForceStartQuest is not ported yet.
func (t *npcTalk) ForceStartQuest(int32, int32) bool { t.refuse(); return false }

// ForceCompleteQuest is not ported yet.
func (t *npcTalk) ForceCompleteQuest(int32, int32) bool { t.refuse(); return false }

// UpdateAreaInfo is not ported yet.
func (t *npcTalk) UpdateAreaInfo(int16, string) { t.refuse() }

// BlockPortal is not ported yet.
func (t *npcTalk) BlockPortal(string) { t.refuse() }

// UnblockPortal is not ported yet.
func (t *npcTalk) UnblockPortal(string) { t.refuse() }

// SaveLocation is not ported yet.
func (t *npcTalk) SaveLocation(string) { t.refuse() }

// SavedLocation is not ported yet. It also clears what it returns.
func (t *npcTalk) SavedLocation(string) int32 { t.refuse(); return 0 }
