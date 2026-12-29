package login

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/database"
)

type fakeAccount struct {
	database.Account
	name      string
	state     database.LoginState
	lastLogin sql.NullTime
	tempBan   time.Time
	banReason int8
	hwid      string
	macs      string
}

// fakeStore is an in-memory Store.
type fakeStore struct {
	mu        sync.Mutex
	accounts  map[int32]*fakeAccount
	nextID    int32
	chars     map[int32][]database.Character // by account
	ipBans    []string
	hwidBans  []string
	macBans   []string
	lookupErr error // what AccountByName fails with
	stateErr  error // what SetLoginState fails with

	deletion  map[int32]database.DeletionChecks // by character; the zero value blocks nothing
	deleteErr error                             // what DeleteCharacter fails with
	deleted   []int32
}

// seededStore holds what testdata/seed.sql leaves in the database.
func seededStore() *fakeStore {
	sp := func(first ...int) []int { return append(first, make([]int, 10-len(first))...) }
	const sha1OfPW = "1a91d62f7ca67399625a4368a6ab5d4a3baa6073"
	hash := "$2a$04$KYdaHdMOyFekF4VLMN2wpu8T1n8t0BtB.Zp1mY0ZwEgikahaORNAa" // "parity-test"
	account := func(id int32, name, password string, tos bool) *fakeAccount {
		return &fakeAccount{name: name, Account: database.Account{
			ID: id, Password: password, CharacterSlots: 3, AcceptedTOS: tos,
		}}
	}
	admin := account(1, "admin", hash, true)
	admin.CharacterSlots = 6
	banned := account(10, "banned", "pw", true)
	banned.Banned, banned.banReason = true, 2
	tempBanned := account(11, "tempban", "pw", true)
	tempBanned.tempBan, tempBanned.banReason = time.Date(2035, 1, 2, 3, 4, 5, 0, time.UTC), 5
	oldSHA1 := account(13, "oldsha1", sha1OfPW, true)
	oldSHA1.Gender = 1
	return &fakeStore{
		nextID: 14,
		accounts: map[int32]*fakeAccount{
			1: admin, 10: banned, 11: tempBanned, 12: account(12, "oldplain", "pw", false), 13: oldSHA1,
		},
		chars: map[int32][]database.Character{1: {
			{
				ID: 1, Name: "Admin", Level: 1, Hair: 30030, Face: 20000, Str: 12, Dex: 5, Int: 4, Luk: 4,
				HP: 50, MaxHP: 50, MP: 5, MaxMP: 5, AP: 500, SP: sp(), Map: 10000, SpawnPoint: 2, GM: 6, FamilyID: -1,
				Rank: 1, JobRank: 1,
				Equips: []database.Equip{{ItemID: 1040002, Position: -5}, {ItemID: 1060002, Position: -6}, {ItemID: 1072001, Position: -7}, {ItemID: 1302000, Position: -11}},
			},
			{
				ID: 50, Name: "Evan", Level: 200, Job: 2211, Exp: 123456, GachaExp: 7, Str: 40, Dex: 41, Int: 42, Luk: 43,
				HP: 31000, MaxHP: 32000, MP: 31001, MaxMP: 32001, AP: 3, SP: []int{1, 0, 300, 0, 0, 0, 0, 0, 0, 2},
				Fame: -5, Map: 100000000, SpawnPoint: 3, SkinColor: 4, Gender: 1, Hair: 31000, Face: 21000, FamilyID: 9,
				Rank: 12, RankMove: -3, JobRank: 4, JobRankMove: 5,
				Equips: []database.Equip{
					{ItemID: 1002357, Position: -101}, {ItemID: 1040002, Position: -5}, {ItemID: 1042003, Position: -105},
					{ItemID: 1302000, Position: -11}, {ItemID: 1702099, Position: -111}, {ItemID: 1042003, Position: -106},
					{ItemID: 1060002, Position: -6},
				},
			},
			{
				ID: 51, Name: "TwelveLetter", Level: 30, Job: 100, Str: 12, Dex: 5, Int: 4, Luk: 4,
				HP: 50, MaxHP: 50, MP: 5, MaxMP: 5, SP: sp(61), Hair: 30000, Face: 20000, FamilyID: -1, Rank: 2, JobRank: 1,
			},
		}},
	}
}

// update changes an account if it exists, like an SQL UPDATE.
func (f *fakeStore) update(id int32, change func(*fakeAccount)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a := f.accounts[id]; a != nil {
		change(a)
	}
	return nil
}

func (f *fakeStore) get(id int32) (fakeAccount, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a := f.accounts[id]; a != nil {
		return *a, true
	}
	return fakeAccount{}, false
}

func (f *fakeStore) byName(name string) *fakeAccount {
	for _, a := range f.accounts {
		if strings.EqualFold(a.name, name) {
			return a
		}
	}
	return nil
}

func (f *fakeStore) AccountByName(_ context.Context, name string) (*database.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lookupErr != nil {
		return nil, f.lookupErr
	}
	a := f.byName(name)
	if a == nil {
		return nil, database.ErrNotFound
	}
	account := a.Account
	return &account, nil
}

func (f *fakeStore) CreateAccount(_ context.Context, name, hash string) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.nextID
	f.nextID++
	f.accounts[id] = &fakeAccount{name: name, Account: database.Account{ID: id, Password: hash, Gender: 10, CharacterSlots: 3}}
	return id, nil
}

func (f *fakeStore) SetPasswordByName(_ context.Context, name, hash string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a := f.byName(name); a != nil {
		a.Password = hash
	}
	return nil
}

