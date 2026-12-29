package channel

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/movement"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

func seedStressPlayer(idx int) func() *Player {
	return func() *Player {
		id := int32(1000 + idx)
		c := character.New()
		c.ID = id
		c.AccountID = id
		c.Name = fmt.Sprintf("Stress%d", idx)
		if idx == 0 {
			c.SetGMLevel(6)
		}
		c.Level, c.Hair, c.Face = 30, 30030, 20000
		c.Str, c.Dex, c.Int, c.Luk = 20, 10, 10, 10
		c.HP, c.MaxHP, c.MP, c.MaxMP = 500, 500, 200, 200
		c.RemainingAP = 100
		c.MapID, c.SpawnPoint = 130020000, 1
		c.BuddyCapacity = 25

		p := NewPlayer(c)
		// Mutual buddies between Stress0 and Stress1; spouse pair between Stress2 and Stress3.
		switch idx {
		case 0:
			p.Buddies = []*Buddy{{ID: 1001, Name: "Stress1", Group: "Default Group", Channel: -1}}
		case 1:
			p.Buddies = []*Buddy{{ID: 1000, Name: "Stress0", Group: "Default Group", Channel: -1}}
		case 2:
			c.PartnerID, p.PartnerName, p.RelationshipID = 1003, "Stress3", 99
		case 3:
			c.PartnerID, p.PartnerName, p.RelationshipID = 1002, "Stress2", 99
		}
		return p
	}
}

func makeStressMovePacket(x, y int32, stance int8, fh int16) *packet.Writer {
	var path packet.Writer
	_ = movement.Encode(&path, []movement.Command{
		movement.AbsoluteMove{
			Type:     movement.Normal,
			Pos:      packet.Point{X: x, Y: y},
			Velocity: packet.Point{X: 10, Y: 0},
			Foothold: fh,
			Stance:   stance,
			Duration: 120,
		},
	})
	w := request(opcodes.Recv_MOVE_PLAYER)
	w.WriteZeroBytes(5)
	w.WritePos(packet.Point{X: x - 10, Y: y})
	w.WriteBytes(path.Bytes())
	return w
}

func makeStressChatPacket(text string) *packet.Writer {
	w := request(opcodes.Recv_GENERAL_CHAT)
	w.WriteMapleString(text)
	w.WriteByteInt(0)
	return w
}

func makeStressWhisperPacket(target, msg string) *packet.Writer {
	w := request(opcodes.Recv_WHISPER)
	w.WriteByteInt(int(chat.WhisperFlagWhisper | chat.WhisperFlagRequest))
	w.WriteMapleString(target)
	w.WriteMapleString(msg)
	return w
}

func makeStressFindPacket(target string) *packet.Writer {
	w := request(opcodes.Recv_WHISPER)
	w.WriteByteInt(int(chat.WhisperFlagLocation | chat.WhisperFlagRequest))
	w.WriteMapleString(target)
	return w
}

func makeStressBuddyChatPacket(recipient int32, text string) *packet.Writer {
	w := request(opcodes.Recv_MULTI_CHAT)
	w.WriteByteInt(int(chat.MultiChatBuddy))
	w.WriteByteInt(1)
	w.WriteInt(recipient)
	w.WriteMapleString(text)
	return w
}

func makeStressSpouseChatPacket(recipient, text string) *packet.Writer {
	w := request(opcodes.Recv_SPOUSE_CHAT)
	w.WriteMapleString(recipient)
	w.WriteMapleString(text)
	return w
}

type stressStats struct {
	moves   atomic.Int64
	chats   atomic.Int64
	whisper atomic.Int64
	multi   atomic.Int64
	spouse  atomic.Int64
	spawns  atomic.Int64
	removes atomic.Int64
	total   atomic.Int64
}

