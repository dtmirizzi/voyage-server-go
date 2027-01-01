package channel

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// NPCs' shops from the customs folder: server/admin-shops.json, which Voyage-Editor writes
// when an NPC with a shop is published. A price above 0 is what a player pays for one, 0 or
// below what the NPC pays for one of theirs. The file is read again when it changes.
//
// Port of server/AdminShop.java.

var _ script.AdminShopper = (*npcTalk)(nil)

// How a trade went, see server/AdminShop.java.
const (
	adminOK           = 0
	adminNotBartered  = 1
	adminBegging      = 4
	adminTooManyMesos = 5
	adminNotAnyMore   = 6
	adminGreedy       = 9
	adminBusy         = 10
)

const adminShopRows = 400

// adminEntry is a row of a shop.
type adminEntry struct {
	sn, item, price int32
	off             bool // shown greyed and not traded
	max             int16
}

type adminShop struct {
	entries      []adminEntry
	wish, closed bool
}

// adminShops is the file as it was read last.
type adminShops struct {
	mu     sync.Mutex
	readAt time.Time
	shops  map[int32]*adminShop
}

// adminVisit is a player at a shop: whose and on which map, and the list it was sent, nil
// once the window is closed.
type adminVisit struct {
	npc, mapID int32
	sent       []adminEntry
	wished     bool
}

// adminShopOf is AdminShop.of: the shop of an NPC, or nil.
func (srv *Server) adminShopOf(npc int32) *adminShop {
	book := srv.book()
	if book == nil || book.customs == "" {
		return nil
	}
	file := filepath.Join(book.customs, "server", "admin-shops.json")
	all := &book.adminShops
	all.mu.Lock()
	defer all.mu.Unlock()
	info, err := os.Stat(file)
	if err == nil && !info.ModTime().Equal(all.readAt) {
		var root *data.Node
		var src []byte
		if src, err = os.ReadFile(file); err == nil {
			root, err = data.Parse(src, "admin-shops.json")
		}
		if err == nil {
			all.shops, all.readAt = readAdminShops(root), info.ModTime()
		}
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			srv.log.Warn("the customs folder's NPC shops can't be read", "file", file, "err", err)
		}
		all.shops, all.readAt = nil, time.Time{}
	}
	return all.shops[npc]
}

// readAdminShops is AdminShop.read.
func readAdminShops(root *data.Node) map[int32]*adminShop {
	out := map[int32]*adminShop{}
	for _, npc := range root.Children() {
		id, err := strconv.ParseInt(npc.Name(), 10, 32)
		if err != nil {
			continue
		}
		var rows []*data.Node
		if items := npc.ChildByPath("items"); items != nil {
			for _, row := range items.Children() {
				if name := row.Name(); len(name) <= 4 && name != "" && name[0] >= '0' && name[0] <= '9' {
					if _, err := strconv.Atoi(name); err == nil {
						rows = append(rows, row)
					}
				}
			}
		}
		number := func(n *data.Node) int { i, _ := strconv.Atoi(n.Name()); return i }
		slices.SortStableFunc(rows, func(a, b *data.Node) int { return cmp.Compare(number(a), number(b)) })
		sh := &adminShop{wish: intOf(npc, "wish", 0) != 0, closed: intOf(npc, "closed", 0) != 0}
		for _, row := range rows {
			item := intOf(row, "item", 0)
			if item >= 1000000 && item <= 9999999 && len(sh.entries) < adminShopRows {
				sh.entries = append(sh.entries, adminEntry{
					sn: int32(len(sh.entries) + 1), item: item, price: intOf(row, "price", 0),
					off: intOf(row, "off", 0) != 0, max: int16(max(1, min(math.MaxInt16, intOf(row, "max", 1)))),
				})
			}
		}
		out[int32(id)] = sh
	}
	return out
}

// hasOwnScript reports whether the customs folder has a script for the NPC, which then runs
// in place of opening its shop. Port of AdminShop.hasOwnScript.
func (srv *Server) hasOwnScript(npc int32) bool {
	book := srv.book()
	if book == nil || book.customs == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(book.customs, "scripts", "npc", strconv.Itoa(int(npc))+".js"))
	return err == nil
}

// Port of tools/PacketCreator.java adminShop.
func adminShopWindow(npc int32, rows []adminEntry, wish bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ADMIN_SHOP)
	w.WriteInt(npc)
	w.WriteShort(len(rows))
	for _, e := range rows {
		w.WriteInt(e.sn)
		w.WriteInt(e.item)
		w.WriteInt(e.price)
		w.WriteBool(e.off)
		w.WriteShort(int(e.max))
	}
	w.WriteBool(wish)
	return w
}

// Port of tools/PacketCreator.java adminShopResult.
func adminShopResult(code byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ADMIN_SHOP_MESSAGE)
	w.WriteByteInt(4)
	w.WriteByteInt(int(code))
	return w
}

// openAdminShop is AdminShop.open: a closed shop, or none, says it isn't doing business.
// Not while a shop of the game's own is open, as the client would not show it.
func (s *session) openAdminShop(npc int32) {
	if s.player.shop != nil {
		s.enableActions()
		return
	}
	shop := s.srv.adminShopOf(npc)
	var rows []adminEntry
	if shop != nil && !shop.closed {
		rows = shop.entries
	}
	visit := &adminVisit{npc: npc, mapID: s.player.Map.ID()}
	if len(rows) > 0 {
		visit.sent = rows
	}
	s.player.adminShop = visit
	s.send(adminShopWindow(npc, rows, shop != nil && shop.wish))
}

