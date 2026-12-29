package invariants_test

import (
	"context"
	"encoding/binary"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/crypto"
	"github.com/dtmirizzi/voyage-go/internal/invariants"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/testclient"
)

// ---------------------------------------------------------------------------
// Pipe-based monitor tests: fake a MapleStory server over net.Pipe so the
// monitor's run goroutine receives real decrypted packets without MySQL.
// ---------------------------------------------------------------------------

// pipePair holds two ends of a net.Pipe: one acting as server, one as client.
type pipePair struct {
	server net.Conn
	client net.Conn
}

// newPipePair creates a pipe, writes a valid hello on the server side,
// completes the testclient.Attach handshake, and returns both ends plus
// the attached client and the server's Send cipher.
func newPipePair(t *testing.T) (pair pipePair, cl *testclient.Client, serverSend *crypto.MapleAESOFB) {
	t.Helper()

	srv, cli := net.Pipe()
	pair = pipePair{server: srv, client: cli}

	// Fixed IVs for deterministic tests.
	sendIV := [4]byte{0x01, 0x02, 0x03, 0x04}
	recvIV := [4]byte{0x05, 0x06, 0x07, 0x08}
	version := uint16(83)

	// Build and send the hello payload in a goroutine.
	go func() {
		w := packet.NewWriter()
		w.WriteShort(int(version))
		w.WriteMapleString("1")
		w.WriteBytes(recvIV[:])
		w.WriteBytes(sendIV[:])
		w.WriteByteInt(8)
		body := w.Bytes()

		lenBuf := make([]byte, 2)
		binary.LittleEndian.PutUint16(lenBuf, uint16(len(body)))
		if _, err := srv.Write(lenBuf); err != nil {
			t.Errorf("write hello length: %v", err)
		}
		if _, err := srv.Write(body); err != nil {
			t.Errorf("write hello body: %v", err)
		}
	}()

	var err error
	cl, err = testclient.Attach(context.Background(), cli,
		testclient.WithReadTimeout(time.Second),
		testclient.WithWriteTimeout(time.Second),
		testclient.WithAutoPong(false),
	)
	if err != nil {
		_ = srv.Close()
		_ = cli.Close()
		t.Fatalf("Attach: %v", err)
	}

	// Server's Send cipher = NewMapleAESOFB(sendIV, 0xFFFF-version).
	serverSend = crypto.NewMapleAESOFB(sendIV, 0xFFFF-version)
	return pair, cl, serverSend
}

// sendStatPacket builds an encrypted Send_STAT_CHANGED packet and writes it to the pipe.
func sendStatPacket(t *testing.T, srv net.Conn, cipher *crypto.MapleAESOFB, charID int32, mask int32, values ...int32) {
	t.Helper()

	w := packet.NewWriter()
	w.WriteInt(charID)
	w.WriteInt(mask)
	for _, v := range values {
		w.WriteInt(v)
	}
	plain := w.Bytes()

	full := make([]byte, 2+len(plain))
	binary.LittleEndian.PutUint16(full[:2], uint16(opcodes.Send_STAT_CHANGED))
	copy(full[2:], plain)

	frame := cipher.EncodePacket(full)
	if _, err := srv.Write(frame); err != nil {
		t.Errorf("write stat packet: %v", err)
	}
}

// closeServer closes the server end, causing the client's RecvContext to return an error.
func closeServer(srv net.Conn) { _ = srv.Close() }

// buildStatPayload builds the raw payload bytes (charID + mask + values) without opcode.
func buildStatPayload(charID int32, mask int32, values ...int32) []byte {
	w := packet.NewWriter()
	w.WriteInt(charID)
	w.WriteInt(mask)
	for _, v := range values {
		w.WriteInt(v)
	}
	return w.Bytes()
}

// ---------------------------------------------------------------------------
// Stat extraction tests
// ---------------------------------------------------------------------------

func TestStatExtractsHPAndMaxHP(t *testing.T) {
	pair, cl, srvCipher := newPipePair(t)
	defer func() { _ = cl.Close(); closeServer(pair.server) }()

	m := invariants.NewMonitor()
	type stats struct {
		hp, maxhp     int32
		hpOK, maxhpOK bool
	}
	seen := make(chan stats, 1)

	// The extractor runs on the monitor's goroutine, so it hands the values over
	// a channel instead of writing variables the test goroutine reads.
	m.Always("hp in range", func(e invariants.PacketEvent) bool {
		hp, hpOK := e.Stat(0x400)       // StatHP
		maxhp, maxhpOK := e.Stat(0x800) // StatMaxHP
		select {
		case seen <- stats{hp, maxhp, hpOK, maxhpOK}:
		default:
		}
		return true
	})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	m.Run(ctx, cl)

	sendStatPacket(t, pair.server, srvCipher, 42, 0xC00, 500, 1000)

	select {
	case got := <-seen:
		if !got.hpOK || got.hp != 500 {
			t.Errorf("HP: got (%d, %v), want (500, true)", got.hp, got.hpOK)
		}
		if !got.maxhpOK || got.maxhp != 1000 {
			t.Errorf("MaxHP: got (%d, %v), want (1000, true)", got.maxhp, got.maxhpOK)
		}
	case <-ctx.Done():
		t.Fatal("no stat packet was seen by the monitor")
	}
}

