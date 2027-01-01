package channel

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// Port of client/command/commands/gm5, and of net/packet/logging.

var gm5Commands = map[string]cmdFunc{
	"debug":        (*cmdCall).debugCommand,
	"set":          (*cmdCall).setValues,
	"showpackets":  (*cmdCall).showPackets,
	"showmovelife": (*cmdCall).showMoveLife,
	"showsessions": (*cmdCall).showSessions,
	"iplist":       (*cmdCall).ipList,
}

// Port of SetCommand.java. The values are ServerConstants.DEBUG_VALUES, which a developer
// reads from the code they are trying out; nothing else does.
func (c *cmdCall) setValues() {
	c.srv.cmds.mu.Lock()
	defer c.srv.cmds.mu.Unlock()
	for i := range c.args {
		n, ok := c.int(i)
		if !ok || i >= len(c.srv.cmds.debugValues) {
			return
		}
		c.srv.cmds.debugValues[i] = n
	}
}

// Port of ShowPacketsCommand.java.
func (c *cmdCall) showPackets() {
	c.srv.cmds.showPackets.Store(!c.srv.cmds.showPackets.Load())
}

// Port of ShowMoveLifeCommand.java.
func (c *cmdCall) showMoveLife() {
	c.srv.cmds.showMoveLife.Store(!c.srv.cmds.showMoveLife.Load())
}

// The packets that are too many to log.
// Port of net/packet/logging/LoggingUtil.java and MonitoredChrLogger.java isRecvBlocked.
var (
	quietPackets = []opcodes.RecvOpcode{
		opcodes.Recv_MOVE_PLAYER, opcodes.Recv_HEAL_OVER_TIME, opcodes.Recv_SPECIAL_MOVE, opcodes.Recv_QUEST_ACTION,
		opcodes.Recv_MOVE_PET, opcodes.Recv_MOVE_LIFE, opcodes.Recv_NPC_ACTION,
	}
	unmonitoredPackets = []opcodes.RecvOpcode{
		opcodes.Recv_MOVE_PLAYER, opcodes.Recv_GENERAL_CHAT, opcodes.Recv_TAKE_DAMAGE, opcodes.Recv_MOVE_PET,
		opcodes.Recv_MOVE_LIFE, opcodes.Recv_NPC_ACTION, opcodes.Recv_FACE_EXPRESSION,
	}
)

// logPacket is what client/Client.java channelRead logs of a packet that has come.
func (s *session) logPacket(op opcodes.RecvOpcode, payload []byte) {
	if s.srv.cmds.showPackets.Load() && !slices.Contains(quietPackets, op) {
		s.log.Debug("Received packet id " + strconv.Itoa(int(op)))
	}
	if s.player == nil || slices.Contains(unmonitoredPackets, op) {
		return
	}
	s.srv.cmds.mu.Lock()
	_, monitored := s.srv.cmds.monitored[s.player.Char.ID]
	s.srv.cmds.mu.Unlock()
	if monitored {
		s.log.Info("monitored packet", "account", s.player.Char.AccountID, "character", s.player.Char.Name,
			"packet", strconv.Itoa(int(op))+"-"+strings.ToUpper(hex.EncodeToString(payload)))
	}
}

// Port of ShowSessionsCommand.java and net/server/coordinator/session/SessionCoordinator.java
// printSessionTrace. The sessions that are at the login server are not listed.
func (c *cmdCall) showSessions() {
	var accounts []int32
	var hwids []string
	func() {
		c.srv.mu.Lock()
		defer c.srv.mu.Unlock()
		for _, m := range c.srv.players {
			accounts = append(accounts, m.account)
			if m.session.hwid != "" {
				hwids = append(hwids, m.session.hwid)
			}
		}
	}()
	slices.Sort(accounts)
	slices.Sort(hwids)
	text := "Opened server sessions:\r\n\r\n"
	if len(accounts) > 0 {
		text += "Current online clients:\r\n"
		for _, id := range slices.Compact(accounts) {
			text += "  " + decimal(id) + "\r\n"
		}
	}
	if len(hwids) > 0 {
		text += "Current online HWIDs:\r\n"
		for _, hwid := range slices.Compact(hwids) {
			text += "  " + hwid + "\r\n"
		}
	}
	c.talk(npcTempleKeeper, text)
}

