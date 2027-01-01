package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ============================================================================
// 5. MESSENGER (Recv_MESSENGER 0x7A)
// ============================================================================

type messengerMember struct {
	id      int32
	name    string
	channel int
	pos     int
	look    []byte
}

type socialMessenger struct {
	id    int32
	world int
	slots [messengerMaxMembers]*messengerMember
}

func (m *socialMessenger) count() int {
	n := 0
	for _, s := range m.slots {
		if s != nil {
			n++
		}
	}
	return n
}

func (m *socialMessenger) lowestFreeSlot() int {
	for i, s := range m.slots {
		if s == nil {
			return i
		}
	}
	return -1
}

func (m *socialMessenger) memberIDs() []int32 {
	var ids []int32
	for _, s := range m.slots {
		if s != nil {
			ids = append(ids, s.id)
		}
	}
	return ids
}

func (srv *Server) messengerCharLook(p *Player) []byte {
	w := packet.NewWriter()
	c := p.Char
	w.WriteByteInt(int(c.Gender))
	w.WriteByteInt(int(c.Skin))
	w.WriteInt(c.Face)
	w.WriteBool(false) // mega=true in PacketCreator.addCharLook(p, chr, true)
	w.WriteInt(c.Hair)
	_, all := srv.wornEquips(p)
	addCharEquips(w, p, all)
	return w.Bytes()
}

// handleMessenger ports net/server/channel/handlers/MessengerHandler.java.
func (s *session) handleMessenger(p *packet.Reader) error {
	mode := p.ReadUnsignedByte()
	me := s.player
	hub := s.srv.social()

	switch mode {
	case 0x00: // open or join
		messengerID := p.ReadInt()
		look := s.srv.messengerCharLook(me)

		hub.mu.Lock()
		if curID := hub.messengerByChar[me.Char.ID]; curID > 0 {
			delete(hub.messengerInvites, me.Char.ID)
			hub.mu.Unlock()
			return nil
		}
		if messengerID == 0 {
			delete(hub.messengerInvites, me.Char.ID)
			hub.nextMessengerID++
			m := &socialMessenger{id: hub.nextMessengerID, world: me.world}
			m.slots[0] = &messengerMember{id: me.Char.ID, name: me.Char.Name, channel: me.channel, pos: 0, look: look}
			hub.messengers[m.id] = m
			hub.messengerByChar[me.Char.ID] = m.id
			mid := m.id
			hub.mu.Unlock()

			me.Char.MessengerID = mid
			me.Char.MessengerPosition = 0
			s.send(messengerJoinPacket(0))
			return nil
		}

		m := hub.messengers[messengerID]
		if m == nil {
			hub.mu.Unlock()
			s.send(messengerJoinPacket(-1))
			return nil
		}
		inv, ok := hub.messengerInvites[me.Char.ID]
		if !ok || inv.groupID != messengerID {
			hub.mu.Unlock()
			s.send(chat.ServerNotice(chat.NoticePinkText, "Could not verify your Maple Messenger accept since the invitation rescinded."))
			s.send(messengerJoinPacket(-1))
			return nil
		}
		delete(hub.messengerInvites, me.Char.ID)
		pos := m.lowestFreeSlot()
		if pos < 0 {
			hub.mu.Unlock()
			s.send(messengerJoinPacket(-1))
			return nil
		}
		var existing []messengerMember
		for _, em := range m.slots {
			if em != nil {
				existing = append(existing, *em)
			}
		}
		joined := &messengerMember{id: me.Char.ID, name: me.Char.Name, channel: me.channel, pos: pos, look: look}
		m.slots[pos] = joined
		hub.messengerByChar[me.Char.ID] = m.id
		joinedCopy := *joined
		hub.mu.Unlock()

		me.Char.MessengerID = messengerID
		me.Char.MessengerPosition = int32(pos)
		s.send(messengerJoinPacket(pos))
		for _, em := range existing {
			s.send(addMessengerPlayerPacket(em))
			if om, _ := s.srv.findOnlineByID(me.world, em.id); om != nil {
				om.send(addMessengerPlayerPacket(joinedCopy))
			}
		}

	case 0x02: // leave
		s.leaveMessenger()

	case 0x03: // invite
		targetName := p.ReadLengthPrefixedString()
		hub.mu.Lock()
		mid := hub.messengerByChar[me.Char.ID]
		m := hub.messengers[mid]
		if m == nil {
			hub.mu.Unlock()
			s.send(messengerChatPacket(me.Char.Name + " : This Maple Messenger is currently unavailable. Please quit this chat."))
			return nil
		}
		if m.count() >= messengerMaxMembers {
			hub.mu.Unlock()
			s.send(messengerChatPacket(me.Char.Name + " : You cannot have more than 3 people in the Maple Messenger"))
			return nil
		}
		hub.mu.Unlock()

		target, _ := s.srv.findOnlineByName(me.world, targetName)
		if target == nil {
			s.send(messengerNotePacket(targetName, 4, 0))
			return nil
		}
		hub.mu.Lock()
		if hub.messengerByChar[target.id] > 0 {
			hub.mu.Unlock()
			s.send(messengerChatPacket(me.Char.Name + " : " + targetName + " is already using Maple Messenger"))
			return nil
		}
		if _, busy := hub.messengerInvites[target.id]; busy {
			hub.mu.Unlock()
			s.send(messengerChatPacket(me.Char.Name + " : " + targetName + " is already managing a Maple Messenger invitation"))
			return nil
		}
		hub.messengerInvites[target.id] = socialInvite{
			groupID:  mid,
			fromID:   me.Char.ID,
			fromName: me.Char.Name,
		}
		hub.mu.Unlock()

		target.send(messengerInvitePacket(me.Char.Name, mid))
		s.send(messengerNotePacket(targetName, 4, 1))

	case 0x05: // decline invite
		inviterName := p.ReadLengthPrefixedString()
		_ = p.ReadLengthPrefixedString() // decliner's own name
		auto := 0
		if p.Available() > 0 && p.ReadUnsignedByte() != 0 {
			auto = 1
		}
		inviter, _ := s.srv.findOnlineByName(me.world, inviterName)
		hub.mu.Lock()
		// only the refusal of an invitation to the inviter's own chat is passed on
		// (World.java declineChat)
		asked := false
		if inviter != nil {
			mid := hub.messengerByChar[inviter.id]
			if inv, ok := hub.messengerInvites[me.Char.ID]; ok && mid > 0 && inv.groupID == mid {
				delete(hub.messengerInvites, me.Char.ID)
				asked = true
			}
		}
		hub.mu.Unlock()
		if asked {
			inviter.send(messengerNotePacket(me.Char.Name, 5, auto))
		}

	case 0x06: // chat
		text := p.ReadLengthPrefixedString()
		hub.mu.Lock()
		mid := hub.messengerByChar[me.Char.ID]
		m := hub.messengers[mid]
		if m == nil {
			hub.mu.Unlock()
			return nil
		}
		ids := m.memberIDs()
		hub.mu.Unlock()

		s.srv.broadcastToIDs(me.world, ids, me.Char.ID, messengerChatPacket(text))
	}
	return nil
}

