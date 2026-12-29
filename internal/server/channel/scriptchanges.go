package channel

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The methods of script.Player that change the player. They work for quest and
// reactor scripts only,
// see refuse.

// changing refuses if it is not a quest's or a reactor's script that wants something changed.
func (t *npcTalk) changing() {
	if !t.reacting && !t.portaling && t.game().scripts.QuestConversation(t.client) == nil {
		t.refuse()
	}
}

// GainExp is the port of client/Character.java gainExp(int, true, true).
func (t *npcTalk) GainExp(gain int32) {
	t.changing()
	t.gainExp(gain)
}

// GainFame is the port of client/Character.java gainFame(int).
func (t *npcTalk) GainFame(delta int32) {
	t.changing()
	t.gainFame(delta)
}

// GainMeso is the port of client/Character.java gainMeso(int, true, false, true).
func (t *npcTalk) GainMeso(gain int32) {
	t.changing()
	t.gainMeso(gain)
}

// ChangeMap is the port of client/Character.java changeMap(int).
func (t *npcTalk) ChangeMap(mapID int32) { t.warp(mapID, randomSpawnPoint) }

// ChangeMapToPortal is the port of client/Character.java changeMap(int, int).
func (t *npcTalk) ChangeMapToPortal(mapID, portal int32) {
	t.warp(mapID, func(m *gamemap.Map) *gamemap.Portal { return m.PortalByID(int(portal)) })
}

// ChangeMapToPortalName is the port of client/Character.java changeMap(int, String).
func (t *npcTalk) ChangeMapToPortalName(mapID int32, portal string) {
	t.warp(mapID, func(m *gamemap.Map) *gamemap.Portal { return m.PortalByName(portal) })
}

func (t *npcTalk) warp(mapID int32, choose func(*gamemap.Map) *gamemap.Portal) {
	t.changing()
	if err := t.s.changeMap(mapID, choose); err != nil {
		panic(err)
	}
}

// WarpEveryone is not ported yet.
func (t *npcTalk) WarpEveryone(int32) { t.refuse() }

// CanHoldAll is the port of client/inventory/Inventory.java checkSpots.
func (t *npcTalk) CanHoldAll(items []script.ItemStack) bool {
	t.changing() // scripts ask it before they give items
	return t.canHold(items)
}

// CanHoldAfterRemoving is the port of scripting/AbstractPlayerInteraction.java canHold with
// an item to remove.
func (t *npcTalk) CanHoldAfterRemoving(item script.ItemStack, removeID, removeQuantity int32) bool {
	t.changing()
	return t.canHoldAfterRemoving([]script.ItemStack{item}, []script.ItemStack{{ID: removeID, Quantity: int16(removeQuantity)}})
}

// AddItem is the port of scripting/AbstractPlayerInteraction.java gainItem for a quantity
// of 0 or more. Pets are not ported.
func (t *npcTalk) AddItem(item script.ItemStack, randomStats bool, expires int64) bool {
	t.changing()
	inv := t.p.Char.Inventory(character.ItemInventoryType(item.ID))
	book := t.s.srv.book()
	if inv == nil || !book.itemInfo(item.ID).known {
		panic(fmt.Sprintf("there is no item %d", item.ID))
	}
	if character.IsPet(item.ID) {
		t.refuse()
	}
	if _, ok := t.space(inv, item, 0); !ok {
		return false
	}
	it := character.NewItem(item.ID, 0, item.Quantity)
	if inv.Type() == character.InventoryEquip {
		it = book.newEquip(item.ID)
		if accessory := item.ID >= 1110000 && item.ID < 1140000; accessory && it.Equip.UpgradeSlots <= 0 {
			it.Equip.UpgradeSlots = 3
		}
		if randomStats {
			t.s.srv.randomizeStats(it.Equip)
		}
	}
	if expires >= 0 {
		it.SetExpiration(t.s.srv.now().UnixMilli() + expires)
	}
	if it.Equip != nil {
		return t.addNew(it)
	}
	return t.addStack(book, it, false)
}