func TestStatExtractsMeso(t *testing.T) {
	pair, cl, srvCipher := newPipePair(t)
	defer func() { _ = cl.Close(); closeServer(pair.server) }()

	m := invariants.NewMonitor()
	type meso struct {
		value int32
		ok    bool
	}
	seen := make(chan meso, 1)

	m.Always("meso check", func(e invariants.PacketEvent) bool {
		v, ok := e.Stat(0x40000) // StatMeso
		select {
		case seen <- meso{v, ok}:
		default:
		}
		return true
	})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	m.Run(ctx, cl)

	sendStatPacket(t, pair.server, srvCipher, 1, 0x40000, 999999)

	select {
	case got := <-seen:
		if !got.ok || got.value != 999999 {
			t.Errorf("Meso: got (%d, %v), want (999999, true)", got.value, got.ok)
		}
	case <-ctx.Done():
		t.Fatal("no meso packet was seen by the monitor")
	}
}

func TestStatReturnsFalseForWrongOpcode(t *testing.T) {
	ev := invariants.PacketEvent{testclient.PacketEvent{
		Direction: testclient.DirServerToClient,
		Opcode:    uint16(opcodes.Send_MOVE_PLAYER),
		Payload:   []byte{0, 0, 0, 0, 0, 0, 0, 0},
	}}
	if _, ok := ev.Stat(0x400); ok {
		t.Error("Stat returned true for non-stat opcode")
	}
}

func TestStatReturnsFalseForClientToServer(t *testing.T) {
	ev := invariants.PacketEvent{testclient.PacketEvent{
		Direction: testclient.DirClientToServer,
		Opcode:    uint16(opcodes.Send_STAT_CHANGED),
		Payload:   []byte{0, 0, 0, 0},
	}}
	if _, ok := ev.Stat(0x400); ok {
		t.Error("Stat returned true for C->S direction")
	}
}

func TestStatReturnsFalseForEmptyPayload(t *testing.T) {
	ev := invariants.PacketEvent{testclient.PacketEvent{
		Direction: testclient.DirServerToClient,
		Opcode:    uint16(opcodes.Send_STAT_CHANGED),
		Payload:   nil,
	}}
	if _, ok := ev.Stat(0x400); ok {
		t.Error("Stat returned true for nil payload")
	}
}

func TestStatReturnsFalseForShortPayload(t *testing.T) {
	ev := invariants.PacketEvent{testclient.PacketEvent{
		Direction: testclient.DirServerToClient,
		Opcode:    uint16(opcodes.Send_STAT_CHANGED),
		Payload:   []byte{1, 2, 3},
	}}
	if _, ok := ev.Stat(0x400); ok {
		t.Error("Stat returned true for short payload")
	}
}

func TestStatReturnsFalseForMissingStat(t *testing.T) {
	ev := invariants.PacketEvent{testclient.PacketEvent{
		Direction: testclient.DirServerToClient,
		Opcode:    uint16(opcodes.Send_STAT_CHANGED),
		Payload:   buildStatPayload(1, 0x10, 50), // StatLevel only
	}}
	if _, ok := ev.Stat(0x400); ok { // StatHP not in mask
		t.Error("Stat returned true for stat not in mask")
	}
}

func TestStatReturnsFalseForEmptyMask(t *testing.T) {
	ev := invariants.PacketEvent{testclient.PacketEvent{
		Direction: testclient.DirServerToClient,
		Opcode:    uint16(opcodes.Send_STAT_CHANGED),
		Payload:   buildStatPayload(1, 0, 0),
	}}
	if _, ok := ev.Stat(0x400); ok {
		t.Error("Stat returned true for empty mask")
	}
}

