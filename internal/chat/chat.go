package chat

import (
	"errors"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	// MaxChatLength is the maximum permitted chat line length for regular players
	// (Java Byte.MAX_VALUE = 127). Exceeding it triggers a packet-edit alert and disconnect.
	// Ported from GeneralChatHandler.java, MultiChatHandler.java, and WhisperHandler.java.
	MaxChatLength = 127

	// SpamCooldown is the minimum interval between chat packets for spam type 7.
	// Ported from GeneralChatHandler.java, MultiChatHandler.java, and WhisperHandler.java
	// (getLastSpam(7) + 200 > currentServerTime()).
	SpamCooldown = 200 * time.Millisecond

	// MinGMLevel is the minimum gmLevel considered a GM by Character.isGM() (gmLevel > 1).
	// Ported from client/Character.java:isGM.
	MinGMLevel = 2

	// JailMapID is the map where player commands are disabled.
	// Ported from constants/id/MapId.java:JAIL.
	JailMapID int32 = 300000012

	// BalloonNormal renders both the overhead speech bubble and chat-box entry (show == 0).
	BalloonNormal byte = 0
	// BalloonOnly renders only the overhead speech bubble (e.g. skill macros; show != 0).
	BalloonOnly byte = 1

	// MapMutedMessage is the pink-text notice sent when a non-GM chats on a muted map.
	// Ported from net/server/channel/handlers/GeneralChatHandler.java.
	MapMutedMessage = "The map you are in is currently muted. Please try again later."
)

var (
	// ErrEmptyMessage is returned when a chat line is empty.
	ErrEmptyMessage = errors.New("chat: empty message")
	// ErrMessageTooLong is returned when a chat line exceeds MaxChatLength.
	ErrMessageTooLong = errors.New("chat: message exceeds 127 bytes")
	// ErrDisallowedControlChar is returned when a chat line contains disallowed ASCII
	// control characters (0x00..0x09, 0x0B..0x0C, 0x0E..0x1F).
	ErrDisallowedControlChar = errors.New("chat: disallowed control character")
)

// Visibility describes which map occupants receive a general chat broadcast.
type Visibility int

const (
	// VisibilityNone means the message is not broadcast to the map.
	VisibilityNone Visibility = iota
	// VisibilityAll broadcasts to every character on the map (MapleMap.broadcastMessage).
	VisibilityAll
	// VisibilityGMOnly broadcasts only to GMs on the map (MapleMap.broadcastGMMessage).
	VisibilityGMOnly
)

// GeneralChatOutcome reports what GeneralChatHandler did with an incoming packet.
type GeneralChatOutcome int

const (
	OutcomeBroadcastAll GeneralChatOutcome = iota
	OutcomeBroadcastGMOnly
	OutcomeCommand
	OutcomeIgnoredSlash
	OutcomeEmpty
	OutcomeRateLimited
	OutcomePacketEdit
	OutcomeMapMuted
)

// AdminChatScope is the broadcast scope byte of Recv_ADMIN_CHAT (0x0076).
// Ported from net/server/channel/handlers/AdminChatHandler.java.
type AdminChatScope byte

const (
	AdminScopeWorld   AdminChatScope = 0
	AdminScopeChannel AdminChatScope = 1
	AdminScopeMap     AdminChatScope = 2
)

// IsGM reports whether gmLevel satisfies Character.isGM() (gmLevel > 1).
// Ported from client/Character.java:isGM.
func IsGM(gmLevel int) bool {
	return gmLevel >= MinGMLevel
}

// WhiteChatBackground reports whether general chat uses the GM white-background style.
// Ported from client/Character.java:getWhiteChat.
func WhiteChatBackground(gmLevel int, whiteChatEnabled bool) bool {
	return IsGM(gmLevel) && whiteChatEnabled
}

// GeneralChatVisibility returns the broadcast visibility for a character speaking in general chat.
// Hidden characters broadcast only to GMs on the map; visible characters broadcast to everyone.
// Ported from net/server/channel/handlers/GeneralChatHandler.java.
func GeneralChatVisibility(hidden bool) Visibility {
	if hidden {
		return VisibilityGMOnly
	}
	return VisibilityAll
}