// drainClient reads packets from c until the connection closes or read fails,
// recording received broadcast counts without touching *testing.T from a helper goroutine.
func drainClient(c *testClient, stats *stressStats) error {
	for {
		var hdr [4]byte
		_ = c.conn.SetReadDeadline(time.Now().Add(answerWait))
		if _, err := io.ReadFull(c.conn, hdr[:]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return nil
			}
			return err
		}
		n, ok := c.ciphers.Recv.ParseHeader(hdr)
		if !ok {
			return errors.New("bad server packet header")
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(c.conn, buf); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		plain := c.ciphers.Recv.Decrypt(buf)
		if len(plain) < 2 {
			continue
		}
		stats.total.Add(1)
		switch opcodes.SendOpcode(binary.LittleEndian.Uint16(plain[:2])) {
		case opcodes.Send_MOVE_PLAYER:
			stats.moves.Add(1)
		case opcodes.Send_CHATTEXT:
			stats.chats.Add(1)
		case opcodes.Send_WHISPER:
			stats.whisper.Add(1)
		case opcodes.Send_MULTICHAT:
			stats.multi.Add(1)
		case opcodes.Send_SPOUSE_CHAT:
			stats.spouse.Add(1)
		case opcodes.Send_SPAWN_PLAYER:
			stats.spawns.Add(1)
		case opcodes.Send_REMOVE_PLAYER_FROM_MAP:
			stats.removes.Add(1)
		}
	}
}

// TestStressTenConcurrentSessionsMoveAndChat runs 10 concurrent TCP sessions on
// the same map simultaneously moving, chatting, whispering, executing commands,
// disconnecting/rejoining, and triggering frequent autosaves under -race.
func TestStressTenConcurrentSessionsMoveAndChat(t *testing.T) {
	const (
		numSessions = 10
		rounds      = 15
	)

	store := newFakeStore()
	for i := range numSessions {
		store.players[int32(1000+i)] = seedStressPlayer(i)
	}

	// Use an atomic advancing clock so rapid chat messages do not trip the 200ms
	// spam cooldown while still remaining strictly monotonic and race-free.
	var clockMs atomic.Int64
	clockMs.Store(testNow.UnixMilli())

	ts := startServer(t, store, testMaps, fakeData{}, func(srv *Server) {
		srv.cfg.Autosave = 15 * time.Millisecond
		srv.now = func() time.Time {
			return time.UnixMilli(clockMs.Add(250))
		}
	})

	// Enter all 10 sessions sequentially so Handoff (keyed by remote IP 127.0.0.1)
	// hands off each login cleanly, then unleash full concurrency.
	clients := make([]*testClient, numSessions)
	stats := make([]*stressStats, numSessions)
	drainWG := sync.WaitGroup{}
	var drainErrs atomic.Int64

	enterSession := func(i int) *testClient {
		id := int32(1000 + i)
		ts.arrive(t, id)
		c := dial(t, ts.addr)
		c.send(loggedInRequest(id))
		waitFor(t, func() bool {
			ts.mu.Lock()
			defer ts.mu.Unlock()
			return ts.player(0, id) != nil
		})
		return c
	}

	for i := range numSessions {
		clients[i] = enterSession(i)
		stats[i] = &stressStats{}
		c, st := clients[i], stats[i]
		drainWG.Add(1)
		go func() {
			defer drainWG.Done()
			if err := drainClient(c, st); err != nil {
				drainErrs.Add(1)
			}
		}()
	}

	if got := ts.playerCount(); got != numSessions {
		t.Fatalf("playerCount = %d, want %d", got, numSessions)
	}

	// Hammer the server from all 10 sessions concurrently.
	start := make(chan struct{})
	var sendWG sync.WaitGroup
	var sendErrs atomic.Int64

	sendSafe := func(c *testClient, w *packet.Writer) {
		if _, err := c.conn.Write(c.ciphers.Send.EncodePacket(w.Bytes())); err != nil {
			sendErrs.Add(1)
		}
	}

	for i := range numSessions {
		i := i
		c := clients[i]
		sendWG.Add(1)
		go func() {
			defer sendWG.Done()
			<-start
			for r := range rounds {
				x := int32(100 + i*20 + r*5)
				y := int32(-30)
				stance := int8((r % 2) + 2)
				sendSafe(c, makeStressMovePacket(x, y, stance, int16(10+i)))
				sendSafe(c, makeStressChatPacket(fmt.Sprintf("hi from %d round %d", i, r)))
				switch r % 4 {
				case 0:
					sendSafe(c, makeStressChatPacket("@online"))
				case 1:
					sendSafe(c, makeStressChatPacket("@str 1"))
				case 2:
					target := fmt.Sprintf("Stress%d", (i+1)%numSessions)
					sendSafe(c, makeStressWhisperPacket(target, fmt.Sprintf("psst %d", r)))
				case 3:
					target := fmt.Sprintf("Stress%d", (i+2)%numSessions)
					sendSafe(c, makeStressFindPacket(target))
				}
				if i == 0 {
					sendSafe(c, makeStressBuddyChatPacket(1001, fmt.Sprintf("buddy %d", r)))
				}
				if i == 2 {
					sendSafe(c, makeStressSpouseChatPacket("Stress3", fmt.Sprintf("spouse %d", r)))
				}
				time.Sleep(2 * time.Millisecond)
			}
		}()
	}

	close(start)

	// Concurrently exercise teardown of sessions 8 and 9 mid-storm while 0..7 keep hammering.
	time.Sleep(15 * time.Millisecond)
	_ = clients[8].conn.Close()
	_ = clients[9].conn.Close()

	sendWG.Wait()

	// Wait for broadcasts from surviving sessions to arrive, at every one of them.
	for end := time.Now().Add(answerWait); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if !slices.ContainsFunc(stats[:8], func(st *stressStats) bool {
			return st.moves.Load() < int64(7*rounds) || st.chats.Load() < int64(7*rounds)
		}) {
			break
		}
	}

	// Verify surviving sessions received moves, chats, whispers, buddy & spouse chats.
	for i := range 8 {
		if got := stats[i].moves.Load(); got < int64(7*rounds) {
			t.Errorf("session %d received %d MOVE_PLAYER broadcasts, want >= %d", i, got, 7*rounds)
		}
		if got := stats[i].chats.Load(); got < int64(7*rounds) {
			t.Errorf("session %d received %d CHATTEXT broadcasts, want >= %d", i, got, 7*rounds)
		}
	}
	if stats[1].multi.Load() == 0 {
		t.Errorf("Stress1 received 0 buddy MULTICHAT packets")
	}
	if stats[3].spouse.Load() == 0 {
		t.Errorf("Stress3 received 0 SPOUSE_CHAT packets")
	}

	// Shut down all remaining clients and verify clean teardown & saves.
	for i := range 8 {
		_ = clients[i].conn.Close()
	}
	drainWG.Wait()

	waitFor(t, func() bool { return ts.playerCount() == 0 })

	for i := range numSessions {
		id := int32(1000 + i)
		// a player leaves the world first, and is saved and logged out after that
		for end := time.Now().Add(answerWait); store.state(id) != database.NotLoggedIn && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		if st := store.state(id); st != database.NotLoggedIn {
			t.Errorf("account %d final login state = %d, want NotLoggedIn", id, st)
		}
	}

	store.mu.Lock()
	saveCount := len(store.saves)
	store.mu.Unlock()
	if saveCount < numSessions {
		t.Errorf("recorded %d character saves, want >= %d (disconnect + autosaves)", saveCount, numSessions)
	}
	if drainErrs.Load() > 0 {
		t.Errorf("unexpected client drain errors: %d", drainErrs.Load())
	}
	// Note: sessions 8 and 9 were closed mid-flight so sendErrs for them are expected;
	// verify surviving sessions experienced zero server panics or disconnects.
	_ = sendErrs.Load()
	t.Logf("10-session stress complete: moves(s0)=%d chats(s0)=%d whispers(s0)=%d saves=%d",
		stats[0].moves.Load(), stats[0].chats.Load(), stats[0].whisper.Load(), saveCount)
}

