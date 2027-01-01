package channel

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	cashMap             = 100000000
	payer, payerAccount = 1601, 16001
	mate, mateAccount   = 1602, 16002
)

// cashData is the game data of the tests, with items of its own.
type cashData struct {
	fakeData
	book *questBook
}

func (d cashData) itemBook() *questBook { return d.book }

// cashFake adds to the fake store what only cash items and the cash shop ask of one.
type cashFake struct {
	*fakeStore
	there    []database.Character
	made     []*character.Character
	rings    int32
	canceled []string
	pending  bool
}

func (f *cashFake) Characters(context.Context, int32, int) ([]database.Character, error) {
	return f.there, nil
}

func (f *cashFake) CreateVeteran(_ context.Context, c *character.Character) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.made = append(f.made, c)
	return int32(len(f.made)), nil
}

func (f *cashFake) CancelNameChange(context.Context, int32) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled = append(f.canceled, "name")
	return f.pending, nil
}

func (f *cashFake) CancelWorldTransfer(context.Context, int32) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.canceled = append(f.canceled, "world")
	return f.pending, nil
}

func (f *cashFake) CreateRings(context.Context, int32, int32, string, int32, string) (int32, int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rings += 2
	return f.rings - 1, f.rings, nil
}

type delayed struct {
	in time.Duration
	do func()
}

type cashRig struct {
	t     *testing.T
	ts    *testServer
	store *cashFake
	mem   *memEconomyStore
	clock atomic.Int64 // seconds since testNow

	mu    sync.Mutex
	later []delayed
}

func cashNodes(t *testing.T, src string) *data.Node {
	t.Helper()
	n, err := data.Parse([]byte(src), "x.img")
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func newCashRig(t *testing.T) *cashRig {
	t.Helper()
	items := cashNodes(t, `{
		"5120000": {"info": {"stateChangeItem": 2000000}}, "5120001": {"info": {}},
		"2000000": {"spec": {"hp": 50}},
		"5300000": {"spec": {"hp": 50, "time": 600000, "morph": 1}},
		"5300001": {"spec": {"time": 600000, "ghost": 2}}, "5300002": {"spec": {"time": 600000}},
		"1002869": {"info": {"tuc": 7, "incPDD": 3}}
	}`)
	texts := cashNodes(t, `{"5120000": {"msg": "%s says %s"}, "5120001": {"msg": "%s: %s"}}`)
	looks := cashNodes(t, `{"Info": {
		"CharMale": {"0": {"0": 20000}, "1": {"0": 30000}, "2": {"0": 0, "1": 7}, "3": {"0": 0}},
		"CharFemale": {"0": {"0": 21000}, "1": {"0": 31000}, "2": {"0": 0}, "3": {"0": 0}}}}`)
	book := emptyBook()
	book.item = func(id int32) *data.Node { return items.ChildByPath(strconv.Itoa(int(id))) }
	book.name = func(int32) string { return "Hero" }
	book.text = func(string) *data.Node { return texts }
	book.etc = func(string) *data.Node { return looks }

	r := &cashRig{t: t, store: &cashFake{fakeStore: newFakeStore()}}
	r.ts = startServer(t, r.store, mobMaps{cashMap: newMobMap(cashMap), 910000001: newMobMap(910000001)},
		cashData{book: book}, func(s *Server) {
			s.now = func() time.Time { return testNow.Add(time.Duration(r.clock.Load()) * time.Second) }
			s.after = func(in time.Duration, do func()) *time.Timer {
				switch in {
				case avatarMegaphoneTime, 15 * time.Second, 30 * time.Second, 60 * time.Second, kiteTime:
					r.mu.Lock()
					defer r.mu.Unlock()
					r.later = append(r.later, delayed{in, do})
					return time.NewTimer(time.Hour)
				}
				return time.AfterFunc(in, do)
			}
		})
	r.mem = economyOf(r.ts.Server).store.(*memEconomyStore)
	return r
}

// run does what was to be done after some time.
func (r *cashRig) run(in time.Duration) {
	r.t.Helper()
	r.mu.Lock()
	var due []func()
	r.later = slices.DeleteFunc(r.later, func(d delayed) bool {
		if d.in == in {
			due = append(due, d.do)
		}
		return d.in == in
	})
	r.mu.Unlock()
	if len(due) == 0 {
		r.t.Fatalf("nothing waits for %v", in)
	}
	for _, do := range due {
		do()
	}
}

// join brings a character to the map, with its cash items in slots from 1.
func (r *cashRig) join(id, account int32, name string, mapID int32, change func(*character.Character), items ...int32) (*testClient, *Player) {
	r.t.Helper()
	mk := newEconPlayer(id, account, name, mapID, packet.Point{X: 10, Y: 20})
	c, p := loginEconPlayer(r.t, r.ts, r.store.fakeStore, r.mem, func() *Player {
		p := mk()
		for i, item := range items {
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(item, int16(i+1), 1))
		}
		if change != nil {
			change(p.Char)
		}
		return p
	})
	return c, p
}