// CanSeeChat reports whether a viewer with viewerGMLevel receives a general chat message
// sent by a character whose hidden state is senderHidden.
// Ported from server/maps/MapleMap.java:broadcastGMMessage (chr.isGM()).
func CanSeeChat(senderHidden bool, viewerGMLevel int) bool {
	if !senderHidden {
		return true
	}
	return IsGM(viewerGMLevel)
}

// ShowsInChatLog reports whether the show/balloon byte puts the line in the chat log.
// Per Voyage-Client/src/social/chat.js:onChat, show == 0 logs to the chat box;
// non-zero displays an overhead balloon only.
func ShowsInChatLog(show byte) bool {
	return show == BalloonNormal
}

// BalloonByte normalizes a balloon-only boolean into the wire show byte.
func BalloonByte(balloonOnly bool) byte {
	if balloonOnly {
		return BalloonOnly
	}
	return BalloonNormal
}

// ContainsControlChars reports whether text contains ASCII control characters other
// than CR (0x0D) and LF (0x0A), matching Voyage-Client/src/social/chat.js:cursed.
func ContainsControlChars(text string) bool {
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c <= 0x1F && c != '\r' && c != '\n' {
			return true
		}
	}
	return false
}

// StripControlChars removes disallowed ASCII control characters (0x00..0x1F except CR/LF).
func StripControlChars(text string) string {
	if !ContainsControlChars(text) {
		return text
	}
	var sb strings.Builder
	sb.Grow(len(text))
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c <= 0x1F && c != '\r' && c != '\n' {
			continue
		}
		sb.WriteByte(c)
	}
	return sb.String()
}

// ValidateText checks general/multi-chat text against Java server and client rules:
// non-empty, length <= MaxChatLength (127) unless isGM is true, and no disallowed
// ASCII control characters.
//
// Ported from GeneralChatHandler.java, MultiChatHandler.java, and Voyage-Client/src/social/chat.js.
func ValidateText(text string, isGM bool) error {
	if text == "" {
		return ErrEmptyMessage
	}
	if len(text) > MaxChatLength && !isGM {
		return ErrMessageTooLong
	}
	if ContainsControlChars(text) {
		return ErrDisallowedControlChar
	}
	return nil
}

// ValidateWhisperText validates a whisper body. Unlike GeneralChatHandler,
// WhisperHandler.java enforces message.length() <= Byte.MAX_VALUE for all senders,
// including GMs.
func ValidateWhisperText(text string) error {
	if text == "" {
		return ErrEmptyMessage
	}
	if len(text) > MaxChatLength {
		return ErrMessageTooLong
	}
	if ContainsControlChars(text) {
		return ErrDisallowedControlChar
	}
	return nil
}

// IsRateLimited reports whether a sender who last sent chat at lastSpam is still
// within the 200ms spam cooldown at now.
// Ported from AutobanManager.getLastSpam(7) + 200 > currentServerTime().
func IsRateLimited(lastSpam, now time.Time) bool {
	if lastSpam.IsZero() {
		return false
	}
	return lastSpam.Add(SpamCooldown).After(now)
}

// MakeMapleReadable disambiguates lookalike character sequences in MapleStory's bitmap font.
// Ported from client/Character.java:makeMapleReadable.
func MakeMapleReadable(in string) string {
	s := strings.ReplaceAll(in, "I", "i")
	s = strings.ReplaceAll(s, "l", "L")
	s = strings.ReplaceAll(s, "rn", "Rn")
	s = strings.ReplaceAll(s, "vv", "Vv")
	s = strings.ReplaceAll(s, "VV", "Vv")
	return s
}

// Recorder is a sender whose lines are logged, for USE_ENABLE_CHAT_LOG. kind is what
// server/ChatLogger.java is given.
type Recorder interface{ LogChat(kind, text string) }

func logChat(sender any, kind, text string) {
	if r, ok := sender.(Recorder); ok {
		r.LogChat(kind, text)
	}
}

// GeneralChatSender is the subset of character/session/map operations needed by
// HandleGeneralChat.
type GeneralChatSender interface {
	ID() int32
	Name() string
	GMLevel() int
	Hidden() bool
	WhiteChat() bool
	MapMuted() bool
	LastChatSpam() time.Time
	RecordChatSpam(now time.Time)
	SendPacket(w *packet.Writer)
	BroadcastMap(w *packet.Writer)
	BroadcastMapGM(w *packet.Writer)
	AlertPacketEdit(reason string)
	Disconnect()
}

