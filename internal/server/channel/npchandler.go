package channel

import (
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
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
	mobs    func() *data.Node // String/Mob.img, nil if it can't be read
	book    *questBook
	random  func(n int32) int32 // a number from 0 to below n
	home    string              // the folder that holds scripts, and beside it handbook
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
	book, err := openQuestBook(assetsDir, log)
	if err != nil {
		return nil, err
	}
	loader := script.Loader{CustomsDir: filepath.Join(assetsDir, "customs"), ScriptsDir: scriptsDir}
	scripts := script.NewManager(loader, book, log)
	scripts.Cannot = cannotScript
	return &NPCs{
		GameData: game,
		scripts:  scripts,
		book:     book,
		home:     filepath.Dir(scriptsDir),
		random:   rand.Int32N,
		names: sync.OnceValue(func() *data.Node {
			n, err := strs.GetData("Npc.img")
			if err != nil {
				log.Error("could not read the NPC names", "err", err)
			}
			return n
		}),
		mobs: sync.OnceValue(func() *data.Node {
			n, err := strs.GetData("Mob.img")
			if err != nil {
				log.Error("could not read the monster names", "err", err)
			}
			return n
		}),
	}, nil
}

// mobName returns a monster's name. Port of server/life/LifeFactory.java getMonster.
func (n *NPCs) mobName(id int32) string {
	return data.GetStringPathDefault(strconv.Itoa(int(id))+"/name", n.mobs(), "MISSINGNO")
}

// name returns an NPC's name. Port of server/life/LifeFactory.java getNPC.
func (n *NPCs) name(id int32) string {
	return data.GetStringPathDefault(strconv.Itoa(int(id))+"/name", n.names(), "MISSINGNO")
}

// mapNPC is an NPC on a map. Port of the fields of server/life/NPC.java that are sent.
type mapNPC struct {
	oid, id      int32
	x, y, cy     int
	fh, rx0, rx1 int
	facesRight   bool // the f of the map data is 1
}

// npcMap is a MapHandle that has NPCs.
type npcMap interface{ npcs() []mapNPC }

// npcs returns the NPCs in the order of the map data. It has the same ones all the time, so
// their object ids follow from that; those that scripts add are in npcKeepers. Those that the
// map data hides are among them, as
// sendSpawnData in server/life/NPC.java does not look at that.
// Port of server/maps/MapFactory.java loadLifeFromWz, without the plife table.
func (g gameMap) npcs() []mapNPC {
	list := make([]mapNPC, len(g.m.NPCSpawns))
	for i, n := range g.m.NPCSpawns {
		list[i] = mapNPC{
			oid: firstObjectID + int32(i), id: int32(n.ID),
			x: n.Pos.X, y: n.Pos.Y, cy: n.Cy, fh: n.Foothold, rx0: n.Rx0, rx1: n.Rx1, facesRight: n.F == 1,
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
	return s.srv.npcsOn(s.player.field(), s.player.Map)
}

// showNPCs shows the client the NPCs on its map, in the middle of entering it. Who comes first
// controls them. Then each is shown again, as Java's pass over what is in view does, which is
// the whole map with USE_MAXRANGE on as in config.yaml. srv.mu must be held.
// Port of server/maps/MapleMap.java sendObjectPlacement and server/life/NPC.java
// sendSpawnData.
func (s *session) showNPCs() {
	s.showPlayerNPCs()
	list := s.npcsHere()
	if len(list) == 0 {
		return
	}
	mine := s.srv.npcKeepers.claim(s.player.field(), s.player.member, list)
	for _, n := range list {
		s.send(spawnNPC(n))
		if mine {
			s.send(controlNPC(n))
		}
	}
	for _, n := range list {
		s.send(spawnNPC(n))
	}
}

// npcTalk is a session's side of its conversations. It belongs to the session's goroutine,
// like the player, and scripts run there too, so reading the player takes no lock.
//
// It is the script.Player of the conversations. All scripts can look at the player and
// talk, and change it, see scriptchanges.go.
type npcTalk struct {
	s         *session
	p         *Player
	client    *script.Client
	cooldown  time.Time // when the last conversation ended
	reacting  bool      // the script of a reactor is running
	portaling bool      // going through a portal script (set by enterPortal)
	eventing  bool      // the script of an event is at work
	// remote collects what the event must be told once it is done, see eventPlayer.do.
	remote *[]func()

	// blockedPortals remembers portal script names that are blocked for this player.
	// Port of client/Character.java blockedPortals.
	blockedPortals map[string]bool

	dojoEnergy int32            // of the Mu Lung Dojo
	entered    map[int32]string // the script seen on each map, see ScriptMemory
	festival   int32            // points of the Monster Carnival
	played     int32            // how long its last match lasted, in seconds
	votePoints int32            // as getVotePoints last read them
	arena      *arena           // the match of the Ariant Coliseum that the player is or was in
	pyramid    *pyramid         // the run of Nett's pyramid that the player is in
	tombClock  *time.Timer      // takes it out of Pharaoh Yeti's Tomb
	beauty     *beautyVisit     // the latest visit to a beauty parlour

	delayed []func()      // news about quests, sent when the conversation ends
	timers  []*time.Timer // that end quests with a time limit
}

// game returns the game data, or nil if this server has no conversations and no quests.
func (t *npcTalk) game() *NPCs {
	game, _ := t.s.srv.data.(*NPCs)
	return game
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
	if s.npc != nil {
		if game := s.npc.game(); game != nil {
			game.scripts.Close(s.npc.client)
		}
		for _, timer := range s.npc.timers {
			timer.Stop()
		}
	}
	s.npc = nil
}

// busy reports whether the player is in a conversation.
func (t *npcTalk) busy(game *NPCs) bool {
	return game.scripts.NPCConversation(t.client) != nil || game.scripts.QuestConversation(t.client) != nil
}

// handleNPCTalk starts a conversation with the NPC that was clicked. The NPC must be on
// the player's map; like Java, it does not check how far away the player is.
//
// Not ported: Duey. Java sends nothing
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
		if !talk.busy(game) {
			s.talkToPlayerNPC(game, oid)
		}
		return
	}
	if s.srv.cfg.game().UseDebug {
		s.tell(chat.NoticePinkText, "Talking to NPC "+strconv.Itoa(int(id)))
	}
	if id == npcDuey || talk.busy(game) {
		s.send(chat.EnableActions())
		return
	}
	// hair, faces and skins of the customs folder this NPC gives: offered beside what it
	// does otherwise
	if !s.talkAtParlour(game, id, oid) {
		s.talkToNPC(game, id, oid)
	}
}