// use uses a cash item and returns what the client is told.
func (r *cashRig) use(c *testClient, slot int16, id int32, parts ...any) []string {
	r.t.Helper()
	r.clock.Add(10)
	return sends(c, req(opcodes.Recv_USE_CASH_ITEM, append([]any{slot, id}, parts...)...))
}

func charOf[T any](r *cashRig, id int32, get func(*Player) T) T {
	r.t.Helper()
	return inspectPlayer(r.t, r.ts, id, get)
}

func (r *cashRig) has(id, item int32) bool {
	r.t.Helper()
	return charOf(r, id, func(p *Player) bool { return p.Char.Inventory(character.InventoryCash).FindByID(item) != nil })
}

// tells checks that the client was told something.
func tells(t *testing.T, got []string, want ...*packet.Writer) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(got, wire(w)) {
			t.Errorf("not told %s: %v", wire(w), got)
		}
	}
}

func bytesOf(op opcodes.SendOpcode, parts ...any) *packet.Writer {
	w := packet.NewOpcodeWriter(op)
	for _, p := range parts {
		switch v := p.(type) {
		case int32:
			w.WriteInt(v)
		case int16:
			w.WriteShort(int(v))
		case int8:
			w.WriteByteInt(int(v))
		case byte:
			w.WriteByteInt(int(v))
		case int64:
			w.WriteLong(v)
		case string:
			w.WriteMapleString(v)
		case []byte:
			w.WriteBytes(v)
		}
	}
	return w
}

func TestAPReset(t *testing.T) {
	t.Parallel()
	r := newCashRig(t)
	const reset = 5050000
	c, _ := r.join(payer, payerAccount, "Payer", cashMap, func(c *character.Character) {
		c.Job, c.Level, c.Str, c.Dex, c.Int = character.Warrior, 30, 40, 4, 5
		c.MaxHP, c.HP, c.MaxMP, c.MP, c.HPMPAPUsed = 1000, 1000, 300, 300, 2
	}, reset, reset, reset, reset, reset, reset, reset, reset)
	type state struct{ str, dex, int_, ap, hp, maxHP, maxMP, used int32 }
	now := func() state {
		return charOf(r, payer, func(p *Player) state {
			c := p.Char
			return state{c.Str, c.Dex, c.Int, c.RemainingAP, c.HP, c.MaxHP, c.MaxMP, c.HPMPAPUsed}
		})
	}
	swap := func(slot int16, to, from character.Stat) []string {
		return r.use(c, slot, reset, int32(to), int32(from))
	}
	left := func() int16 {
		return charOf(r, payer, func(p *Player) int16 {
			return int16(len(p.Char.Inventory(character.InventoryCash).Items()))
		})
	}

	tells(t, swap(1, character.StatDex, character.StatDex), chat.ServerNotice(chat.NoticePinkText, "You don't have the minimum DEX required to swap."))
	if left() != 8 {
		t.Fatal("a refused reset used the item")
	}
	swap(1, character.StatDex, character.StatStr)
	if got := now(); got != (state{39, 5, 5, 0, 1000, 1000, 300, 2}) {
		t.Errorf("str to dex: %+v", got)
	}
	// A warrior loses 54 HP, and gets 2 MP with a reset.
	swap(2, character.StatMaxMP, character.StatMaxHP)
	if got := now(); got != (state{39, 5, 5, 0, 946, 946, 302, 2}) {
		t.Errorf("hp to mp: %+v", got)
	}
	// and loses 4 MP, and gets 20 HP
	swap(3, character.StatMaxHP, character.StatMaxMP)
	if got := now(); got != (state{39, 5, 5, 0, 946, 966, 298, 2}) {
		t.Errorf("mp to hp: %+v", got)
	}
	// the smallest MP of a warrior of level 30 is 4*30+55
	if left() != 5 {
		t.Errorf("%d resets left", left())
	}
	charOf(r, payer, func(p *Player) int { p.Char.MaxMP = 178; return 0 })
	tells(t, swap(4, character.StatStr, character.StatMaxMP),
		chat.ServerNotice(chat.NoticePinkText, "You don't have the minimum MP pool required to swap."))
	charOf(r, payer, func(p *Player) int { p.Char.HPMPAPUsed = 0; return 0 })
	tells(t, swap(4, character.StatStr, character.StatMaxHP),
		chat.ServerNotice(chat.NoticePinkText, "You don't have enough HPMP stat points to spend on AP Reset."))
	// Java uses the item up although the point can't be put where it was to go.
	charOf(r, payer, func(p *Player) int { p.Char.Int = maxStat; return 0 })
	tells(t, swap(4, character.StatInt, character.StatStr), chat.ServerNotice(chat.NoticePinkText, "Couldn't execute AP assign operation."))
	if got := now(); got.str != 38 || got.ap != 1 || left() != 4 {
		t.Errorf("an AP with nowhere to go: %+v, %d left", got, left())
	}
	swap(5, character.StatStr, character.Stat(0x999999))
	if left() != 4 {
		t.Error("an unknown stat used the item")
	}
}