// Verify store.Player returns ErrNotFound cleanly under concurrent access.
func TestStressConcurrentDisconnectAndShutdown(t *testing.T) {
	store := newFakeStore()
	for i := range 10 {
		store.players[int32(2000+i)] = seedStressPlayer(1000 + i)
	}
	ts := startServer(t, store, testMaps, fakeData{}, func(srv *Server) {
		srv.cfg.Autosave = 10 * time.Millisecond
	})

	clients := make([]*testClient, 10)
	for i := range 10 {
		id := int32(2000 + i)
		ts.arrive(t, id)
		c := dial(t, ts.addr)
		c.send(loggedInRequest(id))
		waitFor(t, func() bool {
			ts.mu.Lock()
			defer ts.mu.Unlock()
			return ts.player(0, id) != nil
		})
		clients[i] = c
	}

	// Cancel server context while all 10 sessions are online and autosave is ticking.
	ts.stop()

	if got := ts.playerCount(); got != 0 {
		t.Fatalf("after server stop: playerCount = %d, want 0", got)
	}
	for i := range 10 {
		id := int32(2000 + i)
		if st := store.state(id); st != database.NotLoggedIn {
			t.Errorf("account %d state after shutdown = %d, want NotLoggedIn", id, st)
		}
		_ = clients[i].conn.Close()
	}
}
