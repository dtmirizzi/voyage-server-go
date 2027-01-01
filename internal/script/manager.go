package script

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// clickDelay is how long after a click or an answer the next NPC can be clicked.
// Port of client/Client.java canClickNPC.
const clickDelay = 500 // milliseconds

// Loader finds script files.
type Loader struct {
	// CustomsDir is the customs folder of the assets, whose scripts folder overrides
	// ScriptsDir. Empty for none. Port of provider/DataProviderFactory.java customsFolder.
	CustomsDir string
	// ScriptsDir is the server's own scripts folder.
	ScriptsDir string
}

// names lists the scripts of a folder of the server's own, without their ".js".
func (l Loader) names(folder string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(l.ScriptsDir, folder))
	if err != nil {
		return nil, fmt.Errorf("scripts of %s: %w", folder, err)
	}
	var names []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".js"); ok && !e.IsDir() {
			names = append(names, name)
		}
	}
	return names, nil
}

// File returns the file that path (such as "npc/1002000.js") is read from, or "" if there
// is none. Port of scripting/AbstractScriptManager.java scriptFile.
func (l Loader) File(path string) string {
	if l.CustomsDir != "" && !strings.Contains(path, "..") {
		own := filepath.Join(l.CustomsDir, "scripts", path)
		if info, err := os.Stat(own); err == nil && info.Mode().IsRegular() {
			return own
		}
	}
	file := filepath.Join(l.ScriptsDir, path)
	if _, err := os.Stat(file); err != nil {
		return ""
	}
	return file
}

// Load evaluates a script. The error is fs.ErrNotExist if there is no such file.
// Port of scripting/AbstractScriptManager.java getInvocableScriptEngine(String).
func (l Loader) Load(path string) (*Runtime, error) {
	return l.load(path, nil)
}

func (l Loader) load(path string, m *Manager) (*Runtime, error) {
	file := l.File(path)
	if file == "" {
		return nil, fmt.Errorf("script %s: %w", path, fs.ErrNotExist)
	}
	src, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(src) { // Files.newBufferedReader throws MalformedInputException
		return nil, fmt.Errorf("script %s is not UTF-8", path)
	}
	return newRuntime(path, string(src), m)
}

// QuestData is the static quest data that quest scripts depend on, from
// server/quest/Quest.java.
type QuestData interface {
	HasScriptRequirement(quest int16, checkEnd bool) bool
	IsAutoComplete(quest int16) bool
	IsMedalQuest(quest int16) bool // constants/game/GameConstants.java isMedalQuest
}

// Client is a player's session as scripts see it. It is owned by one goroutine, the one
// that handles the player's packets, and so are the calls to Manager for it.
type Client struct {
	Player Player
	Sink   PacketSink

	lastNPCClick int64 // milliseconds; client/Client.java lastNpcClick

	unported []string // see Unported
}

// Unported returns what the NPC or item script that is running now mentions that is not
// ported, see Manager.QuestGaps. It is nil if none is running, or if the server can do all
// that the script asks for. A Player uses it to keep such a script from changing anything,
// as it would stop halfway: with the fare taken and the player still there, say.
func (c *Client) Unported() []string { return c.unported }

func (c *Client) send(w *packet.Writer) {
	c.Sink.SendPacket(w.Bytes())
}

// Manager runs the scripts of all players. It is the port of NPCScriptManager.java,
// QuestScriptManager.java and PortalScriptManager.java, which are singletons in Java.
//
// Every conversation evaluates its script anew and keeps that Runtime, with the script's
// globals, until it is disposed. Java means to cache engines per client, but
// AbstractScriptManager.java getInvocableScriptEngine(String, Client) stores them under
// "npc/1.js" and looks for "scripts/npc/1.js", as resetContext does, so its cache never
// hits. Scripts rely on that: their "var status" starts over with each conversation, even
// when a dispose names another file than the one that ran. The unused cache is left out.
//
// The lock guards the maps and is never held while a script runs.
type Manager struct {
	// Settings may be set before the first conversation.
	Settings Settings
	// Worlds, if set before the first script runs, lets scripts change their world.
	Worlds WorldControl
	// BossLog, set as Worlds is, keeps how often characters have tried a boss.
	BossLog BossLogHost
	// Cannot names methods that the Player has but cannot carry out, see Unported.
	Cannot []string

	loader Loader
	quests QuestData
	log    *slog.Logger
	now    func() time.Time

	mu      sync.Mutex
	npcs    map[*Client]npcSession
	quest   map[*Client]questSession
	portals map[string]*Runtime
}

// The runtime of a session is nil until its script has been loaded.
type npcSession struct {
	cm      *Conversation
	runtime *Runtime
}

