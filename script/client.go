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
	h["getChannelServer"] = []any{func() methods { return m.channelMethods(c) }}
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
