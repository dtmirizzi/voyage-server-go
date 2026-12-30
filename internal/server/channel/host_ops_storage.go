package channel

import "github.com/dtmirizzi/voyage-go/internal/character"

// arrangeStored stacks what goes together in a storage and sorts it. Port of
// server/StorageInventory.java mergeItems and sortItems.
func (s *session) arrangeStored(items []*character.Item) []*character.Item {
	book := s.srv.book()
	slots := make([]*character.Item, len(items)) // the i-th item is in slot i+1
	copy(slots, items)
	swap := func(a, b int) { slots[a], slots[b] = slots[b], slots[a] }
	// move is StorageInventory.move of the item at src onto the one at dst.
	move := func(src, dst int) {
		source, target := slots[src], slots[dst]
		if target == nil {
			slots[dst], slots[src] = source, nil
			return
		}
		info := book.itemInfo(source.ItemID)
		kind := source.ItemID / 1000000
		switch {
		case target.ItemID != source.ItemID || character.IsRechargeable(source.ItemID) || info.only ||
			source.Owner != target.Owner || kind == 1 || kind == 5:
			swap(src, dst)
		case int(source.Quantity)+int(target.Quantity) > int(info.slotMax):
			source.Quantity = source.Quantity + target.Quantity - info.slotMax
			target.Quantity = info.slotMax
		default:
			target.Quantity += source.Quantity
			slots[src] = nil
		}
	}
	for dst := range slots {
		if slots[dst] == nil {
			continue
		}
		for src := dst + 1; src < len(slots); src++ {
			if slots[src] == nil || slots[src].ItemID != slots[dst].ItemID {
				continue
			}
			if slots[dst].Quantity == book.itemInfo(slots[dst].ItemID).slotMax {
				break
			}
			move(src, dst)
		}
	}
	kept := make([]*character.Item, 0, len(slots))
	for _, it := range slots {
		if it != nil {
			kept = append(kept, it)
		}
	}
	book.sortItems(kept, s.srv.cfg.game().UseItemSortByName, false)
	for i, it := range kept {
		it.Position = int16(i + 1)
	}
	return kept
}
