package script

import (
	"unicode/utf16"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// NPC ids from constants/id/NpcId.java.
const (
	npcMapleAdministrator = 9010000
	npcDimensionalMirror  = 9010022
)

// Dialog types, the msgType of tools/PacketCreator.java getNPCTalk and its variants.
const (
	talkSay           = 0
	talkYesNo         = 1
	talkGetText       = 2
	talkGetNumber     = 3
	talkSimple        = 4
	talkStyle         = 7
	talkAcceptDecline = 0x0C
	talkMirror        = 0x0E
)

// The buttons of a talkSay dialog (previous, next): getNPCTalk's endBytes.
var (
	buttonsOk       = []byte{0, 0}
	buttonsNext     = []byte{0, 1}
	buttonsPrev     = []byte{1, 0}
	buttonsNextPrev = []byte{1, 1}
)

// talkHeader writes what every NPC_TALK packet starts with.
func talkHeader(npc int32, msgType int, speaker int8) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_NPC_TALK)
	w.WriteByteInt(4)
	w.WriteInt(npc)
	w.WriteByteInt(msgType)
	w.WriteByteInt(int(speaker))
	return w
}

// Port of tools/PacketCreator.java getNPCTalk.
func npcTalk(npc int32, msgType int, talk string, endBytes []byte, speaker int8) *packet.Writer {
	w := talkHeader(npc, msgType, speaker)
	w.WriteMapleString(talk)
	w.WriteBytes(endBytes)
	return w
}

// Port of tools/PacketCreator.java getNPCTalkStyle.
func npcTalkStyle(npc int32, talk string, styles []int32) *packet.Writer {
	w := talkHeader(npc, talkStyle, 0)
	w.WriteMapleString(talk)
	w.WriteByteInt(len(styles))
	for _, style := range styles {
		w.WriteInt(style)
	}
	return w
}

// Port of tools/PacketCreator.java getNPCTalkNum.
func npcTalkNumber(npc int32, talk string, def, minimum, maximum int32) *packet.Writer {
	w := talkHeader(npc, talkGetNumber, 0)
	w.WriteMapleString(talk)
	w.WriteInt(def)
	w.WriteInt(minimum)
	w.WriteInt(maximum)
	return w
}

// Port of tools/PacketCreator.java getNPCTalkText.
func npcTalkText(npc int32, talk, def string) *packet.Writer {
	w := talkHeader(npc, talkGetText, 0)
	w.WriteMapleString(talk)
	w.WriteMapleString(def)
	w.WriteInt(0)
	return w
}

// Port of tools/PacketCreator.java getDimensionalMirror.
func dimensionalMirror(talk string) *packet.Writer {
	w := talkHeader(npcDimensionalMirror, talkMirror, 0)
	w.WriteInt(0)
	w.WriteMapleString(talk)
	return w
}

// Port of tools/PacketCreator.java enableActions: updatePlayerStats with no stats.
func enableActions() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_STAT_CHANGED)
	w.WriteBool(true)
	w.WriteInt(0)
	return w
}

// Port of tools/PacketCreator.java getShowItemGain with inChat set.
func showItemGain(itemID int32, quantity int16) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	w.WriteByteInt(3)
	w.WriteByteInt(1)
	w.WriteInt(itemID)
	w.WriteInt(int32(quantity))
	return w
}

// Port of tools/PacketCreator.java serverNotice(int, String): serverMessage with channel 0,
// megaEar false and npc 0.
func serverNotice(kind int32, message string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SERVERMESSAGE)
	w.WriteByteInt(int(kind))
	if kind == 4 { // the ticker: a flag, then the text only if there is one
		w.WriteBool(message != "")
		if message != "" {
			w.WriteMapleString(message)
		}
		return w
	}
	w.WriteMapleString(message)
	switch kind {
	case 3:
		w.WriteByteInt(-1) // channel - 1
		w.WriteBool(false)
	case 6, 7:
		w.WriteInt(0)
	}
	return w
}

// Port of tools/PacketCreator.java environmentChange. mapEffect and showEffect are mode 3,
// mapSound is mode 4 and musicChange is mode 6.
func environmentChange(env string, mode int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FIELD_EFFECT)
	w.WriteByteInt(int(mode))
	w.WriteMapleString(env)
	return w
}

