// Package chat implements Voyage/MapleStory v83 chat handlers, validation,
// whisper/group chat flows, chat packet encoding, and the @/! command dispatcher.
//
// Ported from:
//   - net/server/channel/handlers/GeneralChatHandler.java
//   - net/server/channel/handlers/WhisperHandler.java
//   - net/server/channel/handlers/MultiChatHandler.java
//   - net/server/channel/handlers/SpouseChatHandler.java
//   - net/server/channel/handlers/AdminChatHandler.java
//   - net/server/channel/handlers/CloseChalkboardHandler.java
//   - client/command/CommandsExecutor.java and client/command/commands/gm0/*
//   - tools/PacketCreator.java
package chat

import (
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// NoticeType identifies the display style of a Send_SERVERMESSAGE (0x0044) packet.
// Ported from tools/PacketCreator.java:serverNotice / serverMessage.
type NoticeType byte

const (
	NoticeBlue      NoticeType = 0 // [Notice]
	NoticePopup     NoticeType = 1 // Modal dialog popup
	NoticeMegaphone NoticeType = 2 // Megaphone
	NoticeSuperMega NoticeType = 3 // Super megaphone (includes channel + ear bool)
	NoticeTicker    NoticeType = 4 // Top scrolling message (includes shown bool)
	NoticePinkText  NoticeType = 5 // Pink text in chat log (Character.message / dropMessage(5, ...))
	NoticeLightBlue NoticeType = 6 // Light-blue text in chat log (trailing int 0)
	NoticeNPC       NoticeType = 7 // Broadcasting NPC (trailing int npcID)
)

// MultiChatMode identifies the destination channel of a Send_MULTICHAT (0x0086) packet.
// Ported from net/server/channel/handlers/MultiChatHandler.java and tools/PacketCreator.java:multiChat.
type MultiChatMode byte

const (
	MultiChatBuddy    MultiChatMode = 0
	MultiChatParty    MultiChatMode = 1
	MultiChatGuild    MultiChatMode = 2
	MultiChatAlliance MultiChatMode = 3
)

// WhisperFlag bitmask constants for Recv_WHISPER / Send_WHISPER packets.
// Ported from tools/PacketCreator.java:WhisperFlag.
type WhisperFlag byte

const (
	WhisperFlagLocation       WhisperFlag = 0x01
	WhisperFlagWhisper        WhisperFlag = 0x02
	WhisperFlagRequest        WhisperFlag = 0x04
	WhisperFlagResult         WhisperFlag = 0x08
	WhisperFlagReceive        WhisperFlag = 0x10
	WhisperFlagBlocked        WhisperFlag = 0x20
	WhisperFlagLocationFriend WhisperFlag = 0x40
)

// FindResultType describes where a /find target is located.
// Ported from net/server/channel/handlers/WhisperHandler.java:RT_*.
type FindResultType byte

const (
	FindITC              FindResultType = 0x00
	FindSameChannel      FindResultType = 0x01
	FindCashShop         FindResultType = 0x02
	FindDifferentChannel FindResultType = 0x03
)

// ChatText builds a Send_CHATTEXT (0x00A2) map broadcast packet.
// whiteBG selects GM white-background styling; show == 0 renders both the
// overhead balloon and chat box entry, while show != 0 renders balloon-only.
//
// Ported from tools/PacketCreator.java:getChatText.
func ChatText(charID int32, text string, whiteBG bool, show byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CHATTEXT)
	w.WriteInt(charID)
	w.WriteBool(whiteBG)
	w.WriteMapleString(text)
	w.WriteByteInt(int(show))
	return w
}

// MultiChat builds a Send_MULTICHAT (0x0086) packet for buddy, party, guild,
// or alliance chat.
//
// Ported from tools/PacketCreator.java:multiChat.
func MultiChat(senderName, text string, mode MultiChatMode) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MULTICHAT)
	w.WriteByteInt(int(mode))
	w.WriteMapleString(senderName)
	w.WriteMapleString(text)
	return w
}

// SpouseChat builds a Send_SPOUSE_CHAT (0x0088) couple/spouse message packet.
//
// Ported from tools/PacketCreator.java:OnCoupleMessage.
func SpouseChat(fiance, text string, spouse bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPOUSE_CHAT)
	if spouse {
		w.WriteByteInt(5)
		w.WriteMapleString(fiance)
		w.WriteByteInt(5)
	} else {
		w.WriteByteInt(4)
		w.WriteByteInt(1)
	}
	w.WriteMapleString(text)
	return w
}

// WhisperFindResult builds a Send_WHISPER (0x0087) response to /find or buddy find.
// When resultType == FindSameChannel, fieldOrChannel is the map ID and pos is written.
//
// Ported from tools/PacketCreator.java:getFindResult.
func WhisperFindResult(targetName string, resultType FindResultType, fieldOrChannel int32, pos packet.Point, flag WhisperFlag) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_WHISPER)
	w.WriteByteInt(int(flag | WhisperFlagResult))
	w.WriteMapleString(targetName)
	w.WriteByteInt(int(resultType))
	w.WriteInt(fieldOrChannel)
	if resultType == FindSameChannel {
		w.WriteInt(pos.X)
		w.WriteInt(pos.Y)
	}
	return w
}

