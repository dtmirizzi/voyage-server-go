package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// =============================================================================
// Packet Builders (Byte-exact ports of tools/PacketCreator.java)
// =============================================================================

// --- Trade & PlayerShop & HiredMerchant & MiniGame Packets ---

func miniRoomErrorPacket(status byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piRoom)
	_ = w.WriteByte(0)
	_ = w.WriteByte(status)
	return w
}

func tradeStartPacket(tr *tradeSession, number byte, selfLook []byte, selfName string, partner ...any) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piRoom)
	if tr.isCash {
		_ = w.WriteByte(6)
	} else {
		_ = w.WriteByte(3)
	}
	_ = w.WriteByte(2)
	_ = w.WriteByte(number)
	if number == 1 && len(partner) == 2 {
		_ = w.WriteByte(0)
		w.WriteBytes(partner[0].([]byte))
		w.WriteMapleString(partner[1].(string))
	}
	_ = w.WriteByte(number)
	w.WriteBytes(selfLook)
	w.WriteMapleString(selfName)
	_ = w.WriteByte(0xFF)
	return w
}

func tradePartnerAddPacket(look []byte, name string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	_ = w.WriteByte(1)
	w.WriteBytes(look)
	w.WriteMapleString(name)
	return w
}

func tradeInvitePacket(name string, isCash bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piInvite)
	if isCash {
		_ = w.WriteByte(6)
	} else {
		_ = w.WriteByte(3)
	}
	w.WriteMapleString(name)
	w.WriteBytes([]byte{0xB7, 0x50, 0x00, 0x00})
	return w
}

func tradeDeclinePacket(name string, reason byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piDecline)
	_ = w.WriteByte(reason)
	w.WriteMapleString(name)
	return w
}

func cashTradeBirthdayPacket(action byte, ok bool, value int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piOpenCash)
	_ = w.WriteByte(action)
	_ = w.WriteByte(6)
	w.WriteBool(ok)
	w.WriteInt(value)
	if action == 4 {
		_ = w.WriteByte(0)
	}
	return w
}

func (srv *Server) tradeItemAddPacket(p *Player, number byte, it *character.Item) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piSetItems)
	_ = w.WriteByte(number)
	_ = w.WriteByte(byte(it.Position))
	srv.addItemDetails(w, p, it)
	return w
}

func tradeMesoSetPacket(number byte, meso int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piSetMeso)
	_ = w.WriteByte(number)
	w.WriteInt(meso)
	return w
}

func tradeConfirmationPacket() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piConfirm)
	return w
}

func tradeResultPacket(number, operation byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	_ = w.WriteByte(number)
	_ = w.WriteByte(operation)
	return w
}

func tradeChatPacket(name, msg string, seat byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piChat)
	_ = w.WriteByte(piChatThing)
	_ = w.WriteByte(seat)
	w.WriteMapleString(name + " : " + msg)
	return w
}