type questSession struct {
	qm      *QuestConversation
	runtime *Runtime
}

// NewManager returns a manager with no conversations.
func NewManager(loader Loader, quests QuestData, log *slog.Logger) *Manager {
	return &Manager{
		Settings: defaultSettings(),

		loader:  loader,
		quests:  quests,
		log:     log,
		now:     time.Now,
		npcs:    map[*Client]npcSession{},
		quest:   map[*Client]questSession{},
		portals: map[string]*Runtime{},
	}
}

// load returns nil if the script does not exist or fails, which it logs.
func (m *Manager) load(path string) *Runtime {
	rt, err := m.loader.load(path, m)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			m.log.Warn("script did not load", "path", path, "err", err)
		}
		return nil
	}
	return rt
}

// Port of client/Client.java canClickNPC.
func (m *Manager) canClickNPC(c *Client) bool {
	return c.lastNPCClick+clickDelay < m.now().UnixMilli()
}

// RemoveClickedNPC is client/Client.java removeClickedNPC: the next click is not too soon.
func (m *Manager) RemoveClickedNPC(c *Client) { c.lastNPCClick = 0 }

// HasNPCScript reports whether there is a script npc/<id>.js.
func (m *Manager) HasNPCScript(npc int32) bool {
	return m.load("npc/"+strconv.Itoa(int(npc))+".js") != nil
}

// Port of client/Client.java setClickedNPC.
func (m *Manager) setClickedNPC(c *Client) {
	c.lastNPCClick = m.now().UnixMilli()
}

func (m *Manager) npcSession(c *Client) npcSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.npcs[c]
}

func (m *Manager) setNPCSession(c *Client, s npcSession) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.npcs[c] = s
}

func (m *Manager) questSession(c *Client) questSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.quest[c]
}

func (m *Manager) setQuestSession(c *Client, s questSession) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.quest[c] = s
}

// NPCConversation returns the player's open NPC conversation, or nil.
// Port of NPCScriptManager.java getCM.
func (m *Manager) NPCConversation(c *Client) *Conversation {
	return m.npcSession(c).cm
}

func (m *Manager) inNPCConversation(c *Client) bool {
	return m.NPCConversation(c) != nil
}

// QuestConversation returns the player's open quest conversation, or nil.
// Port of QuestScriptManager.java getQM.
func (m *Manager) QuestConversation(c *Client) *QuestConversation {
	return m.questSession(c).qm
}

// StartNPC opens a conversation with an NPC, ending the one before. It runs npc/<script>.js,
// or npc/<npc>.js if script is empty or has no file, and returns false if there is none.
// oid is the NPC's object id on the map, or -1.
// Port of NPCScriptManager.java start(Client, int, int, String, Character).
func (m *Manager) StartNPC(c *Client, npc, oid int32, script string) bool {
	return m.startNPC(newConversation(m, c, npc, oid, script, false), "cm")
}

// StartNPCWithParty is StartNPC for a script whose start takes the members of a party, as
// cpqchallenge's. Port of NPCScriptManager.java start(String, Client, int, List).
func (m *Manager) StartNPCWithParty(c *Client, npc int32, script string, party []PartyMember) bool {
	return m.startNPC(newConversation(m, c, npc, -1, script, false), "cm", m.members(party))
}

// StartItem opens the conversation of a scripted item, from item/<script>.js.
// Port of NPCScriptManager.java start(Client, ScriptedItem, Character).
func (m *Manager) StartItem(c *Client, npc int32, script string) bool {
	return m.startNPC(newConversation(m, c, npc, -1, script, true), "im")
}

// Java retries a missing start function as start(chr), which looks up the same name again.
func (m *Manager) startNPC(cm *Conversation, global string, args ...any) bool {
	c := cm.client
	m.DisposeNPC(c)
	if !m.canClickNPC(c) {
		c.send(enableActions())
		return true
	}
	m.setNPCSession(c, npcSession{cm: cm})

	var rt *Runtime
	var path string
	if cm.scriptName != "" {
		folder := "npc/"
		if cm.itemScript {
			folder = "item/"
		}
		path = folder + cm.scriptName + ".js"
		rt = m.load(path)
	}
	if rt == nil {
		path = fmt.Sprintf("npc/%d.js", cm.npc)
		rt = m.load(path)
		cm.itemScript = false
	}
	if rt == nil {
		m.DisposeNPC(c)
		return false
	}
	known := cm.methods()
	cm.unported = m.gapsIn(c, m.loader.File(path), known, m.Cannot)
	if len(cm.unported) > 0 {
		m.log.Warn("NPC script needs something that is not ported, so it can't change the player",
			"npc", cm.npc, "path", path, "needs", cm.unported)
	}
	if err := rt.Set(global, known); err != nil {
		m.failNPC(c, cm.npc, err)
		return false
	}
	m.setNPCSession(c, npcSession{cm: cm, runtime: rt})
	m.setClickedNPC(c)
	if err := m.invokeNPC(cm, rt, "start", args...); errors.Is(err, ErrNoFunction) {
		m.log.Error("NPC script has no start", "npc", cm.npc) // Java leaves it open as well
	} else if err != nil {
		m.failNPC(c, cm.npc, err)
		return false
	}
	return true
}

