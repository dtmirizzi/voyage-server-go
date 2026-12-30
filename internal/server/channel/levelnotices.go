package channel

import (
	"fmt"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Who hears of a level-up. Port of the end of client/Character.java levelUp.

// level200 is Character.java LEVEL_200.
const level200 = "[Congrats] %s has reached Level %d! Congratulate %s on such an amazing achievement!"

// announceHighestLevel tells the world of a player that reached the last level of its job.
func (t *npcTalk) announceHighestLevel(level int32) {
	name := t.p.Char.Name // Character.java getMedalText comes first
	if medal := t.p.Char.Inventory(character.InventoryEquipped).Item(slotMedal); medal != nil {
		if book := t.s.srv.book(); book != nil {
			name = "<" + book.name(medal.ItemID) + "> " + name
		}
	}
	t.s.srv.toWorld(t.p.world, chat.ServerNotice(chat.NoticeLightBlue, fmt.Sprintf(level200, name, level, name)))
}

// afterLevelUp tells the guild and the family of a level-up. At level 10 the player leaves
// its party; USE_PERFECT_PITCH is off.
func (t *npcTalk) afterLevelUp() {
	s, me := t.s, t.p
	srv, c := s.srv, me.Char
	hub := srv.social()
	var guild []int32
	hub.mu.Lock()
	if g := hub.guilds[hub.guildByChar[c.ID]]; g != nil {
		guild = g.memberIDs()
	}
	hub.mu.Unlock()
	srv.broadcastToIDs(me.world, guild, c.ID, levelUpMessage(2, c.Level, c.Name))

	if c.Level == 10 && s.leaveOwnParty() {
		s.showHint("You have reached #blevel 10#k, therefore you must leave your #rstarter party#k.", 0)
	}
	s.guildUpdate()

	if senior := srv.giveFamilyRep(me.world, c.ID, c.Level, familyRepPerLevelUp); senior != 0 {
		if m, _ := srv.findOnlineByID(me.world, senior); m != nil { // only to the direct senior
			m.send(levelUpMessage(1, c.Level, c.Name))
		}
	}
}

// levelUpMessage is the port of tools/PacketCreator.java levelUpMessage: 1 is for the
// family, 2 for the guild.
func levelUpMessage(kind int, level int32, name string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_NOTIFY_LEVELUP)
	w.WriteByteInt(kind)
	w.WriteInt(level)
	w.WriteMapleString(name)
	return w
}
