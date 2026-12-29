package script

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// StorageHost is a Player whose account has a storage. Without it getStorage is not ported.
//
// Such a server must also handle the STORAGE packet, with which the player moves things in
// the window that Storage.Send opens: client/processor/npc/StorageProcessor.java.
type StorageHost interface {
	Storage() *Storage
}

// The limits of a storage.
const (
	newStorageSlots = 4
	maxStorageSlots = 48
	minStorageLevel = 15
)

// Storage is the items and mesos that the characters of an account in one world share,
// which NPCs keep. It is safe for use by several goroutines.
// Port of server/Storage.java, without arrangeItems.
type Storage struct {
	data StorageData

	mu    sync.Mutex
	id    int32
	slots int8
	meso  int32
	npc   int32 // who opened it last
	items []*character.Item
	// tabs is what the client's window shows for each inventory type: a slot in its
	// packets is an index into one of these.
	tabs map[character.InventoryType][]*character.Item
}

// StorageData is what a storage needs to know of the game's data.
type StorageData struct {
	// WriteItem is tools/PacketCreator.java addItemInfo with zeroPosition true.
	WriteItem func(w *packet.Writer, it *character.Item)
	// Fees returns info/trunkPut and info/trunkGet of the NPC, which are 100 and 0 if
	// it has none.
	Fees func(npc int32) (store, takeOut int32)
}

// NewStorage returns a storage with those contents. id is its storageid.
func NewStorage(id int32, slots int8, meso int32, items []*character.Item, data StorageData) *Storage {
	return &Storage{
		data: data, id: id, slots: slots, meso: meso, items: slices.Clone(items),
		tabs: map[character.InventoryType][]*character.Item{},
	}
}

// LoadStorage reads the storage of an account in a world, and makes one if there is none.
// Port of Storage.java loadOrCreateFromDB.
func LoadStorage(ctx context.Context, db *sql.DB, account, world int32, data StorageData) (*Storage, error) {
	const find = "SELECT storageid, slots, meso FROM storages WHERE accountid = ? AND world = ?"
	var id, slots, meso int32
	err := db.QueryRowContext(ctx, find, account, world).Scan(&id, &slots, &meso)
	if errors.Is(err, sql.ErrNoRows) {
		slots = newStorageSlots
		var made sql.Result
		made, err = db.ExecContext(ctx, "INSERT INTO storages (accountid, world, slots, meso) VALUES (?, ?, ?, 0)", account, world, slots)
		if err == nil {
			var n int64
			n, err = made.LastInsertId()
			id = int32(n)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("storage of account %d in world %d: %w", account, world, err)
	}

	// The items' accountid column has the id of the storage.
	rows, err := db.QueryContext(ctx, character.SelectItemsSQL(character.StoreStorage, false), character.StoreStorage, id)
	if err != nil {
		return nil, fmt.Errorf("items of storage %d: %w", id, err)
	}
	defer func() { _ = rows.Close() }()
	var items []*character.Item
	for rows.Next() {
		row, err := character.ScanItemRow(rows)
		if err != nil {
			return nil, fmt.Errorf("items of storage %d: %w", id, err)
		}
		items = append(items, row.Item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("items of storage %d: %w", id, err)
	}
	return NewStorage(id, int8(slots), meso, items, data), nil
}

// Save writes the storage. Do it in the transaction that saves the character, or a crash
// between the two could lose what moved from one to the other, or double it.
// Port of Storage.java saveToDB.
func (s *Storage) Save(ctx context.Context, tx *sql.Tx) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	exec := func(query string, args ...any) (int32, error) {
		res, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return 0, fmt.Errorf("save storage %d: %w", s.id, err)
		}
		id, err := res.LastInsertId()
		return int32(id), err
	}
	if _, err := exec("UPDATE storages SET slots = ?, meso = ? WHERE storageid = ?", s.slots, s.meso, s.id); err != nil {
		return err
	}
	if _, err := exec(character.DeleteItemsSQL(character.StoreStorage), character.StoreStorage, s.id); err != nil {
		return err
	}
	for _, it := range s.items {
		query, args := character.InsertItemSQL(character.StoreStorage, s.id, it.InventoryType(), it)
		row, err := exec(query, args...)
		if err != nil {
			return err
		}
		if it.Equip != nil {
			query, args = character.InsertEquipSQL(row, it.Equip)
			if _, err := exec(query, args...); err != nil {
				return err
			}
		}
	}
	return nil
}

// Slots is how many items fit.
func (s *Storage) Slots() int8 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.slots
}

// CanGainSlots tells whether the storage may grow by that much.
func (s *Storage) CanGainSlots(slots int32) bool {
	return slots+int32(s.Slots()) <= maxStorageSlots
}

// GainSlots makes the storage bigger, or returns false if it may not be.
func (s *Storage) GainSlots(slots int32) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slots += int32(s.slots); slots > maxStorageSlots {
		return false
	}
	s.slots = int8(slots)
	return true
}

// Meso is the money in the storage.
func (s *Storage) Meso() int32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meso
}

// SetMeso changes the money. It panics if meso is negative, where Java throws.
func (s *Storage) SetMeso(meso int32) {
	if meso < 0 {
		panic("a storage cannot owe mesos")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.meso = meso
}

// Items returns the items, in order.
func (s *Storage) Items() []*character.Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.items)
}

// Full tells whether nothing more fits.
func (s *Storage) Full() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.full()
}

func (s *Storage) full() bool { return len(s.items) >= int(s.slots) }