// Java's getMinHp and getMinMp, takeHp and takeMp, and what a reset gives.
func TestAPResetTables(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		job    character.Job
		hp, mp int32 // the smallest pools at level 10
	}{
		{character.Beginner, 158, 95}, {character.Warrior, 358, 95}, {character.Page, 358, 195}, {character.Fighter, 658, 95},
		{character.Magician, 154, 219}, {character.FPWizard, 154, 669}, {character.Bowman, 258, 125}, {character.Thief, 258, 125},
		{character.Hunter, 558, 275}, {character.Assassin, 558, 275}, {character.Pirate, 258, 125}, {character.Brawler, 558, 275},
		{character.GM, 0, 0},
	} {
		if hp, mp := minHP(c.job, 10), minMP(c.job, 10); hp != c.hp || mp != c.mp {
			t.Errorf("%v: %d HP and %d MP, want %d and %d", c.job, hp, mp, c.hp, c.mp)
		}
	}
	for job, want := range map[character.Job][4]int32{
		character.Aran1: {20, 2, 54, 4}, character.BlazeWizard1: {6, 18, 10, 31}, character.NightWalker1: {16, 10, 20, 12},
		character.WindArcher1: {16, 10, 20, 12}, character.ThunderBreaker1: {18, 14, 42, 16}, character.Beginner: {8, 6, 12, 8},
	} {
		if got := [4]int32{resetHP(job), resetMP(job), takeHP(job), takeMP(job)}; got != want {
			t.Errorf("%v: %v, want %v", job, got, want)
		}
	}
}

func TestSPReset(t *testing.T) {
	t.Parallel()
	r := newCashRig(t)
	const reset, slash, strike = 5050001, 1001004, 1001005
	c, _ := r.join(payer, payerAccount, "Payer", cashMap, func(c *character.Character) {
		c.Job = character.Warrior
		c.Skills.Change(slash, character.Skill{Level: 1, Expiration: -1})
		c.Macros[0] = &character.SkillMacro{Name: "m", Skill1: slash, Skill2: strike}
	}, reset, reset, reset)
	level := func(id int32) int8 {
		return charOf(r, payer, func(p *Player) int8 { s, _ := p.Char.Skills.Get(id); return s.Level })
	}
	got := r.use(c, 1, reset, int32(strike), int32(slash))
	want := macros([character.MaxSkillMacros]*character.SkillMacro{{Name: "m", Skill2: strike}})
	tells(t, got, updateSkill(slash, character.Skill{Expiration: -1}), updateSkill(strike, character.Skill{Level: 1, Expiration: -1}), want)
	if level(slash) != 0 || level(strike) != 1 || r.has(payer, reset) == false {
		t.Errorf("levels %d %d", level(slash), level(strike))
	}
	// nothing to move: Java uses the item up anyway
	r.use(c, 2, reset, int32(strike), int32(slash))
	if level(strike) != 1 || charOf(r, payer, func(p *Player) int { return len(p.Char.Inventory(character.InventoryCash).Items()) }) != 1 {
		t.Error("an SP reset that moves nothing")
	}
	// a hidden skill of an Aran is refused, and keeps the item
	r.use(c, 3, reset, hiddenAranSkills[0], int32(slash))
	if !r.has(payer, reset) {
		t.Error("a hidden skill used the item")
	}
}

func TestMapleTV(t *testing.T) {
	t.Parallel()
	r := newCashRig(t)
	const star, heart, megassenger = 5075000, 5075002, 5075004
	c, _ := r.join(payer, payerAccount, "Payer", cashMap, nil, star, heart, megassenger)
	o, _ := r.join(mate, mateAccount, "Mate", cashMap, nil)
	mine := charOf(r, payer, charLookBytes)
	theirs := charOf(r, mate, charLookBytes)
	lines := []any{"one", "two", "three", "four", "a fifth line that is long"}
	said(o)

	// 5075000 is the plain kind: a byte, whom it is with, the lines and a number.
	r.use(c, 1, star, append(append([]any{int8(0), "Mate"}, lines...), int32(0))...)
	tv := bytesOf(opcodes.Send_SEND_TV, int8(3), int8(0), mine, "Payer", "Mate",
		"one", "two", "three", "four", "a fifth line th", int32(1337), theirs)
	tells(t, said(o), bytesOf(opcodes.Send_ENABLE_TV, int32(0), int8(0)), tv)
	if r.has(payer, star) {
		t.Error("the TV was not used up")
	}
	tells(t, r.use(c, 2, heart, append(append([]any{""}, lines...), int32(0))...),
		chat.ServerNotice(chat.NoticePopup, "MapleTV is already in use."))
	if !r.has(payer, heart) {
		t.Error("a busy TV took the item")
	}
	r.run(15 * time.Second)
	tells(t, said(o), bytesOf(opcodes.Send_REMOVE_TV))
	// the megassenger of kind 4 also shouts, with the ear, and names nobody
	r.use(c, 3, megassenger, append(append([]any{int8(1)}, lines...), int32(0))...)
	tells(t, said(o),
		bytesOf(opcodes.Send_SEND_TV, int8(1), int8(1), mine, "Payer", int16(0), "one", "two", "three", "four", "a fifth line th", int32(1337)),
		chat.ServerMessage(chat.NoticeSuperMega, 1, "Payer :  one two three four a fifth line that is long", false, true, 0))
	r.run(30 * time.Second)
}

