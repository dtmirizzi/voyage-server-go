package script

// Weddings, and what else client/Character.java, client/Client.java, World.java and
// Channel.java do for the NPCs that could not change the player.

import (
	"fmt"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// Newlywed is a Player who can be engaged and married. Port of the marriage fields of
// client/Character.java.
type Newlywed interface {
	// IsMarried is isMarried: a ring and a partner.
	IsMarried() bool
	// MarriageRing is getMarriageRing: the ring of one who has a partner.
	MarriageRing() (itemID int32, equipped, ok bool)
	// SetMarriageItemID is setMarriageItemId.
	SetMarriageItemID(itemID int32)
}

// WeddingHall is a Player on a server that holds weddings: the reservations of
// net/server/channel/Channel.java and net/server/world/World.java.
type WeddingHall interface {
	// RelationshipID is World.getRelationshipId: the marriage of a character, or -1.
	RelationshipID(characterID int32) int32
	// WorldPlayer and ChannelPlayer are getPlayerStorage().getCharacterById of the world
	// and of the channel.
	WorldPlayer(characterID int32) *Client
	ChannelPlayer(characterID int32) *Client

	IsWeddingReserved(weddingID int32) bool
	// WeddingReservationTimeLeft is nil if the wedding is not reserved.
	WeddingReservationTimeLeft(weddingID int32) *string
	// OngoingWedding is nil if there is none.
	OngoingWedding(cathedral bool) *int32
	OngoingWeddingType(cathedral bool) bool
	AcceptOngoingWedding(cathedral bool) bool
	IsOngoingWeddingGuest(cathedral bool, characterID int32) bool
	PushWeddingReservation(weddingID int32, cathedral, premium bool, groom, bride int32) int32
	WeddingReservationStatus(weddingID int32, cathedral bool) int32
}

// WeddingCloser is an EventWorld whose channel holds weddings, which the wedding events
// close: Channel.java closeOngoingWedding.
type WeddingCloser interface {
	CloseOngoingWedding(cathedral bool)
}

// LevelUpper is client/Character.java levelUp.
type LevelUpper interface{ LevelUp(takeExp bool) }

// Renamer is client/Character.java setName, which lasts until the next login.
type Renamer interface{ SetName(name string) }

// Chalker is client/Character.java setChalkboard, with "" for none.
type Chalker interface{ SetChalkboard(text string) }

// AllianceMember is client/Character.java getMGC, of which scripts ask the alliance rank.
type AllianceMember interface {
	AllianceRank() (rank int32, inGuild bool)
}

// GuildMaster is client/Character.java disbandGuild and increaseGuildCapacity.
type GuildMaster interface {
	DisbandGuild()
	IncreaseGuildCapacity()
}

// PartyQuester is client/Character.java setPartyQuest(null).
type PartyQuester interface{ ClearPartyQuest() }

// VoteHolder is client/Client.java getVotePoints and useVotePoints.
type VoteHolder interface {
	VotePoints() int32
	UseVotePoints(points int32)
}

// ItemLocator is a Player whose items scripts can reach and change.
type ItemLocator interface {
	// ItemInSlot is client/inventory/Inventory.java getItem, nil for an empty slot.
	ItemInSlot(t character.InventoryType, slot int16) *character.Item
	// ForceUpdateItem is client/Character.java forceUpdateItem.
	ForceUpdateItem(item *character.Item)
}

type liveItemRef struct{ *character.Item }

// Port of client/inventory/Item.java, of what scripts use.
func itemHandle(it *character.Item) handle {
	if it == nil {
		return handle{}
	}
	return handle{liveItemRef{it}, methods{
		"getItemId":     {func() int32 { return it.ItemID }},
		"getPosition":   {func() int16 { return it.Position }},
		"getQuantity":   {func() int16 { return it.Quantity }},
		"setExpiration": {it.SetExpiration},
	}}
}

// weddingPlayerMethods are methods of client/Character.java that need more than a Player.
func (i *interaction) weddingPlayerMethods() methods {
	p := i.player()
	h := methods{"updateAreaInfo": {func(area int16, info string) { p.UpdateAreaInfo(area, info) }}}
	if host, ok := p.(Newlywed); ok {
		h["isMarried"] = []any{host.IsMarried}
		h["setMarriageItemId"] = []any{host.SetMarriageItemID}
		h["getMarriageRing"] = []any{func() handle {
			id, equipped, ok := host.MarriageRing()
			if !ok {
				return handle{}
			}
			return handle{methods: methods{
				"getItemId": {func() int32 { return id }},
				"equipped":  {func() bool { return equipped }},
			}}
		}}
	}
	if host, ok := p.(EventHost); ok {
		// Java's returns the event instance whatever it is, and fails to cast any but a
		// Marriage.
		h["getMarriageInstance"] = []any{func() handle {
			in := host.EventInstance()
			if in != nil && !in.IsMarriage() {
				panic("ClassCastException: the event of the player is not a wedding")
			}
			return i.manager.eventHandle(in)
		}}
	}
	if host, ok := p.(ChannelHost); ok {
		h["getWorld"] = []any{host.World}
	}
	if host, ok := p.(LevelUpper); ok {
		h["levelUp"] = []any{host.LevelUp}
	}
	if host, ok := p.(Renamer); ok {
		h["setName"] = []any{host.SetName}
	}
	if host, ok := p.(Chalker); ok {
		h["setChalkboard"] = []any{func(text *string) {
			if text == nil {
				host.SetChalkboard("")
				return
			}
			host.SetChalkboard(*text)
		}}
	}
	if host, ok := p.(ItemLocator); ok {
		h["forceUpdateItem"] = []any{func(it liveItemRef) {
			if it.Item == nil {
				panic("NullPointerException: no item")
			}
			host.ForceUpdateItem(it.Item)
		}}
	}
	if host, ok := p.(AllianceMember); ok {
		h["getMGC"] = []any{func() methods {
			rank, in := host.AllianceRank()
			if !in {
				return nil
			}
			return methods{"getAllianceRank": {func() int32 { return rank }}}
		}}
	}
	if host, ok := p.(GuildMaster); ok {
		h["disbandGuild"] = []any{host.DisbandGuild}
		h["increaseGuildCapacity"] = []any{host.IncreaseGuildCapacity}
	}
	if host, ok := p.(PartyQuester); ok {
		// Scripts only take the party quest away.
		h["setPartyQuest"] = []any{func(pq any) {
			if pq != nil {
				panic("scripts can only clear the party quest")
			}
			host.ClearPartyQuest()
		}}
	}
	return h
}

// weddingMethods are those of AbstractPlayerInteraction.java getInventory.
func (i *interaction) weddingMethods() methods {
	host, ok := i.player().(InventoryHost)
	if !ok {
		return nil
	}
	return methods{"getInventory": {
		func(t int32) methods {
			if t < -1 || t > 5 {
				return nil
			}
			return inventoryMethods(host, character.InventoryType(t))
		},
		func(t inventoryTypeRef) methods { return inventoryMethods(host, t.t) },
	}}
}

// voteMethods are those of client/Client.java about vote points.
func voteMethods(c *Client) methods {
	host, ok := c.Player.(VoteHolder)
	if !ok {
		return nil
	}
	return methods{"getVotePoints": {host.VotePoints}, "useVotePoints": {host.UseVotePoints}}
}

// hallPlayers is a PlayerStorage.
func (m *Manager) hallPlayers(find func(int32) *Client) methods {
	return methods{"getCharacterById": {func(id int32) handle { return m.character(find(id)) }}}
}

// weddingWorldMethods are those of net/server/world/World.java that wedding scripts call.
func (m *Manager) weddingWorldMethods(c *Client) methods {
	host, ok := c.Player.(WeddingHall)
	if !ok {
		return nil
	}
	return methods{
		"getRelationshipId": {host.RelationshipID},
		"getPlayerStorage":  {func() methods { return m.hallPlayers(host.WorldPlayer) }},
	}
}

// weddingChannelMethods are those of net/server/channel/Channel.java.
func (m *Manager) weddingChannelMethods(c *Client) methods {
	host, ok := c.Player.(WeddingHall)
	if !ok {
		return nil
	}
	return methods{
		"getPlayerStorage":              {func() methods { return m.hallPlayers(host.ChannelPlayer) }},
		"isWeddingReserved":             {host.IsWeddingReserved},
		"getWeddingReservationTimeLeft": {host.WeddingReservationTimeLeft},
		"getOngoingWedding":             {host.OngoingWedding},
		"getOngoingWeddingType":         {host.OngoingWeddingType},
		"acceptOngoingWedding":          {host.AcceptOngoingWedding},
		"isOngoingWeddingGuest":         {host.IsOngoingWeddingGuest},
		"pushWeddingReservation":        {host.PushWeddingReservation},
		"getWeddingReservationStatus":   {host.WeddingReservationStatus},
	}
}

// IsMarriage tells whether the instance is a wedding's, a server/Marriage.java.
func (in *EventInstance) IsMarriage() bool { return in.marriage }

// PlayerByID is getPlayerById: a player of the instance, or nil.
func (in *EventInstance) PlayerByID(id int32) *Client { return in.playerByID(id) }

// IntValue is a property as a number, and whether it is one.
func (in *EventInstance) IntValue(key string) (int32, bool) {
	value := in.Property(key)
	if value == nil {
		return 0, false
	}
	var n int32
	if _, err := fmt.Sscan(*value, &n); err != nil {
		return 0, false
	}
	return n, true
}

// GridStatus is gridCheck: what the grid has of a player.
func (in *EventInstance) GridStatus(characterID int32) (status int32, ok bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	status, ok = in.grid[characterID]
	return status, ok
}

// UpdateObject changes an object property under the instance's lock.
func (in *EventInstance) UpdateObject(key string, change func(old any) any) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.objectProps[key] = change(in.objectProps[key])
}

// UpdateProperty changes a property under the instance's lock.
func (in *EventInstance) UpdateProperty(key string, change func(old string, set bool) (string, bool)) {
	in.mu.Lock()
	defer in.mu.Unlock()
	old, set := in.props[key]
	if value, ok := change(old, set); ok {
		in.props[key] = value
	}
}
