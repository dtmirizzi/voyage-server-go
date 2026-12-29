package channel

import (
	"context"
	"database/sql"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

var discard = slog.New(slog.DiscardHandler)

// testNow is what a test server's clock shows.
var testNow = time.UnixMilli(1800000000000)

// fakeStore is a Store in memory with the characters of testdata/seed.sql.
type fakeStore struct {
	mu      sync.Mutex
	players map[int32]func() *Player
	states  map[int32]database.LoginState // by account
	since   map[int32]time.Time
	notes   map[string][]Note
	parcels map[int32]bool // by character: quick
	logouts map[int32]time.Time
	history []database.LoginState // everything stored

	saves  []characterUpdate
	saving func(characterUpdate) // if set, called before a save is stored

	checking chan struct{} // if set, AccountLoginState announces itself here and waits

	misc miscRecords
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		players: map[int32]func() *Player{1: seedAdmin, 200: seedEvan, 210: seedSpouse},
		states:  map[int32]database.LoginState{},
		since:   map[int32]time.Time{},
		notes: map[string][]Note{"Evan": {
			{ID: 60, From: "Spouse", Message: "Hello", SentAt: 1700000000000, Fame: 1},
			{ID: 62, From: "Admin", Message: "Hi", SentAt: 1700000000001},
		}},
		parcels: map[int32]bool{200: true},
		logouts: map[int32]time.Time{},
	}
}

func (f *fakeStore) AccountLoginState(_ context.Context, id int32) (database.LoginState, sql.NullTime, error) {
	if f.checking != nil {
		f.checking <- struct{}{}
		<-f.checking
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	since, ok := f.since[id]
	return f.states[id], sql.NullTime{Time: since, Valid: ok}, nil
}

func (f *fakeStore) SetLoginState(_ context.Context, id int32, state database.LoginState, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.states[id], f.since[id] = state, at
	f.history = append(f.history, state)
	return nil
}

func (f *fakeStore) ClearLoginState(_ context.Context, id int32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.states[id] = database.NotLoggedIn
	return nil
}

func (f *fakeStore) state(id int32) database.LoginState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.states[id]
}

func (f *fakeStore) Player(_ context.Context, id int32) (*Player, error) {
	if load := f.players[id]; load != nil {
		return load(), nil
	}
	return nil, database.ErrNotFound
}

func (f *fakeStore) Notes(_ context.Context, name string) ([]Note, error) { return f.notes[name], nil }

func (f *fakeStore) DeleteNote(_ context.Context, id int32) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for name, notes := range f.notes {
		for i, n := range notes {
			if n.ID == id {
				fame := n.Fame
				f.notes[name] = append(notes[:i], notes[i+1:]...)
				return fame, nil
			}
		}
	}
	return 0, nil
}

func (f *fakeStore) SendNote(_ context.Context, message, from, to string, sentAt int64, fame int32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notes[to] = append(f.notes[to], Note{From: from, Message: message, SentAt: sentAt, Fame: fame})
	return nil
}

func (f *fakeStore) TakeParcelNotice(_ context.Context, id int32) (arrived, quick bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	quick, arrived = f.parcels[id]
	delete(f.parcels, id)
	return arrived, quick, nil
}

func (f *fakeStore) SetLastLogout(_ context.Context, id int32, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logouts[id] = at
	return nil
}