func TestAvatarMegaphone(t *testing.T) {
	t.Parallel()
	r := newCashRig(t)
	const tiger = 5390001
	c, _ := r.join(payer, payerAccount, "Payer", cashMap, func(c *character.Character) {
		c.Inventory(character.InventoryEquipped).AddItemFromDB(character.NewEquip(1142000, slotMedal, 0))
	}, tiger)
	o, _ := r.join(mate, mateAccount, "Mate", 910000001, nil)
	look := slices.Clone(charOf(r, payer, charLookBytes))
	look[6] = 0
	said(o)
	r.use(c, 1, tiger, "a", "b", "c", "d", int8(1))
	tells(t, said(o), bytesOf(opcodes.Send_SET_AVATAR_MEGAPHONE, int32(tiger), "<Hero> Payer", "a", "b", "c", "d", int32(0), int8(1), look))
	if r.has(payer, tiger) {
		t.Error("not used up")
	}
	r.run(avatarMegaphoneTime)
	tells(t, said(o), bytesOf(opcodes.Send_CLEAR_AVATAR_MEGAPHONE, int8(1)))
}

func TestKites(t *testing.T) {
	t.Parallel()
	r := newCashRig(t)
	const banner = 5080000
	c, _ := r.join(payer, payerAccount, "Payer", cashMap, nil, banner)
	got := r.use(c, 1, banner, "hi")
	oid := charOf(r, payer, func(p *Player) int32 {
		p.session.srv.mu.Lock()
		defer p.session.srv.mu.Unlock()
		return p.session.srv.fields[p.field()].kites[0].oid
	})
	x, fh := charOf(r, payer, func(p *Player) int16 { return int16(p.Position.X) }), charOf(r, payer, func(p *Player) int16 { return p.Foothold })
	spawn := bytesOf(opcodes.Send_SPAWN_KITE, oid, int32(banner), "hi", "Payer", x, fh)
	tells(t, got, spawn)
	// who comes later sees it too
	r.run(kiteTime)
	tells(t, said(c), bytesOf(opcodes.Send_REMOVE_KITE, int8(0), oid))

	fm, _ := r.join(1604, 16004, "Trader", 910000001, nil, banner)
	tells(t, r.use(fm, 1, banner, "no"), bytesOf(opcodes.Send_CANNOT_SPAWN_KITE))
	if !r.has(1604, banner) {
		t.Error("the Free Market took the kite")
	}
}

func TestKiteSeenOnArrival(t *testing.T) {
	t.Parallel()
	r := newCashRig(t)
	const banner = 5080000
	c, _ := r.join(payer, payerAccount, "Payer", cashMap, nil, banner)
	got := r.use(c, 1, banner, "hi")
	mk := newEconPlayer(mate, mateAccount, "Mate", cashMap, packet.Point{})
	r.store.players[mate] = mk
	r.ts.arrive(t, mateAccount)
	late := dial(t, r.ts.addr)
	late.send(loggedInRequest(mate))
	arrived := said(late)
	i := slices.IndexFunc(got, func(p string) bool {
		return slices.Contains(arrived, p) && strings.HasPrefix(p, wire(packet.NewOpcodeWriter(opcodes.Send_SPAWN_KITE)))
	})
	if i < 0 {
		t.Errorf("the kite %v is not among %v", got, arrived)
	}
}

func TestWeather(t *testing.T) {
	t.Parallel()
	r := newCashRig(t)
	const snow, plain, unknown = 5120000, 5120001, 5120009
	c, _ := r.join(payer, payerAccount, "Payer", cashMap, func(c *character.Character) { c.HP = 100 }, snow, plain, unknown)
	r.join(mate, mateAccount, "Mate", cashMap, func(c *character.Character) { c.HP = 100 })
	got := r.use(c, 1, snow, "hello")
	tells(t, got, bytesOf(opcodes.Send_BLOW_WEATHER, int8(0), int32(snow), "Payer says hello"))
	hp := func(p *Player) int32 { return p.Char.HP }
	waitFor(t, func() bool { return charOf(r, payer, hp) == 150 && charOf(r, mate, hp) == 150 })
	// while one is on, another is used up and shows nothing
	got = r.use(c, 2, plain, "again")
	if slices.Contains(got, wire(bytesOf(opcodes.Send_BLOW_WEATHER, int8(0), int32(plain), "Payer: again"))) || r.has(payer, plain) {
		t.Error("a second weather", got)
	}
	r.run(30 * time.Second)
	tells(t, said(c), bytesOf(opcodes.Send_BLOW_WEATHER, int8(0), int32(0)))
	r.use(c, 3, unknown, "x")
	if !r.has(payer, unknown) {
		t.Error("weather without a message used up")
	}
}

