package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

func (srv *Server) hiredMerchantPacket(p *Player, hm *hiredMerchant, isOwner, firstTime bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piRoom)
	_ = w.WriteByte(5)
	_ = w.WriteByte(4)
	slot := 0
	if !isOwner {
		for i, v := range hm.visitors {
			if v != nil && v.charID == p.Char.ID {
				slot = i + 1
				break
			}
		}
	}
	w.WriteShort(slot)
	w.WriteInt(hm.itemID)
	w.WriteMapleString("Hired Merchant")
	for i, v := range hm.visitors {
		if v != nil {
			_ = w.WriteByte(byte(i + 1))
			w.WriteBytes(v.look)
			w.WriteMapleString(v.name)
		}
	}
	_ = w.WriteByte(0xFF)
	if isOwner {
		w.WriteShort(len(hm.messages))
		for _, m := range hm.messages {
			w.WriteMapleString(m.text)
			_ = w.WriteByte(m.slot)
		}
	} else {
		w.WriteShort(0)
	}
	w.WriteMapleString(hm.ownerName)
	if isOwner {
		w.WriteShort(0)
		w.WriteShort(int(srv.now().Sub(hm.openedAt).Minutes()))
		w.WriteBool(firstTime)
		w.WriteByteInt(len(hm.sold))
		for _, sr := range hm.sold {
			w.WriteInt(sr.itemID)
			w.WriteShort(int(sr.quantity))
			w.WriteInt(sr.mesos)
			w.WriteMapleString(sr.buyer)
		}
		w.WriteInt(hm.merchantMesos)
	}
	w.WriteMapleString(hm.description)
	_ = w.WriteByte(0x10)
	if isOwner {
		w.WriteInt(hm.merchantMesos)
	} else {
		w.WriteInt(p.Char.Meso)
	}
	w.WriteByteInt(len(hm.items))
	if len(hm.items) == 0 {
		_ = w.WriteByte(0)
	} else {
		for _, si := range hm.items {
			w.WriteShort(int(si.bundles))
			w.WriteShort(int(si.item.Quantity))
			w.WriteInt(si.price)
			srv.addItemDetails(w, p, si.item)
		}
	}
	return w
}

func (srv *Server) updateHiredMerchantPacket(p *Player, hm *hiredMerchant, isOwner bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piUpdateMerchant)
	if isOwner {
		w.WriteInt(hm.merchantMesos)
	} else {
		w.WriteInt(p.Char.Meso)
	}
	w.WriteByteInt(len(hm.items))
	for _, si := range hm.items {
		w.WriteShort(int(si.bundles))
		w.WriteShort(int(si.item.Quantity))
		w.WriteInt(si.price)
		srv.addItemDetails(w, p, si.item)
	}
	return w
}

func hiredMerchantChatPacket(msg string, slot byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piChat)
	_ = w.WriteByte(piChatThing)
	_ = w.WriteByte(slot)
	w.WriteMapleString(msg)
	return w
}

func hiredMerchantVisitorAddPacket(look []byte, name string, slot int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteByteInt(slot)
	w.WriteBytes(look)
	w.WriteMapleString(name)
	return w
}

func hiredMerchantVisitorLeavePacket(slot int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	if slot != 0 {
		w.WriteByteInt(slot)
	}
	return w
}

func leaveHiredMerchantPacket(slot, status byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	_ = w.WriteByte(slot)
	_ = w.WriteByte(status)
	return w
}

func hiredMerchantOwnerLeavePacket() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piRealCloseMerchant)
	_ = w.WriteByte(0)
	return w
}

func hiredMerchantOwnerMaintenanceLeavePacket() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piRealCloseMerchant)
	_ = w.WriteByte(5)
	return w
}

func hiredMerchantMesoTakenPacket() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piMerchantMesoTaken)
	return w
}

func viewMerchantVisitorHistoryPacket(list []pastVisitor) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piViewVisitors)
	w.WriteShort(len(list))
	for _, v := range list {
		w.WriteMapleString(v.name)
		w.WriteInt(int32(v.duration.Milliseconds()))
	}
	return w
}

func viewMerchantBlacklistPacket(names []string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piViewBlacklist)
	w.WriteShort(len(names))
	for _, n := range names {
		w.WriteMapleString(n)
	}
	return w
}

func spawnHiredMerchantBoxPacket(hm *hiredMerchant) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_HIRED_MERCHANT)
	w.WriteInt(hm.ownerID)
	w.WriteInt(hm.itemID)
	w.WriteShort(int(hm.pos.X))
	w.WriteShort(int(hm.pos.Y))
	w.WriteShort(0)
	w.WriteMapleString(hm.ownerName)
	_ = w.WriteByte(5)
	w.WriteInt(hm.objID)
	w.WriteMapleString(hm.description)
	_ = w.WriteByte(byte(hm.itemID % 100))
	w.WriteBytes([]byte{1, 4})
	return w
}

func updateHiredMerchantBoxPacket(hm *hiredMerchant) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_UPDATE_HIRED_MERCHANT)
	w.WriteInt(hm.ownerID)
	_ = w.WriteByte(5)
	w.WriteInt(hm.objID)
	w.WriteMapleString(hm.description)
	_ = w.WriteByte(byte(hm.itemID % 100))
	// HiredMerchant.java getShopRoomInfo: a merchant that is closed shows as full
	cur := len(hm.visitors) + 1
	if hm.open && !hm.inMaintenance {
		cur = 0
		for _, v := range hm.visitors {
			if v != nil {
				cur++
			}
		}
	}
	w.WriteByteInt(cur)
	w.WriteByteInt(len(hm.visitors) + 1)
	return w
}

func removeHiredMerchantBoxPacket(ownerID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_DESTROY_HIRED_MERCHANT)
	w.WriteInt(ownerID)
	return w
}

func hiredMerchantBoxPacket() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ENTRUSTED_SHOP_CHECK_RESULT)
	_ = w.WriteByte(0x07)
	return w
}

func retrieveFirstMessagePacket() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ENTRUSTED_SHOP_CHECK_RESULT)
	_ = w.WriteByte(0x09)
	return w
}

func fredrickMessagePacket(op byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FREDRICK_MESSAGE)
	_ = w.WriteByte(op)
	return w
}
