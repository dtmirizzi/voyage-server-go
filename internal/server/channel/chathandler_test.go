package channel

import (
	"context"
	"encoding/hex"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type chatHarness struct {
	t     *testing.T
	srv   *Server
	store *fakeStore
	ch    *world.Channel
	clock *testClock
}

func newChatHarness(t *testing.T) *chatHarness {
	t.Helper()
	store := newFakeStore()
	clock := &testClock{now: testNow}
	srv := New(DefaultConfig(), store, testMaps, fakeData{}, &Handoff{}, discard)
	srv.now = clock.Now
	ch := world.FromConfig(config.Default())[0].Channel(1)
	return &chatHarness{
		t:     t,
		srv:   srv,
		store: store,
		ch:    ch,
		clock: clock,
	}
}

type joinedClient struct {
	client *testClient
	ended  chan struct{}
	charID int32
}

// join enters a character from the harness's store over an in-memory net.Pipe
// and drains its initial enter-world packets.
func (h *chatHarness) join(accountID, charID int32) *joinedClient {
	h.t.Helper()
	if err := h.store.SetLoginState(context.Background(), accountID, database.ServerTransition, h.clock.Now()); err != nil {
		h.t.Fatal(err)
	}
	h.srv.handoff.Put("null", testHWID)

	clientConn, serverConn := net.Pipe()
	h.t.Cleanup(func() { _ = clientConn.Close() })

	ended := make(chan struct{})
	go func() {
		defer close(ended)
		newSession(h.srv, h.ch, serverConn).run(context.Background())
	}()

	tc := handshake(h.t, clientConn)
	tc.send(loggedInRequest(charID))

	waitFor(h.t, func() bool {
		h.srv.mu.Lock()
		defer h.srv.mu.Unlock()
		return h.srv.player(0, charID) != nil
	})
	// Drain enter-world burst so subsequent assertions only observe chat traffic.
	_, closed := tc.receiveAll(80 * time.Millisecond)
	if closed {
		h.t.Fatalf("client %d closed during enter-world", charID)
	}
	return &joinedClient{client: tc, ended: ended, charID: charID}
}

func (h *chatHarness) drain(clients ...*joinedClient) {
	h.t.Helper()
	for _, jc := range clients {
		_, closed := jc.client.receiveAll(50 * time.Millisecond)
		if closed {
			h.t.Fatalf("client %d closed unexpectedly", jc.charID)
		}
	}
}

func generalChatRequest(text string, show byte) *packet.Writer {
	w := request(opcodes.Recv_GENERAL_CHAT)
	w.WriteMapleString(text)
	w.WriteByteInt(int(show))
	return w
}

func TestChatBroadcastTwoSessionsGoldenBytes(t *testing.T) {
	h := newChatHarness(t)

	// Evan (200) and Spouse (210) share map 130020000; Admin (1) is on map 200082200.
	evan := h.join(20, 200)
	spouse := h.join(21, 210)
	admin := h.join(1, 1)
	h.drain(evan, spouse, admin)

	// Normal general chat from Evan -> both Evan and Spouse receive exact golden bytes; Admin does not.
	evan.client.send(generalChatRequest("Hello!", chat.BalloonNormal))
	wantHello := hex.EncodeToString(chat.ChatText(200, "Hello!", false, chat.BalloonNormal).Bytes())
	// Verify derived golden bytes: opcode A2 00, cid 200 (c8 00 00 00), gm 00, str "Hello!", show 00.
	if wantHello != "a200c800000000060048656c6c6f2100" {
		t.Fatalf("unexpected golden hex: %s", wantHello)
	}
	evan.client.expect(wantHello)
	spouse.client.expect(wantHello)
	admin.client.expectSilence()

	// Balloon-only chat (show=1) from Spouse -> both receive exact golden bytes.
	h.clock.Advance(time.Second)
	spouse.client.send(generalChatRequest("Hi", chat.BalloonOnly))
	wantHi := "a200d2000000000200486901"
	evan.client.expect(wantHi)
	spouse.client.expect(wantHi)
	admin.client.expectSilence()
}

func TestChatHiddenGMVisibilityAndWhiteChat(t *testing.T) {
	h := newChatHarness(t)

	// Put Admin (GM 6) and Mod (GM 2) on the same map 130020000 as Evan (GM 0).
	h.store.players[1] = func() *Player {
		p := seedAdmin()
		p.Char.MapID, p.Char.SpawnPoint = 130020000, 1
		return p
	}
	h.store.players[300] = func() *Player {
		c := character.New()
		c.ID, c.AccountID, c.Name = 300, 30, "Mod"
		c.SetGMLevel(2)
		c.Level, c.MapID, c.SpawnPoint = 10, 130020000, 1
		return NewPlayer(c)
	}

	evan := h.join(20, 200)
	admin := h.join(1, 1)
	mod := h.join(30, 300)
	h.drain(evan, admin, mod)

	h.srv.change(t, 1, func(p *Player) { p.chat.hidden, p.chat.whiteChat = true, true })

	// Hidden GM chats -> GM peers (Admin + Mod) get white-background CHATTEXT; regular player Evan hears nothing.
	admin.client.send(generalChatRequest("gm only", chat.BalloonNormal))
	wantGM := hex.EncodeToString(chat.ChatText(1, "gm only", true, chat.BalloonNormal).Bytes())
	admin.client.expect(wantGM)
	mod.client.expect(wantGM)
	evan.client.expectSilence()
}

func TestChatCommandHelpReplyToSenderOnly(t *testing.T) {
	h := newChatHarness(t)

	evan := h.join(20, 200)
	spouse := h.join(21, 210)
	h.drain(evan, spouse)

	// @help replies via yellow tip to sender only; Spouse receives silence.
	evan.client.send(generalChatRequest("@help", chat.BalloonNormal))
	raw := evan.client.receive()
	r := packet.NewReader(raw)
	if op := opcodes.SendOpcode(r.ReadShort()); op != opcodes.Send_SET_WEEK_EVENT_MESSAGE {
		t.Fatalf("@help reply opcode = %v, want SET_WEEK_EVENT_MESSAGE", op)
	}
	if b := r.ReadUnsignedByte(); b != 0xFF {
		t.Fatalf("@help yellow tip prefix = 0x%02X, want 0xFF", b)
	}
	msg := r.ReadLengthPrefixedString()
	if !strings.Contains(msg, "@help") || !strings.Contains(msg, "@commands") {
		t.Fatalf("unexpected @help output: %q", msg)
	}
	spouse.client.expectSilence()

	// @checkgm also replies to sender only.
	evan.client.send(generalChatRequest("@checkgm", chat.BalloonNormal))
	evan.client.expect(hex.EncodeToString(chat.YellowTip("GM level: 0").Bytes()))
	spouse.client.expectSilence()

	// Non-GM sending !checkgm is NOT treated as a command: it broadcasts as normal chat.
	h.clock.Advance(time.Second)
	evan.client.send(generalChatRequest("!checkgm", chat.BalloonNormal))
	wantBang := hex.EncodeToString(chat.ChatText(200, "!checkgm", false, chat.BalloonNormal).Bytes())
	evan.client.expect(wantBang)
	spouse.client.expect(wantBang)
}

func TestChatBlockedTextCases(t *testing.T) {
	h := newChatHarness(t)

	evan := h.join(20, 200)
	spouse := h.join(21, 210)
	h.drain(evan, spouse)

	// 1. Disallowed ASCII control characters (NUL, TAB, ESC) are blocked without disconnect.
	for _, bad := range []string{"hi\x00there", "hi\tthere", "hi\x1b[31m"} {
		evan.client.send(generalChatRequest(bad, chat.BalloonNormal))
	}
	evan.client.expectSilence()
	spouse.client.expectSilence()

	// 2. Empty message and slash command are ignored without broadcast.
	evan.client.send(generalChatRequest("", chat.BalloonNormal))
	evan.client.send(generalChatRequest("/find Spouse", chat.BalloonNormal))
	evan.client.expectSilence()
	spouse.client.expectSilence()

	// 3. Muted map blocks regular players with pink notice to sender only.
	h.srv.setMapMuted(130020000, true)
	evan.client.send(generalChatRequest("can anyone hear me?", chat.BalloonNormal))
	evan.client.expect(hex.EncodeToString(chat.ServerNotice(chat.NoticePinkText, chat.MapMutedMessage).Bytes()))
	spouse.client.expectSilence()
	h.srv.setMapMuted(130020000, false)

	// 4. 200ms rate limit sends EnableActions to sender only and suppresses broadcast.
	evan.client.send(generalChatRequest("first", chat.BalloonNormal))
	wantFirst := hex.EncodeToString(chat.ChatText(200, "first", false, chat.BalloonNormal).Bytes())
	evan.client.expect(wantFirst)
	spouse.client.expect(wantFirst)

	h.clock.Advance(100 * time.Millisecond)
	evan.client.send(generalChatRequest("too fast", chat.BalloonNormal))
	evan.client.expect(hex.EncodeToString(chat.EnableActions().Bytes()))
	spouse.client.expectSilence()

	// 5. Over-127-byte message from non-GM triggers packet-edit disconnect; peer hears no chat.
	h.clock.Advance(time.Second)
	evan.client.send(generalChatRequest(strings.Repeat("a", chat.MaxChatLength+1), chat.BalloonNormal))
	waitEnd(t, evan.ended)
	// Drain Spouse's leave-world notifications (removePlayer / buddy / partner); none should be CHATTEXT.
	pkts, _ := spouse.client.receiveAll(quietPeriod)
	for _, raw := range pkts {
		if op := opcodes.SendOpcode(packet.NewReader(raw).ReadShort()); op == opcodes.Send_CHATTEXT {
			t.Fatalf("blocked >127 chat leaked to peer: %x", raw)
		}
	}
}

func TestWhisperBuddyAndSpouseChatWired(t *testing.T) {
	h := newChatHarness(t)

	evan := h.join(20, 200)
	spouse := h.join(21, 210)
	h.drain(evan, spouse)

	// 1. Direct whisper (case-insensitive lookup: "spouse" -> "Spouse").
	wWhisper := request(opcodes.Recv_WHISPER)
	wWhisper.WriteByteInt(int(chat.WhisperFlagWhisper | chat.WhisperFlagRequest))
	wWhisper.WriteMapleString("spouse")
	wWhisper.WriteMapleString("psst")
	evan.client.send(wWhisper)

	spouse.client.expect(hex.EncodeToString(chat.WhisperReceive("Evan", 0, false, "psst").Bytes()))
	evan.client.expect(hex.EncodeToString(chat.WhisperResult("Spouse", true).Bytes()))

	// 2. /find on the same channel returns map ID + position.
	h.srv.mu.Lock()
	spousePos := h.srv.player(0, 210).now.Load().position
	h.srv.mu.Unlock()

	wFind := request(opcodes.Recv_WHISPER)
	wFind.WriteByteInt(int(chat.WhisperFlagLocation | chat.WhisperFlagRequest))
	wFind.WriteMapleString("Spouse")
	evan.client.send(wFind)

	evan.client.expect(hex.EncodeToString(
		chat.WhisperFindResult("Spouse", chat.FindSameChannel, 130020000, spousePos, chat.WhisperFlagLocation).Bytes(),
	))

	// 3. Buddy chat (Recv_MULTI_CHAT mode 0) delivers to mutual buddy Spouse.
	h.clock.Advance(time.Second)
	wBuddy := request(opcodes.Recv_MULTI_CHAT)
	wBuddy.WriteByteInt(int(chat.MultiChatBuddy))
	wBuddy.WriteByteInt(1)
	wBuddy.WriteInt(210)
	wBuddy.WriteMapleString("hey buddy")
	evan.client.send(wBuddy)

	spouse.client.expect(hex.EncodeToString(chat.MultiChat("Evan", "hey buddy", chat.MultiChatBuddy).Bytes()))

	// 4. Spouse chat (Recv_SPOUSE_CHAT) delivers to both Evan and Spouse.
	wSpouse := request(opcodes.Recv_SPOUSE_CHAT)
	wSpouse.WriteMapleString("Spouse")
	wSpouse.WriteMapleString("hi honey")
	evan.client.send(wSpouse)

	wantSpouse := hex.EncodeToString(chat.SpouseChat("Evan", "hi honey", true).Bytes())
	spouse.client.expect(wantSpouse)
	evan.client.expect(wantSpouse)
}
