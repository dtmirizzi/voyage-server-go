package channel

import (
	"context"
	"fmt"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The other players that a script finds, on a map say. A player belongs to the goroutine of
// its session, so what the script of one session wants of another's player is done there.

var (
	_ script.Player          = (*otherPlayer)(nil)
	_ script.Positioned      = (*otherPlayer)(nil)
	_ script.PacketSink      = (*otherPlayer)(nil)
	_ script.PartyHost       = (*otherPlayer)(nil)
	_ script.Guilded         = (*otherPlayer)(nil)
	_ script.GuildMessenger  = (*otherPlayer)(nil)
	_ script.Friendly        = (*otherPlayer)(nil)
	_ script.Relative        = (*otherPlayer)(nil)
	_ script.RingBearer      = (*otherPlayer)(nil)
	_ script.PartySeeker     = (*otherPlayer)(nil)
	_ script.LetterKeeper    = (*otherPlayer)(nil)
	_ script.Allianced       = (*otherPlayer)(nil)
	_ script.WeddingHost     = (*otherPlayer)(nil)
	_ script.CharacterLookup = (*otherPlayer)(nil)
	_ script.EventHost       = (*otherPlayer)(nil)
	_ script.MapHost         = (*otherPlayer)(nil)
)

// askWait is how long a script waits for another player's session. Two scripts that ask each
// other's players at once would otherwise wait for good.
const askWait = 2 * time.Second

// otherPlayer is the script.Player of a player of another session.
type otherPlayer struct {
	m  *member
	by *session // whose script it is
}

// clientOf returns a player as the scripts of this session see it.
func (s *session) clientOf(m *member) *script.Client {
	if m == s.player.member {
		return s.npcTalk().client
	}
	other := &otherPlayer{m, s}
	return &script.Client{Player: other, Sink: other}
}

// sessionOf returns the session of a player that a script has, or nil.
func sessionOf(c *script.Client) *session {
	if c == nil {
		return nil
	}
	switch p := c.Player.(type) {
	case *npcTalk:
		return p.s
	case *otherPlayer:
		return p.m.session
	case *eventPlayer:
		return p.s
	case eventPartyPlayer:
		return p.s
	}
	return nil
}

// allowed calls do with the player's side of conversations, letting it change the player:
// the script that asks for it is one that may. It belongs to the player's goroutine.
func allowed(p *Player, do func(*npcTalk)) (err error) {
	t := p.session.npcTalk()
	was := t.portaling
	t.portaling = true
	defer func() {
		t.portaling = was
		if r := recover(); r != nil {
			err = fmt.Errorf("channel: %v", r)
		}
	}()
	do(t)
	return nil
}

// get asks the owner for something. It fails the script if the player cannot answer.
func get[T any](o *otherPlayer, what func(*npcTalk) T) T {
	type answer struct {
		v   T
		err error
	}
	ctx, cancel := context.WithTimeout(context.Background(), askWait)
	defer cancel()
	a, err := ask(ctx, o.m.session, func(p *Player) (a answer) {
		a.err = allowed(p, func(t *npcTalk) { a.v = what(t) })
		return a
	})
	if err == nil {
		err = a.err
	}
	if err != nil {
		panic(fmt.Sprintf("player %d: %v", o.m.id, err))
	}
	return a.v
}

// changing refuses, as for the script's own player, if the script may not change players.
func (o *otherPlayer) changing() { o.by.npcTalk().changing() }

// changeOther is get for what changes the player.
func changeOther[T any](o *otherPlayer, do func(*npcTalk) T) T {
	o.changing()
	return get(o, do)
}

// tell has the owner change something of its player, without waiting.
func (o *otherPlayer) tell(do func(*npcTalk)) {
	o.changing()
	posted := o.m.session.post(func(p *Player) {
		if err := allowed(p, do); err != nil {
			p.session.log.Error("another player's script failed", "err", err)
		}
	})
	if !posted {
		o.m.session.log.Warn("a player is too busy for a script", "character", o.m.id)
	}
}

// EventInstance is the event the player is in, or nil.
func (o *otherPlayer) EventInstance() *script.EventInstance { return o.m.session.eventInstance() }

// SetEventInstance puts the player into an event.
func (o *otherPlayer) SetEventInstance(in *script.EventInstance) {
	o.changing()
	o.m.session.event.Store(in)
}

// EventManager returns an event of the player's channel.
func (o *otherPlayer) EventManager(name string) *script.EventManager {
	s := o.m.session
	return s.srv.eventManager(s.world, s.channel, name)
}

// ExpRate is the exp rate of the player's world.
func (o *otherPlayer) ExpRate() int32 { return int32(o.m.session.ch.World().Rates().Exp) }

// MesoRate is the meso rate of the player's world.
func (o *otherPlayer) MesoRate() int32 { return int32(o.m.session.ch.World().Rates().Meso) }

// HasEmptySlot is client/Character.java hasEmptySlot.
func (o *otherPlayer) HasEmptySlot(kind character.InventoryType) bool {
	return get(o, func(t *npcTalk) bool { return t.HasEmptySlot(kind) })
}

// Map is the map the player is on.
func (o *otherPlayer) Map() script.Map {
	s, v := o.m.session, o.m.now.Load()
	if where := s.srv.liveMap(o.by, fieldKey{s.world, s.channel, v.mapID, v.instance}); where != nil {
		return where
	}
	return nil
}

// WarpMap is the map of that id for the player.
func (o *otherPlayer) WarpMap(id int32) script.Map { return o.m.session.warpMap(o.by, id) }

// SendPacket sends the player a packet.
func (o *otherPlayer) SendPacket(payload []byte) { o.m.send(rawPacket(payload)) }

// ID returns the character's id.
func (o *otherPlayer) ID() int32 { return o.m.id }

// Name returns the character's name.
func (o *otherPlayer) Name() string { return o.m.name }

// MapID returns the id of the map the player is on.
func (o *otherPlayer) MapID() int32 { return o.m.now.Load().mapID }

// Position is where the player stands.
func (o *otherPlayer) Position() script.Point {
	at := o.m.now.Load().position
	return script.Point{X: at.X, Y: at.Y}
}

// Gender returns 0 for male and 1 for female.
func (o *otherPlayer) Gender() int32 { return get(o, (*npcTalk).Gender) }

// Level returns the character's level.
func (o *otherPlayer) Level() int32 { return get(o, (*npcTalk).Level) }

// JobID returns the id of the character's job.
func (o *otherPlayer) JobID() int32 { return get(o, (*npcTalk).JobID) }

// Meso returns the character's money.
func (o *otherPlayer) Meso() int32 { return get(o, (*npcTalk).Meso) }

// IsPartyLeader reports whether the player leads its party.
func (o *otherPlayer) IsPartyLeader() bool { return get(o, (*npcTalk).IsPartyLeader) }

// QuestExpRate is the player's.
func (o *otherPlayer) QuestExpRate() int32 { return get(o, (*npcTalk).QuestExpRate) }

// QuestMesoRate is the player's.
func (o *otherPlayer) QuestMesoRate() int32 { return get(o, (*npcTalk).QuestMesoRate) }

// GainExp gives the player exp.
func (o *otherPlayer) GainExp(n int32) { o.tell(func(t *npcTalk) { t.GainExp(n) }) }

// GainFame gives the player fame.
func (o *otherPlayer) GainFame(n int32) { o.tell(func(t *npcTalk) { t.GainFame(n) }) }

// GainMeso gives the player mesos.
func (o *otherPlayer) GainMeso(n int32) { o.tell(func(t *npcTalk) { t.GainMeso(n) }) }

// ChangeMap warps the player.
func (o *otherPlayer) ChangeMap(id int32) { o.tell(func(t *npcTalk) { t.ChangeMap(id) }) }

// ChangeMapToPortal warps the player to a portal.
func (o *otherPlayer) ChangeMapToPortal(id, portal int32) {
	o.tell(func(t *npcTalk) { t.ChangeMapToPortal(id, portal) })
}

// ChangeMapToPortalName warps the player to a portal.
func (o *otherPlayer) ChangeMapToPortalName(id int32, portal string) {
	o.tell(func(t *npcTalk) { t.ChangeMapToPortalName(id, portal) })
}

// WarpEveryone warps everyone on the player's map.
func (o *otherPlayer) WarpEveryone(id int32) { o.tell(func(t *npcTalk) { t.WarpEveryone(id) }) }

// ItemQuantity counts an item of the player's.
func (o *otherPlayer) ItemQuantity(id int32, equipped bool) int32 {
	return get(o, func(t *npcTalk) int32 { return t.ItemQuantity(id, equipped) })
}

// HaveItemWithID reports whether the player has an item.
func (o *otherPlayer) HaveItemWithID(id int32, equipped bool) bool {
	return get(o, func(t *npcTalk) bool { return t.HaveItemWithID(id, equipped) })
}

// CanHoldAll reports whether the player has room.
func (o *otherPlayer) CanHoldAll(items []script.ItemStack) bool {
	return get(o, func(t *npcTalk) bool { return t.CanHoldAll(items) })
}

// CanHoldAfterRemoving reports whether the player would have room.
func (o *otherPlayer) CanHoldAfterRemoving(item script.ItemStack, removeID, removeQuantity int32) bool {
	return get(o, func(t *npcTalk) bool { return t.CanHoldAfterRemoving(item, removeID, removeQuantity) })
}

// AddItem gives the player an item.
func (o *otherPlayer) AddItem(item script.ItemStack, randomStats bool, expires int64) bool {
	return changeOther(o, func(t *npcTalk) bool { return t.AddItem(item, randomStats, expires) })
}

// RemoveItem takes an item from the player.
func (o *otherPlayer) RemoveItem(id, quantity int32) {
	o.tell(func(t *npcTalk) { t.RemoveItem(id, quantity) })
}

// RemoveEquipped takes a worn item from the player.
func (o *otherPlayer) RemoveEquipped(id, quantity int32) {
	o.tell(func(t *npcTalk) { t.RemoveEquipped(id, quantity) })
}

// QuestStatus is the player's.
func (o *otherPlayer) QuestStatus(quest int32) script.QuestStatus {
	return get(o, func(t *npcTalk) script.QuestStatus { return t.QuestStatus(quest) })
}

// QuestNoRecord is the player's.
func (o *otherPlayer) QuestNoRecord(quest int32) script.QuestStatus {
	return get(o, func(t *npcTalk) script.QuestStatus { return t.QuestNoRecord(quest) })
}

// QuestProgress is the player's.
func (o *otherPlayer) QuestProgress(quest, info int32) string {
	return get(o, func(t *npcTalk) string { return t.QuestProgress(quest, info) })
}

// SetQuestProgress sets the player's.
func (o *otherPlayer) SetQuestProgress(quest, info int32, progress string) {
	o.tell(func(t *npcTalk) { t.SetQuestProgress(quest, info, progress) })
}

// ForceStartQuest starts a quest of the player's.
func (o *otherPlayer) ForceStartQuest(quest, npc int32) bool {
	return changeOther(o, func(t *npcTalk) bool { return t.ForceStartQuest(quest, npc) })
}

// ForceCompleteQuest completes a quest of the player's.
func (o *otherPlayer) ForceCompleteQuest(quest, npc int32) bool {
	return changeOther(o, func(t *npcTalk) bool { return t.ForceCompleteQuest(quest, npc) })
}

// ResetAllQuestProgress resets a quest of the player's.
func (o *otherPlayer) ResetAllQuestProgress(quest int32) {
	o.tell(func(t *npcTalk) { t.ResetAllQuestProgress(quest) })
}

// ResetQuestProgress resets a part of a quest of the player's.
func (o *otherPlayer) ResetQuestProgress(quest, info int32) {
	o.tell(func(t *npcTalk) { t.ResetQuestProgress(quest, info) })
}

// RaiseQuestMobCount counts a monster for the player's quests.
func (o *otherPlayer) RaiseQuestMobCount(mob int32) {
	o.tell(func(t *npcTalk) { t.RaiseQuestMobCount(mob) })
}

// ContainsAreaInfo looks at the player's area info.
func (o *otherPlayer) ContainsAreaInfo(area int16, info string) bool {
	return get(o, func(t *npcTalk) bool { return t.ContainsAreaInfo(area, info) })
}

// GetAreaInfo is the player's.
func (o *otherPlayer) GetAreaInfo(area int16) string {
	return get(o, func(t *npcTalk) string { return t.GetAreaInfo(area) })
}

// UpdateAreaInfo sets the player's.
func (o *otherPlayer) UpdateAreaInfo(area int16, info string) {
	o.tell(func(t *npcTalk) { t.UpdateAreaInfo(area, info) })
}

// MapContainsNPC reports whether the player's map has an NPC.
func (o *otherPlayer) MapContainsNPC(npc int32) bool {
	return get(o, func(t *npcTalk) bool { return t.MapContainsNPC(npc) })
}

// BroadcastToMap sends to everyone on the player's map.
func (o *otherPlayer) BroadcastToMap(payload []byte) {
	o.tell(func(t *npcTalk) { t.BroadcastToMap(payload) })
}

// PlayerCount counts the players of a map.
func (o *otherPlayer) PlayerCount(mapID int32) int32 {
	return get(o, func(t *npcTalk) int32 { return t.PlayerCount(mapID) })
}

// BlockPortal blocks a portal for the player.
func (o *otherPlayer) BlockPortal(name string) { o.tell(func(t *npcTalk) { t.BlockPortal(name) }) }

// UnblockPortal unblocks it.
func (o *otherPlayer) UnblockPortal(name string) { o.tell(func(t *npcTalk) { t.UnblockPortal(name) }) }

// SaveLocation has the player remember where it is.
func (o *otherPlayer) SaveLocation(kind string) { o.tell(func(t *npcTalk) { t.SaveLocation(kind) }) }

// SavedLocation is what the player remembered.
func (o *otherPlayer) SavedLocation(kind string) int32 {
	return changeOther(o, func(t *npcTalk) int32 { return t.SavedLocation(kind) })
}

// SetCS ends the player's crafting.
func (o *otherPlayer) SetCS(crafting bool) { o.tell(func(t *npcTalk) { t.SetCS(crafting) }) }

// SetNPCCooldown is the player's.
func (o *otherPlayer) SetNPCCooldown(at time.Time) {
	o.tell(func(t *npcTalk) { t.SetNPCCooldown(at) })
}

// FlushDelayedQuestUpdates sends the player its news about quests.
func (o *otherPlayer) FlushDelayedQuestUpdates() { o.tell((*npcTalk).FlushDelayedQuestUpdates) }

// ---- script.PartyHost ----

// Party returns the player's party, or nil.
func (o *otherPlayer) Party() *script.Party {
	return get(o, (*npcTalk).Party)
}

// ---- script.Guilded ----

// Guild returns the player's guild, or nil.
func (o *otherPlayer) Guild() *script.Guild {
	return get(o, (*npcTalk).Guild)
}

// GuildRank returns the player's rank in their guild.
func (o *otherPlayer) GuildRank() int32 {
	return get(o, (*npcTalk).GuildRank)
}

// GuildRanks returns the top 50 guilds.
func (o *otherPlayer) GuildRanks() []script.GuildRanking {
	return get(o, (*npcTalk).GuildRanks)
}

// ---- script.GuildMessenger ----

// GuildMessage sends a message to the player's guild.
func (o *otherPlayer) GuildMessage(message string) {
	o.tell(func(t *npcTalk) { t.GuildMessage(message) })
}

// ---- script.Friendly ----

// BuddyCapacity returns the player's buddy list capacity.
func (o *otherPlayer) BuddyCapacity() int32 {
	return get(o, (*npcTalk).BuddyCapacity)
}

// SetBuddyCapacity sets the player's buddy list capacity.
func (o *otherPlayer) SetBuddyCapacity(cap int32) {
	o.tell(func(t *npcTalk) { t.SetBuddyCapacity(cap) })
}

// ---- script.Relative ----

// Married returns whether the player is married.
func (o *otherPlayer) Married() bool {
	return get(o, (*npcTalk).Married)
}

// PartnerID returns the player's spouse's character id, or 0.
func (o *otherPlayer) PartnerID() int32 {
	return get(o, (*npcTalk).PartnerID)
}

// FamilyJuniors returns how many juniors the player has.
func (o *otherPlayer) FamilyJuniors() (n int32, inFamily bool) {
	type familyResult struct {
		n        int32
		inFamily bool
	}
	r := get(o, func(t *npcTalk) familyResult {
		n, inFamily := t.FamilyJuniors()
		return familyResult{n, inFamily}
	})
	return r.n, r.inFamily
}

// UnclaimedGifts returns wedding gifts waiting for the player.
func (o *otherPlayer) UnclaimedGifts() []script.ItemStack {
	return get(o, (*npcTalk).UnclaimedGifts)
}

// ---- script.RingBearer ----

// GiveMarriageRings gives marriage rings to both the player and their partner.
func (o *otherPlayer) GiveMarriageRings(partner *script.Client, ringID int32) {
	o.tell(func(t *npcTalk) { t.GiveMarriageRings(partner, ringID) })
}

// BreakMarriageRing breaks a marriage ring or engagement token.
func (o *otherPlayer) BreakMarriageRing(ringItemID int32) {
	o.tell(func(t *npcTalk) { t.BreakMarriageRing(ringItemID) })
}

// ---- script.PartySeeker ----

// PartySearch returns whether the player accepts party search invites.
func (o *otherPlayer) PartySearch() bool {
	return get(o, (*npcTalk).PartySearch)
}

// SetPartySearch sets whether the player accepts party search invites.
func (o *otherPlayer) SetPartySearch(on bool) {
	o.tell(func(t *npcTalk) { t.SetPartySearch(on) })
}

// ---- script.LetterKeeper ----

// Letters returns the player's data string.
func (o *otherPlayer) Letters() string {
	return get(o, (*npcTalk).Letters)
}

// SetLetters sets the player's data string.
func (o *otherPlayer) SetLetters(s string) {
	o.tell(func(t *npcTalk) { t.SetLetters(s) })
}

// ---- script.Allianced ----

// Alliance returns the player's alliance, or nil.
func (o *otherPlayer) Alliance() *script.Alliance {
	return get(o, (*npcTalk).Alliance)
}

// CanBeUsedAllianceName checks whether an alliance name is available.
func (o *otherPlayer) CanBeUsedAllianceName(name string) bool {
	return get(o, func(t *npcTalk) bool { return t.CanBeUsedAllianceName(name) })
}

// CreateAlliance creates an alliance from the player's party guild masters.
func (o *otherPlayer) CreateAlliance(name string) *script.Alliance {
	return changeOther(o, func(t *npcTalk) *script.Alliance { return t.CreateAlliance(name) })
}

// DisbandAlliance disbands an alliance by id.
func (o *otherPlayer) DisbandAlliance(allianceID int32) {
	o.tell(func(t *npcTalk) { t.DisbandAlliance(allianceID) })
}

// UpgradeAlliance increases alliance capacity.
func (o *otherPlayer) UpgradeAlliance() {
	o.tell((*npcTalk).UpgradeAlliance)
}

// ---- script.WeddingHost ----

// SendMarriageWishlist sends the wishlist for the groom or bride.
func (o *otherPlayer) SendMarriageWishlist(groom bool) {
	o.tell(func(t *npcTalk) { t.SendMarriageWishlist(groom) })
}

// CreateMarriageWishlist opens the wishlist input dialog.
func (o *otherPlayer) CreateMarriageWishlist() bool {
	return changeOther(o, (*npcTalk).CreateMarriageWishlist)
}

// SendMarriageGifts sends a wedding gift result packet.
func (o *otherPlayer) SendMarriageGifts(items []script.ItemStack) {
	o.tell(func(t *npcTalk) { t.SendMarriageGifts(items) })
}

// ---- script.CharacterLookup ----

// GetClientByID finds an online player's script client by their character ID.
func (o *otherPlayer) GetClientByID(id int32) *script.Client {
	return get(o, func(t *npcTalk) *script.Client { return t.GetClientByID(id) })
}

// GetClientByName finds an online player's script client by their name.
func (o *otherPlayer) GetClientByName(name string) *script.Client {
	return get(o, func(t *npcTalk) *script.Client { return t.GetClientByName(name) })
}

// MarketPortalID is the portal of a map's way to the market, as the player's session finds it.
func (o *otherPlayer) MarketPortalID(mapID int32) int32 {
	return get(o, func(t *npcTalk) int32 { return t.MarketPortalID(mapID) })
}