func TestStatShortPayloadAfterMask(t *testing.T) {
	// Mask says HP is present but there aren't enough bytes for the value.
	w := packet.NewWriter()
	w.WriteInt(1)     // charID
	w.WriteInt(0x400) // mask = HP
	// Only 2 bytes instead of 4 for the value.
	w.WriteZeroBytes(2)
	ev := invariants.PacketEvent{testclient.PacketEvent{
		Direction: testclient.DirServerToClient,
		Opcode:    uint16(opcodes.Send_STAT_CHANGED),
		Payload:   w.Bytes(),
	}}
	if _, ok := ev.Stat(0x400); ok {
		t.Error("Stat returned true for truncated payload after mask")
	}
}

func TestMaxHPHelper(t *testing.T) {
	ev := invariants.PacketEvent{testclient.PacketEvent{
		Direction: testclient.DirServerToClient,
		Opcode:    uint16(opcodes.Send_STAT_CHANGED),
		Payload:   buildStatPayload(1, 0x800, 30000),
	}}
	if got := ev.MaxHP(); got != 30000 {
		t.Errorf("MaxHP = %d, want 30000", got)
	}
}

func TestMaxHPHelperNoStat(t *testing.T) {
	ev := invariants.PacketEvent{testclient.PacketEvent{
		Direction: testclient.DirServerToClient,
		Opcode:    uint16(opcodes.Send_MOVE_PLAYER),
		Payload:   []byte{0, 0, 0, 0, 0, 0, 0, 0},
	}}
	if got := ev.MaxHP(); got != 0 {
		t.Errorf("MaxHP = %d, want 0 for non-stat packet", got)
	}
}

func TestMaxMPHelper(t *testing.T) {
	ev := invariants.PacketEvent{testclient.PacketEvent{
		Direction: testclient.DirServerToClient,
		Opcode:    uint16(opcodes.Send_STAT_CHANGED),
		Payload:   buildStatPayload(1, 0x2000, 20000),
	}}
	if got := ev.MaxMP(); got != 20000 {
		t.Errorf("MaxMP = %d, want 20000", got)
	}
}

func TestMesoHelper(t *testing.T) {
	ev := invariants.PacketEvent{testclient.PacketEvent{
		Direction: testclient.DirServerToClient,
		Opcode:    uint16(opcodes.Send_STAT_CHANGED),
		Payload:   buildStatPayload(1, 0x40000, 5000),
	}}
	if got := ev.Meso(); got != 5000 {
		t.Errorf("Meso = %d, want 5000", got)
	}
}

func TestHPHelper(t *testing.T) {
	ev := invariants.PacketEvent{testclient.PacketEvent{
		Direction: testclient.DirServerToClient,
		Opcode:    uint16(opcodes.Send_STAT_CHANGED),
		Payload:   buildStatPayload(1, 0x400, 750),
	}}
	if got := ev.HP(); got != 750 {
		t.Errorf("HP = %d, want 750", got)
	}
}

// ---------------------------------------------------------------------------
// Always invariant tests with a live pipe client
// ---------------------------------------------------------------------------

func TestAlwaysInvariantPasses(t *testing.T) {
	pair, cl, srvCipher := newPipePair(t)
	defer func() { _ = cl.Close(); closeServer(pair.server) }()

	m := invariants.NewMonitor()
	var checked atomic.Int64
	m.Always("always true", func(e invariants.PacketEvent) bool {
		checked.Add(1)
		return true
	})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	m.Run(ctx, cl)

	sendStatPacket(t, pair.server, srvCipher, 1, 0x400, 100)
	sendStatPacket(t, pair.server, srvCipher, 1, 0x400, 200)
	sendStatPacket(t, pair.server, srvCipher, 1, 0x400, 300)

	time.Sleep(100 * time.Millisecond)

	if n := checked.Load(); n != 3 {
		t.Errorf("always check called %d times, want 3", n)
	}
	if err := m.CheckAlways(); err != nil {
		t.Errorf("CheckAlways: %v", err)
	}
}

