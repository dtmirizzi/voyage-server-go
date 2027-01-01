package script

import "time"

// charRef and clientRef are the parameters of methods that take a Character or a Client.
// Both stand for a player, as a Client here is a player and their connection.
type (
	charRef   struct{ *Client }
	clientRef struct{ *Client }
)

// Positioned is a Player that knows where on the map it is.
type Positioned interface {
	Position() Point
}

// character is a player as scripts see them, or null: what getPlayer() returns, and what
// they find on maps, in parties and in events.
func (m *Manager) character(c *Client) handle {
	if c == nil {
		return handle{}
	}
	return handle{charRef{c}, (&interaction{manager: m, client: c}).playerMethods()}
}

func (m *Manager) characters(clients []*Client) list {
	var all list
	for _, c := range clients {
		all = append(all, m.character(c))
	}
	return all
}

// playerMethods lists the methods of client/Character.java that scripts call on getPlayer()
// and that the Player can answer.
func (i *interaction) playerMethods() methods {
	p := i.player()
	h := notPorted(playerNotPorted).extend(methods{
		"getId":        {p.ID},
		"getName":      {p.Name},
		"getGender":    {p.Gender},
		"getLevel":     {p.Level},
		"getJob":       {func() handle { return jobHandle(p.JobID()) }},
		"getMapId":     {p.MapID},
		"getMeso":      {p.Meso},
		"gainMeso":     {p.GainMeso},
		"changeMap":    {p.ChangeMap, p.ChangeMapToPortal, p.ChangeMapToPortalName},
		"saveLocation": {p.SaveLocation},
		// Java's is null where there is none.
		"getAreaInfo": {func(area int16) *string {
			if info := p.GetAreaInfo(area); info != "" {
				return &info
			}
			return nil
		}},
		"getSavedLocation": {p.SavedLocation},
		"getClient":        {func() handle { return i.manager.clientHandle(i.client) }},
		"setCS":            {p.SetCS},
		// Port of startMapEffect.
		"startMapEffect": {
			func(text string, itemID int32) { i.startMapEffect(text, itemID, 30*time.Second) },
			func(text string, itemID, duration int32) {
				i.startMapEffect(text, itemID, time.Duration(duration)*time.Millisecond)
			},
		},
		// Port of client/Job.java getType, of a job that is not custom made.
		"getJobType": {func() int32 { return p.JobID() / 1000 }},
		"message":    {func(message string) { i.send(serverNotice(5, message)) }},
		"dropMessage": {
			func(message string) { i.send(serverNotice(0, message)) },
			func(kind int32, message string) { i.send(serverNotice(kind, message)) },
		},
	})
	h.extend(i.extraPlayerMethods())
	h.extend(i.pqPlayerMethods())
	h.extend(i.weddingPlayerMethods())
	h.extend(i.upstreamPlayerMethods())
	h["sendPacket"] = []any{func(sent packetRef) { i.client.Sink.SendPacket(sent.payload) }}
	if host, ok := p.(DojoHost); ok {
		h["setDojoStage"] = []any{host.SetDojoStage}
	}
	if host, ok := p.(InventoryHost); ok {
		h["getInventory"] = []any{func(t inventoryTypeRef) methods { return inventoryMethods(host, t.t) }}
	}
	if host, ok := p.(BuffHost); ok {
		h["getBuffSource"] = []any{func(stat buffStatRef) int32 { return host.BuffSource(stat.bit) }}
	}
	if host, ok := p.(JobChanger); ok {
		h["changeJob"] = []any{func(job jobRef) { host.ChangeJob(int32(*job.Job)) }}
	}
	if host, ok := p.(MapHost); ok {
		h["changeMap"] = append(h["changeMap"], func(to mapRef) { p.ChangeMapToPortal(to.ID(), 0) },
			func(to mapRef, portal int32) { p.ChangeMapToPortal(to.ID(), portal) },
			func(to mapRef, portal portalRef) {
				var id int32 // Java goes to the first portal when given none
				if portal.MapPortal != nil {
					id = portal.ID
				}
				p.ChangeMapToPortal(to.ID(), id)
			})
		h["getMap"] = []any{func() handle { return i.manager.mapHandle(host.Map()) }}
		h["getWarpMap"] = []any{func(id int32) handle { return i.manager.mapHandle(i.warpMap(host)(id)) }}
	}
	if host, ok := p.(PartyHost); ok {
		h["getParty"] = []any{func() handle { return i.manager.partyHandle(host.Party()) }}
	}
	if host, ok := p.(EventHost); ok {
		h["getEventInstance"] = []any{func() handle { return i.manager.eventHandle(host.EventInstance()) }}
		h["getExpRate"], h["getMesoRate"] = []any{host.ExpRate}, []any{host.MesoRate}
	}
	if host, ok := p.(StorageHost); ok {
		h["getStorage"] = []any{func() handle { return host.Storage().handle() }}
	}
	h["getAbstractPlayerInteraction"] = []any{func() handle { return handle{methods: i.methods()} }}
	if user, ok := p.(ItemUser); ok {
		// Port of cancelEffect(int).
		h["cancelEffect"] = []any{user.CancelItem}
	}
	if host, ok := p.(Respawner); ok {
		// Port of respawn(int) and respawn(EventInstanceManager, int).
		h["respawn"] = []any{
			func(to int32) { host.Respawn(to) },
			func(in eventRef, to int32) {
				in.Unregister(i.client)
				host.Respawn(to)
			},
		}
	}
	h["equals"] = []any{func(o charRef) bool { return o.Client != nil && o.Player.ID() == p.ID() }}
	if host, ok := p.(GagaRescuer); ok {
		h["getEvents"] = []any{func() methods { return eventsMap(host) }}
	}
	if host, ok := p.(MapSetter); ok {
		h["setMap"] = []any{host.SetMapID}
	}
	if host, ok := p.(Positioned); ok {
		h["getPosition"] = []any{func() handle { return pointHandle(host.Position()) }}
	}
	return h
}

