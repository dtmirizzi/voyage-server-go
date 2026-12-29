package channel

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The methods of script.Player that change the player. Any script may call them, as in
// Java, except an NPC's that also needs something the server cannot do, see refuse.

// changing refuses if the NPC or item script that wants something changed could not do all
// that it goes on to ask for. Quest scripts are checked for that before they start, and
// those of reactors, portals, maps and events are let do what they can.
func (t *npcTalk) changing() {
	if !t.reacting && !t.portaling && !t.eventing && len(t.client.Unported()) > 0 {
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
// of 0 or more.
func (t *npcTalk) AddItem(item script.ItemStack, randomStats bool, expires int64) bool {
	t.changing()
	inv := t.p.Char.Inventory(character.ItemInventoryType(item.ID))
	book := t.s.srv.book()
	if inv == nil || !book.itemInfo(item.ID).known {
		panic(fmt.Sprintf("there is no item %d", item.ID))
	}
	if _, ok := t.space(inv, item, 0); !ok {
		return false
	}
	it := character.NewItem(item.ID, 0, item.Quantity)
	if character.IsPet(item.ID) {
		pet, ok := t.newPet(item.ID)
		if !ok {
			return false
		}
		it.PetID = pet.ID
		t.p.keepPet(pet)
	}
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
	// A pet does not stack, so it is added as it is, which also keeps its number.
	if it.Equip != nil || it.PetID > -1 {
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

// BlockPortal keeps the player out of the portals of a script until it is unblocked or the
// session ends. Port of client/Character.java blockPortal.
func (t *npcTalk) BlockPortal(scriptName string) {
	if t.blockedPortals[scriptName] {
		return
	}
	if t.blockedPortals == nil {
		t.blockedPortals = make(map[string]bool)
	}
	t.blockedPortals[scriptName] = true
	t.s.send(chat.EnableActions())
}

// UnblockPortal removes a portal block.
// Port of client/Character.java unblockPortal.
func (t *npcTalk) UnblockPortal(scriptName string) {
	delete(t.blockedPortals, scriptName)
}

// isPortalBlocked reports whether a portal script is blocked for this player.
// Port of client/Character.java getBlockedPortals.
func (t *npcTalk) isPortalBlocked(scriptName string) bool { return t.blockedPortals[scriptName] }

// SaveLocation is not ported yet.
func (t *npcTalk) SaveLocation(string) { t.refuse() }

// SavedLocation is not ported yet. It also clears what it returns.
func (t *npcTalk) SavedLocation(string) int32 { t.refuse(); return 0 }

// ---- GROUP D: guilds, alliances, marriage, CPQ & dungeons ----

// LogLeaf logs a leaf prize. Port of MapleLeafLogger.log.
// Also satisfies script.LeafLogger.
func (t *npcTalk) LogLeaf(prize string) {
	t.s.srv.log.Info("leaf", "character", t.p.Char.ID, "prize", prize)
}

// HasMerchant returns whether the player has an open hired merchant.
// Port of client/Character.java hasMerchant.
func (t *npcTalk) HasMerchant() bool {
	return t.p.Char.HasMerchant
}

// Alliance returns the player's alliance, or nil.
// Port of Server.getInstance().getAlliance(getPlayer().getGuild().getAllianceId()).
func (t *npcTalk) Alliance() *script.Alliance {
	hub := t.s.srv.social()
	hub.mu.Lock()
	gid := hub.guildByChar[t.p.Char.ID]
	g := hub.guilds[gid]
	if g == nil || g.allianceID == 0 {
		hub.mu.Unlock()
		return nil
	}
	a := hub.alliances[g.allianceID]
	if a == nil {
		hub.mu.Unlock()
		return nil
	}
	alliance := &script.Alliance{ID: a.id, Name: a.name, Capacity: a.capacity}
	hub.mu.Unlock()
	return alliance
}

// CanBeUsedAllianceName checks whether an alliance name is available.
// Port of Alliance.canBeUsedAllianceName.
func (t *npcTalk) CanBeUsedAllianceName(name string) bool {
	if strings.Contains(name, " ") || len(name) > 12 {
		return false
	}
	if records := t.s.srv.allianceStore(); records != nil {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		taken, err := records.AllianceNameTaken(ctx, name)
		if err != nil {
			t.s.log.Error("could not look up an alliance name", "name", name, "err", err)
		}
		if err != nil || taken {
			return false
		}
	}
	hub := t.s.srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for _, a := range hub.alliances {
		if strings.EqualFold(a.name, name) {
			return false
		}
	}
	return true
}

// CreateAlliance creates an alliance from the player's party guild masters.
// Port of Alliance.createAlliance(getParty(), name).
func (t *npcTalk) CreateAlliance(name string) *script.Alliance {
	// Find the party and guild masters.
	guildMasters := t.partyGuildMasters()
	if len(guildMasters) != 2 {
		return nil
	}
	if !t.CanBeUsedAllianceName(name) {
		return nil
	}
	guildIDs := make([]int32, len(guildMasters))
	hub := t.s.srv.social()
	hub.mu.Lock()
	for i, cid := range guildMasters {
		gid := hub.guildByChar[cid]
		guildIDs[i] = gid
		// Neither guild may be in an alliance already, as createAllianceOnDb requires.
		if g := hub.guilds[gid]; g == nil || g.allianceID != 0 || i > 0 && gid == guildIDs[0] {
			hub.mu.Unlock()
			return nil
		}
	}
	hub.mu.Unlock()

	a := t.s.srv.createAlliance(name, guildIDs...)
	if a == nil {
		return nil
	}

	// The guild masters' ranks are written, as saveGuildStatus does.
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	for i, cid := range guildMasters {
		t.s.saveCharGuildStatus(ctx, cid, guildIDs[i], 1, int8(i+1))
	}
	if db := t.s.srv.socialDB(); db != nil {
		for _, gid := range guildIDs {
			if _, err := db.sql.ExecContext(ctx, "UPDATE guilds SET allianceId = ? WHERE guildid = ?", a.id, gid); err != nil {
				t.s.log.Warn("create alliance", "guild", gid, "err", err)
			}
		}
	}

	// Broadcast alliance creation packets to all members.
	hub.mu.Lock()
	asnap, gsnaps, allIDs := hub.allianceSnapshotLocked(a)
	hub.mu.Unlock()

	t.s.srv.broadcastToIDs(t.p.world, allIDs, 0, updateAllianceInfoPacket(asnap, gsnaps))
	t.s.srv.broadcastToIDs(t.p.world, allIDs, 0, getGuildAlliancesPacket(gsnaps))
	return &script.Alliance{ID: a.id, Name: a.name, Capacity: a.capacity}
}

// DisbandAlliance disbands an alliance by id.
// Port of Alliance.disbandAlliance.
func (t *npcTalk) DisbandAlliance(allianceID int32) {
	hub := t.s.srv.social()
	hub.mu.Lock()
	a := hub.alliances[allianceID]
	if a == nil {
		hub.mu.Unlock()
		return
	}
	// Get all member IDs before disbanding.
	var allIDs []int32
	guildIDs := slices.Clone(a.guilds)
	for _, gid := range guildIDs {
		if g := hub.guilds[gid]; g != nil {
			allIDs = append(allIDs, g.memberIDs()...)
			g.allianceID = 0
			for _, m := range g.members {
				m.allianceRank = 5
			}
		}
	}
	delete(hub.alliances, allianceID)
	hub.mu.Unlock()
	t.s.srv.deleteAlliance(allianceID)

	// Broadcast disband packet to all members.
	t.s.srv.broadcastToIDs(t.p.world, allIDs, 0, disbandAlliancePacket(allianceID))
	if db := t.s.srv.socialDB(); db != nil {
		for _, gid := range guildIDs {
			if _, err := db.sql.ExecContext(context.Background(), "UPDATE guilds SET allianceId = 0 WHERE guildid = ?", gid); err != nil {
				t.s.srv.log.Warn("disband alliance", "guild", gid, "err", err)
			}
		}
	}
}

// UpgradeAlliance increases alliance capacity and broadcasts updates.
// Port of NPCConversationManager.java upgradeAlliance.
func (t *npcTalk) UpgradeAlliance() {
	hub := t.s.srv.social()
	hub.mu.Lock()
	gid := hub.guildByChar[t.p.Char.ID]
	g := hub.guilds[gid]
	if g == nil || g.allianceID == 0 {
		hub.mu.Unlock()
		return
	}
	a := hub.alliances[g.allianceID]
	if a == nil {
		hub.mu.Unlock()
		return
	}
	a.capacity++
	asnap, gsnaps, allIDs := hub.allianceSnapshotLocked(a)
	hub.mu.Unlock()
	t.s.srv.saveAlliance(asnap.id)

	t.s.srv.broadcastToIDs(t.p.world, allIDs, 0, getGuildAlliancesPacket(gsnaps))
	t.s.srv.broadcastToIDs(t.p.world, allIDs, 0, allianceNoticePacket(asnap.id, asnap.notice))
	t.s.send(updateAllianceInfoPacket(asnap, gsnaps))
}

// SendMarriageWishlist sends the marriage wishlist packet.
// Port of NPCConversationManager.java sendMarriageWishlist.
func (t *npcTalk) SendMarriageWishlist(groom bool) {
	hub := misc2Of(t.s.srv)
	key := channelKey{t.p.world, t.p.channel}
	hub.mu.Lock()
	wed := hub.weddings[key]
	if wed == nil {
		hub.mu.Unlock()
		return
	}
	side := 0
	if groom {
		side = 1
	}
	var mode byte
	var myID int32
	if groom {
		myID = wed.groom
	} else {
		myID = wed.bride
	}
	if t.p.Char.ID == myID {
		mode = 0x0A // Load own wishlist
	} else {
		mode = 0x09 // Load wedding registry
	}
	wishes := slices.Clone(wed.wishes[side])
	gifts := slices.Clone(wed.gifts[side])
	hub.mu.Unlock()

	pkt := packet.NewOpcodeWriter(opcodes.Send_WEDDING_GIFT_RESULT)
	pkt.WriteByteInt(int(mode))
	if mode == 0x09 {
		pkt.WriteByteInt(len(wishes))
		for _, name := range wishes {
			pkt.WriteMapleString(name)
		}
	} else {
		pkt.WriteLong(32)
		pkt.WriteByteInt(len(gifts))
		for _, it := range gifts {
			t.s.srv.addItemDetails(pkt, t.p, it)
		}
	}
	t.s.send(pkt)
}

// CreateMarriageWishlist opens the wishlist input dialog for the player's marriage.
// Port of NPCConversationManager.java createMarriageWishlist.
func (t *npcTalk) CreateMarriageWishlist() bool {
	hub := misc2Of(t.s.srv)
	key := channelKey{t.p.world, t.p.channel}
	hub.mu.Lock()
	wed := hub.weddings[key]
	if wed == nil {
		hub.mu.Unlock()
		return false
	}
	var side int
	if wed.groom == t.p.Char.ID {
		side = 1
	} else if wed.bride == t.p.Char.ID {
		side = 0
	} else {
		hub.mu.Unlock()
		return false
	}
	if len(wed.wishes[side]) > 0 {
		hub.mu.Unlock()
		return false
	}
	hub.mu.Unlock()

	// Send MARRIAGE_REQUEST with byte 9 (open wishlist dialog).
	pkt := packet.NewOpcodeWriter(opcodes.Send_MARRIAGE_REQUEST)
	pkt.WriteByteInt(9)
	t.s.send(pkt)
	return true
}

// partyGuildMasters returns character IDs of party members who are guild masters
// (guild rank 1) and are on the same map as the party leader.
// Port of Alliance.getPartyGuildMasters.
func (t *npcTalk) partyGuildMasters() []int32 {
	hub := t.s.srv.social()
	hub.mu.Lock()
	partyID := hub.partyByChar[t.p.Char.ID]
	party := hub.parties[partyID]
	if party == nil {
		hub.mu.Unlock()
		return nil
	}
	leader := party.memberByID(party.leaderID)
	if leader == nil {
		hub.mu.Unlock()
		return nil
	}
	leaderID := party.leaderID // the party may change once the lock is free
	var guildMasters []int32
	for _, m := range party.members {
		g := hub.guilds[hub.guildByChar[m.id]]
		if g != nil {
			member := g.memberByID(m.id)
			if member != nil && member.guildRank == 1 && m.mapID == leader.mapID {
				guildMasters = append(guildMasters, m.id)
			}
		}
	}
	hub.mu.Unlock()

	if len(guildMasters) < 2 {
		return nil
	}
	// Ensure the party leader is first.
	if guildMasters[0] != leaderID {
		for i, id := range guildMasters {
			if id == leaderID {
				guildMasters[0], guildMasters[i] = guildMasters[i], guildMasters[0]
				break
			}
		}
	}
	return guildMasters
}

// dojoEnergyPacket builds the dojo energy packet.
// Port of PacketCreator.java getEnergy.
func dojoEnergyPacket(energy int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SESSION_VALUE)
	w.WriteMapleString("energy")
	w.WriteMapleString(strconv.Itoa(int(energy)))
	return w
}
