package channel

import (
	"bytes"
	"encoding/hex"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
)

// moveRequest is MOVE_PLAYER as the web client writes it (apps/Voyage-Client/src/net/
// channel/field.js): a key, a crc, the start of the path and the path, here in hex.
func moveRequest(t *testing.T, x, y int32, path string) *packet.Writer {
	t.Helper()
	b, err := hex.DecodeString(path)
	if err != nil {
		t.Fatal(err)
	}
	w := request(opcodes.Recv_MOVE_PLAYER)
	w.WriteZeroBytes(5)
	w.WritePos(packet.Point{X: x, Y: y})
	w.WriteBytes(b)
	return w
}

// where is what the server has of a player's place.
type where struct {
	at       packet.Point
	stance   int8
	foothold int16
}

func (ts *testServer) where(t *testing.T, id int32) where {
	t.Helper()
	ts.mu.Lock()
	defer ts.mu.Unlock()
	p := ts.player(0, id)
	if p == nil {
		t.Fatalf("player %d is not there", id)
	}
	v := p.now.Load()
	return where{v.position, v.stance, v.foothold}
}

const (
	// what the web client's writeMovement gives for a walk to -300, 275 on foothold 42
	// facing left, a jump, a drop through a platform, and the same walk again
	walkPath = "04" + "00d4fe130183ff00002a0003fe01" + "01f9ffd5fd061e00" + "0f010002000300fcff00006300073c00" + "00d4fe130183ff00002a0003fe01"
	jumpPath = "01" + "01f9ffd5fd061e00"
	// what the move of -300, 275 (d4fe 1301) looks like to others, up to the path
	evanMoves = "b900" + "c8000000" + "d4fe1301"
)

func TestMovePlayer(t *testing.T) {
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, nil)
	admin, _ := ts.enter(t, 1, 1) // on another map
	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod) // the spouse arriving
	if got, want := ts.where(t, 200), (where{at: packet.Point{X: 365, Y: -32}}); got != want {
		t.Fatalf("starts at %+v, want %+v", got, want)
	}

	// The client sends one more byte, the keys it held, that is not passed on.
	move := moveRequest(t, 365, -32, walkPath)
	move.WriteByteInt(0)
	evan.send(move)
	spouse.expect("b900" + "c8000000" + "6d01e0ff" + walkPath)
	if got, want := ts.where(t, 200), (where{packet.Point{X: -300, Y: 275}, 3, 42}); got != want {
		t.Errorf("walked to %+v, want %+v", got, want)
	}

	// A jump only changes the stance.
	evan.send(moveRequest(t, -300, 275, jumpPath))
	spouse.expect(evanMoves + jumpPath)
	if got, want := ts.where(t, 200), (where{packet.Point{X: -300, Y: 275}, 6, 42}); got != want {
		t.Errorf("jumped to %+v, want %+v", got, want)
	}

	// Commands the server skips are passed on all the same.
	evan.send(moveRequest(t, -300, 275, "0115010203"))
	spouse.expect(evanMoves + "0115010203")

	if got, want := ts.where(t, 210), (where{at: packet.Point{X: 790, Y: -21}}); got != want {
		t.Errorf("the other is at %+v, want %+v", got, want)
	}
	evan.expectSilence() // nothing comes back to the one moving
	admin.expectSilence()
}

// A bad path is not shown to others and does not end the connection. What came before the
// bad command counts, as in Java, which applies commands while it reads them.
func TestBadMovement(t *testing.T) {
	const walk = "000100020003000400050006" + "0700" // to 1, 2 on foothold 5, stance 6
	unmoved, walked := where{at: packet.Point{X: 365, Y: -32}}, where{packet.Point{X: 1, Y: 2}, 6, 5}
	for _, tt := range []struct {
		name, path string
		want       where
	}{
		{"no path", "", unmoved},
		{"empty", "00", unmoved},
		{"negative count", "80" + walk, unmoved},
		{"unknown command", "01" + "17" + "00000000000000000000", unmoved},
		{"cut off", "01" + walk[:10], unmoved},
		{"unknown command after a walk", "02" + walk + "7f", walked},
		{"cut off after a walk", "03" + walk + "01f9ff", walked},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ts := startServer(t, newFakeStore(), testMaps, fakeData{}, nil)
			evan, _ := ts.enter(t, 20, 200)
			spouse, _ := ts.enter(t, 21, 210)
			evan.send(moveRequest(t, 0, 0, tt.path))
			if tt.path == "" {
				evan.send(request(opcodes.Recv_MOVE_PLAYER)) // not even a start
			}
			// Skipped commands move nobody, so this shows what the bad path did. It also is
			// the first thing the other one hears of.
			evan.send(moveRequest(t, -300, 275, "0115010203"))
			spouse.expect(evanMoves + "0115010203")
			if got := ts.where(t, 200); got != tt.want {
				t.Errorf("at %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestMoveBeforeEntering(t *testing.T) {
	log := &lockedBuffer{}
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, func(srv *Server) {
		srv.log = slog.New(slog.NewTextHandler(log, nil))
	})
	c := dial(t, ts.addr)
	c.send(moveRequest(t, 0, 0, walkPath))
	c.send(changeMapRequest("east00"))
	c.expectSilence()
	if got := log.String(); strings.Contains(got, "panic") || strings.Contains(got, "map change") {
		t.Errorf("log: %s", got)
	}
}

func changeMapRequest(portal string) *packet.Writer {
	w := request(opcodes.Recv_CHANGE_MAP)
	w.WriteByteInt(0)
	w.WriteInt(-1)
	w.WriteMapleString(portal)
	w.WriteZeroBytes(3)
	return w
}

func TestChangeMapIsLogged(t *testing.T) {
	log := &lockedBuffer{}
	ts := startServer(t, newFakeStore(), testMaps, fakeData{}, func(srv *Server) {
		srv.log = slog.New(slog.NewTextHandler(log, nil))
	})
	c, _ := ts.enter(t, 20, 200)
	c.send(changeMapRequest("east00"))
	c.send(request(opcodes.Recv_CHANGE_MAP))
	for _, want := range []string{"map=130020000 target=-1 portal=east00", `from="cash shop"`} {
		waitFor(t, func() bool { return strings.Contains(log.String(), want) })
	}
	c.expectSilence()
}

// lockedBuffer is a buffer that a server can log to while a test reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