// Respawner is a Player whose death can be undone. Respawn is client/Character.java
// respawn, after the event: to that map, with 50 HP.
type Respawner interface{ Respawn(mapID int32) }

// playerNotPorted is what scripts call on a Character that needs more than a Player has.
var playerNotPorted = []string{
	"getMap", "getPosition", "getWarpMap",
	"addDojoPointsByMap", "canHold", "getBuffSource", "changeJob", "countItem", "disbandGuild",
	"enteredScript", "forceUpdateItem", "gainAriantPoints", "gainExp",
	"genericGuildMessage", "getAriantColiseum",
	"getAriantPoints", "getBuddylist", "getCashShop", "getDojoPoints",
	"getDojoStage", "getEventInstance", "getEvents", "getExp", "getExpRate", "getFace",
	"getFamilyEntry", "getFestivalPoints", "getFinishedDojoTutorial", "getGuild",
	"getGuildId", "getGuildRank", "getHair", "getHp", "getInventory", "getJobStyle",
	"getMGC", "getMarriageInstance", "getMarriageRing", "getMesoRate", "getMount",
	"getNoPets", "getNpcCooldown", "resetEnteredScript", "getPartnerId", "getParty", "getPet", "getQuestStatus",
	"getRemainingSp", "getSkillLevel", "getStorage", "getTeam", "getVanquisherKills",
	"getVanquisherStage", "getWorld", "gmLevel", "gotPartyQuestItem", "hasEntered",
	"haveItem", "haveItemEquipped", "haveItemWithId", "increaseGuildCapacity", "isAlive",
	"isCygnus", "isGM", "isMale", "isMarried", "isRecvPartySearchInviteEnabled", "levelUp",
	"peekSavedLocation", "removePartyQuestItem", "resetStats", "sendPacket",
	"setBuddyCapacity", "setChalkboard", "setChallenged", "setDojoPoints",
	"setDojoStage", "setFinishedDojoTutorial", "setMarriageItemId", "setName",
	"setNpcCooldown", "setPartyQuest", "setPartyQuestItemObtained", "setVanquisherKills",
	"setVanquisherStage", "showHint", "toggleRecvPartySearchInvite", "updateAreaInfo", "updateHp",
}