// invokeNPC calls a function of an NPC's script, during which the client knows what the
// script is missing. A script may dispose of its conversation and then go on, and one may
// open another, so this follows the call and not the conversation.
func (m *Manager) invokeNPC(cm *Conversation, rt *Runtime, function string, args ...any) error {
	c := cm.client
	defer func(was []string) { c.unported = was }(c.unported)
	c.unported = cm.unported
	_, err := rt.Invoke(function, args...)
	return err
}

func (m *Manager) failNPC(c *Client, npc int32, err error) {
	m.log.Error("NPC script failed", "npc", npc, "err", err)
	m.DisposeNPC(c)
}

// NPCAction gives the script the player's answer to its last dialog. mode is the button
// (-1 to end the chat, 0 for no or previous, 1 for yes or next), kind is the type of the
// dialog and selection is the choice, or -1. Port of NPCScriptManager.java action.
func (m *Manager) NPCAction(c *Client, mode, kind int8, selection int32) {
	s := m.npcSession(c)
	if s.runtime == nil {
		return
	}
	m.setClickedNPC(c)
	if err := m.invokeNPC(s.cm, s.runtime, "action", mode, kind, selection); err != nil {
		m.failNPC(c, s.cm.npc, err)
	}
}

// DisposeNPC ends the player's NPC conversation, if there is one, and sends nothing.
// Port of NPCScriptManager.java dispose(Client).
func (m *Manager) DisposeNPC(c *Client) {
	if cm := m.NPCConversation(c); cm != nil {
		m.disposeNPC(cm)
	}
}

// disposeNPC ends whatever NPC conversation the player has, even if cm is an older one.
// Port of NPCScriptManager.java dispose(NPCConversationManager).
func (m *Manager) disposeNPC(cm *Conversation) {
	c := cm.client
	c.Player.SetCS(false)
	c.Player.SetNPCCooldown(m.now())
	m.mu.Lock()
	delete(m.npcs, c)
	m.mu.Unlock()
	c.Player.FlushDelayedQuestUpdates()
}

// StartQuest opens the conversation that starts a scripted quest. It does nothing if a
// quest conversation is open. Port of QuestScriptManager.java start(Client, short, int).
func (m *Manager) StartQuest(c *Client, quest int16, npc int32) {
	m.openQuest(newQuestConversation(m, c, quest, npc, true), "start", true)
}

// EndQuest opens the conversation that completes a scripted quest. The quest must be
// started, and its NPC on the player's map unless it completes by itself.
// Port of QuestScriptManager.java end(Client, short, int).
func (m *Manager) EndQuest(c *Client, quest int16, npc int32) {
	if c.Player.QuestStatus(int32(quest)) != QuestStarted ||
		!c.Player.MapContainsNPC(npc) && !m.quests.IsAutoComplete(quest) {
		m.DisposeQuest(c)
		return
	}
	m.openQuest(newQuestConversation(m, c, quest, npc, false), "end", true)
}

// RaiseOpen runs the raiseOpen function of a quest script.
// Port of QuestScriptManager.java raiseOpen.
func (m *Manager) RaiseOpen(c *Client, quest int16, npc int32) {
	m.openQuest(newQuestConversation(m, c, quest, npc, true), "raiseOpen", false)
}

// openQuest is what the three functions above have in common. scripted is false for
// raiseOpen, which does not check the quest data and passes no arguments.
func (m *Manager) openQuest(qm *QuestConversation, function string, scripted bool) {
	c := qm.client
	if m.QuestConversation(c) != nil || !m.canClickNPC(c) {
		return
	}
	m.setQuestSession(c, questSession{qm: qm})
	if scripted && !m.quests.HasScriptRequirement(qm.quest, !qm.start) {
		qm.Dispose()
		return
	}
	rt := m.load(fmt.Sprintf("quest/%d.js", qm.quest))
	if rt == nil && m.quests.IsMedalQuest(qm.quest) {
		rt = m.load("quest/medalQuest.js")
	}
	if rt == nil {
		if scripted {
			m.log.Warn("quest is uncoded", "quest", qm.quest, "function", function)
		}
		qm.Dispose()
		return
	}
	if err := rt.Set("qm", qm.methods()); err != nil {
		m.failQuest(c, qm.quest, err)
		return
	}
	m.setQuestSession(c, questSession{qm: qm, runtime: rt})
	m.setClickedNPC(c)
	var args []any
	if scripted {
		args = []any{int8(1), int8(0), int32(0)}
	}
	if _, err := rt.Invoke(function, args...); err != nil {
		m.failQuest(c, qm.quest, err)
	}
}