// randomizeStats is the port of server/ItemInformationProvider.java randomizeStats.
func (srv *Server) randomizeStats(e *character.Equip) {
	vary := func(limit float64, stats ...*int16) {
		for _, s := range stats {
			if *s != 0 {
				by := int32(min(math.Ceil(float64(*s)*0.1), limit))
				*s += int16(srv.random(by*2+1) - by)
			}
		}
	}
	vary(5, &e.Str, &e.Dex, &e.Int, &e.Luk, &e.MAtk, &e.WAtk, &e.Acc, &e.Avoid, &e.Jump, &e.Speed)
	vary(10, &e.WDef, &e.MDef, &e.HP, &e.MP)
}

// RemoveItem is the port of InventoryManipulator.java removeById for an item's own
// inventory.
func (t *npcTalk) RemoveItem(itemID, quantity int32) {
	t.changing()
	t.remove(character.ItemInventoryType(itemID), itemID, quantity)
}

// RemoveEquipped is RemoveItem for what the player wears.
func (t *npcTalk) RemoveEquipped(itemID, quantity int32) {
	t.changing()
	t.remove(character.InventoryEquipped, itemID, quantity)
}

// SetQuestProgress is the port of client/Character.java setQuestProgress.
func (t *npcTalk) SetQuestProgress(quest, infoNumber int32, progress string) {
	t.changing()
	t.setProgress(quest, infoNumber, progress)
}

// ForceStartQuest is the port of server/quest/Quest.java forceStart.
func (t *npcTalk) ForceStartQuest(quest, npc int32) bool {
	t.changing()
	t.forceStart(int16(quest), npc)
	return true
}

// ForceCompleteQuest is the port of server/quest/Quest.java forceComplete.
func (t *npcTalk) ForceCompleteQuest(quest, npc int32) bool {
	t.changing()
	t.forceComplete(int16(quest), npc)
	return true
}

// QuestNoRecord is the port of AbstractPlayerInteraction.java getQuestNoRecord.
// Returns the quest status without creating the quest if it doesn't exist.
func (t *npcTalk) QuestNoRecord(quest int32) script.QuestStatus {
	q := t.p.quest(int16(quest))
	if q == nil {
		return script.QuestNotStarted
	}
	return script.QuestStatus(q.Status)
}

// ResetAllQuestProgress is the port of AbstractPlayerInteraction.java resetAllQuestProgress.
func (t *npcTalk) ResetAllQuestProgress(quest int32) {
	t.changing()
	q := t.p.quest(int16(quest))
	if q != nil {
		q.ResetAllProgress()
		t.p.unsaved = true
		t.announceQuest(q)
	}
}

// ResetQuestProgress is the port of AbstractPlayerInteraction.java resetQuestProgress.
func (t *npcTalk) ResetQuestProgress(quest, infoNumber int32) {
	t.changing()
	q := t.p.quest(int16(quest))
	if q != nil {
		q.ResetProgress(infoNumber)
		t.p.unsaved = true
		t.announceQuest(q)
	}
}

// UpdateAreaInfo is the port of client/Character.java updateAreaInfo and of
// tools/PacketCreator.java updateAreaInfo.
func (t *npcTalk) UpdateAreaInfo(area int16, info string) {
	t.changing()
	if i := slices.IndexFunc(t.p.Areas, func(a AreaInfo) bool { return a.Area == area }); i >= 0 {
		t.p.Areas[i].Info = info
	} else {
		t.p.Areas = append(t.p.Areas, AreaInfo{Area: area, Info: info})
	}
	t.p.unsaved = true
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO)
	w.WriteByteInt(0x0A)
	w.WriteShort(int(area))
	w.WriteMapleString(info)
	t.s.send(w)
}

// BlockPortal marks a portal as blocked for this player for 4 hours.
// Port of client/Character.java blockPortal.
func (t *npcTalk) BlockPortal(scriptName string) {
	if t.blockedPortals == nil {
		t.blockedPortals = make(map[string]time.Time)
	}
	t.blockedPortals[scriptName] = t.s.srv.now().Add(4 * time.Hour)
}

// UnblockPortal removes a portal block.
// Port of client/Character.java unblockPortal.
func (t *npcTalk) UnblockPortal(scriptName string) {
	delete(t.blockedPortals, scriptName)
}