// Store puts an item in, or returns false if the storage is full.
func (s *Storage) Store(it *character.Item) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.full() {
		return false
	}
	s.items = append(s.items, it)
	s.show(it.InventoryType())
	return true
}

// TakeOut removes an item, which must be one of Items, or returns false if it is gone.
func (s *Storage) TakeOut(it *character.Item) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := slices.Index(s.items, it)
	if n >= 0 {
		s.items = slices.Delete(s.items, n, n+1)
	}
	s.show(it.InventoryType())
	return n >= 0
}

// show makes the tab of an inventory type list what the storage has of it.
func (s *Storage) show(t character.InventoryType) {
	var tab []*character.Item
	for _, it := range s.items {
		if it.InventoryType() == t {
			tab = append(tab, it)
		}
	}
	s.tabs[t] = tab
}

// ItemAt returns the item in a slot of the client's window, or nil if there is none or the
// window is closed. It stands in for getSlot and getItem of Storage.java.
func (s *Storage) ItemAt(t character.InventoryType, slot int8) *character.Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	tab := s.tabs[t]
	if slot < 0 || int(slot) >= len(tab) || !slices.Contains(s.items, tab[slot]) {
		return nil
	}
	return tab[slot]
}

// StoreFee and TakeOutFee are what the NPC that opened the storage asks for each item.
func (s *Storage) StoreFee() int32 {
	fee, _ := s.fees()
	return fee
}

// TakeOutFee is documented with StoreFee.
func (s *Storage) TakeOutFee() int32 {
	_, fee := s.fees()
	return fee
}

func (s *Storage) fees() (store, takeOut int32) {
	s.mu.Lock()
	npc := s.npc
	s.mu.Unlock()
	return s.data.Fees(npc)
}

// Send opens the storage window, for players of level 15 and up.
// Port of Storage.java sendStorage and tools/PacketCreator.java getStorage.
func (s *Storage) Send(c *Client, npc int32) {
	if c.Player.Level() < minStorageLevel {
		c.send(serverNotice(1, "You may only use the storage once you have reached level 15."))
		c.send(enableActions())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	slices.SortStableFunc(s.items, func(a, b *character.Item) int {
		return int(a.InventoryType()) - int(b.InventoryType())
	})
	// Until something moves, every tab has all the items, as in Java.
	for t := character.InventoryEquipped; t <= character.InventoryCanHold; t++ {
		s.tabs[t] = slices.Clone(s.items)
	}
	s.npc = npc

	w := packet.NewOpcodeWriter(opcodes.Send_STORAGE)
	w.WriteByteInt(0x16)
	w.WriteInt(npc)
	w.WriteByteInt(int(s.slots))
	w.WriteShort(0x7E)
	w.WriteShort(0)
	w.WriteInt(0)
	w.WriteInt(s.meso)
	w.WriteShort(0)
	s.writeItems(w, s.items)
	w.WriteShort(0)
	w.WriteByteInt(0)
	c.send(w)
}

func (s *Storage) writeItems(w *packet.Writer, items []*character.Item) {
	w.WriteByteInt(len(items))
	for _, it := range items {
		s.data.WriteItem(w, it)
	}
}

// SendStored and SendTakenOut answer the client that put an item in or took one out.
// Port of Storage.java sendStored and tools/PacketCreator.java storeStorage.
func (s *Storage) SendStored(c *Client, t character.InventoryType) { s.sendTab(c, 0x0D, t) }

// SendTakenOut is documented with SendStored. Its packet is takeOutStorage.
func (s *Storage) SendTakenOut(c *Client, t character.InventoryType) { s.sendTab(c, 0x09, t) }

func (s *Storage) sendTab(c *Client, kind int, t character.InventoryType) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := packet.NewOpcodeWriter(opcodes.Send_STORAGE)
	w.WriteByteInt(kind)
	w.WriteByteInt(int(s.slots))
	w.WriteShort(2 << t) // InventoryType.java getBitfieldEncoding
	w.WriteShort(0)
	w.WriteInt(0)
	s.writeItems(w, s.tabs[t])
	c.send(w)
}

// SendMeso answers the client that put mesos in or took some out.
// Port of Storage.java sendMeso and tools/PacketCreator.java mesoStorage.
func (s *Storage) SendMeso(c *Client) {
	w := packet.NewOpcodeWriter(opcodes.Send_STORAGE)
	w.WriteByteInt(0x13)
	w.WriteByteInt(int(s.Slots()))
	w.WriteShort(2)
	w.WriteShort(0)
	w.WriteInt(0)
	w.WriteInt(s.Meso())
	c.send(w)
}

// Close forgets what the window showed.
func (s *Storage) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.tabs)
}

// handle is a storage as scripts see it. The methods with an Item are left out: no script
// has one to give.
func (s *Storage) handle() handle {
	if s == nil {
		return handle{}
	}
	return handle{storageRef{s}, methods{
		"sendStorage":   {func(to clientRef, npc int32) { s.Send(to.Client, npc) }},
		"sendMeso":      {func(to clientRef) { s.SendMeso(to.Client) }},
		"getSlots":      {s.Slots},
		"canGainSlots":  {s.CanGainSlots},
		"gainSlots":     {s.GainSlots},
		"getMeso":       {s.Meso},
		"setMeso":       {s.SetMeso},
		"isFull":        {s.Full},
		"getStoreFee":   {s.StoreFee},
		"getTakeOutFee": {s.TakeOutFee},
		"close":         {s.Close},
	}}
}

type storageRef struct{ *Storage }