func TestSmallCashItems(t *testing.T) {
	t.Parallel()
	r := newCashRig(t)
	const note, quick, names, worlds, extend, heart, morph = 5090000, 5330000, 5400000, 5401000, 5500000, 5073000, 5300000
	c, _ := r.join(payer, payerAccount, "Payer", cashMap, nil, note, quick, names, worlds, extend, heart, morph)

	tells(t, r.use(c, 1, note, "Friend", "see you"), bytesOf(opcodes.Send_MEMO_RESULT, int8(4)))
	r.store.mu.Lock()
	sent := r.store.notes["Friend"]
	r.store.mu.Unlock()
	if len(sent) != 1 || sent[0].From != "Payer" || sent[0].Message != "see you" || sent[0].Fame != 0 || r.has(payer, note) {
		t.Errorf("the note: %+v", sent)
	}
	tells(t, r.use(c, 2, quick), bytesOf(opcodes.Send_PARCEL, int8(0x1A)))
	if !r.has(payer, quick) {
		t.Error("the ticket goes with a parcel, not before")
	}
	r.store.pending = true
	tells(t, r.use(c, 3, names, int8(0), int32(0)), bytesOf(opcodes.Send_CANCEL_NAME_CHANGE_RESULT, int8(0)))
	r.store.pending = false
	tells(t, r.use(c, 4, worlds, int8(0), int32(0)), bytesOf(opcodes.Send_CANCEL_TRANSFER_WORLD_RESULT, int8(2), int8(0)))
	if r.has(payer, names) || r.has(payer, worlds) || !slices.Equal(r.store.canceled, []string{"name", "world"}) {
		t.Error("canceling", r.store.canceled)
	}
	r.use(c, 5, extend)
	if !r.has(payer, extend) {
		t.Error("Java keeps an expiration item")
	}
	r.use(c, 6, heart, "love")
	if r.has(payer, heart) {
		t.Error("Java uses up a heart megaphone")
	}
	r.use(c, 7, morph)
	got := charOf(r, payer, func(p *Player) int32 {
		v, _ := p.buffValue(buffMorph)
		return v
	})
	if r.has(payer, morph) || got != 1 {
		t.Error("a morph card gave", got)
	}
}

func TestMapleLife(t *testing.T) {
	t.Parallel()
	r := newCashRig(t)
	const cardA, cardB = 5431000, 5432000
	c, _ := r.join(payer, payerAccount, "Payer", cashMap, nil, cardA, cardA, cardB, cardA)
	r.mem.mu.Lock()
	r.mem.accounts[payerAccount] = &accountEconomyInfo{CharSlots: 3}
	r.mem.mu.Unlock()
	// name, face, hair, hair color, skin, gender, job, improved SP
	make := func(slot int16, card int32, name string, hair, color, gender, job, improve int32) []string {
		face := int32(20000 + 1000*gender)
		return r.use(c, slot, card, name, face, hair, color, int32(0), gender, job, improve)
	}
	taken := bytesOf(opcodes.Send_MAPLELIFE_RESULT, int32(2), int32(3), int8(0))
	failed := func(code int32) *packet.Writer { return mapleLifeError(code) }

	tells(t, make(1, cardA, "x", 30000, 0, 0, 0, 0), taken)
	tells(t, make(1, cardA, "Newbie", 30010, 0, 0, 0, 0), failed(2))
	r.store.there = []database.Character{{}, {}, {}}
	tells(t, make(1, cardA, "Newbie", 30000, 0, 0, 0, 0), failed(3))
	r.store.there = nil
	if !r.has(payer, cardA) || len(r.store.made) != 0 {
		t.Fatal("a failure used the card")
	}
	got := make(1, cardA, "Newbie", 30000, 7, 0, 0, 10)
	tells(t, got, mapleLifeError(0), chat.Hint("#bSuccess#k on creation of the new character through the Maple Life card.", 500, 10))
	// Java sends the new character's entry to who made it, in no family and with no ranks
	entry := le16(int(opcodes.Send_ADD_NEW_CHAR_ENTRY)) + "00" + le32(1)
	if !slices.ContainsFunc(got, func(h string) bool {
		return strings.HasPrefix(h, entry) && strings.HasSuffix(h, "00"+"01"+strings.Repeat(le32(0), 4))
	}) {
		t.Errorf("no entry of the new character: %v", got)
	}
	w := r.store.made[0]
	if w.Job != character.Warrior || w.Level != 30 || w.MapID != 102000000 || w.Str != 35 || w.Dex != 5 || w.Int != 4 ||
		w.RemainingAP != 123 || w.RemainingSP[0] != 46 || w.MaxHP != 1565 || w.HP != 1565 || w.MaxMP != 208 || w.Meso != 100000 || w.Hair != 30007 {
		t.Errorf("the warrior: %+v", w)
	}
	for id, level := range map[int32]int8{1000000: 5, 1000001: 10} {
		if s, _ := w.Skills.Get(id); s.Level != level || s.MasterLevel != 20 {
			t.Errorf("skill %d: %+v", id, s)
		}
	}
	items := func(c *character.Character, kind character.InventoryType) (ids []int32) {
		for _, it := range c.Inventory(kind).Items() {
			ids = append(ids, it.ItemID)
		}
		slices.Sort(ids)
		return ids
	}
	if got := items(w, character.InventoryEquipped); !slices.Equal(got, []int32{1040021, 1060016, 1072039, 1302008}) {
		t.Errorf("worn: %v", got)
	}
	if got := items(w, character.InventoryEquip); !slices.Equal(got, []int32{1312005, 1422001, 1442001}) {
		t.Errorf("bag: %v", got)
	}
	if got := items(w, character.InventoryUse); !slices.Equal(got, []int32{2000002, 2000003}) {
		t.Errorf("potions: %v", got)
	}
	// a female magician, and a pirate for any other number
	make(2, cardA, "Wizard", 31000, 0, 1, 1, 2)
	m := r.store.made[1]
	if m.Int != 20 || m.Str != 12 || m.MaxMP != 809 || m.RemainingSP[0] != 60 || len(items(m, character.InventoryEquipped)) != 4 {
		t.Errorf("the magician: %+v", m)
	}
	make(3, cardB, "Sailor", 30000, 0, 0, 9, 0)
	p := r.store.made[2]
	if p.Job != character.Pirate || p.MapID != 120000000 || p.Dex != 20 || p.MaxHP != 846 || p.RemainingSP[0] != 61 {
		t.Errorf("the pirate: %+v", p)
	}
	r.mem.mu.Lock()
	slots := r.mem.accounts[payerAccount].CharSlots
	r.mem.accounts[payerAccount].CharSlots = maxCharacterSlots
	r.mem.mu.Unlock()
	if slots != 4 {
		t.Errorf("card B brought %d slots", slots)
	}
	charOf(r, payer, func(p *Player) int {
		p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(cardB, 9, 1))
		return 0
	})
	tells(t, make(9, cardB, "Fifth", 30000, 0, 0, 2, 0),
		chat.ServerNotice(chat.NoticePopup, "You have already used up all 12 extra character slots."))
	make(4, cardA, "Broken", 30000, 0, 0, 0, 11) // Java fails on an SP that is not on its list
	if !r.has(payer, cardA) || len(r.store.made) != 3 {
		t.Error("a broken request made a character")
	}
}