// Port of IpListCommand.java. This server has one world.
func (c *cmdCall) ipList() {
	text := "Player-IP relation:"
	if players := c.everyone(0); len(players) > 0 {
		text += "\r\n" + c.s.ch.World().Name() + "\r\n"
		for _, m := range players {
			text += "  " + m.name + " - " + m.session.remoteIP + "\r\n"
		}
	}
	c.talk(22000, text)
}

// Port of DebugCommand.java. "timer", the statistics of Java's thread pool, has nothing to
// report here; "Objects" of "map" and "Knowns aggro" of "monster" are not kept here.
func (c *cmdCall) debugCommand() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !debug <type>")
		return
	}
	switch c.args[0] {
	case "type", "help":
		text := "Available #bdebug types#k:\r\n\r\n"
		for i, kind := range []string{
			"monster", "packet", "portal", "spawnpoint", "pos", "map", "mobsp", "event", "areas", "reactors",
			"servercoupons", "playercoupons", "timer", "marriage", "buff", "",
		} {
			text += "#L" + strconv.Itoa(i) + "#" + kind + "#l\r\n"
		}
		c.talk(npcSpinel, text)
	case "monster", "portal", "spawnpoint", "map", "mobsp", "reactors":
		c.debugMap(c.args[0])
	case "pos":
		c.drop(chat.NoticeLightBlue, "Current map position: ("+double(c.p.Position.X)+", "+double(c.p.Position.Y)+").")
	case "event":
		if in := c.s.eventInstance(); in != nil {
			c.drop(chat.NoticeLightBlue, "Current event name: "+in.Name()+".")
		} else {
			c.drop(chat.NoticeLightBlue, "Player currently not in an event.")
		}
	case "areas":
		c.drop(chat.NoticeLightBlue, "Configured areas on map "+decimal(c.p.Map.ID())+":")
		if m := mapData(c.p.Map); m != nil {
			for i, r := range m.Areas {
				c.drop(chat.NoticeLightBlue, "Id: "+strconv.Itoa(i)+" -> posX: "+double(int32(r.X))+" posY: '"+double(int32(r.Y))+
					"' dX: "+double(int32(r.Width))+" dY: "+double(int32(r.Height))+".")
			}
		}
	case "servercoupons", "coupons": // no coupons run here
		c.drop(chat.NoticeLightBlue, "Currently active SERVER coupons: ")
	case "playercoupons":
		c.drop(chat.NoticeLightBlue, "Currently active PLAYER coupons: ")
	case "marriage":
		c.debugMarriages()
	case "buff":
		for _, b := range c.p.buffs {
			c.s.log.Debug("buff", "character", c.p.Char.Name, "source", b.source, "stats", b.stats, "ends", b.ends)
		}
	}
}

// double writes a whole number as Java writes a double of it.
func double(n int32) string { return decimal(n) + ".0" }

