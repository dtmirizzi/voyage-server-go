package script

// ChannelHost is a Player that knows where in the server it is and can be disconnected.
// Without it those methods of getClient() are not ported.
type ChannelHost interface {
	World() int32
	Channel() int32
	Disconnect()
	// StoredVar and SetStoredVar are the numbers that scripts keep on a channel, which are
	// 0 until they are set. Port of net/server/channel/Channel.java getStoredVar.
	StoredVar(key int32) int32
	SetStoredVar(key, value int32)
}

// DojoHost is a Player on a channel that has the Mu Lung Dojo.
type DojoHost interface {
	// LookupPartyDojo is the dojo that the party of that id is in, or -1.
	// Port of net/server/channel/Channel.java lookupPartyDojo.
	LookupPartyDojo(partyID int32) int32
	// IngressDojo takes a free dojo from the stage on, for the party if there is one. It
	// returns which, -1 if all are taken or -2 if the party has one. Port of ingressDojo.
	IngressDojo(partyDojo bool, party *Party, fromStage int32) int32
	// ResetDojoMap starts the maps of a dojo over. Port of resetDojoMap.
	ResetDojoMap(fromMapID int32)
	// FreeDojoSectionIfEmpty gives a dojo back that nobody is in. Port of
	// freeDojoSectionIfEmpty.
	FreeDojoSectionIfEmpty(mapID int32)
	// SetDojoStage is client/Character.java setDojoStage.
	SetDojoStage(stage int32)
}

// clientHandle is a player's connection as scripts see it: getClient(), and the field c of
// AbstractPlayerInteraction.java.
func (m *Manager) clientHandle(c *Client) handle {
	h := notPorted(clientNotPorted).extend(methods{
		"getPlayer":  {func() handle { return m.character(c) }},
		"sendPacket": {func(sent packetRef) { c.Sink.SendPacket(sent.payload) }},
	})
	host, ok := c.Player.(ChannelHost)
	if ok {
		h.extend(methods{
			"getWorld":   {host.World},
			"getChannel": {host.Channel},
			// (shutdown, cashShop)
			"disconnect": {func(bool, bool) { host.Disconnect() }},
		})
	}
	h.extend(voteMethods(c))
	h["getChannelServer"] = []any{func() methods { return m.channelMethods(c) }}
	// getWorldServer returns a world object with whatever world-level methods are available.
	h["getWorldServer"] = []any{func() methods {
		w := methods{}
		if rater, ok := c.Player.(WorldRater); ok {
			w["getTransportationTime"] = []any{rater.TransportationTime}
		}
		w.extend(m.weddingWorldMethods(c))
		return w
	}}
	return handle{clientRef{c}, h}
}

// channelMethods is what scripts call on net/server/channel/Channel.java.
func (m *Manager) channelMethods(c *Client) methods {
	h := notPorted(channelNotPorted)
	if host, ok := c.Player.(ChannelHost); ok {
		h.extend(methods{
			"getStoredVar": {host.StoredVar},
			"setStoredVar": {host.SetStoredVar},
		})
	}
	if host, ok := c.Player.(DojoHost); ok {
		// It takes a Party, and null has no dojo.
		h["lookupPartyDojo"] = []any{func(party partyRef) int32 {
			if party.Party == nil {
				return -1
			}
			return host.LookupPartyDojo(party.ID)
		}}
		h["ingressDojo"] = []any{
			func(partyDojo bool, fromStage int32) int32 { return host.IngressDojo(partyDojo, nil, fromStage) },
			func(partyDojo bool, party partyRef, fromStage int32) int32 {
				return host.IngressDojo(partyDojo, party.Party, fromStage)
			},
		}
		h["resetDojoMap"] = []any{host.ResetDojoMap}
		h["freeDojoSectionIfEmpty"] = []any{host.FreeDojoSectionIfEmpty}
	}
	h.extend(m.weddingChannelMethods(c))
	h.extend(m.dojoKeeperMethods(c))
	if host, ok := c.Player.(MapHost); ok {
		// Unlike getWarpMap, this is the channel's map even during an event.
		h["getMapFactory"] = []any{func() methods {
			return methods{"getMap": {func(id int32) handle { return m.mapHandle(host.WarpMap(id)) }}}
		}}
	}
	if host, ok := c.Player.(EventHost); ok {
		h["getEventSM"] = []any{func() methods {
			return methods{"getEventManager": {func(name string) handle { return m.managerHandle(host.EventManager(name)) }}}
		}}
	}
	return h
}

// The methods that scripts call on a Client and on its channel that need more than a
// ChannelHost has: vote points, the world, weddings and the Mu Lung Dojo.
var (
	clientNotPorted = []string{
		"disconnect", "getChannel", "getVotePoints", "getWorld", "getWorldServer", "sendPacket", "useVotePoints",
	}
	channelNotPorted = []string{
		"acceptOngoingWedding", "dismissDojoSchedule", "freeDojoSectionIfEmpty", "getEvent", "getEventSM",
		"getMapFactory", "getOngoingWedding", "getOngoingWeddingType", "getPlayerStorage", "getStoredVar",
		"getWeddingReservationStatus", "getWeddingReservationTimeLeft", "ingressDojo", "isOngoingWeddingGuest",
		"isWeddingReserved", "lookupPartyDojo", "pushWeddingReservation", "resetDojo", "resetDojoMap",
		"setStoredVar",
	}
)