// ---- cash shop ----

// shopAt has two characters, the first of them in the cash shop with 10000 of each cash.
func shopAt(t *testing.T) (*cashRig, *testClient, *testClient) {
	t.Helper()
	r := newCashRig(t)
	o, _ := r.join(mate, mateAccount, "Mate", cashMap, nil)
	c, _ := r.join(payer, payerAccount, "Payer", cashMap, func(c *character.Character) { c.Level = 30 })
	r.mem.mu.Lock()
	r.mem.accounts[payerAccount] = &accountEconomyInfo{Name: "payer", Birthday: "1998-03-15", NXCredit: 10000, MaplePoint: 10000, NXPrepaid: 10000, CharSlots: 3}
	r.mem.charsByName["friend"] = memCharRec{charID: 9001, accountID: 90001, name: "Friend"}
	r.mem.mu.Unlock()
	cat := economyOf(r.ts.Server).getCatalog(r.ts.Server)
	for _, e := range []cashCatalogEntry{
		{SN: 1, ItemID: 9110000, Price: 100, OnSale: true},
		{SN: 2, ItemID: 1112001, Count: 1, Price: 300, OnSale: true},
		{SN: 3, ItemID: 9100000, Price: 500, OnSale: true},
		{SN: 4, ItemID: 2000000, Count: 1, Price: 20000, OnSale: true},
		{SN: nameChangeSN, ItemID: itemNameChange, Price: 700, OnSale: true},
		{SN: 7, ItemID: 2000000, Count: 1, Price: 100, OnSale: true},
		{SN: 8, ItemID: 9100001, Price: 500, OnSale: true},
	} {
		cat.items[e.SN] = e
	}
	cat.packages[9100000] = []int32{7, 7}
	cat.packages[9100001] = []int32{77}
	sends(c, request(opcodes.Recv_ENTER_CASHSHOP))
	said(o)
	return r, c, o
}

const bday = int32(19980315)

func shopDo(c *testClient, op byte, parts ...any) []string {
	return sends(c, req(opcodes.Recv_CASHSHOP_OPERATION, append([]any{int8(op)}, parts...)...))
}

func (r *cashRig) lockerOf(account int32) []*character.Item {
	r.mem.mu.Lock()
	defer r.mem.mu.Unlock()
	return slices.Clone(r.mem.lockers[lockerKey(character.StoreCashExplorer, account)])
}