// isPortalBlocked reports whether a portal script is blocked for this player.
// Port of client/Character.java containsPortalBlockedByScript.
func (t *npcTalk) isPortalBlocked(scriptName string) bool {
	if t.blockedPortals == nil {
		return false
	}
	expiry, ok := t.blockedPortals[scriptName]
	if !ok {
		return false
	}
	if t.s.srv.now().After(expiry) {
		delete(t.blockedPortals, scriptName)
		return false
	}
	return true
}

// SaveLocation is not ported yet.
func (t *npcTalk) SaveLocation(string) { t.refuse() }

// SavedLocation is not ported yet. It also clears what it returns.
func (t *npcTalk) SavedLocation(string) int32 { t.refuse(); return 0 }

// ---- GROUP D: guilds, alliances, marriage, CPQ & dungeons ----

// LogLeaf logs a leaf prize. Port of MapleLeafLogger.log.
func (t *npcTalk) LogLeaf(prize string) {
	t.s.srv.log.Info("leaf", "character", t.p.Char.ID, "prize", prize)
}

// DivideTeams sets the player's team. Port of NPCConversationManager.java divideTeams.
func (t *npcTalk) DivideTeams() {
	// Without an event instance, set team 0.
	t.team = 0
}

// DojoEnergy sends the dojo energy packet.
// Port of AbstractPlayerInteraction.java dojoEnergy.
func (t *npcTalk) DojoEnergy() {
	t.s.send(dojoEnergyPacket(t.dojoEnergy))
}

// ResetDojoEnergy sets the player's dojo energy to 0.
// Port of AbstractPlayerInteraction.java resetDojoEnergy.
func (t *npcTalk) ResetDojoEnergy() {
	t.dojoEnergy = 0
}

// ResetPartyDojoEnergy resets dojo energy for all party members on the same map.
// Port of AbstractPlayerInteraction.java resetPartyDojoEnergy.
func (t *npcTalk) ResetPartyDojoEnergy() {
	t.dojoEnergy = 0
	t.s.srv.mu.Lock()
	defer t.s.srv.mu.Unlock()
	for _, m := range t.s.srv.players {
		if m.world == t.p.world && m.channel == t.p.channel && m.now.Load().mapID == t.p.Map.ID() {
			if m.id != t.p.Char.ID {
				if talk := m.session.npc; talk != nil {
					talk.dojoEnergy = 0
				}
			}
		}
	}
}

// StartDungeonInstance checks if a mini-dungeon instance can be started.
// Port of AbstractPlayerInteraction.java startDungeonInstance.
func (t *npcTalk) StartDungeonInstance(dungeonID int32) bool {
	// Mini-dungeons are not ported yet. Return false to indicate failure.
	return false
}

// GuildMessage sends a message to the player's guild.
// Port of AbstractPlayerInteraction.java guildMessage.
func (t *npcTalk) GuildMessage(message string) {
	// Guilds are not ported yet.
}

// SpawnMonster spawns a monster on the player's map.
// Port of AbstractPlayerInteraction.java spawnMonster.
func (t *npcTalk) SpawnMonster(id, x, y int32) {
	// Monster spawning is not ported yet.
}

// SpawnNPC spawns an NPC on the player's map.
// Port of AbstractPlayerInteraction.java spawnNpc.
func (t *npcTalk) SpawnNPC(id, x, y int32) {
	// NPC spawning is not ported yet.
}

// GetChrById finds a character by their ID.
// Port of NPCConversationManager.java getChrById.
func (t *npcTalk) GetChrById(id int32) *Player {
	// Character lookup is not ported yet.
	return nil
}

// GetMapleCharacter finds a character by their name.
// Port of NPCConversationManager.java getMapleCharacter.
func (t *npcTalk) GetMapleCharacter(name string) *Player {
	// Character lookup is not ported yet.
	return nil
}

// DoGachapon runs a gachapon roll.
// Port of NPCConversationManager.java doGachapon.
func (t *npcTalk) DoGachapon(npcID int32) {
	// Gachapon is not ported yet.
}

// dojoEnergyPacket builds the dojo energy packet.
// Port of PacketCreator.java getEnergy.
func dojoEnergyPacket(energy int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SESSION_VALUE)
	w.WriteMapleString("energy")
	w.WriteMapleString(strconv.Itoa(int(energy)))
	return w
}