func (f *fakeStore) SaveCharacter(_ context.Context, u characterUpdate) error {
	if f.saving != nil {
		f.saving(u)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saves = append(f.saves, u)
	return nil
}

func (f *fakeStore) SaveProgress(ctx context.Context, u characterUpdate) error {
	return f.SaveCharacter(ctx, u)
}

func seedAdmin() *Player {
	c := character.New()
	c.ID, c.AccountID, c.Name = 1, 1, "Admin"
	c.SetGMLevel(6)
	c.Level, c.Hair, c.Face = 1, 30030, 20000
	c.Str, c.Dex, c.Int, c.Luk = 12, 5, 4, 4
	c.HP, c.MaxHP, c.MP, c.MaxMP = 50, 50, 5, 5
	c.RemainingAP, c.Meso, c.BuddyCapacity = 500, 100000000, 25
	c.MapID, c.SpawnPoint = 200082200, 1
	for _, t := range []character.InventoryType{character.InventoryEquip, character.InventoryUse, character.InventorySetup,
		character.InventoryEtc} {
		c.Inventory(t).SetSlotLimit(96)
	}
	for _, e := range []struct {
		id         int32
		slot       int16
		slots      int8
		watk, wdef int16
	}{{1040002, -5, 7, 0, 3}, {1060002, -6, 7, 0, 2}, {1072001, -7, 5, 0, 2}, {1302000, -11, 7, 17, 0}} {
		it := character.NewEquip(e.id, e.slot, e.slots)
		it.Equip.WAtk, it.Equip.WDef = e.watk, e.wdef
		c.Inventory(character.InventoryEquipped).AddItemFromDB(it)
	}
	c.Inventory(character.InventoryEtc).AddItemFromDB(character.NewItem(4161001, 1, 1))
	c.Skills.Change(12, character.Skill{MasterLevel: 20, Expiration: -1})
	p := NewPlayer(c)
	p.Keys = map[int32]KeyBinding{
		2: {4, 10}, 3: {4, 12}, 4: {4, 13}, 5: {4, 18}, 6: {4, 24}, 7: {4, 21}, 16: {4, 8}, 17: {4, 5}, 18: {4, 0}, 19: {4, 4}, 23: {4, 1}, 24: {4, 25}, 25: {4, 19}, 26: {4, 14}, 27: {4, 15}, 29: {5, 52}, 31: {4, 2}, 33: {4, 26}, 34: {4, 17}, 35: {4, 11}, 37: {4, 3}, 38: {4, 20}, 39: {4, 27}, 40: {4, 16},
		41: {4, 23}, 43: {4, 9}, 44: {5, 50}, 45: {5, 51}, 46: {4, 6}, 48: {4, 22}, 50: {4, 7}, 56: {5, 53},
		57: {5, 54}, 59: {6, 100}, 60: {6, 101}, 61: {6, 102}, 62: {6, 103}, 63: {6, 104}, 64: {6, 105}, 65: {6, 106},
	}
	return p
}

func seedSpouse() *Player {
	c := character.New()
	c.ID, c.AccountID, c.Name, c.Gender = 210, 21, "Spouse", 1
	c.Level, c.Job, c.Hair, c.Face = 30, 1100, 31000, 21000
	c.Str, c.Dex, c.Int, c.Luk = 12, 5, 4, 4
	c.HP, c.MaxHP, c.MP, c.MaxMP = 50, 50, 5, 5
	c.RemainingSP[0] = 61
	c.MapID, c.SpawnPoint = 130020000, 99
	c.BuddyCapacity, c.PartnerID, c.MarriageItemID = 25, 200, 1112803
	c.Skills.Change(11000000, character.Skill{Level: 3, Expiration: -1})
	p := NewPlayer(c)
	p.RelationshipID, p.PartnerName = 5, "Evan"
	ring := character.NewEquip(1112803, -12, 0)
	ring.Equip.RingID = 11
	c.Inventory(character.InventoryEquipped).AddItemFromDB(ring)
	p.addRing(Ring{ID: 11, PartnerRingID: 10, PartnerID: 200, ItemID: 1112803, PartnerName: "Evan", Worn: true})
	p.NewYearCards = seedCards()
	p.Buddies = []*Buddy{{ID: 200, Name: "Evan", Group: "Default Group", Channel: -1}}
	return p
}

func seedCards() []NewYearCard {
	return []NewYearCard{
		{ID: 3, SenderID: 210, SenderName: "Spouse", ReceiverID: 200, ReceiverName: "Evan", Message: "Happy new year",
			Received: true, SentAt: 1700000000000, ReceivedAt: 1700000001000},
		{ID: 4, SenderID: 200, SenderName: "Evan", ReceiverID: 210, ReceiverName: "Spouse", Message: "And you",
			SenderDiscarded: true, Received: true, SentAt: 1700000000000},
	}
}

func seedEvan() *Player {
	c := character.New()
	c.ID, c.AccountID, c.Name = 200, 20, "Evan"
	c.Level, c.Job, c.Exp, c.GachaExp = 120, 2211, 123456, 7
	c.Str, c.Dex, c.Int, c.Luk = 40, 41, 42, 43
	c.HP, c.MaxHP, c.MP, c.MaxMP = 31000, 1000, 1100, 1050
	c.RemainingAP, c.Fame, c.Meso = 3, -5, 987654321
	c.RemainingSP = [character.SkillBooks]int32{0: 1, 2: 300, 9: 2}
	c.MapID, c.SpawnPoint = 130020000, 1
	c.Skin, c.Hair, c.Face = 4, 31000, 21000
	c.BuddyCapacity, c.PartnerID, c.MarriageItemID, c.MonsterBookCover = 25, 210, 1112803, 2380000
	c.Mount = character.Mount{Level: 3, Exp: 44, Tiredness: 5}
	c.Inventory(character.InventorySetup).SetSlotLimit(48)

	c.Skills.Change(1001004, character.Skill{Level: 5, Expiration: -1})
	c.Skills.Change(1121000, character.Skill{Level: 1, MasterLevel: 10, Expiration: 1900000000000})
	c.Skills.Change(21110007, character.Skill{Level: 2, MasterLevel: 10, Expiration: -1})
	c.Skills.Change(9999999, character.Skill{Level: 1, MasterLevel: 1, Expiration: -1})
	c.Macros[0] = &character.SkillMacro{Skill1: 1001004, Name: "one", Shout: 1}
	c.Macros[3] = &character.SkillMacro{Skill1: 1, Skill2: 2, Skill3: 3, Name: "four", Position: 3}

	p := NewPlayer(c)
	p.LinkedName, p.LinkedLevel = "Linked", 77
	p.RelationshipID, p.PartnerName = 5, "Spouse"

	worn := c.Inventory(character.InventoryEquipped)
	equip := func(id int32, slot int16, slots int8, ring int32) *character.Item {
		it := character.NewEquip(id, slot, slots)
		it.Equip.RingID = ring
		return it
	}
	worn.AddItemFromDB(equip(1002357, -101, 0, -1))
	coat := equip(1040002, -5, 7, -1)
	coat.Owner, coat.Flag = "Smith", 1
	e := coat.Equip
	e.Level, e.Str, e.Dex, e.Int, e.Luk, e.HP, e.MP, e.WAtk, e.MAtk = 1, 1, 2, 3, 4, 100, 60, 7, 8
	e.WDef, e.MDef, e.Acc, e.Avoid, e.Hands, e.Speed, e.Jump, e.Vicious = 9, 10, 11, 12, 13, 14, 15, 2
	worn.AddItemFromDB(coat)
	sword := equip(1302000, -11, 7, -1)
	sword.Equip.WAtk = 17
	worn.AddItemFromDB(sword)
	cover := equip(1702099, -111, 0, -1)
	cover.Expiration = 1900000000000
	worn.AddItemFromDB(cover)
	worn.AddItemFromDB(equip(1112803, -12, 0, 10))
	worn.AddItemFromDB(equip(1112001, -112, 0, 12))
	worn.AddItemFromDB(equip(1112800, -113, 0, 14))
	worn.AddItemFromDB(equip(1402001, -13, 7, -1))
	bag := c.Inventory(character.InventoryEquip)
	bag.AddItemFromDB(equip(1112801, 1, 0, 16))
	staff := equip(1382009, 3, 7, -1)
	staff.Flag = 8
	staff.Equip.MAtk, staff.Equip.ItemLevel, staff.Equip.ItemExp = 99, 3, 123
	bag.AddItemFromDB(staff)
	p.addRing(Ring{ID: 16, PartnerRingID: 17, PartnerID: 1, ItemID: 1112801, PartnerName: "Admin"})
	p.addRing(Ring{ID: 14, PartnerRingID: 15, PartnerID: 1, ItemID: 1112800, PartnerName: "Admin", Worn: true})
	p.addRing(Ring{ID: 12, PartnerRingID: 13, PartnerID: 210, ItemID: 1112001, PartnerName: "Spouse", Worn: true})
	p.addRing(Ring{ID: 10, PartnerRingID: 11, PartnerID: 210, ItemID: 1112803, PartnerName: "Spouse", Worn: true})

	add := func(t character.InventoryType, id int32, slot, quantity int16) *character.Item {
		it := character.NewItem(id, slot, quantity)
		c.Inventory(t).AddItemFromDB(it)
		return it
	}
	add(character.InventoryUse, 2000000, 1, 5)
	add(character.InventoryUse, 2070000, 2, 500).Owner = "Me"
	add(character.InventorySetup, 3010000, 1, 1)
	add(character.InventoryEtc, 4000000, 24, 100)
	snowy := add(character.InventoryCash, 5000000, 1, 1)
	snowy.PetID, snowy.Expiration = 30, 1900000000000
	add(character.InventoryCash, 5000001, 2, 1).PetID = 31
	add(character.InventoryCash, 5120000, 3, 7)
	p.PetData[30] = &Pet{ID: 30, ItemID: 5000000, Name: "Snowy", Level: 12, Tameness: 30000, Fullness: 90, Summoned: true, Attribute: 1}
	p.PetData[31] = &Pet{ID: 31, ItemID: 5000001, Name: "Home", Level: 1, Fullness: 100}
	p.addPet(p.PetData[30])
	p.Exclusions = []PetExclusion{{PetID: 30, Items: []int32{2000000, 4000000}}, {PetID: 31, Items: []int32{4000001}}}

	p.Cooldowns = seedCooldowns(testNow)
	p.Keys = map[int32]KeyBinding{2: {4, 10}, 89: {5, 53}, 91: {7, 2000000}, 92: {7, 2000003}}
	p.Quickslots = [8]byte{1, 2, 3, 4, 5, 6, 7, 0x80}
	p.TeleportMaps[0], p.TeleportMaps[1], p.VIPTeleportMaps[0] = 100000000, 102000000, 101000000
	p.Areas = []AreaInfo{{21, "mo1=o"}, {5, "x"}}
	p.Cards = []MonsterCard{{2380000, 2}, {2388001, 5}}
	p.NewYearCards = seedCards()

	first := &Quest{ID: 1021, Status: questStarted, CompletedAt: 1700000000000}
	first.SetProgress(100100, "003")
	first.SetProgress(100101, "010")
	info := &Quest{ID: 7067, CompletedAt: 1700000000000}
	info.SetProgress(0, "info")
	p.Quests = []*Quest{{ID: 1000, Status: questCompleted, CompletedAt: 1700000000000}, first,
		{ID: 3250, Status: questStarted, CompletedAt: 1700000000000}, info, {ID: 2000, CompletedAt: 1700000000000}}

	p.Buddies = []*Buddy{{ID: 210, Name: "Spouse", Group: "Default Group", Channel: -1},
		{ID: 201, Name: "Linked", Group: "A group name of 1", Channel: -1}}
	p.BuddyRequests = []BuddyRequest{{ID: 1, Name: "Admin"}}
	return p
}

// seedCooldowns is what the recording has left of the endless one in the seed.
func seedCooldowns(now time.Time) []Cooldown {
	return []Cooldown{{SkillID: 1121000, Start: now.UnixMilli(), Length: 0x8e85*1000 + 900}}
}

// fakeData is the game data the seed needs, from the real files.
type fakeData struct{}

func (fakeData) Equip(id int32) EquipInfo {
	switch id {
	case 1702099, 1112001, 1112800, 1112801:
		return EquipInfo{Cash: true}
	case 1002357:
		return EquipInfo{ReqLevel: 50}
	case 1402001:
		return EquipInfo{ReqLevel: 10}
	case 1382009:
		return EquipInfo{ReqLevel: 35}
	}
	return EquipInfo{}
}

func (fakeData) Quest(id int16) QuestInfo {
	switch id {
	case 3250:
		return QuestInfo{InfoNumber: 7067}
	case 3900:
		return QuestInfo{TimeLimit: 600}
	}
	return QuestInfo{}
}

func (fakeData) SkillExists(id int32) bool { return id != 9999999 }

// SkillEffect has the skills of the attack tests, as they are at that level in the real data.
func (fakeData) SkillEffect(id, level int32) (SkillEffect, bool) {
	effects := map[int32]SkillEffect{
		1001004: {MPCon: 4, Damage: 165, MobCount: 1, FixDamage: -1, BulletCount: 1},
		1001005: {HPCon: 8, MPCon: 6, Damage: 72, MobCount: 6, FixDamage: -1, BulletCount: 1, Cooldown: 5},
		3001005: {MPCon: 10, Damage: 92, MobCount: 1, FixDamage: -1, BulletCount: 2},
		2001004: {MPCon: 6, Damage: 100, MobCount: 1, FixDamage: -1, BulletCount: 1},
		1100000: {Mastery: 15, FixDamage: -1},
	}
	e, ok := effects[id]
	return e, ok && level > 0
}

func (fakeData) SkillLevels(int32) int32 { return 20 }

func (fakeData) Mob(id int32) (MobInfo, bool) {
	if id == unknownMob {
		return MobInfo{}, false
	}
	return MobInfo{Level: 2, HP: 15, MP: 10, Exp: 9, DeathTime: time.Second, AttackMP: []int32{4}}, true
}

// fakeMaps has two maps with their real spawn points.
type fakeMaps map[int32]map[int32]packet.Point

var testMaps = fakeMaps{
	130020000: {0: {X: 790, Y: -21}, 1: {X: 365, Y: -32}},
	200082200: {0: {X: -251, Y: -1880}, 1: {X: 124, Y: -1189}},
}

func (f fakeMaps) Map(id int32) (MapHandle, error) {
	if f[id] == nil {
		return nil, nil
	}
	return fakeMap{id, f[id]}, nil
}

type fakeMap struct {
	id      int32
	portals map[int32]packet.Point
}

func (m fakeMap) ID() int32 { return m.id }

func (m fakeMap) Portal(id int32) (packet.Point, bool) {
	p, ok := m.portals[id]
	return p, ok
}

func (m fakeMap) GroundBelow(p packet.Point) packet.Point { return packet.Point{X: p.X, Y: 87} }

func (m fakeMap) SavePoint(packet.Point, bool) (mapID, spawnPoint int32) { return m.id, 1 }

// testServer is a running channel 1 of world 0.
type testServer struct {
	*Server
	ch   *world.Channel
	addr string
	stop func() // ends it and waits
}

func startServer(t *testing.T, store Store, maps Maps, data GameData, change func(*Server)) *testServer {
	t.Helper()
	srv := New(DefaultConfig(), store, maps, data, &Handoff{}, discard)
	srv.now = func() time.Time { return testNow }
	if change != nil {
		change(srv)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ch := world.FromConfig(config.Default())[0].Channel(1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ch, ln) }()
	stop := sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	t.Cleanup(stop)
	return &testServer{srv, ch, ln.Addr().String(), stop}
}

// arrive does what the login server does when a character is chosen.
func (ts *testServer) arrive(t *testing.T, account int32) {
	t.Helper()
	if err := ts.store.SetLoginState(context.Background(), account, database.ServerTransition, ts.now()); err != nil {
		t.Fatal(err)
	}
	ts.handoff.Put("127.0.0.1", testHWID)
}

func (ts *testServer) playerCount() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return len(ts.players)
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(answerWait); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("waited too long")
		}
	}
}
