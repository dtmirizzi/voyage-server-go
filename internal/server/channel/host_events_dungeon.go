package channel

// Mini-dungeons: maps off a hunting ground that one player or party has to itself for a
// while. Port of server/maps/MiniDungeon.java and MiniDungeonInfo.java, of
// addMiniDungeon in net/server/channel/Channel.java and of their calls in MapleMap.java
// and World.java.

import (
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

var (
	_ script.DungeonStarter = (*npcTalk)(nil)
	_ script.DungeonStarter = (*eventPlayer)(nil)
)

// miniDungeons are those of MiniDungeonInfo.java: the map that one is entered from, the
// first of its maps, and how many more follow it.
var miniDungeons = []struct{ base, first, more int32 }{
	{105050100, 105050101, 30}, // Cave of Mushrooms
	{105040304, 105040320, 34}, // Golem's Castle Ruins
	{260020600, 260020630, 30}, // Hill of Sandstorms
	{100020000, 100020100, 30}, // Henesys Pig Farm
	{105090311, 105090320, 30}, // Drake's Blue Cave
	{221023400, 221023401, 30}, // Drummer Bunny's Lair
	{240020500, 240020512, 30}, // The Round Table of Kentaurus
	{240040511, 240040800, 19}, // The Restoring Memory
	{240040520, 240040900, 19}, // Newt Secured Zone
	{251010402, 251010410, 30}, // Pillage of Treasure Island
	{261020300, 261020301, 30}, // Critical Error
	{551030000, 551030001, 19}, // Longest Ride on ByeBye Station
}

// dungeonBase returns the map that the mini-dungeon of a map is left to, and whether the
// map is one of a mini-dungeon.
func dungeonBase(mapID int32) (int32, bool) {
	for _, d := range miniDungeons {
		if mapID >= d.first && mapID <= d.first+d.more {
			return d.base, true
		}
	}
	return 0, false
}

// miniDungeon is one that is taken. srv.mu guards it.
type miniDungeon struct {
	base    int32
	ends    time.Time
	players []*member
	timer   *time.Timer // nil once it is over
}

// startDungeon takes the mini-dungeon of a map, unless it is taken.
func (srv *Server) startDungeon(key fieldKey) bool {
	base, ok := dungeonBase(key.mapID)
	if !ok {
		return false
	}
	m, err := srv.maps.Map(key.mapID)
	if err != nil || mapData(m) == nil {
		return false
	}
	length := time.Duration(mapData(m).TimeLimit) * time.Second
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.dungeons[key] != nil {
		return false
	}
	if srv.dungeons == nil {
		srv.dungeons = map[fieldKey]*miniDungeon{}
	}
	d := &miniDungeon{base: base, ends: srv.now().Add(length)}
	d.timer = srv.after(length, func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		srv.closeDungeon(d)
	})
	srv.dungeons[key] = d
	return true
}

// closeDungeon sends everyone in a mini-dungeon back. srv.mu must be held.
// Port of MiniDungeon.java close.
func (srv *Server) closeDungeon(d *miniDungeon) {
	for _, m := range d.players {
		m.session.post(func(p *Player) {
			if err := p.session.changeMap(d.base, randomSpawnPoint); err != nil {
				p.session.log.Error("could not leave a mini-dungeon", "err", err)
			}
		})
	}
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
}

// enterDungeon shows a player who came to a taken mini-dungeon how long it lasts.
// srv.mu must be held. Port of MiniDungeon.java registerPlayer.
func (srv *Server) enterDungeon(p *Player) {
	d := srv.dungeons[p.field()]
	if d == nil {
		return
	}
	if left := int32(d.ends.Sub(srv.now()) / time.Second); left > 0 {
		p.send(clockShown(left))
	}
	if d.timer != nil {
		d.players = append(d.players, p.member)
	}
}

// leaveDungeon takes a player out of the mini-dungeon of a field. The last one gives it
// up, and a party leader who leaves closes it. srv.mu must be held.
// Port of MiniDungeon.java unregisterPlayer.
func (srv *Server) leaveDungeon(p *Player, from fieldKey) {
	d := srv.dungeons[from]
	if d == nil {
		return
	}
	stop := packet.NewOpcodeWriter(opcodes.Send_STOP_CLOCK)
	stop.WriteByteInt(0)
	p.send(stop)
	d.players = slices.DeleteFunc(d.players, func(m *member) bool { return m == p.member })
	leader := srv.leadsParty(p)
	if len(d.players) == 0 {
		if d.timer != nil {
			d.timer.Stop()
		}
		delete(srv.dungeons, from)
		return
	}
	if leader {
		srv.closeDungeon(d)
	}
}

// leadsParty reports whether the player is the leader of a party.
func (srv *Server) leadsParty(p *Player) bool {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	party := hub.parties[hub.partyByChar[p.Char.ID]]
	return party != nil && party.leaderID == p.Char.ID
}

// StartDungeonInstance takes one of the channel's mini-dungeons.
func (t *npcTalk) StartDungeonInstance(mapID int32) bool {
	return t.s.srv.startDungeon(fieldKey{t.s.world, t.s.channel, mapID, 0})
}

// StartDungeonInstance takes one of the channel's mini-dungeons.
func (e *eventPlayer) StartDungeonInstance(mapID int32) bool {
	return e.s.srv.startDungeon(fieldKey{e.s.world, e.s.channel, mapID, 0})
}
