package channel

import (
	"fmt"
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The events that game masters open on a channel for players to join, and what else
// scripts ask of a script.Guest.
//
// Port of server/events/gm/Event.java and of the commands startevent, endevent, joinevent
// and leaveevent.

var (
	_ script.Guest   = (*npcTalk)(nil)
	_ script.Guest   = remoteTalk{}
	_ script.GMEvent = (*gmEvent)(nil)
)

// Port of constants/id/MapId.java.
const (
	eventCoconutHarvest   = 109080000
	eventSnowballEntrance = 109060001
)

const eventDefaultPlayers = 50

// gmEvent is Event.java.
type gmEvent struct {
	srv   *Server
	mapID int32
	limit int32 // guarded by srv.mu
}

func (e *gmEvent) MapID() int32 { return e.mapID }

// Limit is how many may still join.
func (e *gmEvent) Limit() int32 {
	e.srv.mu.Lock()
	defer e.srv.mu.Unlock()
	return e.limit
}

// AddLimit is addLimit and minusLimit.
func (e *gmEvent) AddLimit(by int32) {
	e.srv.mu.Lock()
	defer e.srv.mu.Unlock()
	e.limit += by
}

// gmEventOn is Channel.java getEvent: the event of a player's channel, or nil.
func (srv *Server) gmEventOn(p *Player) *gmEvent {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return srv.gmEvents[channelKey{p.world, p.channel}]
}

// setGMEvent is Channel.java setEvent.
func (srv *Server) setGMEvent(p *Player, e *gmEvent) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.gmEvents == nil {
		srv.gmEvents = map[channelKey]*gmEvent{}
	}
	if e == nil {
		delete(srv.gmEvents, channelKey{p.world, p.channel})
		return
	}
	srv.gmEvents[channelKey{p.world, p.channel}] = e
}

// registerGMCommands adds the commands of game masters that open and close events.
func (srv *Server) registerGMCommands() {
	// Port of client/command/commands/gm3/StartEventCommand.java. As there, the number of
	// players counts only when something follows it.
	srv.commands.Register(3, "Start an event on current map.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		players := eventDefaultPlayers
		if len(args) > 1 {
			n, err := strconv.ParseInt(args[0], 10, 32)
			if err != nil {
				return // Java fails
			}
			players = int(n)
		}
		p := a.p
		srv.setGMEvent(p, &gmEvent{srv: srv, mapID: p.Map.ID(), limit: int32(players)})
		name := ""
		if m := mapData(p.Map); m != nil {
			name = m.Name
		}
		text := fmt.Sprintf("[Event] An event has started on %s and will allow %d players to join. Type @joinevent to participate.", name, players)
		// Port of tools/PacketCreator.java earnTitleMessage.
		title := packet.NewOpcodeWriter(opcodes.Send_SCRIPT_PROGRESS_MESSAGE)
		title.WriteMapleString(text)
		srv.toWorld(p.world, title)
		srv.toWorld(p.world, chat.ServerNotice(chat.NoticeLightBlue, text))
	}, "startevent")

	// Port of client/command/commands/gm3/EndEventCommand.java.
	srv.commands.Register(3, "Close entry for ongoing event.", func(ctx *chat.CommandContext, _ []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		srv.setGMEvent(a.p, nil)
		a.s.tell(chat.NoticePinkText, "You have ended the event. No more players may join.")
	}, "endevent")

	// ---- gm1 commands ----

	srv.commands.Register(1, "Activate GM buffs on self.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdBuffMe(ctx, args)
	}, "buffme")

	srv.commands.Register(1, "Warp to a predefined map.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdGoto(ctx, args)
	}, "goto")

	srv.commands.Register(1, "Show what items drop from a mob.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdWhatDropsFrom(ctx, args)
	}, "whatdropsfrom")

	srv.commands.Register(1, "Show what drops an item.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdWhoDrops(ctx, args)
	}, "whodrops")

	// ---- gm2 commands ----

	srv.commands.Register(2, "Hide from players.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdHide(ctx, args)
	}, "hide")

	srv.commands.Register(2, "Toggle Hide.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdUnHide(ctx, args)
	}, "unhide")

	srv.commands.Register(2, "Fully heal your HP/MP.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdHeal(ctx, args)
	}, "heal")

	srv.commands.Register(2, "Warp to a map.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdWarp(ctx, args)
	}, "warp")

	srv.commands.Register(2, "Move a player to your location.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdWarpHere(ctx, args)
	}, "warphere", "summon")

	srv.commands.Register(2, "Warp to a player.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdWarpTo(ctx, args)
	}, "warpto", "reach", "follow")

	srv.commands.Register(2, "Show info about objects on current map.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdWhereami(ctx, args)
	}, "whereami")

	srv.commands.Register(2, "Recharge and refill all USE items.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdRecharge(ctx, args)
	}, "recharge")

	srv.commands.Register(2, "Set available SP.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdSp(ctx, args)
	}, "sp")

	srv.commands.Register(2, "Set available AP.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdAp(ctx, args)
	}, "ap")

	srv.commands.Register(2, "Max out all character stats.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdMaxStat(ctx, args)
	}, "maxstat")

	srv.commands.Register(2, "Set all primary stats to new value.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdSetStat(ctx, args)
	}, "setstat")

	srv.commands.Register(2, "Change job of a player.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdJob(ctx, args)
	}, "job")

	srv.commands.Register(2, "Set your level.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdLevel(ctx, args)
	}, "level")

	srv.commands.Register(2, "Clear drops by player.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdClearDrops(ctx, args)
	}, "cleardrops")

	srv.commands.Register(2, "Disconnect a player.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdDc(ctx, args)
	}, "dc")

	// ---- gm3 commands ----

	srv.commands.Register(3, "Kill a player.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdKill(ctx, args)
	}, "kill")

	srv.commands.Register(3, "Send a blue message to everyone on the server.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdNotice(ctx, args)
	}, "notice")

	srv.commands.Register(3, "Set sky background to black.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdNight(ctx, args)
	}, "night")

	srv.commands.Register(3, "Toggle white GM chat.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdToggleWhiteChat(ctx, args)
	}, "togglewhitechat")

	srv.commands.Register(3, "Show current position and foothold.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdPos(ctx, args)
	}, "pos")

	srv.commands.Register(3, "Set base HP/MP of a player.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdMaxHpMp(ctx, args)
	}, "maxhpmp")

	srv.commands.Register(3, "Set HP/MP of a player.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdHpMp(ctx, args)
	}, "hpmp")

	srv.commands.Register(3, "Toggle mute players in the map.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdMuteMap(ctx, args)
	}, "mutemap")

	srv.commands.Register(3, "Kill all mobs in the map.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdKillAll(ctx, args)
	}, "killall")

	srv.commands.Register(3, "Kill all players in the map.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdKillMap(ctx, args)
	}, "killmap")

	// ---- gm4 commands ----

	srv.commands.Register(4, "Set scrolling server message.", func(ctx *chat.CommandContext, args []string) {
		a, ok := ctx.Player.(*chatPlayerAdapter)
		if !ok {
			return
		}
		a.cmdServerMessage(ctx, args)
	}, "servermessage")
}

