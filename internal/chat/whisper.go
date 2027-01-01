package chat

import (
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// WhisperOutcome reports how HandleWhisper resolved a Recv_WHISPER packet.
type WhisperOutcome int

const (
	WhisperOutcomeUnknown WhisperOutcome = iota
	WhisperOutcomeNotFound
	WhisperOutcomeFound
	WhisperOutcomeSent
	WhisperOutcomeBlocked
	WhisperOutcomeRateLimited
	WhisperOutcomePacketEdit
)

// WhisperPlayer is the subset of character/session state required by HandleWhisper,
// DeliverBuddyChat, and HandleSpouseChat.
type WhisperPlayer interface {
	ID() int32
	Name() string
	GMLevel() int
	Hidden() bool
	Channel() int // 1-based channel number, matching Java Client.getChannel()
	MapID() int32
	Position() packet.Point
	InCashShop() bool
	HasVisibleBuddy(charID int32) bool
	LastChatSpam() time.Time
	RecordChatSpam(now time.Time)
	SendPacket(w *packet.Writer)
	AlertPacketEdit(reason string)
	Disconnect()
}

// PlayerLookup resolves online players in the sender's world by name or character ID.
// Ported from net/server/PlayerStorage.java.
type PlayerLookup interface {
	FindByName(name string) WhisperPlayer
	FindByID(id int32) WhisperPlayer
}

// HandleWhisper decodes and processes a Recv_WHISPER (0x0078) packet:
// /find, buddy-find, direct whisper, and client-side blocked-whisper replies.
//
// Ported from net/server/channel/handlers/WhisperHandler.java.
func HandleWhisper(
	now time.Time,
	sender WhisperPlayer,
	lookup PlayerLookup,
	r *packet.Reader,
) (outcome WhisperOutcome, err error) {
	defer packet.Recover(&err)

	request := WhisperFlag(r.ReadUnsignedByte())
	targetName := r.ReadLengthPrefixedString()
	target := lookup.FindByName(targetName)

	if request == (WhisperFlagWhisper | WhisperFlagBlocked) {
		if target != nil {
			hidden := sender.Hidden() && sender.GMLevel() > target.GMLevel()
			target.SendPacket(WhisperBlocked(sender.Name(), hidden))
		}
		return WhisperOutcomeBlocked, nil
	}

	if target == nil {
		sender.SendPacket(WhisperResult(targetName, false))
		return WhisperOutcomeNotFound, nil
	}

	switch request {
	case WhisperFlagLocation | WhisperFlagRequest:
		return handleFind(sender, target, WhisperFlagLocation), nil
	case WhisperFlagLocationFriend | WhisperFlagRequest:
		return handleFind(sender, target, WhisperFlagLocationFriend), nil
	case WhisperFlagWhisper | WhisperFlagRequest:
		msg := r.ReadLengthPrefixedString()
		return handleWhisperSend(now, msg, sender, target), nil
	default:
		return WhisperOutcomeUnknown, nil
	}
}

// handleFind implements WhisperHandler.java:handleFind.
func handleFind(user, target WhisperPlayer, flag WhisperFlag) WhisperOutcome {
	if user.GMLevel() < target.GMLevel() {
		user.SendPacket(WhisperResult(target.Name(), false))
		return WhisperOutcomeNotFound
	}
	switch {
	case target.InCashShop():
		user.SendPacket(WhisperFindResult(target.Name(), FindCashShop, -1, packet.Point{}, flag))
	case target.Channel() == user.Channel():
		user.SendPacket(WhisperFindResult(target.Name(), FindSameChannel, target.MapID(), target.Position(), flag))
	default:
		user.SendPacket(WhisperFindResult(target.Name(), FindDifferentChannel, int32(target.Channel()-1), packet.Point{}, flag))
	}
	return WhisperOutcomeFound
}

// handleWhisperSend implements WhisperHandler.java:handleWhisper.
func handleWhisperSend(now time.Time, message string, user, target WhisperPlayer) WhisperOutcome {
	if IsRateLimited(user.LastChatSpam(), now) {
		return WhisperOutcomeRateLimited
	}
	user.RecordChatSpam(now)

	if len(message) > MaxChatLength {
		user.AlertPacketEdit(user.Name() + " tried to packet edit with whispers.")
		user.Disconnect()
		return WhisperOutcomePacketEdit
	}

	logChat(user, "Whisper To "+target.Name(), message)
	target.SendPacket(WhisperReceive(user.Name(), user.Channel()-1, IsGM(user.GMLevel()), message))

	hidden := target.Hidden() && target.GMLevel() > user.GMLevel()
	user.SendPacket(WhisperResult(target.Name(), !hidden))
	return WhisperOutcomeSent
}

// MultiChatOutcome reports how HandleMultiChat processed a Recv_MULTI_CHAT packet.
type MultiChatOutcome int

const (
	MultiChatOutcomeDelivered MultiChatOutcome = iota
	MultiChatOutcomeIgnored
	MultiChatOutcomeRateLimited
	MultiChatOutcomePacketEdit
)

// MultiChatSender is the subset of character state needed by HandleMultiChat.
type MultiChatSender interface {
	ID() int32
	Name() string
	GMLevel() int
	HasParty() bool
	GuildID() int32
	AllianceID() int32
	LastChatSpam() time.Time
	RecordChatSpam(now time.Time)
	AlertPacketEdit(reason string)
	Disconnect()
}

// MultiChatRouter delivers buddy, party, guild, and alliance chat messages.
type MultiChatRouter interface {
	BuddyChat(recipients []int32, senderID int32, senderName, text string)
	PartyChat(senderID int32, senderName, text string)
	GuildChat(guildID, senderID int32, senderName, text string)
	AllianceChat(allianceID, senderID int32, senderName, text string)
}

// DeliverBuddyChat sends a Send_MULTICHAT (mode 0) packet to every online recipient
// in recipients whose buddylist visibly contains senderID.
//
// Ported from net/server/world/World.java:buddyChat.
func DeliverBuddyChat(lookup PlayerLookup, recipients []int32, senderID int32, senderName, text string) int {
	pkt := MultiChat(senderName, text, MultiChatBuddy)
	delivered := 0
	for _, cid := range recipients {
		chr := lookup.FindByID(cid)
		if chr != nil && chr.HasVisibleBuddy(senderID) {
			chr.SendPacket(pkt)
			delivered++
		}
	}
	return delivered
}

// HandleMultiChat decodes and processes a Recv_MULTI_CHAT (0x0077) packet
// (buddy, party, guild, alliance chat).
//
// Ported from net/server/channel/handlers/MultiChatHandler.java.
func HandleMultiChat(
	now time.Time,
	sender MultiChatSender,
	router MultiChatRouter,
	r *packet.Reader,
) (outcome MultiChatOutcome, err error) {
	defer packet.Recover(&err)

	if IsRateLimited(sender.LastChatSpam(), now) {
		return MultiChatOutcomeRateLimited, nil
	}

	mode := MultiChatMode(r.ReadUnsignedByte())
	numRecipients := int(r.ReadUnsignedByte())
	recipients := make([]int32, numRecipients)
	for i := range numRecipients {
		recipients[i] = r.ReadInt()
	}
	text := r.ReadLengthPrefixedString()

	if len(text) > MaxChatLength && !IsGM(sender.GMLevel()) {
		sender.AlertPacketEdit(sender.Name() + " tried to packet edit chats.")
		sender.Disconnect()
		return MultiChatOutcomePacketEdit, nil
	}

	delivered := false
	switch mode {
	case MultiChatBuddy:
		if router != nil {
			router.BuddyChat(recipients, sender.ID(), sender.Name(), text)
			delivered = true
			logChat(sender, "Buddy", text)
		}
	case MultiChatParty:
		if sender.HasParty() && router != nil {
			router.PartyChat(sender.ID(), sender.Name(), text)
			delivered = true
			logChat(sender, "Party", text)
		}
	case MultiChatGuild:
		if sender.GuildID() > 0 && router != nil {
			router.GuildChat(sender.GuildID(), sender.ID(), sender.Name(), text)
			delivered = true
			logChat(sender, "Guild", text)
		}
	case MultiChatAlliance:
		if sender.AllianceID() > 0 && router != nil {
			router.AllianceChat(sender.AllianceID(), sender.ID(), sender.Name(), text)
			delivered = true
			logChat(sender, "Ally", text)
		}
	}

	sender.RecordChatSpam(now)
	if delivered {
		return MultiChatOutcomeDelivered, nil
	}
	return MultiChatOutcomeIgnored, nil
}

// SpouseChatSender is the subset of character state needed by HandleSpouseChat.
type SpouseChatSender interface {
	Name() string
	PartnerID() int32
	SendPacket(w *packet.Writer)
}

// HandleSpouseChat decodes and processes a Recv_SPOUSE_CHAT (0x0079) packet.
//
// Ported from net/server/channel/handlers/SpouseChatHandler.java.
func HandleSpouseChat(sender SpouseChatSender, lookup PlayerLookup, r *packet.Reader) (sent bool, err error) {
	defer packet.Recover(&err)

	_ = r.ReadLengthPrefixedString() // recipient name ignored by Java server
	msg := r.ReadLengthPrefixedString()

	partnerID := sender.PartnerID()
	if partnerID <= 0 {
		sender.SendPacket(ServerNotice(NoticePinkText, "You don't have a spouse."))
		return false, nil
	}
	spouse := lookup.FindByID(partnerID)
	if spouse == nil {
		sender.SendPacket(ServerNotice(NoticePinkText, "Your spouse is currently offline."))
		return false, nil
	}

	pkt := SpouseChat(sender.Name(), msg, true)
	spouse.SendPacket(pkt)
	sender.SendPacket(pkt)
	logChat(sender, "Spouse", msg)
	return true, nil
}