func TestCashShopSlots(t *testing.T) {
	t.Parallel()
	r, c, _ := shopAt(t)
	got := shopDo(c, csOpStorageSlots, int8(0), int32(cashNXCredit), int8(0))
	tells(t, got, bytesOf(opcodes.Send_CASHSHOP_OPERATION, int8(0x62), int16(8)), showCashPacket(6000, 10000, 10000))
	got = shopDo(c, csOpStorageSlots, int8(0), int32(cashMaplePoint), int8(1), int32(1))
	tells(t, got, bytesOf(opcodes.Send_CASHSHOP_OPERATION, int8(0x62), int16(16)), showCashPacket(6000, 9900, 10000))
	tells(t, shopDo(c, csOpStorageSlots, int8(0), int32(9), int8(0)), showCashPacket(6000, 9900, 10000))
	tells(t, shopDo(c, csOpStorageSlots, int8(0), int32(cashNXCredit), int8(1), int32(4)), showCashPacket(6000, 9900, 10000))
	got = shopDo(c, csOpCharacterSlot, int8(0), int32(cashNXPrepaid), int32(1))
	tells(t, got, bytesOf(opcodes.Send_CASHSHOP_OPERATION, int8(0x64), int16(4)), showCashPacket(6000, 9900, 9900))
	tells(t, shopDo(c, csOpCharacterSlot, int8(0), int32(cashNXPrepaid), int32(4)), showCashPacket(6000, 9900, 9900))
	r.mem.mu.Lock()
	r.mem.accounts[payerAccount].CharSlots = maxCharacterSlots
	r.mem.mu.Unlock()
	tells(t, shopDo(c, csOpCharacterSlot, int8(0), int32(cashNXPrepaid), int32(1)),
		chat.ServerNotice(chat.NoticePopup, "You have already used up all 12 extra character slots."), showCashPacket(6000, 9900, 9900))
	tells(t, shopDo(c, csOpEquipSlot), showCashShopMessagePacket(0))
}

func TestCashShopDelete(t *testing.T) {
	t.Parallel()
	r, c, _ := shopAt(t)
	shopDo(c, csOpBuy, int8(0), int32(cashNXCredit), int32(7))
	id := int64(r.lockerOf(payerAccount)[0].CashID())
	tells(t, shopDo(c, csOpDeleteItem, int32(1), id), showCashShopMessagePacket(0xC4))
	tells(t, shopDo(c, csOpDeleteItem, bday, id+1), showCashShopMessagePacket(0))
	tells(t, shopDo(c, csOpDeleteItem, bday, id), bytesOf(opcodes.Send_CASHSHOP_OPERATION, int8(0x6C), id))
	if len(r.lockerOf(payerAccount)) != 0 {
		t.Error("still there")
	}
}

func TestCashShopCrushRing(t *testing.T) {
	t.Parallel()
	r, c, o := shopAt(t)
	buy := func(birthday, sn int32, to string) []string {
		return shopDo(c, csOpCrushRing, birthday, int32(cashNXCredit), sn, to, "love")
	}
	same := showCashPacket(10000, 10000, 10000)
	tells(t, buy(1, 2, "Mate"), showCashShopMessagePacket(0xC4), same)
	tells(t, buy(bday, 4, "Mate"), showCashShopMessagePacket(0xA5), same)
	tells(t, buy(bday, 2, "Nobody"), chat.ServerNotice(chat.NoticePopup,
		"The partner you specified cannot be found.\r\nPlease make sure your partner is online and in the same channel."), same)
	tells(t, buy(bday, 7, "Mate"), same)
	got := buy(bday, 2, "Mate")
	mine, theirs := r.lockerOf(payerAccount), r.lockerOf(mateAccount)
	if len(mine) != 1 || len(theirs) != 1 || mine[0].Equip.RingID != 1 || theirs[0].Equip.RingID != 2 || theirs[0].GiftFrom != "Payer" {
		t.Fatalf("rings: %v %v", mine, theirs)
	}
	bought := bytesOf(opcodes.Send_CASHSHOP_OPERATION, byte(0x87))
	addCashItemInformation(bought, mine[0], payerAccount, nil)
	bought.WriteMapleString("Mate")
	bought.WriteInt(1112001)
	bought.WriteShort(1)
	tells(t, got, bought, showCashPacket(9700, 10000, 10000))
	rings := charOf(r, payer, func(p *Player) []Ring { return slices.Clone(p.CrushRings) })
	if !slices.Equal(rings, []Ring{{ID: 1, PartnerRingID: 2, PartnerID: mate, ItemID: 1112001, PartnerName: "Mate"}}) {
		t.Errorf("crush rings: %+v", rings)
	}
	r.mem.mu.Lock()
	gifts := r.mem.gifts[mate]
	r.mem.mu.Unlock()
	if len(gifts) != 1 || gifts[0].RingID != 2 || gifts[0].SN != 2 || gifts[0].Message != "love" {
		t.Errorf("gifts: %+v", gifts)
	}
	r.store.mu.Lock()
	note := r.store.notes["Mate"]
	r.store.mu.Unlock()
	if len(note) != 1 || note[0].Fame != 1 {
		t.Errorf("note: %+v", note)
	}
	tells(t, said(o), showNotes(note))
}