// leaveMessenger takes the player out of the Maple Messenger it is in.
// Port of client/Character.java closePlayerMessenger and net/server/world/World.java
// leaveMessenger.
func (s *session) leaveMessenger() {
	me, hub := s.player, s.srv.social()
	hub.mu.Lock()
	mid := hub.messengerByChar[me.Char.ID]
	m := hub.messengers[mid]
	if m == nil {
		hub.mu.Unlock()
		return
	}
	pos := -1
	for i, slot := range m.slots {
		if slot != nil && slot.id == me.Char.ID {
			pos = i
			m.slots[i] = nil
			break
		}
	}
	delete(hub.messengerByChar, me.Char.ID)
	remIDs := m.memberIDs()
	if len(remIDs) == 0 {
		delete(hub.messengers, mid)
	}
	hub.mu.Unlock()

	me.Char.MessengerID = 0
	me.Char.MessengerPosition = 4
	if pos >= 0 {
		s.srv.broadcastToIDs(me.world, remIDs, me.Char.ID, removeMessengerPlayerPacket(pos))
	}
}

// Messenger packets — ported from tools/PacketCreator.java:4588-4668.

func messengerJoinPacket(pos int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MESSENGER)
	w.WriteByteInt(0x01)
	w.WriteByteInt(pos)
	return w
}

func addMessengerPlayerPacket(m messengerMember) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MESSENGER)
	w.WriteByteInt(0x00)
	w.WriteByteInt(m.pos)
	w.WriteBytes(m.look)
	w.WriteMapleString(m.name)
	w.WriteByteInt(m.channel - 1)
	w.WriteByteInt(0)
	return w
}

func removeMessengerPlayerPacket(pos int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MESSENGER)
	w.WriteByteInt(0x02)
	w.WriteByteInt(pos)
	return w
}

func messengerInvitePacket(from string, messengerID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MESSENGER)
	w.WriteByteInt(0x03)
	w.WriteMapleString(from)
	w.WriteByteInt(0)
	w.WriteInt(messengerID)
	w.WriteByteInt(0)
	return w
}

func messengerNotePacket(text string, mode, mode2 int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MESSENGER)
	w.WriteByteInt(mode)
	w.WriteMapleString(text)
	w.WriteByteInt(mode2)
	return w
}

func messengerChatPacket(text string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MESSENGER)
	w.WriteByteInt(0x06)
	w.WriteMapleString(text)
	return w
}