// Port of tools/PacketCreator.java showSpecialEffect. playPortalSound is effect 7.
func showSpecialEffect(effect int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	w.WriteByteInt(effect)
	return w
}

// Port of tools/PacketCreator.java showIntro.
func showIntro(path string) *packet.Writer {
	w := showSpecialEffect(0x12)
	w.WriteMapleString(path)
	return w
}

// Port of tools/PacketCreator.java showInfo.
func showInfo(path string) *packet.Writer {
	w := showSpecialEffect(0x17)
	w.WriteMapleString(path)
	w.WriteInt(1)
	return w
}

// Port of tools/PacketCreator.java sendHint. The default width counts UTF-16 units, as
// String.length does.
func hint(text string, width, height int32) *packet.Writer {
	if width < 1 {
		width = max(int32(len(utf16.Encode([]rune(text))))*10, 40)
	}
	height = max(height, 5)
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_HINT)
	w.WriteMapleString(text)
	w.WriteShort(int(width))
	w.WriteShort(int(height))
	w.WriteByteInt(1)
	return w
}

// Port of tools/PacketCreator.java disableMinimap.
func disableMinimap() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ADMIN_RESULT)
	w.WriteShort(0x1C)
	return w
}

// Port of tools/PacketCreator.java spawnGuide.
func spawnGuide(spawn bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_GUIDE)
	w.WriteBool(spawn)
	return w
}

// Port of tools/PacketCreator.java talkGuide.
func talkGuide(talk string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_TALK_GUIDE)
	w.WriteByteInt(0)
	w.WriteMapleString(talk)
	w.WriteInt(200)
	w.WriteInt(4000)
	return w
}

// Port of tools/PacketCreator.java guideHint.
func guideHint(hint int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_TALK_GUIDE)
	w.WriteByteInt(1)
	w.WriteInt(hint)
	w.WriteInt(7000)
	return w
}

// Port of tools/PacketCreator.java dojoWarpUp.
func dojoWarpUp() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_DOJO_WARP_UP)
	w.WriteByteInt(0)
	w.WriteByteInt(6)
	return w
}

// Port of tools/PacketCreator.java earnTitleMessage.
func earnTitle(message string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SCRIPT_PROGRESS_MESSAGE)
	w.WriteMapleString(message)
	return w
}

// Port of tools/PacketCreator.java showInfoText.
func showInfoText(text string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO)
	w.WriteByteInt(9)
	w.WriteMapleString(text)
	return w
}

// Port of tools/PacketCreator.java openUI.
func openUI(ui int8) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_OPEN_UI)
	w.WriteByteInt(int(ui))
	return w
}

// Port of tools/PacketCreator.java lockUI.
func lockUI(enable bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_LOCK_UI)
	w.WriteBool(enable)
	return w
}

// Port of tools/PacketCreator.java disableUI.
func disableUI(enable bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_DISABLE_UI)
	w.WriteBool(enable)
	return w
}

// Port of tools/PacketCreator.java getDirectionStatus (from UIPacket).
func getDirectionStatus(enable bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_DIRECTION_STATUS)
	w.WriteBool(enable)
	return w
}

// Port of tools/PacketCreator.java getDirectionInfo with type and value (from UIPacket).
func getDirectionInfo(kind int, value int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_DIRECTION_INFO)
	w.WriteByteInt(kind)
	if kind == 9 {
		w.WriteByteInt(int(value))
	} else {
		w.WriteInt(value)
	}
	return w
}

// Port of tools/PacketCreator.java getDirectionInfo with a string effect (from UIPacket).
func getDirectionStringInfo(data string, value, x, y, a, b int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_DIRECTION_INFO)
	w.WriteByteInt(2)
	w.WriteMapleString(data)
	w.WriteInt(value)
	w.WriteInt(x)
	w.WriteInt(y)
	w.WriteByteInt(int(a))
	if a > 0 {
		w.WriteInt(0)
	}
	w.WriteByteInt(int(b))
	if b > 1 {
		w.WriteInt(0)
	}
	return w
}

// Port of tools/PacketCreator.java getShowQuestCompletion.
func showQuestCompletion(questID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_QUEST_CLEAR)
	w.WriteShort(int(questID))
	return w
}

// Port of tools/PacketCreator.java getClock.
func clock(seconds int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CLOCK)
	w.WriteByteInt(2)
	w.WriteInt(seconds)
	return w
}
