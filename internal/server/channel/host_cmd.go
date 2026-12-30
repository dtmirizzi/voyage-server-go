package channel

import (
	"maps"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The commands of client/command/commands that need the server. gmCommands, generated
// from CommandsExecutor.java, says their names, ranks and order.
//
// A command runs on the goroutine of the one who typed it. What it does to another player
// runs on that player's goroutine (cmdCall.on), and neither waits for the other.

// Port of constants/id/NpcId.java.
const (
	npcMapleAdministrator = 9010000
	npcSpinel             = 9000020
	npcTempleKeeper       = 2140000
)

type cmdFunc func(*cmdCall)

// cmdState is what the commands keep on the server.
type cmdState struct {
	ranking ranking
	login   atomic.Pointer[LoginServer]

	mu sync.Mutex // guards the two below
	// Port of client/autoban/AutobanFactory.java toggleIgnored and
	// net/packet/logging/MonitoredChrLogger.java toggleMonitored: the names by character id.
	ignored, monitored map[int32]string
	debugValues        [1000]int32 // ServerConstants.DEBUG_VALUES, of !set

	showPackets, showMoveLife atomic.Bool
	noRateCoupons             atomic.Bool // USE_SUPPLY_RATE_COUPONS turned off
	shutdown                  atomic.Pointer[func()]
}

// LoginServer is what the commands tell the login server that runs beside this one.
type LoginServer interface {
	// Forget drops who need not give the PIC again. Port of
	// net/server/coordinator/login/LoginBypassCoordinator.java unregisterLoginBypassEntry.
	Forget(hwid string, accountID int32)
	// CanFly and SetFly are net/server/Server.java canFly and changeFly.
	CanFly(accountID int32) bool
	SetFly(accountID int32, on bool)
}

// SetLoginServer gives @enableauth and !fly the login server.
func (srv *Server) SetLoginServer(l LoginServer) { srv.cmds.login.Store(&l) }

// cmdCall is one use of a command.
type cmdCall struct {
	srv  *Server
	s    *session // of who typed it, whose goroutine this is
	p    *Player
	a    *chatPlayerAdapter
	args []string // in lower case
}

// registerCommands adds every command that has a handler, in Java's order. The player
// commands that need no server are in package chat already.
func (srv *Server) registerCommands() {
	handlers := map[string]cmdFunc{}
	for _, group := range []map[string]cmdFunc{gm0Commands, gm1Commands, gm2Commands, gm3Commands, gm4Commands, gm5Commands, gm6Commands} {
		maps.Copy(handlers, group)
	}
	for level, list := range gmCommands {
		for i, name := range list.Names {
			h := handlers[name]
			if h == nil {
				continue
			}
			rank := level
			switch name { // registered without a rank in registerLv2Commands
			case "gachalist", "loot", "mobskill":
				rank = 0
			}
			srv.commands.Register(rank, list.Descriptions[i], srv.command(h), name)
		}
	}
}

func (srv *Server) command(h cmdFunc) chat.CommandFunc {
	return func(ctx *chat.CommandContext, args []string) {
		if a, ok := ctx.Player.(*chatPlayerAdapter); ok {
			h(&cmdCall{srv: srv, s: a.s, p: a.p, a: a, args: args})
		}
	}
}

// yellow is Character.yellowMessage.
func (c *cmdCall) yellow(text string) { c.s.send(chat.YellowTip(text)) }

// drop is Character.dropMessage(int, String).
func (c *cmdCall) drop(kind chat.NoticeType, text string) { c.s.tell(kind, text) }

// message is Character.message, and dropMessage(5, ...).
func (c *cmdCall) message(text string) { c.s.tell(chat.NoticePinkText, text) }

// last is Character.getLastCommandMessage: everything typed after the name, as typed.
func (c *cmdCall) last() string { return c.p.chat.lastCommandMessage }

// join is Command.joinStringFrom.
func (c *cmdCall) join(start int) string { return chat.JoinArgs(c.args, start) }

// arg returns the i'th parameter, or "".
func (c *cmdCall) arg(i int) string {
	if i < len(c.args) {
		return c.args[i]
	}
	return ""
}

// int is Integer.parseInt of the i'th parameter. Where Java throws, for a missing one or
// no number, the command ends without a word: the caller returns.
func (c *cmdCall) int(i int) (int32, bool) {
	n, err := strconv.ParseInt(c.arg(i), 10, 32)
	return int32(n), err == nil
}

// talk is AbstractPlayerInteraction.npcTalk.
func (c *cmdCall) talk(npc int32, text string) { c.s.send(plainNPCTalk(npc, text)) }

// Port of tools/PacketCreator.java getNPCTalk with "00 00" and no speaker.
func plainNPCTalk(npc int32, text string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_NPC_TALK)
	w.WriteByteInt(4)
	w.WriteInt(npc)
	w.WriteByteInt(0)
	w.WriteByteInt(0)
	w.WriteMapleString(text)
	w.WriteBytes([]byte{0, 0})
	return w
}

// find is getPlayerStorage().getCharacterByName of the world, or nil.
func (c *cmdCall) find(name string) *member {
	c.srv.mu.Lock()
	defer c.srv.mu.Unlock()
	for _, m := range c.srv.players {
		if m.world == c.p.world && strings.EqualFold(m.name, name) {
			return m
		}
	}
	return nil
}

// findHere is the same of the channel.
func (c *cmdCall) findHere(name string) *member {
	return c.srv.memberNamed(c.p.world, c.p.channel, name)
}

// everyone returns those of the world, of one channel unless it is 0.
func (c *cmdCall) everyone(channel int) []*member {
	c.srv.mu.Lock()
	defer c.srv.mu.Unlock()
	var all []*member
	for _, m := range c.srv.players {
		if m.world == c.p.world && (channel == 0 || m.channel == channel) {
			all = append(all, m)
		}
	}
	return all
}

// sameMap returns those on the player's map, itself among them.
func (c *cmdCall) sameMap() []*member {
	c.srv.mu.Lock()
	defer c.srv.mu.Unlock()
	all := []*member{c.p.member}
	c.srv.onMap(c.p, func(m *member, _ *view) {
		if m != c.p.member {
			all = append(all, m)
		}
	})
	return all
}

// on runs do with another player's session on that player's goroutine, or at once if it
// is the one who typed the command. do must not touch the typist's Player: it may only
// send to c.s.
func (c *cmdCall) on(m *member, do func(*session, *Player)) {
	if m == c.p.member {
		do(c.s, c.p)
		return
	}
	s := m.session
	s.post(func(p *Player) { do(s, p) })
}