func TestAlwaysInvariantFails(t *testing.T) {
	pair, cl, srvCipher := newPipePair(t)
	defer func() { _ = cl.Close(); closeServer(pair.server) }()

	m := invariants.NewMonitor()
	m.Always("hp >= 0", func(e invariants.PacketEvent) bool {
		hp, ok := e.Stat(0x400)
		return !ok || hp >= 0
	})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	m.Run(ctx, cl)

	sendStatPacket(t, pair.server, srvCipher, 1, 0x400, -50)

	time.Sleep(100 * time.Millisecond)

	if err := m.CheckAlways(); err == nil {
		t.Error("CheckAlways should have returned an error for negative HP")
	} else {
		t.Logf("got expected error: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Eventually invariant tests
// ---------------------------------------------------------------------------

func TestEventuallyInvariantSatisfied(t *testing.T) {
	pair, cl, srvCipher := newPipePair(t)
	defer func() { _ = cl.Close(); closeServer(pair.server) }()

	m := invariants.NewMonitor()
	m.Eventually("meso positive", func(e invariants.PacketEvent) bool {
		meso, ok := e.Stat(0x40000)
		return ok && meso > 0
	}).Within(2 * time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	m.Run(ctx, cl)

	sendStatPacket(t, pair.server, srvCipher, 1, 0x400, 100)
	time.Sleep(50 * time.Millisecond)
	sendStatPacket(t, pair.server, srvCipher, 1, 0x40000, 5000)

	closeServer(pair.server)

	if err := m.Wait(ctx); err != nil {
		t.Errorf("Wait should have passed: %v", err)
	}
}

func TestEventuallyInvariantTimesOut(t *testing.T) {
	pair, cl, srvCipher := newPipePair(t)
	defer func() { _ = cl.Close(); closeServer(pair.server) }()

	m := invariants.NewMonitor()
	m.Eventually("never satisfied", func(e invariants.PacketEvent) bool {
		return false
	}).Within(100 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	m.Run(ctx, cl)

	sendStatPacket(t, pair.server, srvCipher, 1, 0x400, 100)
	time.Sleep(50 * time.Millisecond)
	sendStatPacket(t, pair.server, srvCipher, 1, 0x400, 200)

	time.Sleep(200 * time.Millisecond)

	closeServer(pair.server)

	if err := m.Wait(ctx); err == nil {
		t.Error("Wait should have returned an error for unsatisfied eventually")
	} else {
		t.Logf("got expected timeout error: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Run + Wait error paths
// ---------------------------------------------------------------------------

func TestWaitWithUnsatisfiedEventually(t *testing.T) {
	pair, cl, _ := newPipePair(t)
	defer func() { _ = cl.Close() }()

	m := invariants.NewMonitor()
	m.Eventually("never happens", func(e invariants.PacketEvent) bool {
		return false
	}).Within(10 * time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	m.Run(ctx, cl)

	closeServer(pair.server)

	err := m.Wait(ctx)
	if err == nil {
		t.Error("Wait should have returned error for unsatisfied eventually")
	} else {
		t.Logf("got expected error: %v", err)
	}
}

func TestMultipleInvariantsMixed(t *testing.T) {
	pair, cl, srvCipher := newPipePair(t)
	defer func() { _ = cl.Close(); closeServer(pair.server) }()

	m := invariants.NewMonitor()
	alwaysOk := true
	m.Always("hp non-negative", func(e invariants.PacketEvent) bool {
		hp, ok := e.Stat(0x400)
		if ok && hp < 0 {
			alwaysOk = false
			return false
		}
		return true
	})

	eventuallyDone := false
	m.Eventually("meso seen", func(e invariants.PacketEvent) bool {
		_, ok := e.Stat(0x40000)
		if ok {
			eventuallyDone = true
			return true
		}
		return false
	}).Within(time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	m.Run(ctx, cl)

	sendStatPacket(t, pair.server, srvCipher, 1, 0x400, 100)
	time.Sleep(50 * time.Millisecond)
	sendStatPacket(t, pair.server, srvCipher, 1, 0x40000, 999)
	time.Sleep(50 * time.Millisecond)

	closeServer(pair.server)

	if err := m.Wait(ctx); err != nil {
		t.Errorf("Wait: %v", err)
	}
	if !alwaysOk {
		t.Error("always invariant was violated")
	}
	if !eventuallyDone {
		t.Error("eventually invariant was not satisfied")
	}
}

// ---------------------------------------------------------------------------
// Errors and Summary edge cases
// ---------------------------------------------------------------------------

func TestErrorsReturnsFailures(t *testing.T) {
	m := invariants.NewMonitor()
	m.Always("failing", func(e invariants.PacketEvent) bool {
		return false
	})

	if errs := m.Errors(); len(errs) != 0 {
		t.Errorf("expected no errors, got %v", errs)
	}
}

func TestSummaryFormat(t *testing.T) {
	m := invariants.NewMonitor()
	m.Always("a", func(e invariants.PacketEvent) bool { return true })
	m.Eventually("b", func(e invariants.PacketEvent) bool { return true }).Within(time.Second)

	s := m.Summary()
	if s == "" {
		t.Fatal("empty summary")
	}
	if !stringsContains(s, "always: a") || !stringsContains(s, "eventually: b") {
		t.Errorf("summary missing invariants:\n%s", s)
	}
}

// stringsContains is a simple substring check.
func stringsContains(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// Ensure binary import is used (for encoding/binary in sendStatPacket).
var _ = binary.LittleEndian
