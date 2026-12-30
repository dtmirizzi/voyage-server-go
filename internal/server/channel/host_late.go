package channel

import (
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// host_late.go: what players who arrive later than the first one see of the map.
// Port of server/maps/MapleMap.java sendObjectPlacement, addPlayer (clocks, forced equips),
// and tools/PacketCreator.java spawnPlayerMapObject (guild, buffs, mount, chalkboard).

// ---- Late-arrival spawning (sendObjectPlacement) ----

// showLateArrivalObjects sends shop and hired merchant boxes to a player who just entered
// the map, so they see existing ones. MiniGame boxes are shown through their owner's
// spawnPlayer packet, not separately (MiniGame.sendSpawnData is empty in Java).
// Port of the non-ranged part of server/maps/MapleMap.java sendObjectPlacement.
func (srv *Server) showLateArrivalObjects(p *Player) {
	hub := economyOf(srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()

	mapID := p.Map.ID()
	for _, shop := range hub.playerShops {
		if shop.mapID == mapID && shop.ownerID != p.Char.ID {
			p.send(updatePlayerShopBoxPacket(shop))
		}
	}
	for _, hm := range hub.hiredMerchants {
		if hm.mapID == mapID && hm.ownerID != p.Char.ID {
			p.send(spawnHiredMerchantBoxPacket(hm))
		}
	}
}

// ---- Map clocks ----

// showMapClock sends the wall-clock time if the map has a clock.
// Port of the hasClock part of MapleMap.java addPlayer.
func (srv *Server) showMapClock(p *Player) {
	if d := mapData(p.Map); d != nil && d.HasClock {
		now := time.Now()
		p.send(getClockTimePacket(now.Hour(), now.Minute(), now.Second()))
	}
}

// ---- Forced equip and stats ----

// showForcedMapEquip sends FORCED_MAP_EQUIP if the map has forced equipment.
// Port of the hasForcedEquip and specialEquip parts of MapleMap.java addPlayer.
func (srv *Server) showForcedMapEquip(p *Player) {
	d := mapData(p.Map)
	if d == nil {
		return
	}
	// hasForcedEquip: fieldType 81 or 82
	if d.FieldType == 81 || d.FieldType == 82 {
		p.send(showForcedEquipPacket(-1))
	}
	// specialEquip: fieldType 4 or 19 (coconut)
	if d.FieldType == 4 || d.FieldType == 19 {
		p.send(coconutScorePacket(0, 0))
		p.send(showForcedEquipPacket(p.misc2.team))
	}
}

// showAranGodlyStats sends FORCED_STAT_SET on maps that have godly stats for Aran.
// Port of the isGodlyStatMap part of MapleMap.java addPlayer.
func (srv *Server) showAranGodlyStats(p *Player) {
	if isGodlyStatMap(p.Map.ID()) {
		p.send(aranGodlyStatsPacket())
	}
}

// isGodlyStatMap reports whether a map id is one of the Aran tutorial Burning Forest maps.
// Port of constants/id/MapId.java isGodlyStatMap.
func isGodlyStatMap(id int32) bool {
	return id == 914000200 || id == 914000210 || id == 914000220
}

// changeBackgroundEffectPacket is the port of tools/PacketCreator.java changeBackgroundEffect.
// SET_BACK_EFFECT is sent by the GM @night command (WP4) and requires backgroundTypes
// to be loaded from map data (not yet ported).
//
//nolint:unused // available for WP4 (GM @night command)
func changeBackgroundEffectPacket(remove bool, layer int, transition int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SET_BACK_EFFECT)
	w.WriteBool(remove)
	w.WriteInt(0) // unknown int32
	w.WriteByteInt(layer)
	w.WriteInt(transition)
	return w
}

// ---- Packet helpers ported from PacketCreator.java ----

// getClockTimePacket is the port of tools/PacketCreator.java getClockTime.
func getClockTimePacket(hour, min, sec int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CLOCK)
	w.WriteByteInt(1) // clock type: current time
	w.WriteByteInt(hour)
	w.WriteByteInt(min)
	w.WriteByteInt(sec)
	return w
}

// showForcedEquipPacket is the port of tools/PacketCreator.java showForcedEquip.
func showForcedEquipPacket(team int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FORCED_MAP_EQUIP)
	if team > -1 {
		w.WriteByteInt(team) // 00 = red, 01 = blue
	}
	return w
}

// coconutScorePacket is the port of tools/PacketCreator.java coconutScore.
func coconutScorePacket(team1, team2 int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_COCONUT_SCORE)
	w.WriteShort(team1)
	w.WriteShort(team2)
	return w
}