// Port of client/command/commands/gm0/JoinEventCommand.java.
func (a *chatPlayerAdapter) joinEvent() {
	s, p := a.s, a.p
	refuse := func(why string) { s.tell(chat.NoticePinkText, why) }
	if m := mapData(p.Map); m != nil && m.HasFieldLimit(gamemap.FieldLimitCannotMigrate) {
		refuse("You are currently in a map where you can't join an event.")
		return
	}
	event := s.srv.gmEventOn(p)
	switch {
	case event == nil:
		refuse("There is currently no event in progress.")
	case event.mapID == p.Map.ID():
		refuse("You are already in the event.")
	case event.Limit() <= 0:
		refuse("The limit of players for the event has already been reached.")
	default:
		p.remember("EVENT", p.here())
		if event.mapID == eventCoconutHarvest || event.mapID == eventSnowballEntrance {
			s.npcTalk().SetTeam(int8(event.Limit() % 2))
		}
		event.AddLimit(-1)
		p.rememberOnWarp()
		if err := s.changeMap(event.mapID, randomSpawnPoint); err != nil {
			s.log.Warn("cannot join an event", "map", event.mapID, "err", err)
		}
	}
}

// Port of client/command/commands/gm0/LeaveEventCommand.java. The ola ola and fitness
// events, whose times it also resets, are not ported.
func (a *chatPlayerAdapter) leaveEvent() {
	s, p := a.s, a.p
	back := p.takeLocation("EVENT")
	if back == -1 {
		s.tell(chat.NoticePinkText, "You are not currently in an event.")
		return
	}
	p.rememberOnWarp()
	if err := s.changeMap(back, randomSpawnPoint); err != nil {
		s.log.Warn("cannot leave an event", "map", back, "err", err)
		return
	}
	if event := s.srv.gmEventOn(p); event != nil {
		event.AddLimit(1)
	}
}

// GMEvent is scripting/npc/NPCConversationManager.java getEvent.
func (t *npcTalk) GMEvent() script.GMEvent {
	if e := t.s.srv.gmEventOn(t.p); e != nil {
		return e
	}
	return nil
}

func (r remoteTalk) PlayerNPC(scriptID int32) (n *script.PlayerNPC) {
	r.ask(func(t *npcTalk) { n = t.PlayerNPC(scriptID) })
	return n
}

func (r remoteTalk) HasPlayerNPC(mapID int32) (has bool) {
	r.ask(func(t *npcTalk) { has = t.HasPlayerNPC(mapID) })
	return has
}

func (r remoteTalk) GMEvent() (e script.GMEvent) {
	r.ask(func(t *npcTalk) { e = t.GMEvent() })
	return e
}

func (r remoteTalk) HasLevel30Character() (has bool) {
	r.ask(func(t *npcTalk) { has = t.HasLevel30Character() })
	return has
}

func (r remoteTalk) RunMapScript(path string) { r.change(func(t *npcTalk) { t.RunMapScript(path) }) }
