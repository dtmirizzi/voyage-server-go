package channel

import (
	"encoding/hex"
	"strings"
	"sync"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Only the first one to see a character does not see the equipment that it may not wear.
// That is Java's: ItemInformationProvider.java canWearEquipment(Character, Collection)
// checks once, and then returns everything. It counts over everyone who sees it, whether
// they come or are there, so it is a part of what sessions share.
func TestOnlyTheFirstLookIsChecked(t *testing.T) {
	const cap, capHex = 1002357, "01754b0f00" // needs level 50, see fakeData
	low := func(id int32) func() *Player {
		return func() *Player {
			c := character.New()
			c.ID, c.AccountID, c.Name = id, id, "Low"+string(rune('0'+id%10))
			c.Level, c.HP, c.MaxHP = 10, 50, 50
			c.MapID, c.SpawnPoint = 130020000, 1
			c.Inventory(character.InventoryEquipped).AddItemFromDB(character.NewEquip(cap, -1, 0))
			return NewPlayer(c)
		}
	}
	store := newFakeStore()
	for id := int32(301); id <= 303; id++ {
		store.players[id] = low(id)
	}
	ts := startServer(t, store, testMaps, fakeData{}, nil)
	sees := func(packets [][]byte, id int32) bool {
		t.Helper()
		for _, p := range packetsOf(packets, opcodes.Send_SPAWN_PLAYER) {
			if strings.HasPrefix(p, "a000"+hex.EncodeToString([]byte{byte(id), byte(id >> 8), 0, 0})) {
				return strings.Contains(p, capHex)
			}
		}
		t.Fatalf("%d was not shown", id)
		return false
	}
	first, _ := ts.enter(t, 301, 301)
	second, got2 := ts.enter(t, 302, 302)
	_, got3 := ts.enter(t, 303, 303)
	byFirst, _ := first.receiveAll(quietPeriod)
	bySecond, _ := second.receiveAll(quietPeriod)
	for _, tt := range []struct {
		name     string
		got, cap bool
	}{
		{"301 to 302, who came", sees(got2, 301), false},
		{"302 to 301, who was there", sees(byFirst, 302), false},
		{"303 to 301, the first one there", sees(byFirst, 303), false},
		{"303 to 302, the second one there", sees(bySecond, 303), true},
		{"301 to 303, who came later", sees(got3, 301), true},
		{"302 to 303, who came later", sees(got3, 302), true},
	} {
		if tt.got != tt.cap {
			t.Errorf("%s: shown with the cap: %v, want %v", tt.name, tt.got, tt.cap)
		}
	}
}

// What /find reads of a player belongs together, however often its owner changes it.
func TestLookupIsNotTorn(t *testing.T) {
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, nil)
	ts.enter(t, 20, 200)
	here, there := fakeMap{130020000, nil}, fakeMap{200082200, nil}
	stop := make(chan struct{})
	var changing sync.WaitGroup
	changing.Go(func() {
		for i := int32(0); ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			ts.change(t, 200, func(p *Player) {
				p.Map, p.Position = here, packet.Point{X: 1, Y: 1}
				if i%2 == 0 {
					p.Map, p.Position = there, packet.Point{X: 2, Y: 2}
				}
				p.chat.hidden = i%2 == 0
			})
		}
	})
	lookup := worldPlayerLookup{ts.Server, 0}
	seen := map[int32]int{}
	for seen[1] < 200 || seen[2] < 200 {
		evan := lookup.FindByName("eVAN")
		at, on, hidden := evan.Position(), evan.MapID(), evan.Hidden()
		if at.X != 365 && ( // where it entered
		at.X != at.Y || (at.X == 2) != (on == there.id) || (at.X == 2) != hidden) {
			t.Errorf("at %v on map %d, hidden %v", at, on, hidden)
			break
		}
		seen[at.X]++
	}
	close(stop)
	changing.Wait()
}

// A buddy's channel is changed in the list by the list's owner, and in order.
func TestBuddyChannelReachesTheOwner(t *testing.T) {
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, nil)
	ts.enter(t, 20, 200)
	channelOf := func(id, buddy int32) int {
		t.Helper()
		c, err := ask(t.Context(), ts.member(t, id).session, func(p *Player) int { return p.buddy(buddy).Channel })
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := channelOf(200, 210); c != -1 {
		t.Errorf("offline: channel %d", c)
	}
	for range 3 {
		spouse, _ := ts.enter(t, 21, 210)
		waitFor(t, func() bool { return ts.playerCount() == 2 }) // under load it can lag the packets
		if a, b := channelOf(200, 210), channelOf(210, 200); a != 1 || b != 1 {
			t.Errorf("online: channels %d and %d", a, b)
		}
		_ = spouse.conn.Close()
		waitFor(t, func() bool { return ts.playerCount() == 1 })
		if c := channelOf(200, 210); c != -1 {
			t.Errorf("gone: channel %d", c)
		}
	}
}

// An autosave that waits for an owner that leaves gives up, so that the last save, which
// waits for the autosave, can go on.
func TestAutosaveOfALeavingPlayer(t *testing.T) {
	store := newFakeStore()
	ts := startServer(t, store, testMaps, fakeData{}, nil)

	// one that never answers
	gone := &session{inbox: make(chan func(*Player), 1), leaving: make(chan struct{})}
	saved := make(chan error, 1)
	go func() { saved <- ts.saveNow(t.Context(), &member{session: gone}) }()
	waitFor(t, func() bool { return len(gone.inbox) == 1 })
	close(gone.leaving)
	if err := <-saved; err != nil {
		t.Errorf("autosave: %v", err)
	}
	if n := len(store.saved()); n != 0 {
		t.Errorf("%d saves", n)
	}

	// and one that hangs up while it is asked, which may still answer
	c, _ := ts.enter(t, 20, 200)
	evan := ts.member(t, 200)
	busy, goOn := make(chan struct{}), make(chan struct{})
	evan.session.post(func(*Player) { close(busy); <-goOn })
	<-busy
	go func() { saved <- ts.saveNow(t.Context(), evan) }()
	waitFor(t, func() bool { return len(evan.session.inbox) == 1 })
	_ = c.conn.Close()
	close(goOn)
	if err := <-saved; err != nil {
		t.Errorf("autosave: %v", err)
	}
	waitFor(t, func() bool { return store.state(20) == database.NotLoggedIn })
	if n := len(store.saved()); n < 1 || n > 2 {
		t.Errorf("%d saves", n)
	}
}

// Nobody waits for a player whose inbox is full: it is dropped, as one that does not read
// its packets is.
func TestFullInboxDropsThePlayer(t *testing.T) {
	store := newFakeStore()
	ts := startServer(t, store, testMaps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	m := ts.member(t, 200)
	busy, goOn := make(chan struct{}), make(chan struct{})
	m.session.post(func(*Player) { close(busy); <-goOn })
	<-busy
	n := 0
	for m.session.post(func(*Player) {}) {
		n++
	}
	if n != inboxSize {
		t.Errorf("%d fit, want %d", n, inboxSize)
	}
	ts.enter(t, 21, 210) // has something for the buddy's inbox
	close(goOn)
	if _, closed := evan.receiveAll(answerWait); !closed {
		t.Error("still connected")
	}
	waitFor(t, func() bool { return store.state(20) == database.NotLoggedIn })
}