func (f *fakeStore) AccountLoginState(_ context.Context, id int32) (database.LoginState, sql.NullTime, error) {
	a, ok := f.get(id)
	if !ok {
		return 0, sql.NullTime{}, database.ErrNotFound
	}
	return a.state, a.lastLogin, nil
}

func (f *fakeStore) SetLoginState(_ context.Context, id int32, state database.LoginState, at time.Time) error {
	if f.stateErr != nil {
		return f.stateErr
	}
	return f.update(id, func(a *fakeAccount) {
		a.state, a.lastLogin = state, sql.NullTime{Time: at, Valid: true}
	})
}

func (f *fakeStore) ClearLoginState(_ context.Context, id int32) error {
	return f.update(id, func(a *fakeAccount) { a.state = database.NotLoggedIn })
}

func (f *fakeStore) SetPIN(_ context.Context, id int32, pin string) error {
	return f.update(id, func(a *fakeAccount) { a.PIN = pin })
}

func (f *fakeStore) SetPIC(_ context.Context, id int32, pic string) error {
	return f.update(id, func(a *fakeAccount) { a.PIC = pic })
}

func (f *fakeStore) SetGender(_ context.Context, id int32, gender int8) error {
	return f.update(id, func(a *fakeAccount) { a.Gender = gender })
}

func (f *fakeStore) SetHWID(_ context.Context, id int32, hwid string) error {
	return f.update(id, func(a *fakeAccount) { a.hwid = hwid })
}

func (f *fakeStore) SetMACs(_ context.Context, id int32, macs string) error {
	return f.update(id, func(a *fakeAccount) { a.macs = macs })
}

func (f *fakeStore) AcceptTOS(_ context.Context, id int32) (already bool, err error) {
	err = f.update(id, func(a *fakeAccount) { already, a.AcceptedTOS = a.AcceptedTOS, true })
	return already, err
}

func (f *fakeStore) TempBan(_ context.Context, id int32) (time.Time, error) {
	a, _ := f.get(id)
	return a.tempBan, nil
}

func (f *fakeStore) BanReason(_ context.Context, id int32) (int8, error) {
	a, _ := f.get(id)
	return a.banReason, nil
}

func (f *fakeStore) IPBanned(_ context.Context, ip string) (bool, error) {
	return slices.ContainsFunc(f.ipBans, func(ban string) bool { return strings.HasPrefix(ip, ban) }), nil
}

func (f *fakeStore) HWIDBanned(_ context.Context, hwid string) (bool, error) {
	return slices.Contains(f.hwidBans, hwid), nil
}

func (f *fakeStore) MACBanned(_ context.Context, macs []string) (bool, error) {
	return slices.ContainsFunc(macs, func(mac string) bool { return slices.Contains(f.macBans, mac) }), nil
}

func (f *fakeStore) CharacterWorlds(_ context.Context, id int32) (map[int32]int8, error) {
	worlds := make(map[int32]int8)
	for _, c := range f.chars[id] {
		worlds[c.ID] = c.World
	}
	return worlds, nil
}

func (f *fakeStore) CharacterSlots(_ context.Context, id int32) (int8, error) {
	a, _ := f.get(id)
	return a.CharacterSlots, nil
}

func (f *fakeStore) Characters(_ context.Context, id int32, world int) ([]database.Character, error) {
	var chars []database.Character
	for _, c := range f.chars[id] {
		if int(c.World) == world {
			chars = append(chars, c)
		}
	}
	return chars, nil
}

func (f *fakeStore) CharacterDeletionChecks(_ context.Context, id int32) (database.DeletionChecks, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c, ok := f.deletion[id]; ok {
		return c, nil
	}
	for _, chars := range f.chars {
		if slices.ContainsFunc(chars, func(c database.Character) bool { return c.ID == id }) {
			return database.DeletionChecks{FamilyID: -1}, nil
		}
	}
	return database.DeletionChecks{}, database.ErrNotFound
}

func (f *fakeStore) DeleteCharacter(_ context.Context, id int32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deleted = append(f.deleted, id)
	for account, chars := range f.chars {
		f.chars[account] = slices.DeleteFunc(chars, func(c database.Character) bool { return c.ID == id })
	}
	return nil
}

func (f *fakeStore) CharNameInUse(_ context.Context, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, cs := range f.chars {
		for _, c := range cs {
			if strings.EqualFold(c.Name, name) {
				return true, nil
			}
		}
	}
	return false, nil
}

func (f *fakeStore) CreateCharacter(_ context.Context, c *character.Character, items []database.StartingItem) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.nextID
	f.nextID++
	fake := database.Character{
		ID: id, Name: c.Name, World: int8(c.World), Gender: int(c.Gender), SkinColor: int(c.Skin),
		Face: int32(c.Face), Hair: int32(c.Hair), Level: int(c.Level), Job: int(c.Job), Str: int(c.Str), Dex: int(c.Dex), Int: int(c.Int), Luk: int(c.Luk),
		HP: int(c.HP), MaxHP: int(c.MaxHP), MP: int(c.MP), MaxMP: int(c.MaxMP), SP: []int{0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, Map: c.MapID,
	}
	for _, it := range items {
		if it.InventoryType == -1 || it.InventoryType == 1 {
			fake.Equips = append(fake.Equips, database.Equip{ItemID: it.ItemID, Position: it.Position})
		}
	}
	f.chars[c.AccountID] = append(f.chars[c.AccountID], fake)
	return id, nil
}
