package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

func (srv *Server) playerShopPacket(p *Player, shop *playerShop, owner bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piRoom)
	_ = w.WriteByte(4)
	_ = w.WriteByte(4)
	if owner {
		_ = w.WriteByte(0)
	} else {
		_ = w.WriteByte(1)
	}
	_ = w.WriteByte(0)
	w.WriteBytes(shop.ownerLook)
	w.WriteMapleString(shop.ownerName)
	for i, v := range shop.visitors {
		if v != nil {
			_ = w.WriteByte(byte(i + 1))
			w.WriteBytes(v.look)
			w.WriteMapleString(v.name)
		}
	}
	_ = w.WriteByte(0xFF)
	w.WriteMapleString(shop.description)
	_ = w.WriteByte(0x10)
	w.WriteByteInt(len(shop.items))
	for _, si := range shop.items {
		w.WriteShort(int(si.bundles))
		w.WriteShort(int(si.item.Quantity))
		w.WriteInt(si.price)
		srv.addItemDetails(w, p, si.item)
	}
	return w
}

func (srv *Server) playerShopItemUpdatePacket(p *Player, shop *playerShop) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piUpdateMerchant)
	w.WriteByteInt(len(shop.items))
	for _, si := range shop.items {
		w.WriteShort(int(si.bundles))
		w.WriteShort(int(si.item.Quantity))
		w.WriteInt(si.price)
		srv.addItemDetails(w, p, si.item)
	}
	return w
}

func playerShopOwnerUpdatePacket(sold soldRecord, pos int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piUpdatePlayerShop)
	w.WriteByteInt(pos)
	w.WriteShort(int(sold.quantity))
	w.WriteMapleString(sold.buyer)
	return w
}

func playerShopChatPacket(name, msg string, slot byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piChat)
	_ = w.WriteByte(piChatThing)
	_ = w.WriteByte(slot)
	w.WriteMapleString(name + " : " + msg)
	return w
}

func playerShopNewVisitorPacket(look []byte, name string, slot int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piVisit)
	w.WriteByteInt(slot)
	w.WriteBytes(look)
	w.WriteMapleString(name)
	return w
}

func playerShopRemoveVisitorPacket(slot int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	if slot != 0 {
		w.WriteShort(slot)
	}
	return w
}

func updatePlayerShopBoxPacket(shop *playerShop) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_UPDATE_CHAR_BOX)
	w.WriteInt(shop.ownerID)
	_ = w.WriteByte(4)
	w.WriteInt(shop.objID)
	w.WriteMapleString(shop.description)
	_ = w.WriteByte(0)
	_ = w.WriteByte(byte(shop.itemID % 100))
	cur := 1
	for _, v := range shop.visitors {
		if v != nil {
			cur++
		}
	}
	w.WriteByteInt(cur)
	_ = w.WriteByte(4)
	_ = w.WriteByte(0)
	return w
}

func removePlayerShopBoxPacket(ownerID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_UPDATE_CHAR_BOX)
	w.WriteInt(ownerID)
	_ = w.WriteByte(0)
	return w
}
