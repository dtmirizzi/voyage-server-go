package script

import (
	"math"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// PacketSink receives the packets that scripts send to their player, opcode first and not
// yet encrypted. Counterpart of client/Client.java sendPacket.
type PacketSink interface {
	SendPacket(payload []byte)
}

// Player is what scripts need of client/Character.java. Its methods do all that the Java
// ones do, sending their own packets included; the comments name the Java method where the
// Go name does not.
type Player interface {
	Stats
	Warper
	MesoHolder
	ItemHolder
	QuestHolder
	Field
	PortalMemory
	Conversant
}

// Stats is who the player is.
type Stats interface {
	ID() int32
	Name() string
	Gender() int32
	Level() int32
	JobID() int32 // getJob().getId()
	GainExp(amount int32)
	GainFame(delta int32)
	// QuestExpRate is the multiplier of server/quest/actions/ExpAction.java runAction:
	// getExpRate, or getQuestExpRate if USE_QUEST_RATE is set.
	QuestExpRate() int32
	IsPartyLeader() bool
}

// Warper moves the player. Port of the Character.java changeMap overloads.
type Warper interface {
	ChangeMap(mapID int32)
	ChangeMapToPortal(mapID, portalID int32)
	ChangeMapToPortalName(mapID int32, portal string)
}

// MesoHolder is the player's money.
type MesoHolder interface {
	Meso() int32
	GainMeso(amount int32)
	// QuestMesoRate is the multiplier of server/quest/actions/MesoAction.java runAction:
	// getMesoRate, or getQuestMesoRate if USE_QUEST_RATE is set.
	QuestMesoRate() int32
}

// ItemStack is an amount of one item.
type ItemStack struct {
	ID       int32
	Quantity int16
}

// ItemHolder is the player's inventory.
type ItemHolder interface {
	ItemQuantity(itemID int32, checkEquipped bool) int32
	HaveItemWithID(itemID int32, checkEquipped bool) bool
	// CanHoldAll is client/inventory/Inventory.java checkSpots.
	CanHoldAll(items []ItemStack) bool
	// CanHoldAfterRemoving is AbstractPlayerInteraction.java canHoldAllAfterRemoving.
	CanHoldAfterRemoving(item ItemStack, removeID, removeQuantity int32) bool
	// AddItem makes the item and adds it, or returns false if there is no space. It is the
	// quantity >= 0 half of AbstractPlayerInteraction.java gainItem, without its messages.
	// expires is in milliseconds from now, and negative for never.
	AddItem(item ItemStack, randomStats bool, expires int64) bool
	// RemoveItem and RemoveEquipped are InventoryManipulator.java removeById with fromDrop
	// set, for the item's own inventory and for the worn equipment.
	RemoveItem(itemID, quantity int32)
	RemoveEquipped(itemID, quantity int32)
}

// QuestStatus is client/QuestStatus.java Status.
type QuestStatus int32

// The values of client/QuestStatus.java Status.
const (
	QuestUndefined  QuestStatus = -1
	QuestNotStarted QuestStatus = 0
	QuestStarted    QuestStatus = 1
	QuestCompleted  QuestStatus = 2
)

// QuestHolder is the player's quest log.
type QuestHolder interface {
	QuestStatus(quest int32) QuestStatus
	// QuestProgress is AbstractPlayerInteraction.java getQuestProgress, which redirects a
	// quest's own info number to the quest of that number.
	QuestProgress(quest, infoNumber int32) string
	SetQuestProgress(quest, infoNumber int32, progress string)
	// ForceStartQuest and ForceCompleteQuest are server/quest/Quest.java forceStart and
	// forceComplete.
	ForceStartQuest(quest, npc int32) bool
	ForceCompleteQuest(quest, npc int32) bool
	ContainsAreaInfo(area int16, info string) bool
	GetAreaInfo(area int16) string
	UpdateAreaInfo(area int16, info string)
	// QuestNoRecord is AbstractPlayerInteraction.java getQuestNoRecord: the status of a
	// quest, without creating it if it does not exist.
	QuestNoRecord(quest int32) QuestStatus
	// ResetAllQuestProgress is AbstractPlayerInteraction.java resetAllQuestProgress.
	ResetAllQuestProgress(quest int32)
	// ResetQuestProgress is AbstractPlayerInteraction.java resetQuestProgress.
	ResetQuestProgress(quest, infoNumber int32)
	// RaiseQuestMobCount is client/Character.java raiseQuestMobCount.
	RaiseQuestMobCount(mobID int32)
}

// Field is the map the player is on.
type Field interface {
	MapID() int32
	MapContainsNPC(npc int32) bool
	// BroadcastToMap is getMap().broadcastMessage(packet): the player gets it too.
	BroadcastToMap(payload []byte)
	WarpEveryone(mapID int32)
	// PlayerCount is the number of players on any map of the channel.
	PlayerCount(mapID int32) int32
}

// PortalMemory is what the player remembers of portals and places.
type PortalMemory interface {
	BlockPortal(script string)
	UnblockPortal(script string)
	SaveLocation(kind string)
	SavedLocation(kind string) int32 // getSavedLocation, which also clears it
}

// Conversant is told that a conversation ended.
type Conversant interface {
	SetCS(crafting bool)
	SetNPCCooldown(at time.Time)
	FlushDelayedQuestUpdates()
}

// interaction is the API that all scripts have.
// Port of scripting/AbstractPlayerInteraction.java.
type interaction struct {
	manager *Manager
	client  *Client
	// questNPC is the NPC of quest changes for which the script names none. It stands in
	// for the overrides of startQuest and its kin in NPCConversationManager.java.
	questNPC int32
}

func (i *interaction) player() Player {
	return i.client.Player
}

func (i *interaction) send(w *packet.Writer) {
	i.client.send(w)
}

func (i *interaction) broadcast(w *packet.Writer) {
	i.player().BroadcastToMap(w.Bytes())
}

// methods lists the ported methods of AbstractPlayerInteraction.java by their Java names.
func (i *interaction) methods() methods {
	p := i.player()
	m := notPorted(interactionNotPorted)
	self := []any{func() handle { return i.manager.character(i.client) }}
	return m.extend(i.mapMethods()).extend(i.partyMethods()).extend(i.eventMethods()).extend(i.extraMethods()).extend(i.expeditionMethods()).extend(i.pqMethods()).extend(i.lastMethods()).extend(i.upstreamMethods()).extend(i.weddingMethods()).extend(methods{
		"getPlayer":    self,
		"getClient":    {func() handle { return i.manager.clientHandle(i.client) }},
		"c":            {property(func() any { return i.manager.clientHandle(i.client) })},
		"getChar":      self,
		"getJobId":     {p.JobID},
		"getJob":       {func() handle { return jobHandle(p.JobID()) }},
		"getLevel":     {p.Level},
		"getMapId":     {p.MapID},
		"getHourOfDay": {func() int32 { return int32(i.manager.now().Hour()) }},
		"getCurrentTime": {func() int64 {
			return i.manager.now().UnixMilli()
		}},
		"isLeader":       {p.IsPartyLeader},
		"isPartyLeader":  {p.IsPartyLeader},
		"getPlayerCount": {p.PlayerCount},
		"gainFame":       {p.GainFame},

		"warp":    {p.ChangeMap, p.ChangeMapToPortal, p.ChangeMapToPortalName},
		"warpMap": {p.WarpEveryone},
		"resetMap": {func(mapid int32) {
			if host, ok := p.(MapHost); ok {
				if where := i.warpMap(host)(mapid); where != nil {
					if change, ok := where.(MapChanger); ok {
						change.ResetReactors()
						change.KillAllMonsters()
						change.ClearDrops()
					}
				}
			}
		}},

		"hasItem":         {i.haveOne, i.haveItem},
		"haveItem":        {i.haveOne, i.haveItem},
		"getItemQuantity": {func(id int32) int32 { return p.ItemQuantity(id, false) }},
		"haveItemWithId": {
			func(id int32) bool { return p.HaveItemWithID(id, false) },
			p.HaveItemWithID,
		},
		"canHold": {
			func(id int32) bool { return i.canHold(id, 1) },
			i.canHold,
			func(id, quantity, removeID, removeQuantity int32) bool {
				return p.CanHoldAfterRemoving(ItemStack{id, int16(quantity)}, removeID, removeQuantity)
			},
		},
		"canHoldAll": {
			func(ids []int32) bool {
				ones := make([]int32, len(ids))
				for n := range ones {
					ones[n] = 1
				}
				return i.canHoldAll(ids, ones)
			},
			i.canHoldAll,
		},
		// The overloads that return an Item in Java return nothing here.
		"gainItem": {
			func(id int32) { i.gainItem(id, 1, false, true, -1) },
			func(id int32, quantity int16) { i.gainItem(id, quantity, false, true, -1) },
			func(id int32, show bool) { i.gainItem(id, 1, false, show, -1) },
			func(id int32, quantity int16, show bool) { i.gainItem(id, quantity, false, show, -1) },
			func(id int32, quantity int16, randomStats, show bool) {
				i.gainItem(id, quantity, randomStats, show, -1)
			},
			i.gainItem,
		},
		"removeAll": {i.removeAll},

		"getQuestStatus":   {func(id int32) int32 { return int32(p.QuestStatus(id)) }},
		"isQuestCompleted": {func(id int32) bool { return p.QuestStatus(id) == QuestCompleted }},
		"isQuestStarted":   {func(id int32) bool { return p.QuestStatus(id) == QuestStarted }},
		"isQuestActive":    {func(id int32) bool { return p.QuestStatus(id) == QuestStarted }},
		"getQuestProgress": {
			func(id int32) string { return p.QuestProgress(id, 0) },
			p.QuestProgress,
		},
		"getQuestProgressInt": {
			func(id int32) int32 { return i.questProgressInt(id, 0) },
			i.questProgressInt,
		},
		"setQuestProgress": {
			func(id, progress int32) { p.SetQuestProgress(id, 0, strconv.Itoa(int(progress))) },
			func(id int32, progress string) { p.SetQuestProgress(id, 0, progress) },
			func(id, info, progress int32) { p.SetQuestProgress(id, info, strconv.Itoa(int(progress))) },
			p.SetQuestProgress,
		},
		"startQuest":         {i.startQuest, p.ForceStartQuest},
		"forceStartQuest":    {i.startQuest, p.ForceStartQuest},
		"completeQuest":      {i.completeQuest, p.ForceCompleteQuest},
		"forceCompleteQuest": {i.completeQuest, p.ForceCompleteQuest},
		"containsAreaInfo":   {p.ContainsAreaInfo},
		"getAreaInfo":        {p.GetAreaInfo},
		"updateAreaInfo": {func(area int16, info string) {
			p.UpdateAreaInfo(area, info)
			i.send(enableActions())
		}},
		"getQuestNoRecord":      {func(id int32) int32 { return int32(p.QuestNoRecord(id)) }},
		"resetAllQuestProgress": {func(id int32) { p.ResetAllQuestProgress(id) }},
		"resetQuestProgress":    {func(id, info int32) { p.ResetQuestProgress(id, info) }},

		"openNpc": {
			func(npc int32) { i.openNPC(npc, nil) },
			i.openNPC,
		},
		"npcTalk": {func(npc int32, message string) {
			i.send(npcTalk(npc, talkSay, message, buttonsOk, 0))
		}},

		"playerMessage": {func(kind int32, message string) { i.send(serverNotice(kind, message)) }},
		"dropMessage":   {func(kind int32, message string) { i.send(serverNotice(kind, message)) }},
		"message":       {func(message string) { i.send(serverNotice(5, message)) }},
		"mapMessage":    {func(kind int32, message string) { i.broadcast(serverNotice(kind, message)) }},

		"mapEffect":         {func(path string) { i.send(environmentChange(path, 3)) }},
		"mapSound":          {func(path string) { i.send(environmentChange(path, 4)) }},
		"showEffect":        {func(path string) { i.send(environmentChange(path, 3)) }},
		"playSound":         {func(sound string) { i.broadcast(environmentChange(sound, 4)) }},
		"changeMusic":       {func(song string) { i.broadcast(environmentChange(song, 6)) }},
		"environmentChange": {func(env string, mode int32) { i.broadcast(environmentChange(env, mode)) }},

		"showIntro": {func(path string) { i.send(showIntro(path)) }},
		"showInfo": {func(path string) {
			i.send(showInfo(path))
			i.send(enableActions())
		}},
		"showInstruction": {func(message string, width, height int32) {
			i.send(hint(message, width, height))
			i.send(enableActions())
		}},
		"showInfoText":   {func(message string) { i.send(showInfoText(message)) }},
		"earnTitle":      {func(message string) { i.send(earnTitle(message)) }},
		"disableMinimap": {func() { i.send(disableMinimap()) }},
		"enableActions":  {func() { i.send(enableActions()) }},
		"openUI":         {func(ui int8) { i.send(openUI(ui)) }},
		"lockUI": {func() {
			i.send(disableUI(true))
			i.send(lockUI(true))
		}},
		"unlockUI": {func() {
			i.send(disableUI(false))
			i.send(lockUI(false))
		}},

		"spawnGuide":   {func() { i.send(spawnGuide(true)) }},
		"removeGuide":  {func() { i.send(spawnGuide(false)) }},
		"displayGuide": {func(num int32) { i.send(showInfo("UI/tutorial.img/" + strconv.Itoa(int(num)))) }},
		"talkGuide":    {func(message string) { i.send(talkGuide(message)) }},
		"guideHint":    {func(hint int32) { i.send(guideHint(hint)) }},
		"goDojoUp":     {func() { i.send(dojoWarpUp()) }},

		// Direction methods — shared by ms, cm, and pi.
		"setDirectionStatus": {func(enable bool) {
			i.send(lockUI(enable))
			i.send(disableUI(enable))
			i.send(getDirectionStatus(enable))
		}},
		"lockUI2": {func() {
			i.send(lockUI(true))
			i.send(disableUI(true))
		}},
		"setDirectionMode": {func(enable bool) {
			i.send(lockUI(enable))
			i.send(disableUI(enable))
		}},
		"setDirection": {func(n int32) {
			// Stores the direction value; the client uses the lockUI/disableUI packets.
		}},
		"setStandAloneMode": {func(enable bool) {
			i.send(lockUI(enable))
			i.send(disableUI(enable))
		}},
		"sendDirectionInfo": {
			func(kind, value int32) { i.send(getDirectionInfo(int(kind), value)) },
			func(data string, value, x, y, a, b int32) { i.send(getDirectionStringInfo(data, value, x, y, a, b)) },
		},
		"startDirection": {func(name string) {
			if host, ok := i.player().(interface{ RunMapScript(string) }); ok {
				host.RunMapScript("onUserEnter/" + name)
			}
		}},

		"numberWithCommas":           {numberWithCommas},
		"getFirstJobStatRequirement": {firstJobStatRequirement},
	})
}

func (i *interaction) haveOne(id int32) bool {
	return i.haveItem(id, 1)
}

func (i *interaction) haveItem(id, quantity int32) bool {
	return i.player().ItemQuantity(id, false) >= quantity
}

func (i *interaction) canHold(id, quantity int32) bool {
	return i.canHoldAll([]int32{id}, []int32{quantity})
}

// Port of AbstractPlayerInteraction.java canHoldAll, which cuts quantities to a short.
func (i *interaction) canHoldAll(ids, quantities []int32) bool {
	items := make([]ItemStack, min(len(ids), len(quantities)))
	for n := range items {
		items[n] = ItemStack{ids[n], int16(quantities[n])}
	}
	return i.player().CanHoldAll(items)
}

// Port of AbstractPlayerInteraction.java gainItem(int, short, boolean, boolean, long, Pet)
// without a pet to evolve.
func (i *interaction) gainItem(id int32, quantity int16, randomStats, show bool, expires int64) {
	if quantity >= 0 {
		if !i.player().AddItem(ItemStack{id, quantity}, randomStats, expires) {
			i.send(serverNotice(1, "Your inventory is full. Please remove an item from your "+inventoryTypeName(id)+" inventory."))
			return
		}
	} else {
		i.player().RemoveItem(id, -int32(quantity))
	}
	if show {
		i.send(showItemGain(id, quantity))
	}
}

// Port of AbstractPlayerInteraction.java removeAll.
func (i *interaction) removeAll(id int32) {
	p := i.player()
	possessed := p.ItemQuantity(id, false)
	equipped := p.ItemQuantity(id, true) - possessed
	if possessed > 0 {
		p.RemoveItem(id, possessed)
		i.send(showItemGain(id, int16(-possessed)))
	}
	if inventoryTypeName(id) == "EQUIP" && equipped > 0 {
		p.RemoveEquipped(id, 1)
		i.send(showItemGain(id, -1))
	}
}

// Port of AbstractPlayerInteraction.java getQuestProgressInt.
func (i *interaction) questProgressInt(quest, infoNumber int32) int32 {
	n, err := strconv.ParseInt(i.player().QuestProgress(quest, infoNumber), 10, 32)
	if err != nil {
		return 0
	}
	return int32(n)
}

func (i *interaction) startQuest(quest int32) bool {
	return i.player().ForceStartQuest(quest, i.questNPC)
}

func (i *interaction) completeQuest(quest int32) bool {
	return i.player().ForceCompleteQuest(quest, i.questNPC)
}

// openNPC does nothing while an NPC conversation is open.
// Port of AbstractPlayerInteraction.java openNpc(int, String).
func (i *interaction) openNPC(npc int32, script *string) {
	if i.manager.inNPCConversation(i.client) {
		return
	}
	i.client.lastNPCClick = 0
	name := ""
	if script != nil {
		name = *script
	}
	i.manager.StartNPC(i.client, npc, -1, name)
}

// Conversation is a dialog between a player and an NPC, the "cm" of NPC scripts and the
// "im" of item scripts. Port of scripting/npc/NPCConversationManager.java.
type Conversation struct {
	interaction
	npc        int32
	npcOID     int32
	scriptName string
	itemScript bool
	getText    *string
	unported   []string // what its script mentions that is not ported
	end        func()   // dispose, which QuestConversation overrides
}

func newConversation(m *Manager, c *Client, npc, oid int32, scriptName string, itemScript bool) *Conversation {
	cm := &Conversation{
		interaction: interaction{manager: m, client: c, questNPC: npc},
		npc:         npc,
		npcOID:      oid,
		scriptName:  scriptName,
		itemScript:  itemScript,
	}
	cm.end = func() {
		m.disposeNPC(cm)
		cm.send(enableActions())
	}
	return cm
}

// NPC returns the id of the NPC.
func (cm *Conversation) NPC() int32 {
	return cm.npc
}

// SetGetText stores what the player typed, for the script to read with getText.
// Port of NPCConversationManager.java setGetText.
func (cm *Conversation) SetGetText(text string) {
	cm.getText = &text
}

// Dispose ends the conversation, as the script's own dispose call does.
// Port of NPCConversationManager.java dispose.
func (cm *Conversation) Dispose() {
	cm.end()
}

// say returns the overloads of a dialog method: with and without a speaker.
func (cm *Conversation) say(msgType int, buttons []byte) []any {
	// A script may pass undefined, which reaches a Java String parameter as null.
	text := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	return []any{
		func(s string) { cm.send(npcTalk(cm.npc, msgType, s, buttons, 0)) },
		func(s *string) { cm.send(npcTalk(cm.npc, msgType, text(s), buttons, 0)) },
		func(s string, speaker int8) { cm.send(npcTalk(cm.npc, msgType, s, buttons, speaker)) },
		func(s *string, speaker int8) { cm.send(npcTalk(cm.npc, msgType, text(s), buttons, speaker)) },
	}
}

// methods adds the ported methods of NPCConversationManager.java.
func (cm *Conversation) methods() methods {
	p := cm.player()
	return cm.interaction.methods().extend(notPorted(conversationNotPorted)).extend(cm.extraMethods()).extend(methods{
		"getJobName":     {jobName},
		"getNpc":         {cm.NPC},
		"getNpcObjectId": {func() int32 { return cm.npcOID }},
		"getScriptName": {func() *string {
			if cm.scriptName == "" {
				return nil
			}
			return &cm.scriptName
		}},
		"isItemScript":    {func() bool { return cm.itemScript }},
		"resetItemScript": {func() { cm.itemScript = false }},
		"dispose":         {cm.Dispose},

		"sendNext":          cm.say(talkSay, buttonsNext),
		"sendPrev":          cm.say(talkSay, buttonsPrev),
		"sendNextPrev":      cm.say(talkSay, buttonsNextPrev),
		"sendOk":            cm.say(talkSay, buttonsOk),
		"sendYesNo":         cm.say(talkYesNo, nil),
		"sendAcceptDecline": cm.say(talkAcceptDecline, nil),
		"sendSimple":        cm.say(talkSimple, nil),
		"sendStyle":         {cm.sendStyle},
		"sendGetNumber": {func(text string, def, minimum, maximum int32) {
			cm.send(npcTalkNumber(cm.npc, text, def, minimum, maximum))
		}},
		"sendGetText":           {func(text string) { cm.send(npcTalkText(cm.npc, text, "")) }},
		"sendDimensionalMirror": {func(text string) { cm.send(dimensionalMirror(text)) }},
		"setGetText":            {cm.SetGetText},
		"getText":               {func() *string { return cm.getText }},

		"getMeso": {p.Meso},
		"gainMeso": {
			p.GainMeso,
			func(gain float64) { p.GainMeso(javaInt(gain)) },
		},
		"gainExp":      {p.GainExp},
		"itemQuantity": {func(id int32) int32 { return p.ItemQuantity(id, false) }},
		"getName":      {p.Name},
		"getGender":    {p.Gender},
		"showEffect":   {func(effect string) { cm.broadcast(environmentChange(effect, 3)) }},
		"mapClock":     {func(seconds int32) { cm.broadcast(clock(seconds)) }},
		"cpqCalcAvgLvl": {func(mapid int32) int32 {
			if host, ok := p.(MapHost); ok {
				if where := cm.warpMap(host)(mapid); where != nil {
					players := where.Players()
					if len(players) == 0 {
						return 0
					}
					sum := int32(0)
					for _, c := range players {
						sum += c.Player.Level()
					}
					return sum / int32(len(players))
				}
			}
			return 0
		}},
		"forceStartReactor": {func(mapID, reactorID int32) {
			// Find the map and force-hit the reactor by type ID.
			var where Map
			if host, ok := p.(MapHost); ok {
				if in := cm.eventInstance(); in != nil {
					where = in.Map(mapID)
				} else {
					where = host.WarpMap(mapID)
				}
			}
			if where == nil {
				return
			}
			for _, o := range where.Objects(Reactors) {
				if o.ID == reactorID {
					if change, ok := where.(MapChanger); ok {
						change.ForceReactor(o.OID, 1)
					}
					break
				}
			}
		}},
	})
}

// Port of NPCConversationManager.java sendStyle. An empty list would crash the client.
func (cm *Conversation) sendStyle(text string, styles []int32) {
	if len(styles) > 0 {
		cm.send(npcTalkStyle(cm.npc, text, styles))
		return
	}
	cm.send(npcTalk(cm.npc, talkSay, "Sorry, there are no options of cosmetics available for you here at the moment.", buttonsOk, 0))
	cm.Dispose()
}

// QuestConversation is the dialog of a scripted quest, the "qm" of quest scripts.
// Port of scripting/quest/QuestActionManager.java.
type QuestConversation struct {
	*Conversation
	quest int16
	start bool
}

func newQuestConversation(m *Manager, c *Client, quest int16, npc int32, start bool) *QuestConversation {
	qm := &QuestConversation{
		Conversation: newConversation(m, c, npc, -1, "", false),
		quest:        quest,
		start:        start,
	}
	// Unlike cm.dispose, it does not send enableActions.
	qm.end = func() { m.disposeQuest(qm) }
	return qm
}

// Quest returns the id of the quest.
func (qm *QuestConversation) Quest() int16 {
	return qm.quest
}

// IsStart tells whether the quest is being started, rather than completed. It decides
// between Manager.StartQuestAction and Manager.EndQuestAction for the player's answers.
func (qm *QuestConversation) IsStart() bool {
	return qm.start
}

// methods adds the methods of QuestActionManager.java.
func (qm *QuestConversation) methods() methods {
	p := qm.player()
	quest := int32(qm.quest)
	m := qm.Conversation.methods().extend(notPorted(questNotPorted))
	start := func() bool { return qm.startQuest(quest) }
	complete := func() bool { return qm.completeQuest(quest) }
	m["forceStartQuest"] = append(m["forceStartQuest"], start)
	m["forceCompleteQuest"] = append(m["forceCompleteQuest"], complete)
	m["startQuest"] = append(m["startQuest"], func() { start() })
	m["completeQuest"] = append(m["completeQuest"], func() { complete() })
	if names, ok := qm.manager.quests.(GameNames); ok {
		m["getMedalName"] = []any{func() *string {
			if name, ok := names.ItemName(names.MedalItem(qm.quest)); ok {
				return &name
			}
			return nil
		}}
	}
	return m.extend(methods{
		"getQuest": {func() int32 { return quest }},
		"isStart":  {qm.IsStart},
		"gainExp":  {func(gain int32) { p.GainExp(gain * p.QuestExpRate()) }},
		// MesoAction.java runAction multiplies only gains. QuestActionManager.java overrides
		// gainMeso(int) and not gainMeso(Double), so a fraction escapes the rate.
		"gainMeso": {
			func(gain int32) {
				if gain >= 0 {
					gain *= p.QuestMesoRate()
				}
				p.GainMeso(gain)
			},
			func(gain float64) { p.GainMeso(javaInt(gain)) },
		},
	})
}

// Portal is the portal a script runs for, the part of server/maps/Portal.java it can see.
type Portal struct {
	ID         int32
	Name       string
	ScriptName string
}

// portalMethods lists the methods of the "pi" of portal scripts.
// Port of scripting/portal/PortalPlayerInteraction.java.
func portalMethods(m *Manager, c *Client, portal Portal) methods {
	i := &interaction{manager: m, client: c, questNPC: npcMapleAdministrator}
	h := i.methods().extend(notPorted(portalNotPorted))
	// PortalPlayerInteraction itself has these two, whatever the player is, so a
	// portal script may always call them.
	if host, ok := c.Player.(interface{ HasLevel30Character() bool }); ok {
		h["hasLevel30Character"] = []any{host.HasLevel30Character}
	}
	if host, ok := c.Player.(interface{ RunMapScript(string) }); ok {
		h["runMapScript"] = []any{func() { host.RunMapScript("onUserEnter/" + portal.ScriptName) }}
	}
	return h.extend(methods{
		"getPortal": {func() methods {
			return methods{
				"getId":         {func() int32 { return portal.ID }},
				"getName":       {func() string { return portal.Name }},
				"getScriptName": {func() string { return portal.ScriptName }},
			}
		}},
		"blockPortal":     {func() { c.Player.BlockPortal(portal.ScriptName) }},
		"unblockPortal":   {func() { c.Player.UnblockPortal(portal.ScriptName) }},
		"playPortalSound": {func() { c.send(showSpecialEffect(7)) }},
	})
}

// inventoryTypeName is the name() of constants/inventory/ItemConstants.java getInventoryType.
func inventoryTypeName(itemID int32) string {
	switch int8(itemID / 1000000) {
	case 1:
		return "EQUIP"
	case 2:
		return "USE"
	case 3:
		return "SETUP"
	case 4:
		return "ETC"
	case 5:
		return "CASH"
	}
	return "UNDEFINED"
}

// javaInt is Double.intValue: it cuts the fraction, saturates, and makes NaN 0.
func javaInt(f float64) int32 {
	switch {
	case math.IsNaN(f):
		return 0
	case f >= math.MaxInt32:
		return math.MaxInt32
	case f <= math.MinInt32:
		return math.MinInt32
	}
	return int32(f)
}

// Port of constants/game/GameConstants.java numberWithCommas, for the UK locale of
// USE_DISPLAY_NUMBERS_WITH_COMMA.
func numberWithCommas(n int32) string {
	digits, sign := strconv.FormatInt(int64(n), 10), ""
	if n < 0 {
		digits, sign = digits[1:], "-"
	}
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return sign + digits
}

// Port of AbstractPlayerInteraction.java getFirstJobStatRequirement.
func firstJobStatRequirement(jobType int32) *string {
	var s string
	switch jobType {
	case 1:
		s = "STR 35"
	case 2:
		s = "INT 20"
	case 3, 4:
		s = "DEX 25"
	case 5:
		s = "DEX 20"
	default:
		return nil
	}
	return &s
}

// notPorted makes methods that panic, so that a script which needs one ends with an error
// that says why and not with "not a function".
func notPorted(names []string) methods {
	m := make(methods, len(names))
	for _, name := range names {
		m[name] = notPortedOverloads
	}
	return m
}

// missing is the first overload of a method that is not ported, which tells QuestGaps.
type missing func()

// isPorted tells whether a method exists and does something.
func (m methods) isPorted(name string) bool {
	overloads, ok := m[name]
	if !ok {
		return false
	}
	_, gap := overloads[0].(missing)
	return !gap
}

// notPortedOverloads takes up to six arguments of any type, the most of any Java overload.
var notPortedOverloads = func() []any {
	fail := missing(func() { panic("this method is not ported yet") })
	return []any{
		fail,
		func(any) { fail() },
		func(_, _ any) { fail() },
		func(_, _, _ any) { fail() },
		func(_, _, _, _ any) { fail() },
		func(_, _, _, _, _ any) { fail() },
		func(_, _, _, _, _, _ any) { fail() },
	}
}()

// The methods that need game objects this repository does not have yet: maps, events,
// parties, guilds, pets, skills, shops, expeditions and the party quests.
var (
	interactionNotPorted = []string{
		"canGetFirstJob", "canHoldAllAfterRemoving", "cancelItem",
		"countAllMonstersOnMap", "countMonster", "createExpedition", "displayAranIntro",
		"endExpedition", "evolvePet", "gainAndEquip",
		"getDriedPets", "getEventInstance", "getEventManager", "getExpedition",
		"getExpeditionMemberNames", "getGuild", "getInventory", "getJailTimeLeft",
		"getMap", "getMarketPortalId", "getParty",
		"getQuestRecord", "getUnclaimedMarriageGifts", "getWarpMap",
		"giveCharacterExp", "givePartyExp", "givePartyItems",
		"isAllReactorState", "isEventLeader", "isGuildLeader", "isLeaderExpedition",
		"removeFromParty", "removeHPQItems", "removePartyItems",
		"resetMapObjects",
		"teachSkill", "useItem", "warpParty", "weakenAreaBoss",
	}
	conversationNotPorted = []string{
		"answerCPQChallenge", "canSpawnPlayerNpc", "cancelCPQLobby",
		"challengeParty", "challengeParty2", "changeJob", "changeJobById",
		"cpqLobby", "cpqLobby2", "startPyramid", "enterPharaohsTomb",
		"displayGuildRanks", "fieldLobbied",
		"fieldLobbied2", "fieldTaken", "fieldTaken2",
		"getAvailableMasteryBooks", "getAvailableSkillBooks", "getCosmeticItem",
		"getEvent", "getItemEffect", "getJobName", "getNamesWhoDropsItem",
		"getPlayerNPCByScriptid", "getSkillBookInfo",
		"isCosmeticEquipped", "isUsingOldPqNpcStyle", "itemExists", "maxMastery",
		"openAdminShop", "openShopNPC", "partyMembersInMap", "resetStats", "sendCPQMapLists",
		"sendCPQMapLists2", "sendDefault",
		"setSkin", "startCPQ",
		"startCPQ2",
	}
	questNotPorted  = []string{"getMedalName"}
	portalNotPorted = []string{}
)
