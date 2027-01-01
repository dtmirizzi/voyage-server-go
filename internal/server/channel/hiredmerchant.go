package channel

import (
	"slices"
	"sort"
)

// --- Hired Merchant Handlers ---

func (s *session) piHandleMerchantViewVisitors(hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	list := slices.Clone(hm.pastVisitors)
	hub.mu.Unlock()
	s.send(viewMerchantVisitorHistoryPacket(list))
	return nil
}

func (s *session) piHandleMerchantViewBlacklist(hub *economyHub) error {
	p := s.player
	hub.mu.Lock()
	hm := hub.merchantByChar[p.Char.ID]
	if hm == nil || hm.ownerID != p.Char.ID {
		hub.mu.Unlock()
		return nil
	}
	names := make([]string, 0, len(hm.blacklist))
	for n := range hm.blacklist {
		names = append(names, n)
	}
	sort.Strings(names)
	hub.mu.Unlock()
	s.send(viewMerchantBlacklistPacket(names))
	return nil
}

func merchantRowsLocked(hm *hiredMerchant) []merchantItemRow {
	rows := make([]merchantItemRow, 0, len(hm.items))
	for _, si := range hm.items {
		if si.bundles > 0 {
			rows = append(rows, merchantItemRow{Item: cloneItem(si.item), Bundles: si.bundles})
		}
	}
	return rows
}

func shopRecipientsLocked(shop *playerShop, exceptCharID int32) []*member {
	var out []*member
	if shop.ownerMember != nil && shop.ownerID != exceptCharID {
		out = append(out, shop.ownerMember)
	}
	for _, v := range shop.visitors {
		if v != nil && v.charID != exceptCharID {
			out = append(out, v.member)
		}
	}
	return out
}

func merchantRecipientsLocked(hm *hiredMerchant, exceptCharID int32) []*member {
	var out []*member
	if hm.ownerMember != nil && hm.inMaintenance && hm.ownerID != exceptCharID {
		out = append(out, hm.ownerMember)
	}
	for _, v := range hm.visitors {
		if v != nil && v.charID != exceptCharID {
			out = append(out, v.member)
		}
	}
	return out
}
