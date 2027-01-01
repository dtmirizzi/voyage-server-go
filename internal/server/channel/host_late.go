package channel

import (
	"maps"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// What one sees of a map that was there before one came: boxes, dragons, the clock and
// what the map forces on who enters. Port of those parts of server/maps/MapleMap.java
// addPlayer and sendObjectPlacement.

// showBoxes shows who enters the shop signs and hired merchants of the map. Shops show
// from their creation, merchants once they are opened. A minigame's sign is part of its
// owner's SPAWN_PLAYER (MiniGame.java sendSpawnData is empty). srv.mu must be held.
// Port of PlayerShop.java and HiredMerchant.java sendSpawnData.
func (srv *Server) showBoxes(p *Player) {
	hub := economyOf(srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()

	// where it stands, not where its owner is now
	here := func(mapID int32, at channelKey) bool {
		return mapID == p.Map.ID() && at == (channelKey{p.world, p.channel})
	}
	for _, id := range slices.Sorted(maps.Keys(hub.hiredMerchants)) {
		if hm := hub.hiredMerchants[id]; hm.open && here(hm.mapID, hm.at) {
			p.send(spawnHiredMerchantBoxPacket(hm))
		}
	}
	for _, id := range slices.Sorted(maps.Keys(hub.playerShops)) {
		if shop := hub.playerShops[id]; here(shop.mapID, shop.at) {
			p.send(updatePlayerShopBoxPacket(shop))
		}
	}
}

// writeShopSign is Port of tools/PacketCreator.java updatePlayerShopBoxInfo, with
// server/maps/PlayerShop.java getShopRoomInfo. The hub must be locked.
func writeShopSign(w *packet.Writer, shop *playerShop) {
	w.WriteByteInt(4)
	w.WriteInt(shop.objID)
	w.WriteMapleString(shop.description)
	w.WriteByteInt(0) // no password
	w.WriteByteInt(int(shop.itemID % 100))
	visitors := 0
	for _, v := range shop.visitors {
		if v != nil {
			visitors++
		}
	}
	w.WriteByteInt(visitors)
	w.WriteByteInt(len(shop.visitors))
	w.WriteByteInt(0)
}

// writeRoomSign writes the shop or minigame that a character owns, for SPAWN_PLAYER.
// Port of that part of tools/PacketCreator.java spawnPlayerMapObject.
func (srv *Server) writeRoomSign(w *packet.Writer, characterID int32) {
	hub := economyOf(srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()

	if shop := hub.playerShopByChar[characterID]; shop != nil && shop.ownerID == characterID {
		writeShopSign(w, shop)
		return
	}
	g := hub.miniGameByChar[characterID]
	if g == nil || g.ownerID != characterID {
		w.WriteByteInt(0)
		return
	}
	players, playing := 1, false // addAnnounceBox(p, miniGame, 1, 0)
	if g.visitorMember != nil {
		players, playing = 2, g.progress != 0
	}
	w.WriteByteInt(int(g.roomType()))
	w.WriteInt(g.objID)
	w.WriteMapleString(g.description)
	w.WriteBool(g.password != "")
	w.WriteByteInt(int(g.pieceType))
	w.WriteByteInt(players)
	w.WriteByteInt(2) // capacity
	w.WriteBool(playing)
}

// writeGuild writes the guild of a character for SPAWN_PLAYER. Port of that part of
// tools/PacketCreator.java spawnPlayerMapObject.
func (srv *Server) writeGuild(w *packet.Writer, characterID int32) {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()

	g := hub.guilds[hub.guildByChar[characterID]]
	if g == nil {
		w.WriteMapleString("")
		w.WriteZeroBytes(6)
		return
	}
	w.WriteMapleString(g.name)
	w.WriteShort(int(g.logoBG))
	w.WriteByteInt(int(g.logoBGColor))
	w.WriteShort(int(g.logo))
	w.WriteByteInt(int(g.logoColor))
}

// showForcedEquip tells who enters what the field type forces. Port of
// MapleMap.java addPlayer with hasForcedEquip and specialEquip.
func showForcedEquip(p *Player) {
	d := mapData(p.Map)
	if d == nil {
		return
	}
	switch d.FieldType {
	case 81, 82:
		p.send(forcedMapEquip(-1))
	case 4, 19:
		p.send(coconutScore(0, 0))
		p.send(forcedMapEquip(p.misc2.team))
	}
}

// Port of tools/PacketCreator.java showForcedEquip.
func forcedMapEquip(team int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FORCED_MAP_EQUIP)
	if team > -1 {
		w.WriteByteInt(team) // 0 red, 1 blue
	}
	return w
}

// Port of tools/PacketCreator.java coconutScore.
func coconutScore(team1, team2 int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_COCONUT_SCORE)
	w.WriteShort(team1)
	w.WriteShort(team2)
	return w
}

// Port of constants/id/MapId.java isGodlyStatMap.
func isGodlyStatMap(id int32) bool {
	return id == 914000200 || id == 914000210 || id == 914000220
}

// Port of tools/PacketCreator.java aranGodlyStats.
func aranGodlyStats() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FORCED_STAT_SET)
	w.WriteBytes([]byte{
		0x1F, 0x0F, 0, 0,
		0xE7, 3, 0xE7, 3,
		0xE7, 3, 0xE7, 3,
		0xFF, 0, 0xE7, 3,
		0xE7, 3, 0x78, 0x8C,
	})
	return w
}

// showMapClock sends the time of day on a map with a clock. Port of the hasClock part of
// MapleMap.java addPlayer and of tools/PacketCreator.java getClockTime.
func (srv *Server) showMapClock(p *Player) {
	if d := mapData(p.Map); d == nil || !d.HasClock {
		return
	}
	now := srv.now().Local()
	w := packet.NewOpcodeWriter(opcodes.Send_CLOCK)
	w.WriteByteInt(1) // the time of day
	w.WriteByteInt(now.Hour())
	w.WriteByteInt(now.Minute())
	w.WriteByteInt(now.Second())
	p.send(w)
}

// broadcastNightEffect blackens the sky for everybody on p's map, for the @night command
// (client/command/commands/gm3/NightCommand.java). Port of MapleMap.java
// broadcastNightEffect and sendNightEffect, and of tools/PacketCreator.java
// changeBackgroundEffect.
func (srv *Server) broadcastNightEffect(p *Player) {
	d := mapData(p.Map)
	if d == nil {
		return
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, layer := range slices.Sorted(maps.Keys(d.BackTypes)) {
		if d.BackTypes[layer] < 3 {
			continue
		}
		w := packet.NewOpcodeWriter(opcodes.Send_SET_BACK_EFFECT)
		w.WriteBool(true)
		w.WriteInt(0)
		w.WriteByteInt(layer)
		w.WriteInt(0) // transition
		srv.onMap(p, func(m *member, _ *view) { m.send(w) })
	}
}
