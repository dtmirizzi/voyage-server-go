package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// =============================================================================
// Second-pass social coverage using chatHarness.
// Targets branches missed by the first pass across party, guild, buddy,
// messenger, and family.
//
// NOTE: waitPacketMatch returns a NEW reader, so bytes consumed by the match
// predicate are NOT consumed in the returned reader. The test code must read
// them again.
// =============================================================================

// charN is like newSocialChar but lets the caller override fields.
func charN(id, accID int32, name string, level, meso, buddyCap int32, mapID int32) func() *Player {
	return func() *Player {
		c := character.New()
		c.ID, c.AccountID, c.Name = id, accID, name
		c.Level = level
		c.Job = 100
		c.Meso = meso
		c.BuddyCapacity = buddyCap
		c.MapID, c.SpawnPoint = mapID, 0
		return &Player{Char: c}
	}
}

// =============================================================================
// Multi-session social tests using testServer + arrive + dial.
// Covers uncovered branches in party, guild, alliance, buddy, messenger.
// =============================================================================

type socialServer struct {
	*testServer
	store  *fakeStore
	alice  *testClient
	bob    *testClient
	carol  *testClient
	aliceA int32
	bobA   int32
	carolA int32
}

func newSocialServer(t *testing.T) *socialServer {
	t.Helper()
	store := newFakeStore()
	store.players[601] = newSocialChar(601, 101, "Alice", 30, 20_000_000, 130020000)
	store.players[602] = newSocialChar(602, 102, "Bob", 25, 20_000_000, 130020000)
	store.players[603] = newSocialChar(603, 103, "Carol", 30, 20_000_000, 130020000)

	s := &socialServer{
		store:  store,
		aliceA: 101,
		bobA:   102,
		carolA: 103,
	}
	s.testServer = startServer(t, store, testMaps, fakeData{}, nil)
	s.alice, _ = s.enter(t, 101, 601)
	s.bob, _ = s.enter(t, 102, 602)
	s.carol, _ = s.enter(t, 103, 603)
	_, closed := s.alice.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("alice closed during enter-world")
	}
	_, closed = s.bob.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("bob closed during enter-world")
	}
	_, closed = s.carol.receiveAll(50 * time.Millisecond)
	if closed {
		t.Fatal("carol closed during enter-world")
	}
	return s
}

func (s *socialServer) recvOp(t *testing.T, c *testClient, want opcodes.SendOpcode) *packet.Reader {
	t.Helper()
	for range 64 {
		raw := c.receive()
		r := packet.NewReader(raw)
		if r.Available() < 2 || opcodes.SendOpcode(r.ReadShort()) != want {
			continue
		}
		return packet.NewReader(raw[2:])
	}
	t.Fatalf("did not receive opcode %v within 64 packets", want)
	return nil
}

func (s *socialServer) recvOpMatch(t *testing.T, c *testClient, want opcodes.SendOpcode, match func(*packet.Reader) bool) *packet.Reader {
	t.Helper()
	for range 64 {
		raw := c.receive()
		r := packet.NewReader(raw)
		if r.Available() < 2 || opcodes.SendOpcode(r.ReadShort()) != want {
			continue
		}
		body := packet.NewReader(raw[2:])
		if match(body) {
			return body
		}
	}
	t.Fatalf("client did not receive matching opcode %v within 64 packets", want)
	return nil
}

func (s *socialServer) drain(c *testClient) {
	// Read and discard whatever the client received.
	_, _ = c.receiveAll(50 * time.Millisecond)
}