func (m *Manager) failQuest(c *Client, quest int16, err error) {
	m.log.Error("quest script failed", "quest", quest, "err", err)
	m.DisposeQuest(c)
}

// StartQuestAction gives a quest-start script the player's answer, as NPCAction does. The
// script's start function takes it. Port of QuestScriptManager.java start(Client, byte, byte, int).
func (m *Manager) StartQuestAction(c *Client, mode, kind int8, selection int32) {
	m.questAction(c, "start", mode, kind, selection)
}

// EndQuestAction is StartQuestAction for a quest-end script.
// Port of QuestScriptManager.java end(Client, byte, byte, int).
func (m *Manager) EndQuestAction(c *Client, mode, kind int8, selection int32) {
	m.questAction(c, "end", mode, kind, selection)
}

func (m *Manager) questAction(c *Client, function string, mode, kind int8, selection int32) {
	s := m.questSession(c)
	if s.runtime == nil {
		return
	}
	m.setClickedNPC(c)
	if _, err := s.runtime.Invoke(function, mode, kind, selection); err != nil {
		m.failQuest(c, s.qm.quest, err)
	}
}

// DisposeQuest ends the player's quest conversation, if there is one.
// Port of QuestScriptManager.java dispose(Client).
func (m *Manager) DisposeQuest(c *Client) {
	if qm := m.QuestConversation(c); qm != nil {
		m.disposeQuest(qm)
	}
}

// Port of QuestScriptManager.java dispose(QuestActionManager, Client).
func (m *Manager) disposeQuest(qm *QuestConversation) {
	c := qm.client
	m.mu.Lock()
	delete(m.quest, c)
	m.mu.Unlock()
	c.Player.SetNPCCooldown(m.now())
	c.Player.FlushDelayedQuestUpdates()
}

// ReloadQuests drops all quest conversations.
// Port of QuestScriptManager.java reloadQuestScripts.
func (m *Manager) ReloadQuests() {
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.quest)
}

// Close ends the player's conversations. It must be called when the player leaves.
// Port of client/Client.java closePlayerScriptInteractions.
func (m *Manager) Close(c *Client) {
	c.lastNPCClick = 0
	m.DisposeNPC(c)
	m.DisposeQuest(c)
}

// EnterPortal runs portal/<ScriptName>.js and returns what its enter function does: whether
// the player went through. It is false if the script is missing or fails.
//
// All players share one Runtime per portal script, so its globals outlive the call, and
// players who enter it at once take turns.
// Port of PortalScriptManager.java executePortalScript.
func (m *Manager) EnterPortal(c *Client, portal Portal) bool {
	rt := m.portalRuntime(portal.ScriptName)
	if rt == nil {
		return false
	}
	result, err := rt.Invoke("enter", portalMethods(m, c, portal))
	if err != nil {
		m.log.Warn("portal script failed", "script", portal.ScriptName, "err", err)
		return false
	}
	// PortalScript.enter returns a boolean, and anything else is a ClassCastException.
	entered, ok := result.(bool)
	if !ok {
		m.log.Warn("portal script did not return a boolean", "script", portal.ScriptName)
	}
	return entered
}

// Port of PortalScriptManager.java getPortalScript. A script that fails is not kept.
func (m *Manager) portalRuntime(name string) *Runtime {
	path := "portal/" + name + ".js"
	m.mu.Lock()
	rt := m.portals[path]
	m.mu.Unlock()
	if rt != nil {
		return rt
	}
	if rt = m.load(path); rt == nil {
		return nil
	}
	if !rt.HasFunction("enter") {
		m.log.Warn("portal script has no enter", "script", name)
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if first := m.portals[path]; first != nil { // another player loaded it meanwhile
		return first
	}
	m.portals[path] = rt
	return rt
}

// Devtest runs run(player) of devtest.js, which a developer writes to try things out.
// Port of client/command/commands/gm6/DevtestCommand.java.
func (m *Manager) Devtest(c *Client) error {
	rt, err := m.loader.load("devtest.js", m)
	if err != nil {
		return err
	}
	_, err = rt.Invoke("run", m.character(c))
	return err
}

// ReloadPortals makes portals read their scripts again.
// Port of PortalScriptManager.java reloadPortalScripts.
func (m *Manager) ReloadPortals() {
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.portals)
}