// aranGodlyStatsPacket is the port of tools/PacketCreator.java aranGodlyStats.
func aranGodlyStatsPacket() *packet.Writer {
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

// ---- spawnPlayer guild lookup ----

// guildSummaryInfo is what spawnPlayerMapObject writes of a guild.
// Port of net/server/guild/GuildSummary.
type guildSummaryInfo struct {
	name        string
	logoBG      int16
	logoBGColor int8
	logo        int16
	logoColor   int8
}

// guildSummary returns the summary of a guild, or nil if there is none.
// Port of net/server/world/World.java getGuildSummary.
func (srv *Server) guildSummary(guildID int32, world int) *guildSummaryInfo {
	if guildID < 1 {
		return nil
	}
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	g := hub.guilds[guildID]
	if g == nil || g.world != world {
		return nil
	}
	return &guildSummaryInfo{
		name:        g.name,
		logoBG:      g.logoBG,
		logoBGColor: g.logoBGColor,
		logo:        g.logo,
		logoColor:   g.logoColor,
	}
}

// ---- spawnPlayer components ----

// writeGuildInfo writes the guild name and logo for spawnPlayerMapObject.
// Port of the guild part of PacketCreator.java spawnPlayerMapObject.
func (srv *Server) writeGuildInfo(w *packet.Writer, p *Player) {
	c := p.Char
	if c.GuildID < 1 {
		w.WriteMapleString("")
		w.WriteZeroBytes(6)
		return
	}
	gs := srv.guildSummary(c.GuildID, p.world)
	if gs == nil {
		w.WriteMapleString("")
		w.WriteZeroBytes(6)
		return
	}
	w.WriteMapleString(gs.name)
	w.WriteShort(int(gs.logoBG))
	w.WriteByteInt(int(gs.logoBGColor))
	w.WriteShort(int(gs.logo))
	w.WriteByteInt(int(gs.logoColor))
}

// writeForeignBuffs writes the buffs that other players see on a character.
// Port of tools/PacketCreator.java writeForeignBuffs and twoState.
func writeForeignBuffs(w *packet.Writer, p *Player) {
	shown := !p.chat.hidden

	// bits 96-127
	w.WriteInt(0)

	// bits 64-95: the two-state ones (82-88), Wind Walk (66)
	var windWalk int32
	// Wind Walk not yet tracked in Go
	w.WriteInt(0x01FC0000 | (windWalk & 0x4))

	// bits 32-63: Morph (33), Ghost (49)
	morph, ghost := int32(0), int32(0)
	// Morph and Ghost not yet tracked in Go
	w.WriteInt((morph & 2) | (ghost & 0x20000))

	// bits 0-31: DarkSight, Combo, ShadowPartner, SoulArrow
	var buffmask int64
	if shown {
		if _, ok := p.buffValue(buffDarkSight); ok {
			buffmask |= int64(buffDarkSight.value)
		}
	}
	// Combo, ShadowPartner not yet tracked in Go
	if _, ok := p.buffValue(buffSoulArrow); ok {
		buffmask |= int64(buffSoulArrow.value)
	}
	w.WriteInt(int32((buffmask >> 32) & 0xffffffff))

	// combo byte
	w.WriteByteInt(0)
	// morph short
	if morph != 0 {
		w.WriteShort(int(morph))
	}
	// ghost short
	if ghost != 0 {
		w.WriteShort(int(ghost))
	}
	w.WriteByteInt(0)
	w.WriteByteInt(0)

	// Energy Charge: twoState(p, energyBar, 0) + short
	w.WriteInt(0) // value
	w.WriteInt(0) // reason
	w.WriteByteInt(0)
	w.WriteInt(0)
	w.WriteShort(0)

	// Dash speed: twoState(p, dash ? 1 : 0, 0) + short
	dash := p.hasDash()
	if dash {
		w.WriteInt(1)
	} else {
		w.WriteInt(0)
	}
	w.WriteInt(0)
	w.WriteByteInt(0)
	w.WriteInt(0)
	w.WriteShort(0)

	// Dash jump: twoState(p, dash ? 1 : 0, 0) + short
	if dash {
		w.WriteInt(1)
	} else {
		w.WriteInt(0)
	}
	w.WriteInt(0)
	w.WriteByteInt(0)
	w.WriteInt(0)
	w.WriteShort(0)

	// Riding: twoState(p, mount item id or 0, mount skill id or 0)
	// Monster Riding buff not yet tracked in Go
	w.WriteInt(0)
	w.WriteInt(0)
	w.WriteByteInt(0)
	w.WriteInt(0)

	// Speed Infusion: twoState(p, 0, 0) + byte + int + short
	w.WriteInt(0)
	w.WriteInt(0)
	w.WriteByteInt(0)
	w.WriteInt(0)
	w.WriteByteInt(0)
	w.WriteInt(0)
	w.WriteShort(0)

	// Homing Beacon: twoState(p, 0, 0) + int
	w.WriteInt(0)
	w.WriteInt(0)
	w.WriteByteInt(0)
	w.WriteInt(0)
	w.WriteInt(0)

	// Last one: twoState(p, 0, 0) + short
	w.WriteInt(0)
	w.WriteInt(0)
	w.WriteByteInt(0)
	w.WriteInt(0)
	w.WriteShort(0)
}

// hasDash reports whether the player has Dash active.
// Port of the dash check in PacketCreator.java writeForeignBuffs.
func (p *Player) hasDash() bool {
	for _, id := range skillsNotBuffs {
		if _, ok := p.Char.Skills.Get(id); ok {
			return true
		}
	}
	return false
}

// writeMountInfo writes the mount level, exp and tiredness for spawnPlayerMapObject.
// Port of the mount part of PacketCreator.java spawnPlayerMapObject.
func writeMountInfo(w *packet.Writer, p *Player) {
	c := p.Char
	if c.Mount.Level == 0 && c.Mount.Exp == 0 && c.Mount.Tiredness == 0 {
		w.WriteInt(1)  // mob level
		w.WriteLong(0) // mob exp + tiredness
	} else {
		w.WriteInt(c.Mount.Level)
		w.WriteInt(c.Mount.Exp)
		w.WriteInt(c.Mount.Tiredness)
	}
}

// writeShopBox writes the player shop or minigame box for spawnPlayerMapObject.
// Port of the shop/minigame part of PacketCreator.java spawnPlayerMapObject.
func writeShopBox(w *packet.Writer, p *Player) {
	hub := economyOf(p.session.srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()

	if shop, ok := hub.playerShopByChar[p.Char.ID]; ok && shop != nil && shop.ownerID == p.Char.ID {
		// PlayerShop: same as updatePlayerShopBoxInfo
		w.WriteByteInt(4)
		w.WriteInt(shop.objID)
		w.WriteMapleString(shop.description)
		w.WriteByteInt(0) // pw
		w.WriteByteInt(int(shop.itemID % 100))
		roomInfo := shopRoomInfo(shop)
		w.WriteByteInt(int(roomInfo[0])) // curPlayers
		w.WriteByteInt(int(roomInfo[1])) // maxPlayers
		w.WriteByteInt(0)
		return
	}
	if mg, ok := hub.miniGameByChar[p.Char.ID]; ok && mg != nil && mg.ownerID == p.Char.ID {
		// MiniGame: addAnnounceBox
		gameType := byte(1) // Omok
		if !mg.isOmok {
			gameType = 2 // MatchCard
		}
		w.WriteByteInt(int(gameType))
		w.WriteInt(mg.objID)
		w.WriteMapleString(mg.description)
		w.WriteBool(mg.password != "")
		w.WriteByteInt(int(mg.pieceType))
		if mg.visitorID == 0 {
			w.WriteByteInt(1) // amount = 1 player
		} else {
			w.WriteByteInt(2) // amount = full
		}
		w.WriteByteInt(2) // player capacity
		joinable := byte(0)
		if mg.started {
			joinable = 1
		}
		w.WriteByteInt(int(joinable))
		return
	}
	w.WriteByteInt(0)
}

// shopRoomInfo returns the room info bytes for a player shop.
// Port of PlayerShop.java getShopRoomInfo.
func shopRoomInfo(shop *playerShop) [2]byte {
	cur := byte(0)
	for _, v := range shop.visitors {
		if v != nil {
			cur++
		}
	}
	return [2]byte{cur, 3} // 3 max visitors
}

// writeChalkboardInfo writes the chalkboard for spawnPlayerMapObject.
// Port of the chalkboard part of PacketCreator.java spawnPlayerMapObject.
func writeChalkboardInfo(w *packet.Writer, p *Player) {
	if board := p.chat.chalkboard; board != "" {
		w.WriteByteInt(1)
		w.WriteMapleString(board)
	} else {
		w.WriteByteInt(0)
	}
}

// writeTeamInfo writes the team byte for spawnPlayerMapObject.
// Port of the team part of PacketCreator.java spawnPlayerMapObject.
func writeTeamInfo(w *packet.Writer, p *Player) {
	w.WriteByteInt(p.misc2.team)
}
