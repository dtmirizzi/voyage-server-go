package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Port of client/command/commands/gm3.

var gm3Commands = map[string]cmdFunc{
	"startevent": (*cmdCall).startEvent,
	"endevent":   (*cmdCall).endEvent,
}

// Port of StartEventCommand.java. As there, the number of players counts only when
// something follows it.
func (c *cmdCall) startEvent() {
	players := int32(eventDefaultPlayers)
	if len(c.args) > 1 {
		n, ok := c.int(0)
		if !ok {
			return
		}
		players = n
	}
	c.srv.setGMEvent(c.p, &gmEvent{srv: c.srv, mapID: c.p.Map.ID(), limit: players})
	name := ""
	if m := mapData(c.p.Map); m != nil {
		name = m.Name
	}
	text := "[Event] An event has started on " + name + " and will allow " + decimal(players) + " players to join. Type @joinevent to participate."
	// Port of tools/PacketCreator.java earnTitleMessage.
	title := packet.NewOpcodeWriter(opcodes.Send_SCRIPT_PROGRESS_MESSAGE)
	title.WriteMapleString(text)
	c.srv.toWorld(c.p.world, title)
	c.srv.toWorld(c.p.world, chat.ServerNotice(chat.NoticeLightBlue, text))
}

// Port of EndEventCommand.java.
func (c *cmdCall) endEvent() {
	c.srv.setGMEvent(c.p, nil)
	c.message("You have ended the event. No more players may join.")
}