// isMapleTV reports whether the NPC is one of the screens, which share a script.
func isMapleTV(game *NPCs, npc int32) bool { return strings.HasSuffix(game.name(npc), "Maple TV") }

// talkToNPC is what an NPC does when talked to: its shop, or its script.
// Port of talk in net/server/channel/handlers/NPCTalkHandler.java.
func (s *session) talkToNPC(game *NPCs, id, oid int32) {
	talk := s.npcTalk()
	// a shop the customs folder gives the NPC opens, unless that folder has a script of its own for it
	if s.srv.adminShopOf(id) != nil && !s.srv.hasOwnScript(id) {
		s.openAdminShop(id)
		return
	}
	started := false
	switch {
	case id >= npcGachaponMin && id <= npcGachaponMax:
		started = game.scripts.StartNPC(talk.client, id, -1, "gachapon")
	case isMapleTV(game, id):
		started = game.scripts.StartNPC(talk.client, id, -1, "mapleTV")
	default:
		started = game.scripts.StartNPC(talk.client, id, oid, "")
	}
	if !started {
		if sh := s.srv.shop(id, true); sh != nil && s.player.shop == nil {
			s.openShop(sh)
			return
		}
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

const cannotYet = "This NPC can't do that yet."

// refuse ends the conversation, by failing the script, and tells the player why. It is for
// what is not ported, and for everything that would change the player in the script of an
// NPC that mentions something of that kind, see script.Client.Unported. If only some of
// such a script worked, it could take the player's mesos and then fail to give what they
// were for. Quest scripts are looked through for that before they start, see
// script.Manager.QuestGaps.
func (t *npcTalk) refuse() {
	t.tell(chat.NoticePinkText, cannotYet)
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

// IsPartyLeader returns whether the player leads their party.
// Port of client/Character.java isPartyLeader.
func (t *npcTalk) IsPartyLeader() bool { return t.s.srv.leadsPartyByID(t.p.Char.ID) }

// leadsPartyByID reports whether a character leads its party.
func (srv *Server) leadsPartyByID(charID int32) bool {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	party := hub.parties[hub.partyByChar[charID]]
	return party != nil && party.leaderID == charID
}

// QuestExpRate is what a quest's exp is multiplied by: the world's exp rate, and with
// USE_QUEST_RATE its quest rate too. Port of server/quest/actions/ExpAction.java.
func (t *npcTalk) QuestExpRate() int32 {
	if t.s.srv.cfg.game().UseQuestRate { // getQuestExpRate has no coupon
		rates := t.s.ch.World().Rates()
		return int32(rates.Exp * rates.Quest)
	}
	return t.s.expRate()
}

// QuestMesoRate is what a quest's mesos are multiplied by: the player's meso rate, or with
// USE_QUEST_RATE the world's meso and quest rates. Port of
// server/quest/actions/MesoAction.java.
func (t *npcTalk) QuestMesoRate() int32 {
	if t.s.srv.cfg.game().UseQuestRate {
		rates := t.s.ch.World().Rates()
		return int32(rates.Meso * rates.Quest)
	}
	return t.s.mesoRate()
}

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
func (t *npcTalk) QuestProgress(quest, infoNumber int32) string {
	status, text := t.questNow(quest, infoNumber)
	if number, _ := t.game().book.def(int16(quest)).infoFor(int32(status)); infoNumber > 0 && int32(number) == infoNumber {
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

// GetAreaInfo is the port of client/Character.java getAreaInfo.
func (t *npcTalk) GetAreaInfo(area int16) string {
	for _, a := range t.p.Areas {
		if a.Area == area {
			return a.Info
		}
	}
	return ""
}

// RaiseQuestMobCount is the port of client/Character.java raiseQuestMobCount.
func (t *npcTalk) RaiseQuestMobCount(mobID int32) {
	// The countForQuests method handles this in mobdamage.go.
	// For now, just note that the quest mob count should be raised.
	t.s.countForQuests(mobID)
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
		if v := o.now.Load(); o.world == t.p.world && o.channel == t.p.channel && v.mapID == mapID && v.instance == 0 {
			n++
		}
	}
	return n
}

// SetNPCCooldown is told when a conversation ends.
func (t *npcTalk) SetNPCCooldown(at time.Time) { t.cooldown = at }

// SetCS does nothing: there is no crafting to end.
func (t *npcTalk) SetCS(bool) {}

// FlushDelayedQuestUpdates is the port of client/Character.java flushDelayedUpdateQuests.
func (t *npcTalk) FlushDelayedQuestUpdates() {
	delayed := t.delayed
	t.delayed = nil
	for _, send := range delayed {
		send()
	}
}