// HandleGeneralChat decodes and processes a Recv_GENERAL_CHAT (0x0031) packet.
// If dispatcher is non-nil and cmdCtx is non-nil, command messages (@... / !...)
// are routed to dispatcher.Execute.
//
// Ported from net/server/channel/handlers/GeneralChatHandler.java.
func HandleGeneralChat(
	now time.Time,
	sender GeneralChatSender,
	dispatcher *Dispatcher,
	cmdCtx *CommandContext,
	r *packet.Reader,
) (outcome GeneralChatOutcome, err error) {
	defer packet.Recover(&err)

	text := r.ReadLengthPrefixedString()
	if IsRateLimited(sender.LastChatSpam(), now) {
		sender.SendPacket(EnableActions())
		return OutcomeRateLimited, nil
	}

	gm := IsGM(sender.GMLevel())
	if len(text) > MaxChatLength && !gm {
		sender.AlertPacketEdit(sender.Name() + " tried to packet edit in General Chat.")
		sender.Disconnect()
		return OutcomePacketEdit, nil
	}
	if text == "" {
		return OutcomeEmpty, nil
	}

	if IsCommand(sender.GMLevel(), text) {
		if dispatcher != nil && cmdCtx != nil {
			dispatcher.Execute(cmdCtx, text)
		}
		return OutcomeCommand, nil
	}

	if text[0] == '/' {
		return OutcomeIgnoredSlash, nil
	}

	show := byte(r.ReadSignedByte())
	if sender.MapMuted() && !gm {
		sender.SendPacket(ServerNotice(NoticePinkText, MapMutedMessage))
		return OutcomeMapMuted, nil
	}

	pkt := ChatText(sender.ID(), text, WhiteChatBackground(sender.GMLevel(), sender.WhiteChat()), show)
	if GeneralChatVisibility(sender.Hidden()) == VisibilityAll {
		sender.BroadcastMap(pkt)
		logChat(sender, "General", text)
		sender.RecordChatSpam(now)
		return OutcomeBroadcastAll, nil
	}
	sender.BroadcastMapGM(pkt)
	logChat(sender, "GM General", text)
	sender.RecordChatSpam(now)
	return OutcomeBroadcastGMOnly, nil
}

// AdminChatSender is the subset of character/world/channel/map operations needed by
// HandleAdminChat.
type AdminChatSender interface {
	GMLevel() int
	BroadcastWorld(w *packet.Writer)
	BroadcastChannel(w *packet.Writer)
	BroadcastMap(w *packet.Writer)
}

// HandleAdminChat decodes and processes a Recv_ADMIN_CHAT (0x0076) packet.
//
// Ported from net/server/channel/handlers/AdminChatHandler.java.
func HandleAdminChat(sender AdminChatSender, r *packet.Reader) (handled bool, err error) {
	defer packet.Recover(&err)

	if !IsGM(sender.GMLevel()) {
		return false, nil
	}
	scope := AdminChatScope(r.ReadSignedByte())
	noticeType := NoticeType(r.ReadSignedByte())
	message := r.ReadLengthPrefixedString()

	pkt := ServerNotice(noticeType, message)
	switch scope {
	case AdminScopeWorld:
		sender.BroadcastWorld(pkt)
		logChat(sender, "Alert All", message)
		return true, nil
	case AdminScopeChannel:
		sender.BroadcastChannel(pkt)
		logChat(sender, "Alert Ch", message)
		return true, nil
	case AdminScopeMap:
		sender.BroadcastMap(pkt)
		logChat(sender, "Alert Map", message)
		return true, nil
	default:
		return false, nil
	}
}

// ChalkboardSender is the subset of character/map operations needed by HandleCloseChalkboard.
type ChalkboardSender interface {
	ID() int32
	ClearChalkboard()
	BroadcastMap(w *packet.Writer)
}

// HandleCloseChalkboard processes a Recv_CLOSE_CHALKBOARD (0x0032) packet.
//
// Ported from net/server/channel/handlers/CloseChalkboardHandler.java.
func HandleCloseChalkboard(sender ChalkboardSender) {
	sender.ClearChalkboard()
	sender.BroadcastMap(Chalkboard(sender.ID(), "", true))
}