// WhisperResult builds a Send_WHISPER (0x0087) acknowledgement to the whisper sender
// (or a not-found reply when success is false).
//
// Ported from tools/PacketCreator.java:getWhisperResult.
func WhisperResult(targetName string, success bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_WHISPER)
	w.WriteByteInt(int(WhisperFlagWhisper | WhisperFlagResult))
	w.WriteMapleString(targetName)
	w.WriteBool(success)
	return w
}

// WhisperBlocked builds a Send_WHISPER (0x0087) blocked-whisper notification.
// When notFound is true (e.g. hidden GM above sender), the client renders "Unable to find".
//
// Ported from tools/PacketCreator.java:getWhisperBlocked.
func WhisperBlocked(receiverName string, notFound bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_WHISPER)
	w.WriteByteInt(int(WhisperFlagWhisper | WhisperFlagBlocked))
	w.WriteMapleString(receiverName)
	w.WriteBool(notFound)
	return w
}

// WhisperReceive builds a Send_WHISPER (0x0087) packet delivered to the whisper target.
// channelZeroBased is the sender's 0-based channel index (channel - 1).
//
// Ported from tools/PacketCreator.java:getWhisperReceive.
func WhisperReceive(senderName string, channelZeroBased int, fromAdmin bool, message string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_WHISPER)
	w.WriteByteInt(int(WhisperFlagWhisper | WhisperFlagReceive))
	w.WriteMapleString(senderName)
	w.WriteByteInt(channelZeroBased)
	w.WriteBool(fromAdmin)
	w.WriteMapleString(message)
	return w
}

// ServerNotice builds a Send_SERVERMESSAGE (0x0044) notice packet.
//
// Ported from tools/PacketCreator.java:serverNotice(int, String).
func ServerNotice(noticeType NoticeType, message string) *packet.Writer {
	return ServerMessage(noticeType, 0, message, false, false, 0)
}

// ServerMessage builds a Send_SERVERMESSAGE (0x0044) packet with full options.
//
// Ported from tools/PacketCreator.java:serverMessage.
func ServerMessage(noticeType NoticeType, channel int, message string, ticker, megaEar bool, npcID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SERVERMESSAGE)
	w.WriteByteInt(int(noticeType))
	if ticker || noticeType == NoticeTicker {
		shown := message != ""
		w.WriteBool(shown)
		if shown {
			w.WriteMapleString(message)
		}
	} else {
		w.WriteMapleString(message)
	}
	switch noticeType {
	case NoticeSuperMega:
		w.WriteByteInt(channel - 1)
		w.WriteBool(megaEar)
	case NoticeLightBlue:
		w.WriteInt(0)
	case NoticeNPC:
		w.WriteInt(npcID)
	}
	return w
}

// YellowTip builds a Send_SET_WEEK_EVENT_MESSAGE (0x004D) yellow chat notice
// (Character.yellowMessage).
//
// Ported from tools/PacketCreator.java:sendYellowTip.
func YellowTip(tip string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SET_WEEK_EVENT_MESSAGE)
	w.WriteByteInt(0xFF)
	w.WriteMapleString(tip)
	w.WriteShort(0)
	return w
}

// Hint builds a Send_PLAYER_HINT (0x00D6) popup hint packet (Character.showHint).
// Width < 1 defaults to max(len(msg)*10, 40); height < 5 defaults to 5.
//
// Ported from tools/PacketCreator.java:sendHint.
func Hint(msg string, width, height int) *packet.Writer {
	if width < 1 {
		width = max(len(msg)*10, 40)
	}
	if height < 5 {
		height = 5
	}
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_HINT)
	w.WriteMapleString(msg)
	w.WriteShort(width)
	w.WriteShort(height)
	w.WriteByteInt(1)
	return w
}

// EnableActions builds a Send_STAT_CHANGED (0x001F) packet with an empty stat mask
// and enableActions=true.
//
// Ported from tools/PacketCreator.java:enableActions / updatePlayerStats.
func EnableActions() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_STAT_CHANGED)
	w.WriteBool(true)
	w.WriteInt(0)
	return w
}

// Chalkboard builds a Send_CHALKBOARD (0x00A4) packet to open or close a character's chalkboard.
//
// Ported from tools/PacketCreator.java:useChalkboard.
func Chalkboard(charID int32, text string, close bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CHALKBOARD)
	w.WriteInt(charID)
	if close {
		w.WriteByteInt(0)
	} else {
		w.WriteByteInt(1)
		w.WriteMapleString(text)
	}
	return w
}
