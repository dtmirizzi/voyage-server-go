package channel

import (
	"slices"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The packets, spelled out from tools/PacketCreator.java.

func doorPortal(from, to int32, x, y int) string {
	return "4300" + le32(from) + le32(to) + le16(x) + le16(y)
}

func partyPortal(slot int, town, area int32, x, y int) string {
	return "3e00" + "25" + le8(slot) + le32(town) + le32(area) + le16(x) + le16(y)
}

const portalSound = "ce0007"

func useDoor(owner int32) *packet.Writer { return req(opcodes.Recv_USE_DOOR, owner, int8(0)) }

// doorGame has Evan and Spouse on a real map: Henesys is the town of it.
type doorGame struct {
	*duo
	later *alarms
	open  func(want string)
}

const doorTown, doorField = 100000000, 100010000

func newDoorGame(t *testing.T) *doorGame {
	t.Helper()
	g := &doorGame{later: &alarms{}}
	store := storeOn(doorField, nil)
	ts := startServer(t, store, realMaps(t), fakeData{}, func(srv *Server) { srv.after = g.later.after })
	g.duo = &duo{testServer: ts, store: store}
	g.evan, _ = ts.enter(t, 20, 200)
	waitFor(t, func() bool { return ts.playerCount() == 1 })
	g.spouse, _ = ts.enter(t, 21, 210)
	waitFor(t, func() bool { return ts.playerCount() == 2 })
	g.settle()
	g.open = func(want string) {
		t.Helper()
		g.change(t, 200, func(p *Player) {
			if got := p.session.openDoor(); got != want {
				t.Errorf("openDoor: %q, want %q", got, want)
			}
		})
	}
	return g
}

func (g *doorGame) settle() {
	g.evan.receiveAll(quietPeriod)
	g.spouse.receiveAll(quietPeriod)
}

// stand puts someone on level ground.
func (g *doorGame) stand(t *testing.T, id int32) (at packet.Point) {
	t.Helper()
	g.change(t, id, func(p *Player) {
		for _, fh := range mapData(p.Map).Footholds.All() {
			if fh.Y1 == fh.Y2 && fh.X2-fh.X1 >= 60 && mapData(p.Map).FindFootholdBelow(data.Point{X: fh.X1 + 30, Y: fh.Y1 - 6}) == fh {
				at = packet.Point{X: int32(fh.X1 + 30), Y: int32(fh.Y1)}
				p.Position = at
				p.publishPosition()
				return
			}
		}
		t.Error("the map has no level ground")
	})
	return at
}

func (g *doorGame) townPortal(t *testing.T, n int) packet.Point {
	t.Helper()
	m, err := g.maps.Map(doorTown)
	if err != nil {
		t.Fatal(err)
	}
	p := mapData(m).PortalByID(firstDoorPortal + n)
	if p == nil {
		t.Fatalf("the town has no door portal %d", n)
	}
	return packet.Point{X: int32(p.Pos.X), Y: int32(p.Pos.Y)}
}

func TestDoor(t *testing.T) {
	t.Parallel()
	g := newDoorGame(t)
	at, town := g.stand(t, 200), g.townPortal(t, 0)
	g.open("")
	portal := doorPortal(doorField, doorTown, int(town.X), int(town.Y))
	door := func(opened string) string {
		return pkt(opcodes.Send_SPAWN_DOOR, opened, le32(200), le16(int(at.X)), le16(int(at.Y)))
	}
	expectHexes(t, "who casts it", g.evan, portal, door("00"))
	expectHexes(t, "who sees it", g.spouse, portal, door("00"))

	refused := pkt(opcodes.Send_BLOCKED_MAP, "06")
	g.spouse.send(useDoor(200))
	expectHexes(t, "someone else's door", g.spouse, refused, enabled)
	g.spouse.send(useDoor(5))
	expectHexes(t, "no door", g.spouse, refused, enabled)

	// Alone one arrives at the town's portal.
	through := func(c *testClient, where int32) []string {
		t.Helper()
		c.send(useDoor(200))
		waitFor(t, func() bool { return g.mapOf(t, 200) == where })
		got, _ := c.receiveAll(quietPeriod)
		all := hexes(got)
		if len(all) < 2 || all[0] != portalSound {
			t.Fatalf("through the door: %v", all)
		}
		return all[1:]
	}
	field := func(where int32, portal int, chase string) string {
		return "7d00" + le32(0) + le32(0) + "00" + le32(where) + le8(portal) + le16(1100) + chase
	}
	hasPrefix := func(what, got, want string) {
		t.Helper()
		if len(got) < len(want) || got[:len(want)] != want {
			t.Fatalf("%s\n got %s\nwant %s…", what, got, want)
		}
	}
	all := through(g.evan, doorTown)
	hasPrefix("to town", all[0], field(doorTown, 0x80, "00"))
	if last, want := all[len(all)-1], doorPortal(doorTown, doorField, int(at.X), int(at.Y)); last != want {
		t.Errorf("in town\n got %s\nwant %s", last, want)
	}
	if got := g.where(t, 200).at; got != town {
		t.Errorf("arrived at %v, want %v", got, town)
	}
	g.spouse.receiveAll(quietPeriod)

	// Back one stands at the door itself.
	all = through(g.evan, doorField)
	hasPrefix("back", all[0], field(doorField, 0x80, "01"+le32(at.X)+le32(at.Y)))
	if got := all[len(all)-2:]; got[0] != portal || got[1] != door("01") {
		t.Errorf("back at the door: %v", got)
	}
	if got := g.where(t, 200).at; got != at {
		t.Errorf("came back to %v, want %v", got, at)
	}
	g.spouse.receiveAll(quietPeriod)

	// It can't close before it has opened.
	g.change(t, 200, func(p *Player) { p.session.srv.closeDoor(p) })
	g.evan.expectSilence()
	if n := g.later.ring(doorOpens); n != 1 {
		t.Fatalf("%d doors close later", n)
	}
	gone := pkt(opcodes.Send_REMOVE_DOOR, "00", le32(200))
	expectHexes(t, "its owner", g.evan, gone)
	expectHexes(t, "who saw it", g.spouse, gone)
	g.evan.send(useDoor(200))
	expectHexes(t, "a closed door", g.evan, refused, enabled)

	// In the air there is no ground for it.
	g.change(t, 200, func(p *Player) { p.Position = packet.Point{X: 100000, Y: 0} })
	g.open(doorOnSlope)
}

func TestPartyDoor(t *testing.T) {
	t.Parallel()
	g := newDoorGame(t)
	hub := g.social()
	hub.mu.Lock()
	hub.parties[7] = &socialParty{id: 7, leaderID: 210, members: []*partyMember{{id: 210, channel: 1, online: true}, {id: 200, channel: 1, online: true}}}
	hub.partyByChar[200], hub.partyByChar[210] = 7, 7
	hub.mu.Unlock()

	at, town := g.stand(t, 200), g.townPortal(t, 1)
	x, y := int(town.X), int(town.Y)
	g.open("")
	want := []string{
		partyPortal(1, doorTown, doorField, x, y), doorPortal(doorField, doorTown, x, y),
		pkt(opcodes.Send_SPAWN_DOOR, "00", le32(200), le16(int(at.X)), le16(int(at.Y))),
	}
	// The party is first sent the list with the door on it, Evan being second of it.
	none := le32(noMap) + le32(noMap) + le32(0) + le32(0)
	listed := none + le32(doorTown) + le32(doorField) + le32(town.X) + le32(town.Y) + strings.Repeat(none, 4)
	for who, c := range map[string]*testClient{"who casts it": g.evan, "its party": g.spouse} {
		got := said(c)
		if len(got) == 0 || !strings.HasPrefix(got[0], pkt(opcodes.Send_PARTY_OPERATION, "07", le32(7))) || !strings.HasSuffix(got[0], listed) {
			t.Fatalf("%s: no list with the door in %v", who, got)
		}
		if !slices.Equal(got[1:], want) {
			t.Fatalf("%s\n got %v\nwant %v", who, got[1:], want)
		}
	}

	g.spouse.send(useDoor(200))
	waitFor(t, func() bool { return g.mapOf(t, 210) == doorTown })
	if got := g.where(t, 210).at; got != town {
		t.Errorf("arrived at %v, want %v", got, town)
	}
	g.settle()

	// Another door takes the place of the first.
	g.open("")
	if got, want := said(g.spouse), []string{partyPortal(1, noMap, noMap, 0, 0), doorPortal(noMap, noMap, 0, 0)[:20],
		partyPortal(1, doorTown, doorField, x, y), doorPortal(doorTown, doorField, int(at.X), int(at.Y))}; len(got) == 0 || !slices.Equal(got[1:], want) { // the list again, then the doors
		t.Fatalf("in town\n got %v\nwant %v", got, want)
	}
	g.settle()

	// And it goes with its owner.
	_ = g.evan.conn.Close()
	waitFor(t, func() bool { return g.playerCount() == 1 })
	g.later.ring(doorOpens)
	waitFor(t, func() bool {
		g.mu.Lock()
		defer g.mu.Unlock()
		return len(g.doors) == 0
	})
}