func TestCashShopPackageGift(t *testing.T) {
	t.Parallel()
	r, c, _ := shopAt(t)
	give := func(birthday, sn int32, to string) []string {
		return shopDo(c, csOpPackageGift, birthday, sn, to, "take it")
	}
	no := func(why byte) *packet.Writer { return bytesOf(opcodes.Send_CASHSHOP_OPERATION, byte(0x8C), why) }
	tells(t, give(bday, 2, "Friend"), no(0))
	tells(t, give(bday, 99, "Friend"), no(0))
	tells(t, give(bday, 8, "Friend"), no(0)) // Java fails on a part that the catalog lacks
	tells(t, give(1, 3, "Friend"), no(0xC4))
	tells(t, give(bday, 3, "Nobody"), no(0xA9))
	tells(t, give(bday, 3, "Payer"), no(0xA8))
	got := give(bday, 3, "Friend")
	tells(t, got, bytesOf(opcodes.Send_CASHSHOP_OPERATION, byte(0x8B), "Friend", int32(9100000), int16(0), int16(0), int32(500)),
		showCashPacket(10000, 10000, 9500))
	parts := r.lockerOf(90001)
	if len(parts) != 2 || parts[0].ItemID != 2000000 || parts[1].GiftFrom != "Payer" {
		t.Errorf("parts: %v", parts)
	}
	r.store.mu.Lock()
	note := r.store.notes["Friend"]
	r.store.mu.Unlock()
	if len(note) != 1 || note[0].Message != "Payer has sent you a gift! Go check out the Cash Shop." {
		t.Errorf("note: %+v", note)
	}
	r.mem.mu.Lock()
	r.mem.accounts[payerAccount].NXPrepaid = 1
	r.mem.mu.Unlock()
	tells(t, give(bday, 3, "Friend"), no(0xA5))
}

func TestCashShopNameChange(t *testing.T) {
	t.Parallel()
	r, c, _ := shopAt(t)
	change := func(sn int32, name string) []string { return shopDo(c, csOpNameChange, sn, "Payer", name) }
	no := showCashShopMessagePacket(0)
	tells(t, change(99, "Renamed"), no)
	tells(t, change(7, "Renamed"), showCashPacket(10000, 10000, 10000))
	tells(t, change(nameChangeSN, "x"), no, showCashPacket(10000, 10000, 10000))
	got := change(nameChangeSN, "Renamed")
	items := r.lockerOf(payerAccount)
	if len(items) != 1 || items[0].ItemID != itemNameChange {
		t.Fatal("no item", items, got)
	}
	done := bytesOf(opcodes.Send_CASHSHOP_OPERATION, byte(0x9E))
	addCashItemInformation(done, items[0], payerAccount, nil)
	tells(t, got, done, showCashPacket(10000, 10000, 9300))
}

// The real data has what Maple Life, weather and the veterans' items need.
func TestCashRealData(t *testing.T) {
	t.Parallel()
	book, err := openQuestBook(assetsDir(t), discard)
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{data: cashData{book: book}}
	root := book.etc("MakeCharInfo.img")
	if root == nil {
		t.Fatal("no MakeCharInfo")
	}
	first := func(info, list string) int32 {
		return int32(data.GetIntConvert(root.ChildByPath("Info/" + info + "/" + list).Children()[0], -1))
	}
	for gender, info := range []string{"CharMale", "CharFemale"} {
		face, hair, color, skin := first(info, "0"), first(info, "1"), first(info, "2"), first(info, "3")
		if !srv.validLooks(int32(gender), face, hair+color, skin) {
			t.Errorf("%s: the first looks are refused", info)
		}
		if srv.validLooks(int32(gender), 1, hair, skin) {
			t.Errorf("%s: any face is taken", info)
		}
	}
	for _, v := range veterans {
		if info := book.itemInfo(v.weapon); !info.known {
			t.Errorf("%v: no weapon %d", v.job, v.weapon)
		}
	}
	msg := book.text("Cash.img").ChildByPath("5120000")
	if msg == nil || !strings.Contains(data.GetStringPathDefault("msg", msg, ""), "%s") {
		t.Error("no message of the snow")
	}
	if srv.newStartingEquip(veterans[0].weapon).Equip.WAtk == 0 {
		t.Error("a sword without attack")
	}
}

// UseCashItemHandler.java takes a 530 card whatever its effect did; StatEffect.java gives a
// ghost the ghost morph.
func TestGhostAndEmptyCashCards(t *testing.T) {
	t.Parallel()
	r := newCashRig(t)
	const ghost, empty = 5300001, 5300002
	c, _ := r.join(payer, payerAccount, "Payer", cashMap, nil, ghost, empty)
	r.use(c, 1, ghost)
	got := charOf(r, payer, func(p *Player) int32 {
		v, _ := p.buffValue(buffGhostMorph)
		return v
	})
	if r.has(payer, ghost) || got != 2 {
		t.Error("the ghost card gave", got)
	}
	r.use(c, 2, empty)
	if r.has(payer, empty) {
		t.Error("a card without an effect is kept")
	}
}