// OpenAdminShop is the port of scripting/npc/NPCConversationManager.java openAdminShop.
func (t *npcTalk) OpenAdminShop(npc int32) { t.s.openAdminShop(npc) }

// handleAdminShop answers the window of an NPC's shop of the customs folder.
// Port of net/server/channel/handlers/AdminShopHandler.java.
func (s *session) handleAdminShop(p *packet.Reader) {
	visit := s.player.adminShop
	switch p.ReadSignedByte() {
	case 0: // the list again, only of the shop it was at, there
		if npc := p.ReadInt(); visit != nil && visit.npc == npc && visit.mapID == s.player.Map.ID() {
			s.openAdminShop(npc)
		}
	case 1:
		sn, count, slot := p.ReadInt(), p.ReadShort(), p.ReadShort()
		// Nothing is answered when no window is open: the client then waits for nothing,
		// and a result would end its session.
		if visit != nil && visit.sent != nil {
			s.send(adminShopResult(s.adminTrade(visit, sn, count, slot)))
		}
	case 2:
		if visit != nil {
			visit.sent = nil
		}
	case 3: // what the player wants, noted once a visit
		if item := p.ReadInt(); visit != nil && !visit.wished {
			visit.wished = true
			s.log.Info("a player wishes an NPC had an item", "character", s.player.Char.Name, "npc", visit.npc, "item", item)
		}
	}
}

// adminTrade is AdminShop.tradeOf: count of row sn of the list the player was sent, bought
// from the NPC, or sold to it from slot.
func (s *session) adminTrade(v *adminVisit, sn int32, count, slot int16) byte {
	at := slices.IndexFunc(v.sent, func(e adminEntry) bool { return e.sn == sn })
	if at < 0 {
		return adminNotBartered
	}
	e := v.sent[at]
	if s.player.Map.ID() != v.mapID {
		return adminBusy
	}
	now := s.srv.adminShopOf(v.npc)
	if now == nil || now.closed {
		return adminBusy
	}
	if e.off || !slices.ContainsFunc(now.entries, func(x adminEntry) bool { return x.item == e.item && x.price == e.price && !x.off }) {
		return adminNotAnyMore
	}
	book, id := s.srv.book(), e.item
	name, known := book.ItemName(id)
	if !known {
		return adminNotAnyMore
	}
	// the client asks how many only of what stacks
	kind := id / 1000000
	stacks := kind >= 2 && kind <= 4 && !character.IsRechargeable(id)
	if count < 1 || !stacks && count != 1 {
		return adminGreedy
	}
	c := s.player.Char
	if e.price >= 1 {
		if count > e.max {
			return adminGreedy
		}
		cost := int64(e.price) * int64(count)
		if cost > int64(c.Meso) {
			return adminBegging
		}
		give := count
		if character.IsRechargeable(id) {
			give = s.slotMax(id)
		}
		if !s.hasSpace(id, give, "") {
			return adminGreedy
		}
		if character.IsPet(id) {
			s.givePet(id, name)
		} else {
			s.give(id, give)
		}
		s.addMeso(int32(-cost), false, false)
		return adminOK
	}
	inv := c.Inventory(character.InventoryType(kind))
	if inv == nil || slot < 1 {
		return adminNotBartered
	}
	item := inv.Item(slot)
	if item == nil || item.ItemID != id || item.Quantity < 1 || item.PetID > -1 ||
		book.itemInfo(id).quest || s.srv.isCash(id) || item.Flag&character.FlagLock != 0 {
		return adminNotBartered
	}
	if stacks && count > item.Quantity {
		return adminGreedy
	}
	gain := -int64(e.price) * int64(count)
	if int64(c.Meso)+gain > math.MaxInt32 {
		return adminTooManyMesos
	}
	if !stacks {
		count = item.Quantity // a throwing star or bullet goes with all it holds, as one
	}
	s.take(inv, item, count, false)
	if gain > 0 {
		s.addMeso(int32(gain), false, false)
	}
	return adminOK
}

// givePet creates a pet and puts it in the inventory.
// Port of client/inventory/Pet.java createPet and InventoryManipulator.java addById.
func (s *session) givePet(id int32, name string) {
	creator, ok := s.srv.store.(petCreator)
	if !ok {
		s.log.Error("cannot create a pet", "item", id)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	name = firstPetName(name)
	petID, err := creator.CreatePet(ctx, name)
	if err != nil {
		s.log.Error("could not create a pet", "item", id, "err", err)
		return
	}
	it := character.NewItem(id, 0, 1)
	it.PetID = petID
	it.Expiration = s.srv.now().Add(s.srv.book().petLife(id)).UnixMilli()
	if s.player.PetData == nil {
		s.player.PetData = make(map[int32]*Pet)
	}
	s.player.PetData[petID] = &Pet{ID: petID, ItemID: id, Name: name, Level: 1, Fullness: 100}
	s.npcTalk().addNew(it)
	s.player.unsaved = true
}
