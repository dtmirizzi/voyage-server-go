package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// --- MiniGame Packets ---

func miniGameRoomPacket(g *miniGame, owner bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piRoom)
	_ = w.WriteByte(g.roomType())
	if g.isOmok {
		_ = w.WriteByte(0)
	} else {
		_ = w.WriteByte(2)
	}
	w.WriteBool(!owner)
	_ = w.WriteByte(0)
	w.WriteBytes(g.ownerLook)
	w.WriteMapleString(g.ownerName)
	if g.visitorMember != nil {
		_ = w.WriteByte(1)
		w.WriteBytes(g.visitorLook)
		w.WriteMapleString(g.visitorName)
	}
	_ = w.WriteByte(0xFF)
	_ = w.WriteByte(0)
	w.WriteInt(int32(g.roomType()))
	w.WriteInt(g.ownerRecord.Wins)
	w.WriteInt(g.ownerRecord.Ties)
	w.WriteInt(g.ownerRecord.Losses)
	w.WriteInt(g.ownerScore)
	if g.visitorMember != nil {
		_ = w.WriteByte(1)
		w.WriteInt(int32(g.roomType()))
		w.WriteInt(g.visitorRecord.Wins)
		w.WriteInt(g.visitorRecord.Ties)
		w.WriteInt(g.visitorRecord.Losses)
		w.WriteInt(g.visitorScore)
	}
	_ = w.WriteByte(0xFF)
	w.WriteMapleString(g.description)
	_ = w.WriteByte(g.pieceType)
	_ = w.WriteByte(0)
	return w
}

func miniGameNewVisitorPacket(g *miniGame) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	_ = w.WriteByte(1)
	w.WriteBytes(g.visitorLook)
	w.WriteMapleString(g.visitorName)
	w.WriteInt(1)
	w.WriteInt(g.visitorRecord.Wins)
	w.WriteInt(g.visitorRecord.Ties)
	w.WriteInt(g.visitorRecord.Losses)
	w.WriteInt(g.visitorScore)
	return w
}

func miniGameRemoveVisitorPacket() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	_ = w.WriteByte(1)
	return w
}

func miniGameClosePacket(visitor bool, typ byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	w.WriteBool(visitor)
	_ = w.WriteByte(typ)
	return w
}

func miniGameReadyPacket(ready bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	if ready {
		_ = w.WriteByte(piReady)
	} else {
		_ = w.WriteByte(piUnReady)
	}
	return w
}

func miniGameSimplePacket(action byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(action)
	return w
}

func miniGameStartOmokPacket(loser int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piStart)
	w.WriteByteInt(loser)
	return w
}

func miniGameStartMatchCardPacket(g *miniGame) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piStart)
	w.WriteByteInt(g.loser)
	w.WriteByteInt(len(g.cards))
	for _, c := range g.cards {
		w.WriteInt(c)
	}
	return w
}

func miniGameSkipPacket(owner bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	if owner {
		_ = w.WriteByte(piSkip)
		_ = w.WriteByte(1)
	} else {
		w.WriteShort(int(piSkip))
	}
	return w
}

func miniGameMoveOmokPacket(x, y int, piece byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piMoveOmok)
	w.WriteInt(int32(x))
	w.WriteInt(int32(y))
	_ = w.WriteByte(piece)
	return w
}

func matchCardSelectPacket(turn, slot, firstSlot, typ int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piSelectCard)
	w.WriteByteInt(turn)
	if turn == 1 {
		w.WriteByteInt(slot)
	} else {
		w.WriteByteInt(slot)
		w.WriteByteInt(firstSlot)
		w.WriteByteInt(typ)
	}
	return w
}

func miniGameRetreatResultPacket(accepted bool, count, side int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piAnswerRetreat)
	w.WriteBool(accepted)
	if accepted {
		w.WriteByteInt(count)
		w.WriteByteInt(side)
	}
	return w
}

func miniGameResultPacket(g *miniGame, tie, result, forfeit int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piGetResult)
	matchType := 0
	if tie != 0 {
		matchType = 1
	} else if forfeit == 1 {
		matchType = 2
	}
	w.WriteByteInt(matchType)
	w.WriteBool(result == 2)
	if matchType == 1 {
		_ = w.WriteByte(0)
		w.WriteShort(0)
		w.WriteInt(g.ownerRecord.Wins)
		w.WriteInt(g.ownerRecord.Ties)
		w.WriteInt(g.ownerRecord.Losses)
		w.WriteInt(g.ownerScore)
		w.WriteInt(0)
		w.WriteInt(g.visitorRecord.Wins)
		w.WriteInt(g.visitorRecord.Ties)
		w.WriteInt(g.visitorRecord.Losses)
		w.WriteInt(g.visitorScore)
		_ = w.WriteByte(0)
	} else {
		w.WriteInt(0)
		w.WriteInt(g.ownerRecord.Wins)
		w.WriteInt(g.ownerRecord.Ties)
		w.WriteInt(g.ownerRecord.Losses)
		w.WriteInt(g.ownerScore)
		w.WriteInt(0)
		w.WriteInt(g.visitorRecord.Wins)
		w.WriteInt(g.visitorRecord.Ties)
		w.WriteInt(g.visitorRecord.Losses)
		w.WriteInt(g.visitorScore)
	}
	return w
}

func miniGameBoxPacket(g *miniGame, amount int, playing bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_UPDATE_CHAR_BOX)
	w.WriteInt(g.ownerID)
	_ = w.WriteByte(g.roomType())
	w.WriteInt(g.objID)
	w.WriteMapleString(g.description)
	w.WriteBool(g.password != "")
	_ = w.WriteByte(g.pieceType)
	w.WriteByteInt(amount)
	_ = w.WriteByte(2)
	w.WriteBool(playing)
	return w
}
