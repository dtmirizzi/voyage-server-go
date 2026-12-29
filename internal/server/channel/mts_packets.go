package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// --- MTS Packets ---

func (srv *Server) addMTSItemInfo(w *packet.Writer, p *Player, it *mtsItem) {
	srv.addItemDetails(w, p, it.Item)
	w.WriteInt(it.ID)
	w.WriteInt(it.Price)
	w.WriteInt(mtsFee(it.Price))
	w.WriteShort(0)
	w.WriteShort(0)
	w.WriteLong(fileTime(it.Ends))
	w.WriteMapleString(it.SellerName)
	w.WriteMapleString(it.SellerName)
	w.WriteMapleString(it.Comment)
	w.WriteInt(it.Bids)
	w.WriteInt(it.BidIncre)
	w.WriteInt(it.Bid)
	w.WriteInt(0)
	w.WriteInt(it.BuyNow)
	w.WriteInt(0)
	w.WriteShort(int(it.Status))
}

func (srv *Server) sendMTSPacket(p *Player, items []*mtsItem, tab, itemType, page, pages int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(0x15)
	w.WriteInt(int32(pages * mtsPageSize))
	w.WriteInt(int32(len(items)))
	w.WriteInt(int32(tab))
	w.WriteInt(int32(itemType))
	w.WriteInt(int32(page))
	_ = w.WriteByte(1)
	_ = w.WriteByte(1)
	for _, it := range items {
		srv.addMTSItemInfo(w, p, it)
	}
	_ = w.WriteByte(1)
	return w
}

func (srv *Server) mtsNotYetSoldPacket(p *Player, items []*mtsItem) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(0x23)
	w.WriteInt(int32(len(items)))
	for _, it := range items {
		srv.addMTSItemInfo(w, p, it)
	}
	return w
}

func (srv *Server) mtsTransferInventoryPacket(p *Player, items []*mtsItem) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(0x21)
	w.WriteInt(int32(len(items)))
	for _, it := range items {
		srv.addMTSItemInfo(w, p, it)
	}
	w.WriteInt(0)
	_ = w.WriteByte(1)
	return w
}

func (srv *Server) mtsBuyListPacket(p *Player, items []*mtsItem) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(0x2D)
	w.WriteInt(int32(len(items)))
	for _, it := range items {
		srv.addMTSItemInfo(w, p, it)
	}
	return w
}

func mtsConfirmTransferPacket(invType, pos int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(0x27)
	w.WriteInt(int32(invType))
	w.WriteInt(int32(pos))
	return w
}

func mtsResultPacket(mode byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(mode)
	return w
}

func mtsResultCodePacket(mode, code byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(mode)
	_ = w.WriteByte(code)
	return w
}

func mtsFailBuyPacket() *packet.Writer {
	return mtsResultCodePacket(0x34, 0x42)
}

func mtsWantedListingOverPacket(nx, items int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION)
	_ = w.WriteByte(0x3D)
	w.WriteInt(nx)
	w.WriteInt(items)
	return w
}

func showMTSCashPacket(nxPrepaid, maplePoint int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MTS_OPERATION2)
	w.WriteInt(nxPrepaid)
	w.WriteInt(maplePoint)
	return w
}
