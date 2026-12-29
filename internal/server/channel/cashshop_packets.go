package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// --- Cash Shop & Coupon Packets ---

func addCashItemInformation(w *packet.Writer, it *character.Item, accountID int32, giftMessage *string) {
	isGift := giftMessage != nil
	w.WriteLong(itemUniqueID(it))
	if !isGift {
		w.WriteInt(accountID)
		w.WriteInt(0)
	}
	w.WriteInt(it.ItemID)
	if !isGift {
		w.WriteInt(it.SN)
		w.WriteShort(int(it.Quantity))
	}
	writePadded(w, it.GiftFrom, 13)
	if isGift {
		writePadded(w, *giftMessage, 73)
		return
	}
	w.WriteLong(fileTime(it.Expiration))
	w.WriteLong(0)
}

func (srv *Server) openCashShopPacket(p *Player, accountName string, specials []specialCashItem, mts bool) *packet.Writer {
	op := opcodes.Send_SET_CASH_SHOP
	if mts {
		op = opcodes.Send_SET_ITC
	}
	w := packet.NewOpcodeWriter(op)
	srv.addCharacterInfo(w, p, srv.now())
	if !mts {
		_ = w.WriteByte(1)
	}
	w.WriteMapleString(accountName)
	if mts {
		w.WriteInt(mtsListingFee)
		w.WriteInt(mtsFeePercent)
		w.WriteInt(mtsFeeFlat)
		w.WriteInt(24)
		w.WriteInt(168)
		w.WriteLong(fileTime(srv.now().UnixMilli()))
	} else {
		w.WriteInt(0)
		w.WriteShort(len(specials))
		for _, sc := range specials {
			w.WriteInt(sc.SN)
			w.WriteInt(sc.Modifier)
			_ = w.WriteByte(sc.Info)
		}
		w.WriteZeroBytes(121)
		// 8 tabs x 2 genders x 5 bestsellers (empty zeroes when none recorded yet)
		w.WriteZeroBytes(8 * 2 * 5 * 12)
		w.WriteInt(0)
		w.WriteShort(0)
		_ = w.WriteByte(0)
		w.WriteInt(75)
	}
	return w
}

func showCashPacket(nxCredit, maplePoint, nxPrepaid int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_QUERY_CASH_RESULT)
	w.WriteInt(nxCredit)
	w.WriteInt(maplePoint)
	w.WriteInt(nxPrepaid)
	return w
}

func showCashInventoryPacket(items []*character.Item, accountID int32, storageSlots, charSlots int16) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x4B)
	w.WriteShort(len(items))
	for _, it := range items {
		addCashItemInformation(w, it, accountID, nil)
	}
	w.WriteShort(int(storageSlots))
	w.WriteShort(int(charSlots))
	return w
}

func showGiftsPacket(gifts []cashGift) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x4D)
	w.WriteShort(len(gifts))
	for _, g := range gifts {
		msg := g.Message
		addCashItemInformation(w, g.Item, 0, &msg)
	}
	return w
}

func showWishListPacket(sns []int32, update bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	if update {
		_ = w.WriteByte(0x55)
	} else {
		_ = w.WriteByte(0x4F)
	}
	for i := 0; i < 10; i++ {
		if i < len(sns) {
			w.WriteInt(sns[i])
		} else {
			w.WriteInt(0)
		}
	}
	return w
}

func showBoughtCashItemPacket(it *character.Item, accountID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x57)
	addCashItemInformation(w, it, accountID, nil)
	return w
}

func showBoughtCashPackagePacket(items []*character.Item, accountID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x89)
	w.WriteByteInt(len(items))
	for _, it := range items {
		addCashItemInformation(w, it, accountID, nil)
	}
	w.WriteShort(0)
	return w
}

func showBoughtQuestItemPacket(itemID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x8D)
	w.WriteInt(1)
	w.WriteShort(1)
	_ = w.WriteByte(0x0B)
	_ = w.WriteByte(0)
	w.WriteInt(itemID)
	return w
}

func showCashShopMessagePacket(code byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x5C)
	_ = w.WriteByte(code)
	return w
}

func showGiftSucceedPacket(to string, entry cashCatalogEntry) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x5E)
	w.WriteMapleString(to)
	w.WriteInt(entry.ItemID)
	w.WriteShort(int(entry.Count))
	w.WriteInt(entry.Price)
	return w
}

func showGiftFailedPacket(reason byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x5F)
	_ = w.WriteByte(reason)
	return w
}

func showBoughtInventorySlotsPacket(invType character.InventoryType, slots int16) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x60)
	w.WriteByteInt(int(invType))
	w.WriteShort(int(slots))
	return w
}

func (srv *Server) takeFromCashInventoryPacket(p *Player, it *character.Item) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x68)
	w.WriteShort(int(it.Position))
	srv.addItemDetails(w, p, it)
	return w
}

func putIntoCashInventoryPacket(it *character.Item, accountID int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x6A)
	addCashItemInformation(w, it, accountID, nil)
	return w
}

func showCouponRedeemedItemsPacket(accountID, maplePoints, mesos int32, cashItems []*character.Item, regItems [][2]int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_OPERATION)
	_ = w.WriteByte(0x59)
	if len(cashItems) > 255 {
		cashItems = cashItems[:255]
	}
	w.WriteByteInt(len(cashItems))
	for _, it := range cashItems {
		addCashItemInformation(w, it, accountID, nil)
	}
	w.WriteInt(maplePoints)
	w.WriteInt(int32(len(regItems)))
	for _, pair := range regItems {
		w.WriteShort(int(pair[0]))
		w.WriteShort(0x1F)
		w.WriteInt(pair[1])
	}
	w.WriteInt(mesos)
	return w
}
