package channel

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	gamemap "github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

const liveWeddingItems = `{
	"1112803": {"info": {}},
	"4000313": {"info": {}},
	"4031357": {"info": {}},
	"4031358": {"info": {}},
	"4031377": {"info": {}},
	"4031395": {"info": {}},
	"4031407": {"info": {}},
	"5251000": {"info": {"cash": 1}}
}`

// javaScripts copies scripts of the Java server, or skips the test without them.
func javaScripts(t *testing.T, paths ...string) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	files := map[string]string{}
	for _, path := range paths {
		src, err := os.ReadFile(filepath.Join(home, "voyage-monorepo", "apps", "Voyage-Server", "scripts", path))
		if err != nil {
			t.Skip(err)
		}
		files[path] = string(src)
	}
	return writeScripts(t, files)
}

// TestWeddingFromReservationToRings marries Evan and Spouse in the cathedral with the
// scripts of the Java server: the assistant books it, a guest is invited, the priest opens
// it, the guest comes and blesses, and the couple get their rings.
func TestWeddingFromReservationToRings(t *testing.T) {
	t.Parallel()
	dir := javaScripts(t, "event/WeddingCathedral.js", "npc/9201002.js", "npc/9201005.js")
	items := miscGame(t, "testdata", liveWeddingItems)
	logs := new(logged)
	items.scripts = script.NewManager(script.Loader{ScriptsDir: dir}, items.book, logs.logger())
	items.mobs = func() *data.Node {
		n, err := data.Parse([]byte(`{"9400606": {"name": "Cake"}}`), "Mob.img")
		if err != nil {
			t.Error(err)
		}
		return n
	}
	maps := mobMaps{}
	for _, id := range []int32{680000000, 680000100, 680000200, 680000210, 680000400, 680000500} {
		m := newMobMap(id)
		m.m.Portals = []*gamemap.Portal{{ID: 0, Name: "sp"}, {ID: 1, Name: "we00"}}
		maps[id] = m
	}
	store := storeOn(680000000, func(p *Player) {
		if p.Char.ID == 1 {
			return
		}
		p.Char.Level = 50
		for _, kind := range []character.InventoryType{character.InventoryUse, character.InventoryEtc, character.InventoryCash, character.InventoryEquip} {
			inv := p.Char.Inventory(kind)
			inv.SetSlotLimit(48)
			for _, it := range inv.Items() {
				inv.RemoveSlot(it.Position)
			}
		}
		worn := p.Char.Inventory(character.InventoryEquipped)
		for _, it := range worn.Items() {
			if it.Position == -5 || it.Position == -6 || it.ItemID/1000 == 1112 {
				worn.RemoveSlot(it.Position)
			}
		}
		suit, box := int32(1050131), int32(4031357)
		p.Char.Gender, p.Char.PartnerID = 0, 210
		if p.Char.ID == 210 {
			suit, box = 1051150, 4031358
			p.Char.Gender, p.Char.PartnerID = 1, 200
		} else {
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5251000, 1, 1))
		}
		worn.AddItemFromDB(character.NewEquip(suit, -5, 7))
		p.Char.Inventory(character.InventoryEtc).AddItemFromDB(character.NewItem(box, 1, 1))
	})
	auditOf(store).marriages = map[int32][2]int32{5: {200, 210}}
	ts := startServer(t, store, maps, items, func(srv *Server) { srv.log = slog.New(slog.NewTextHandler(logs, nil)) })
	groom, _ := ts.enter(t, 20, 200)
	bride, _ := ts.enter(t, 21, 210)
	guest, _ := ts.enter(t, 1, 1)
	drain := func() {
		for _, c := range []*testClient{groom, bride, guest} {
			c.receiveAll(quietPeriod)
		}
	}
	drain()

	// talk opens a conversation with an NPC and returns what the player then sees.
	talk := func(who int32, c *testClient, npc int32) string {
		onSession(t, ts, who, func(s *session) bool {
			return items.scripts.StartNPC(s.npcTalk().client, npc, -1, "")
		})
		return seen(c)
	}
	answer := func(c *testClient, kind int, selection ...int32) string {
		if len(selection) > 0 {
			c.send(chooseNPC(kind, 1, selection[0]))
		} else {
			c.send(answerNPC(kind, 1))
		}
		return seen(c)
	}
	has := func(who, item int32) int {
		return read(t, ts, who, func(p *Player) int { return count(p, item) })
	}
	expect := func(what, got, want string) {
		t.Helper()
		if !strings.Contains(got, want) {
			t.Fatalf("%s: want %q in %q\n%s", what, want, got, logs.String())
		}
	}

	// the assistant books the cathedral
	expect("greeting", talk(200, groom, 9201005), "arrange the wedding")
	expect("booking", answer(groom, 4, 1), "15 Wedding Tickets")
	drain()
	if has(200, 4031395) != 15 || has(210, 4031395) != 15 || has(200, 5251000) != 0 {
		t.Fatalf("tickets %d %d, wedding coupons %d\n%s", has(200, 4031395), has(210, 4031395), has(200, 5251000), logs.String())
	}
	expect("booked already", talk(200, groom, 9201005), "arrange the wedding")
	expect("its time", answer(groom, 4, 1), "Cathedral - 3 hours, 0 minutes")

	// the groom invites the guest
	slot := read(t, ts, 200, func(p *Player) int {
		return int(p.Char.Inventory(character.InventoryEtc).FindByID(4031395).Position)
	})
	groom.send(req(opcodes.Recv_RING_ACTION, int8(5), "Admin", 5, int8(slot)))
	seen(groom)
	seen(guest)
	if has(1, 4031407) != 1 || has(200, 4031395) != 14 {
		t.Fatalf("invitation: guest has %d, groom has %d left\n%s", has(1, 4031407), has(200, 4031395), logs.String())
	}
	at := read(t, ts, 1, func(p *Player) int {
		return int(p.Char.Inventory(character.InventoryEtc).FindByID(4031407).Position)
	})
	guest.send(req(opcodes.Recv_RING_ACTION, int8(6), int32(at), 4031407))
	card := invitationCard("Gone", "Gone").Bytes()
	if got := raw(guest); !bytes.Contains(got, card) {
		t.Errorf("invitation card: %x", got)
	}

	// too early for the priest
	expect("priest", talk(200, groom, 9201002), "ready to get married")
	expect("too early", answer(groom, 4, 0), "Have patience")

	for range shippedGame.WeddingReservationDelay {
		ts.weddingTick(0)
	}
	drain()
	expect("priest", talk(200, groom, 9201002), "ready to get married")
	expect("opening", answer(groom, 4, 0), "Let us begin the marriage")
	drain()
	for _, who := range []int32{200, 210} {
		if got := read(t, ts, who, func(p *Player) int32 { return p.Map.ID() }); got != 680000200 {
			t.Fatalf("%d is in %d\n%s", who, got, logs.String())
		}
		if has(who, 4000313) != 1 {
			t.Fatalf("%d has no maple leaf\n%s", who, logs.String())
		}
	}

	// the guest comes in
	expect("assistant", talk(1, guest, 9201005), "I am the guest")
	expect("entry", answer(guest, 4, 2), "Enjoy the wedding")
	drain()
	if got := read(t, ts, 1, func(p *Player) int32 { return p.Map.ID() }); got != 680000200 || has(1, 4031407) != 0 {
		t.Fatalf("the guest is in %d with %d invitations\n%s", got, has(1, 4031407), logs.String())
	}

	// the time to gather ends, and the couple head to the altar
	in := onSession(t, ts, 200, (*session).marriageInstance)
	if in == nil {
		t.Fatalf("no wedding instance\n%s", logs.String())
	}
	eventOf := ts.eventsOf(0, 1).events.Manager("WeddingCathedral")
	if eventOf.Instance("Wedding0") != in {
		t.Fatalf("instances %v", eventOf.Instances())
	}
	in.StopTimer()
	in.StartTimer(1)
	drain()
	if o := onSession(t, ts, 200, func(s *session) *int32 { return s.npcTalk().OngoingWedding(true) }); o != nil {
		t.Errorf("the wedding is still open to guests: %d\n%s", *o, logs.String())
	}
	in.SetProperty("guestBlessings", "1")

	// the guest blesses
	expect("assistant", talk(1, guest, 9201005), "join them now")
	answer(guest, 1)
	drain()
	expect("priest", talk(1, guest, 9201002), "bless this couple")
	expect("blessing", answer(guest, 1), "added to their love")
	if _, ok := in.GridStatus(1); !ok {
		t.Error("the blessing did not count")
	}

	// vows
	in.SetProperty("weddingStage", "2")
	expect("vows", talk(200, groom, 9201002), "Husband and Wife")
	answer(groom, 1)
	drain()
	expect("vows", talk(210, bride, 9201002), "Husband and Wife")
	answer(bride, 1)
	drain()
	for _, who := range []int32{200, 210} {
		got := read(t, ts, who, func(p *Player) [2]int32 {
			ring := int32(0)
			if it := p.Char.Inventory(character.InventoryEquip).FindByID(1112803); it != nil {
				ring = it.ItemID
			}
			return [2]int32{p.Char.MarriageItemID, ring}
		})
		if got != [2]int32{1112803, 1112803} || has(who, 4031357) != 0 || has(who, 4031358) != 0 {
			t.Errorf("%d: married with %v\n%s", who, got, logs.String())
		}
	}
}

// raw is everything that a client has got, one packet after another.
func raw(c *testClient) []byte {
	got, _ := c.receiveAll(quietPeriod)
	return bytes.Join(got, nil)
}

// seen is raw as a string, to look for the words of an NPC in.
func seen(c *testClient) string { return string(raw(c)) }