// debugMarriages logs the marriages that wait.
func (c *cmdCall) debugMarriages() {
	hub := misc2Of(c.srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	var queued []int32
	if w := hub.halls[c.p.world]; w != nil {
		for id := range w.queued {
			queued = append(queued, id)
		}
	}
	slices.Sort(queued)
	c.s.log.Debug("marriage status", "queued", queued)
}

// debugMap is the parts of !debug that look at the map.
func (c *cmdCall) debugMap(what string) {
	m := mapData(c.p.Map)
	var lines []string
	players := len(c.sameMap())
	npcs := c.srv.npcsOn(c.p.field(), c.p.Map)
	event := "null"
	if in := c.s.eventInstance(); in != nil {
		event = in.Name()
	}
	var once sync.Once
	unlock := func() { once.Do(c.srv.mu.Unlock) }
	c.srv.mu.Lock()
	defer unlock()
	f := c.srv.fields[c.p.field()]
	if f == nil {
		return
	}
	at := c.p.Position
	switch what {
	case "monster":
		for _, o := range f.mobs {
			target := "<none>"
			if o.controller != nil {
				target = o.controller.name + " Has aggro: " + strconv.FormatBool(o.angry)
			}
			lines = append(lines, "Monster ID: "+decimal(o.id)+" Aggro target: "+target)
		}
	case "portal":
		best := -1
		var shortest int
		if m != nil {
			for i, p := range m.Portals {
				dx, dy := p.Pos.X-int(at.X), p.Pos.Y-int(at.Y)
				if d := dx*dx + dy*dy; best < 0 || d < shortest {
					best, shortest = i, d
				}
			}
		}
		if best < 0 {
			lines = append(lines, "There is no portal on this map.")
			break
		}
		p := m.Portals[best]
		script, state := p.Script, "0"
		if set, ok := f.portalScripts[int32(p.ID)]; ok {
			script = set
		}
		if script == "" {
			script = "null"
		}
		if f.portalStates[int32(p.ID)] {
			state = "1"
		}
		lines = append(lines, "Closest portal: "+strconv.Itoa(p.ID)+" '"+p.Name+"' Type: "+strconv.Itoa(p.Type)+" --> toMap: "+
			strconv.Itoa(p.TargetMap)+" scriptname: '"+script+"' state: "+state+".")
	case "spawnpoint":
		var closest *spawnPoint
		var shortest int64
		for _, p := range f.points {
			dx, dy := int64(p.at.X-at.X), int64(p.at.Y-at.Y)
			if d := dx*dx + dy*dy; closest == nil || d < shortest {
				closest, shortest = p, d
			}
		}
		if closest == nil {
			lines = append(lines, "There is no mob spawn point on this map.")
			break
		}
		lines = append(lines, "Closest mob spawn point:  Position: x "+double(closest.at.X)+" y "+double(closest.at.Y)+
			" Spawns mobid: '"+strconv.Itoa(closest.life.ID)+"' --> canSpawn: "+strconv.FormatBool(!closest.denied)+
			" canSpawnRightNow: "+strconv.FormatBool(closest.ready(c.srv.now()))+".")
	case "map":
		lines = append(lines, "Current map id "+decimal(f.key.mapID)+", event: '"+event+"'; Players: "+strconv.Itoa(players)+
			", Mobs: "+strconv.Itoa(len(f.mobs))+", Reactors: "+strconv.Itoa(len(f.reactors))+", Items: "+strconv.Itoa(len(f.drops))+
			", NPCs: "+strconv.Itoa(len(npcs))+".")
	case "mobsp":
		lines = append(lines, "Mob spawnpoints on map "+decimal(f.key.mapID)+", with available Mob SPs "+strconv.Itoa(len(f.points))+
			", used "+strconv.Itoa(len(f.mobs))+":")
		for _, p := range f.points {
			spawned := "0"
			if p.taken {
				spawned = "1"
			}
			lines = append(lines, "  id: "+strconv.Itoa(p.life.ID)+" canSpawn: "+strconv.FormatBool(!p.denied)+" numSpawned: "+
				spawned+" x: "+double(p.at.X)+" y: "+double(p.at.Y)+" time: "+strconv.Itoa(p.life.MobTime)+" team: "+strconv.Itoa(p.life.Team))
		}
	case "reactors":
		lines = append(lines, "Current reactor states on map "+decimal(f.key.mapID)+":")
		for _, r := range f.reactors {
			lines = append(lines, "Id: "+decimal(r.id)+" Oid: "+decimal(r.oid)+" name: '"+r.name+"' -> Type: "+strconv.Itoa(r.kind())+
				" State: "+strconv.Itoa(int(r.state))+" Event State: "+strconv.Itoa(int(r.eventState))+
				" Position: x "+double(r.at.X)+" y "+double(r.at.Y)+".")
		}
	}
	unlock()
	for _, line := range lines {
		if what == "monster" {
			c.message(line)
		} else {
			c.drop(chat.NoticeLightBlue, line)
		}
	}
}
