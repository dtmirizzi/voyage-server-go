package chat

import (
	"bytes"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ---------------------------------------------------------------------------
// Golden packet byte tests derived directly from tools/PacketCreator.java
// ---------------------------------------------------------------------------

func TestChatPacketGoldenBytes(t *testing.T) {
	tests := []struct {
		name    string
		pkt     *packet.Writer
		wantHex string
	}{
		{
			// PacketCreator.getChatText(cidfrom=1001, text="Hi!", gm=false, show=0)
			// Opcode CHATTEXT (0x00A2) -> a2 00
			// int32(1001 = 0x000003E9) -> e9 03 00 00
			// bool(false)              -> 00
			// string("Hi!")            -> 03 00 48 69 21
			// byte(0)                  -> 00
			name:    "getChatText_normal",
			pkt:     ChatText(1001, "Hi!", false, BalloonNormal),
			wantHex: "a200e903000000030048692100",
		},
		{
			// PacketCreator.getChatText(cidfrom=42, text="GM", gm=true, show=1)
			// Opcode CHATTEXT (0x00A2) -> a2 00
			// int32(42 = 0x2A)         -> 2a 00 00 00
			// bool(true)               -> 01
			// string("GM")             -> 02 00 47 4d
			// byte(1)                  -> 01
			name:    "getChatText_gm_balloon_only",
			pkt:     ChatText(42, "GM", true, BalloonOnly),
			wantHex: "a2002a000000010200474d01",
		},
		{
			// PacketCreator.multiChat(name="Al", chattext="yo", mode=1)
			// Opcode MULTICHAT (0x0086) -> 86 00
			// byte(1)                   -> 01
			// string("Al")              -> 02 00 41 6c
			// string("yo")              -> 02 00 79 6f
			name:    "multiChat_party",
			pkt:     MultiChat("Al", "yo", MultiChatParty),
			wantHex: "8600010200416c0200796f",
		},
		{
			// PacketCreator.OnCoupleMessage(fiance="Eve", text="hi", spouse=true)
			// Opcode SPOUSE_CHAT (0x0088) -> 88 00
			// byte(5), string("Eve"), byte(5), string("hi")
			name:    "spouseChat_true",
			pkt:     SpouseChat("Eve", "hi", true),
			wantHex: "88000503004576650502006869",
		},
		{
			// PacketCreator.OnCoupleMessage(fiance="", text="hi", spouse=false)
			// Opcode SPOUSE_CHAT (0x0088) -> 88 00
			// byte(4), byte(1), string("hi")
			name:    "spouseChat_false",
			pkt:     SpouseChat("", "hi", false),
			wantHex: "8800040102006869",
		},
		{
			// PacketCreator.getWhisperReceive(sender="Bob", channel=0, fromAdmin=true, message="ok")
			// Opcode WHISPER (0x0087) -> 87 00
			// byte(0x02|0x10 = 0x12)  -> 12
			// string("Bob")           -> 03 00 42 6f 62
			// byte(0)                 -> 00
			// bool(true)              -> 01
			// string("ok")            -> 02 00 6f 6b
			name:    "getWhisperReceive",
			pkt:     WhisperReceive("Bob", 0, true, "ok"),
			wantHex: "8700120300426f62000102006f6b",
		},
		{
			// PacketCreator.getWhisperResult(target="Bob", success=true)
			// Opcode WHISPER (0x0087), byte(0x02|0x08 = 0x0A), string("Bob"), bool(1)
			name:    "getWhisperResult_ok",
			pkt:     WhisperResult("Bob", true),
			wantHex: "87000a0300426f6201",
		},
		{
			// PacketCreator.getWhisperBlocked(receiver="Bob", notFound=false)
			// Opcode WHISPER (0x0087), byte(0x02|0x20 = 0x22), string("Bob"), bool(0)
			name:    "getWhisperBlocked",
			pkt:     WhisperBlocked("Bob", false),
			wantHex: "8700220300426f6200",
		},
		{
			// PacketCreator.getFindResult(target="Bob", RT_SAME_CHANNEL=1, map=100000000, pos=(10,-20), LOCATION=1)
			// Opcode WHISPER (0x0087) -> 87 00
			// byte(0x01|0x08 = 0x09)  -> 09
			// string("Bob")           -> 03 00 42 6f 62
			// byte(1)                 -> 01
			// int32(100000000 = 0x05F5E100) -> 00 e1 f5 05
			// int32(10)               -> 0a 00 00 00
			// int32(-20 = 0xFFFFFFEC) -> ec ff ff ff
			name:    "getFindResult_sameChannel",
			pkt:     WhisperFindResult("Bob", FindSameChannel, 100000000, packet.Point{X: 10, Y: -20}, WhisperFlagLocation),
			wantHex: "8700090300426f620100e1f5050a000000ecffffff",
		},
		{
			// PacketCreator.getFindResult(target="Bob", RT_DIFFERENT_CHANNEL=3, ch=2, LOCATION_FRIEND=0x40)
			// byte(0x40|0x08 = 0x48), string("Bob"), byte(3), int32(2)
			name:    "getFindResult_diffChannel_friend",
			pkt:     WhisperFindResult("Bob", FindDifferentChannel, 2, packet.Point{}, WhisperFlagLocationFriend),
			wantHex: "8700480300426f620302000000",
		},
		{
			// PacketCreator.serverNotice(5, "hi")
			// Opcode SERVERMESSAGE (0x0044), byte(5), string("hi")
			name:    "serverNotice_pink",
			pkt:     ServerNotice(NoticePinkText, "hi"),
			wantHex: "44000502006869",
		},
		{
			// PacketCreator.serverNotice(4, "") -> ticker hidden: opcode 44 00, byte 04, bool 00
			name:    "serverNotice_ticker_empty",
			pkt:     ServerNotice(NoticeTicker, ""),
			wantHex: "44000400",
		},
		{
			// PacketCreator.serverNotice(4, "Hi") -> ticker shown: opcode 44 00, byte 04, bool 01, string "Hi"
			name:    "serverNotice_ticker_shown",
			pkt:     ServerNotice(NoticeTicker, "Hi"),
			wantHex: "4400040102004869",
		},
		{
			// PacketCreator.serverNotice(3, 2, "Yo", true) -> super megaphone ch2 (writes ch-1=1), ear=true
			name:    "serverNotice_superMega",
			pkt:     ServerMessage(NoticeSuperMega, 2, "Yo", false, true, 0),
			wantHex: "4400030200596f0101",
		},
		{
			// PacketCreator.serverNotice(6, "Hi") -> light blue has trailing int32(0)
			name:    "serverNotice_lightBlue",
			pkt:     ServerNotice(NoticeLightBlue, "Hi"),
			wantHex: "4400060200486900000000",
		},
		{
			// PacketCreator.serverNotice(7, "Hi", 9010000) -> NPC broadcast (9010000 = 0x00897B50)
			name:    "serverNotice_npc",
			pkt:     ServerMessage(NoticeNPC, 0, "Hi", false, false, 9010000),
			wantHex: "44000702004869507b8900",
		},
		{
			// PacketCreator.sendYellowTip("ok")
			// Opcode SET_WEEK_EVENT_MESSAGE (0x004D), byte(0xFF), string("ok"), short(0)
			name:    "sendYellowTip",
			pkt:     YellowTip("ok"),
			wantHex: "4d00ff02006f6b0000",
		},
		{
			// PacketCreator.sendHint("ok", 0, 0) -> width=max(20,40)=40 (0x28), height=5
			// Opcode PLAYER_HINT (0x00D6), string("ok"), short(40), short(5), byte(1)
			name:    "sendHint_defaultDims",
			pkt:     Hint("ok", 0, 0),
			wantHex: "d60002006f6b2800050001",
		},
		{
			// PacketCreator.enableActions()
			// Opcode STAT_CHANGED (0x001F), bool(true), int32(0)
			name:    "enableActions",
			pkt:     EnableActions(),
			wantHex: "1f000100000000",
		},
		{
			// PacketCreator.useChalkboard(cid=7, close=true)
			// Opcode CHALKBOARD (0x00A4), int32(7), byte(0)
			name:    "chalkboard_close",
			pkt:     Chalkboard(7, "", true),
			wantHex: "a4000700000000",
		},
		{
			// PacketCreator.useChalkboard(cid=7, "AFK", close=false)
			// Opcode CHALKBOARD (0x00A4), int32(7), byte(1), string("AFK")
			name:    "chalkboard_open",
			pkt:     Chalkboard(7, "AFK", false),
			wantHex: "a4000700000001030041464b",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := hex.EncodeToString(tc.pkt.Bytes())
			if got != tc.wantHex {
				t.Fatalf("bytes mismatch:\n got: %s\nwant: %s", got, tc.wantHex)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Text validation, filter, balloon, and GM visibility table tests
// ---------------------------------------------------------------------------

func TestValidateTextFilterTable(t *testing.T) {
	str127 := strings.Repeat("a", MaxChatLength)
	str128 := strings.Repeat("a", MaxChatLength+1)

	tests := []struct {
		name    string
		text    string
		isGM    bool
		wantErr error
	}{
		{name: "normal_ascii", text: "Hello Maple World!", isGM: false, wantErr: nil},
		{name: "exact_127_non_gm", text: str127, isGM: false, wantErr: nil},
		{name: "over_127_non_gm", text: str128, isGM: false, wantErr: ErrMessageTooLong},
		{name: "over_127_gm_allowed", text: str128, isGM: true, wantErr: nil},
		{name: "empty_rejected", text: "", isGM: true, wantErr: ErrEmptyMessage},
		{name: "nul_control_rejected", text: "hi\x00there", isGM: false, wantErr: ErrDisallowedControlChar},
		{name: "tab_control_rejected", text: "hi\tthere", isGM: false, wantErr: ErrDisallowedControlChar},
		{name: "esc_control_rejected", text: "hi\x1b[31m", isGM: true, wantErr: ErrDisallowedControlChar},
		{name: "crlf_allowed", text: "line1\r\nline2", isGM: false, wantErr: nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateText(tc.text, tc.isGM)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ValidateText(%q, gm=%v) = %v, want %v", tc.text, tc.isGM, err, tc.wantErr)
			}
		})
	}

	// Whispers enforce <= 127 even for GMs (WhisperHandler.java:105).
	if err := ValidateWhisperText(str127); err != nil {
		t.Fatalf("ValidateWhisperText(127) = %v, want nil", err)
	}
	if err := ValidateWhisperText(str128); !errors.Is(err, ErrMessageTooLong) {
		t.Fatalf("ValidateWhisperText(128) = %v, want ErrMessageTooLong", err)
	}

	// Control-char stripping preserves CR/LF and printable bytes.
	if got := StripControlChars("a\x00b\tc\r\nd\x1fe"); got != "abc\r\nde" {
		t.Fatalf("StripControlChars = %q, want %q", got, "abc\r\nde")
	}
}

func TestMakeMapleReadableAndVisibilityRules(t *testing.T) {
	if got := MakeMapleReadable("IllrnvvVV"); got != "iLLRnVvVv" {
		t.Fatalf("MakeMapleReadable = %q, want %q", got, "iLLRnVvVv")
	}

	// Character.isGM() is gmLevel > 1
	if IsGM(0) || IsGM(1) {
		t.Fatal("gmLevel 0 and 1 must not be GM")
	}
	if !IsGM(2) || !IsGM(6) {
		t.Fatal("gmLevel >= 2 must be GM")
	}
	if WhiteChatBackground(1, true) || WhiteChatBackground(3, false) || !WhiteChatBackground(3, true) {
		t.Fatal("WhiteChatBackground mismatch")
	}
	if !CanSeeChat(false, 0) || CanSeeChat(true, 0) || CanSeeChat(true, 1) || !CanSeeChat(true, 2) {
		t.Fatal("CanSeeChat visibility mismatch")
	}
	if !ShowsInChatLog(BalloonByte(false)) || ShowsInChatLog(BalloonByte(true)) {
		t.Fatal("balloon show-in-log rule mismatch")
	}
}

// ---------------------------------------------------------------------------
// Test harness fakes for handlers and commands
// ---------------------------------------------------------------------------

type mockPlayer struct {
	id           int32
	name         string
	gmLevel      int
	hidden       bool
	whiteChat    bool
	mapMuted     bool
	mapID        int32
	channel      int
	pos          packet.Point
	inCashShop   bool
	partnerID    int32
	hasParty     bool
	guildID      int32
	allianceID   int32
	buddies      map[int32]bool
	lastSpam     time.Time
	lastCmdMsg   string
	chalkCleared bool

	sent         [][]byte
	mapAll       [][]byte
	mapGM        [][]byte
	worldPkts    [][]byte
	channelPkts  [][]byte
	alerts       []string
	disconnected bool
}

func (m *mockPlayer) ID() int32                        { return m.id }
func (m *mockPlayer) Name() string                     { return m.name }
func (m *mockPlayer) GMLevel() int                     { return m.gmLevel }
func (m *mockPlayer) Hidden() bool                     { return m.hidden }
func (m *mockPlayer) WhiteChat() bool                  { return m.whiteChat }
func (m *mockPlayer) MapMuted() bool                   { return m.mapMuted }
func (m *mockPlayer) MapID() int32                     { return m.mapID }
func (m *mockPlayer) Channel() int                     { return m.channel }
func (m *mockPlayer) Position() packet.Point           { return m.pos }
func (m *mockPlayer) InCashShop() bool                 { return m.inCashShop }
func (m *mockPlayer) PartnerID() int32                 { return m.partnerID }
func (m *mockPlayer) HasParty() bool                   { return m.hasParty }
func (m *mockPlayer) GuildID() int32                   { return m.guildID }
func (m *mockPlayer) AllianceID() int32                { return m.allianceID }
func (m *mockPlayer) HasVisibleBuddy(cid int32) bool   { return m.buddies[cid] }
func (m *mockPlayer) LastChatSpam() time.Time          { return m.lastSpam }
func (m *mockPlayer) RecordChatSpam(now time.Time)     { m.lastSpam = now }
func (m *mockPlayer) SetLastCommandMessage(msg string) { m.lastCmdMsg = msg }
func (m *mockPlayer) ClearChalkboard()                 { m.chalkCleared = true }
func (m *mockPlayer) SendPacket(w *packet.Writer)      { m.sent = append(m.sent, w.Bytes()) }
func (m *mockPlayer) BroadcastMap(w *packet.Writer)    { m.mapAll = append(m.mapAll, w.Bytes()) }
func (m *mockPlayer) BroadcastMapGM(w *packet.Writer)  { m.mapGM = append(m.mapGM, w.Bytes()) }
func (m *mockPlayer) BroadcastWorld(w *packet.Writer)  { m.worldPkts = append(m.worldPkts, w.Bytes()) }
func (m *mockPlayer) BroadcastChannel(w *packet.Writer) {
	m.channelPkts = append(m.channelPkts, w.Bytes())
}
func (m *mockPlayer) AlertPacketEdit(reason string) { m.alerts = append(m.alerts, reason) }
func (m *mockPlayer) Disconnect()                   { m.disconnected = true }

type mockLookup struct {
	byName map[string]*mockPlayer
	byID   map[int32]*mockPlayer
}

func newMockLookup(players ...*mockPlayer) *mockLookup {
	l := &mockLookup{
		byName: make(map[string]*mockPlayer),
		byID:   make(map[int32]*mockPlayer),
	}
	for _, p := range players {
		l.byName[p.name] = p
		l.byID[p.id] = p
	}
	return l
}

func (l *mockLookup) FindByName(name string) WhisperPlayer {
	if p, ok := l.byName[name]; ok {
		return p
	}
	return nil
}

func (l *mockLookup) FindByID(id int32) WhisperPlayer {
	if p, ok := l.byID[id]; ok {
		return p
	}
	return nil
}

// ---------------------------------------------------------------------------
// GeneralChat, AdminChat, and CloseChalkboard handler tests
// ---------------------------------------------------------------------------

func TestHandleGeneralChatFlows(t *testing.T) {
	now := time.Date(2026, 12, 26, 21, 0, 0, 0, time.UTC)

	t.Run("normal_broadcast", func(t *testing.T) {
		p := &mockPlayer{id: 1001, name: "Alice", gmLevel: 0}
		in := packet.NewWriter()
		in.WriteMapleString("Hi!")
		in.WriteByteInt(0)

		out, err := HandleGeneralChat(now, p, nil, nil, packet.NewReader(in.Bytes()))
		if err != nil || out != OutcomeBroadcastAll {
			t.Fatalf("outcome = (%v, %v), want (OutcomeBroadcastAll, nil)", out, err)
		}
		if len(p.mapAll) != 1 || !bytes.Equal(p.mapAll[0], ChatText(1001, "Hi!", false, 0).Bytes()) {
			t.Fatalf("unexpected map broadcast: %x", p.mapAll)
		}
		if !p.lastSpam.Equal(now) {
			t.Fatal("expected spam timestamp to be recorded")
		}
	})

	t.Run("hidden_gm_broadcasts_gm_only_with_white_bg", func(t *testing.T) {
		p := &mockPlayer{id: 42, name: "Admin", gmLevel: 6, hidden: true, whiteChat: true}
		in := packet.NewWriter()
		in.WriteMapleString("secret")
		in.WriteByteInt(1)

		out, err := HandleGeneralChat(now, p, nil, nil, packet.NewReader(in.Bytes()))
		if err != nil || out != OutcomeBroadcastGMOnly {
			t.Fatalf("outcome = (%v, %v), want (OutcomeBroadcastGMOnly, nil)", out, err)
		}
		if len(p.mapAll) != 0 || len(p.mapGM) != 1 {
			t.Fatalf("expected GM-only broadcast, got all=%d gm=%d", len(p.mapAll), len(p.mapGM))
		}
		if !bytes.Equal(p.mapGM[0], ChatText(42, "secret", true, 1).Bytes()) {
			t.Fatalf("unexpected GM chat packet: %x", p.mapGM[0])
		}
	})

	t.Run("rate_limited_sends_enable_actions", func(t *testing.T) {
		p := &mockPlayer{id: 1, name: "Spammer", lastSpam: now.Add(-100 * time.Millisecond)}
		in := packet.NewWriter()
		in.WriteMapleString("fast")
		in.WriteByteInt(0)

		out, err := HandleGeneralChat(now, p, nil, nil, packet.NewReader(in.Bytes()))
		if err != nil || out != OutcomeRateLimited {
			t.Fatalf("outcome = (%v, %v), want (OutcomeRateLimited, nil)", out, err)
		}
		if len(p.sent) != 1 || !bytes.Equal(p.sent[0], EnableActions().Bytes()) {
			t.Fatalf("expected EnableActions packet, got %x", p.sent)
		}
	})

	t.Run("over_127_disconnects_non_gm_but_allows_gm", func(t *testing.T) {
		longText := strings.Repeat("x", 128)
		in := packet.NewWriter()
		in.WriteMapleString(longText)
		in.WriteByteInt(0)

		nonGM := &mockPlayer{id: 1, name: "Hacker", gmLevel: 1}
		out, err := HandleGeneralChat(now, nonGM, nil, nil, packet.NewReader(in.Bytes()))
		if err != nil || out != OutcomePacketEdit || !nonGM.disconnected || len(nonGM.alerts) != 1 {
			t.Fatalf("expected packet-edit disconnect for non-GM, got out=%v err=%v dc=%v", out, err, nonGM.disconnected)
		}

		gm := &mockPlayer{id: 2, name: "GM", gmLevel: 2}
		out, err = HandleGeneralChat(now, gm, nil, nil, packet.NewReader(in.Bytes()))
		if err != nil || out != OutcomeBroadcastAll || gm.disconnected {
			t.Fatalf("expected GM to bypass 127 limit, got out=%v err=%v dc=%v", out, err, gm.disconnected)
		}
	})

	t.Run("muted_map_blocks_player_not_gm", func(t *testing.T) {
		in := packet.NewWriter()
		in.WriteMapleString("hello")
		in.WriteByteInt(0)

		p := &mockPlayer{id: 1, name: "Muted", mapMuted: true}
		out, err := HandleGeneralChat(now, p, nil, nil, packet.NewReader(in.Bytes()))
		if err != nil || out != OutcomeMapMuted {
			t.Fatalf("outcome = (%v, %v), want OutcomeMapMuted", out, err)
		}
		if len(p.sent) != 1 || !bytes.Equal(p.sent[0], ServerNotice(NoticePinkText, MapMutedMessage).Bytes()) {
			t.Fatalf("expected muted notice, got %x", p.sent)
		}

		gm := &mockPlayer{id: 2, name: "GM", gmLevel: 2, mapMuted: true}
		out, err = HandleGeneralChat(now, gm, nil, nil, packet.NewReader(in.Bytes()))
		if err != nil || out != OutcomeBroadcastAll {
			t.Fatalf("expected GM to talk on muted map, got (%v, %v)", out, err)
		}
	})

	t.Run("slash_ignored_and_at_command_dispatched", func(t *testing.T) {
		p := &mockPlayer{id: 1, name: "Alice", gmLevel: 0}
		inSlash := packet.NewWriter()
		inSlash.WriteMapleString("/find Bob")
		out, err := HandleGeneralChat(now, p, nil, nil, packet.NewReader(inSlash.Bytes()))
		if err != nil || out != OutcomeIgnoredSlash {
			t.Fatalf("slash outcome = (%v, %v), want OutcomeIgnoredSlash", out, err)
		}

		d := NewDefaultDispatcher()
		cmdCtx := &CommandContext{Player: p}
		inCmd := packet.NewWriter()
		inCmd.WriteMapleString("@checkgm")
		out, err = HandleGeneralChat(now, p, d, cmdCtx, packet.NewReader(inCmd.Bytes()))
		if err != nil || out != OutcomeCommand {
			t.Fatalf("command outcome = (%v, %v), want OutcomeCommand", out, err)
		}
		if len(p.sent) != 1 || !bytes.Equal(p.sent[0], YellowTip("GM level: 0").Bytes()) {
			t.Fatalf("expected @checkgm yellow tip, got %x", p.sent)
		}
	})
}

func TestAdminChatAndChalkboard(t *testing.T) {
	in := packet.NewWriter()
	in.WriteByteInt(int(AdminScopeWorld))
	in.WriteByteInt(int(NoticeBlue))
	in.WriteMapleString("Server restart soon")

	nonGM := &mockPlayer{gmLevel: 1}
	handled, err := HandleAdminChat(nonGM, packet.NewReader(in.Bytes()))
	if err != nil || handled || len(nonGM.worldPkts) != 0 {
		t.Fatalf("non-GM should not send admin chat: handled=%v err=%v", handled, err)
	}

	gm := &mockPlayer{gmLevel: 3}
	handled, err = HandleAdminChat(gm, packet.NewReader(in.Bytes()))
	if err != nil || !handled || len(gm.worldPkts) != 1 {
		t.Fatalf("GM world admin chat failed: handled=%v err=%v pkts=%d", handled, err, len(gm.worldPkts))
	}
	if !bytes.Equal(gm.worldPkts[0], ServerNotice(NoticeBlue, "Server restart soon").Bytes()) {
		t.Fatalf("unexpected admin notice packet: %x", gm.worldPkts[0])
	}

	cb := &mockPlayer{id: 9}
	HandleCloseChalkboard(cb)
	if !cb.chalkCleared || len(cb.mapAll) != 1 || !bytes.Equal(cb.mapAll[0], Chalkboard(9, "", true).Bytes()) {
		t.Fatalf("CloseChalkboard failed: cleared=%v mapAll=%x", cb.chalkCleared, cb.mapAll)
	}
}

// ---------------------------------------------------------------------------
// Whisper, Find, MultiChat, and SpouseChat tests
// ---------------------------------------------------------------------------

func TestHandleWhisperAndFind(t *testing.T) {
	now := time.Date(2026, 12, 26, 21, 5, 0, 0, time.UTC)

	alice := &mockPlayer{id: 1, name: "Alice", gmLevel: 0, channel: 1, mapID: 100000000}
	bob := &mockPlayer{id: 2, name: "Bob", gmLevel: 0, channel: 1, mapID: 100000000, pos: packet.Point{X: 100, Y: 200}}
	carol := &mockPlayer{id: 3, name: "Carol", gmLevel: 0, channel: 3, mapID: 104000000}
	cash := &mockPlayer{id: 4, name: "Shopper", gmLevel: 0, channel: 2, inCashShop: true}
	gm := &mockPlayer{id: 5, name: "Admin", gmLevel: 6, hidden: true, channel: 1, mapID: 180000000}
	lookup := newMockLookup(alice, bob, carol, cash, gm)

	t.Run("find_same_channel", func(t *testing.T) {
		in := packet.NewWriter()
		in.WriteByteInt(int(WhisperFlagLocation | WhisperFlagRequest))
		in.WriteMapleString("Bob")

		out, err := HandleWhisper(now, alice, lookup, packet.NewReader(in.Bytes()))
		if err != nil || out != WhisperOutcomeFound {
			t.Fatalf("out=(%v,%v), want WhisperOutcomeFound", out, err)
		}
		want := WhisperFindResult("Bob", FindSameChannel, 100000000, packet.Point{X: 100, Y: 200}, WhisperFlagLocation).Bytes()
		if !bytes.Equal(alice.sent[len(alice.sent)-1], want) {
			t.Fatalf("find same channel mismatch")
		}
	})

	t.Run("find_different_channel_and_cash_shop", func(t *testing.T) {
		in := packet.NewWriter()
		in.WriteByteInt(int(WhisperFlagLocationFriend | WhisperFlagRequest))
		in.WriteMapleString("Carol")
		if _, err := HandleWhisper(now, alice, lookup, packet.NewReader(in.Bytes())); err != nil {
			t.Fatal(err)
		}
		want := WhisperFindResult("Carol", FindDifferentChannel, 2, packet.Point{}, WhisperFlagLocationFriend).Bytes()
		if !bytes.Equal(alice.sent[len(alice.sent)-1], want) {
			t.Fatalf("find diff channel mismatch")
		}

		inCS := packet.NewWriter()
		inCS.WriteByteInt(int(WhisperFlagLocation | WhisperFlagRequest))
		inCS.WriteMapleString("Shopper")
		if _, err := HandleWhisper(now, alice, lookup, packet.NewReader(inCS.Bytes())); err != nil {
			t.Fatal(err)
		}
		wantCS := WhisperFindResult("Shopper", FindCashShop, -1, packet.Point{}, WhisperFlagLocation).Bytes()
		if !bytes.Equal(alice.sent[len(alice.sent)-1], wantCS) {
			t.Fatalf("find cash shop mismatch")
		}
	})

	t.Run("find_higher_gm_returns_not_found", func(t *testing.T) {
		in := packet.NewWriter()
		in.WriteByteInt(int(WhisperFlagLocation | WhisperFlagRequest))
		in.WriteMapleString("Admin")
		out, err := HandleWhisper(now, alice, lookup, packet.NewReader(in.Bytes()))
		if err != nil || out != WhisperOutcomeNotFound {
			t.Fatalf("out=(%v,%v), want WhisperOutcomeNotFound", out, err)
		}
		want := WhisperResult("Admin", false).Bytes()
		if !bytes.Equal(alice.sent[len(alice.sent)-1], want) {
			t.Fatalf("higher GM find should look like not-found")
		}
	})

	t.Run("whisper_to_hidden_gm_delivers_but_reports_not_found", func(t *testing.T) {
		in := packet.NewWriter()
		in.WriteByteInt(int(WhisperFlagWhisper | WhisperFlagRequest))
		in.WriteMapleString("Admin")
		in.WriteMapleString("hello GM")
		out, err := HandleWhisper(now, alice, lookup, packet.NewReader(in.Bytes()))
		if err != nil || out != WhisperOutcomeSent {
			t.Fatalf("out=(%v,%v), want WhisperOutcomeSent", out, err)
		}
		wantRecv := WhisperReceive("Alice", 0, false, "hello GM").Bytes()
		if len(gm.sent) != 1 || !bytes.Equal(gm.sent[0], wantRecv) {
			t.Fatalf("GM did not receive whisper")
		}
		wantAck := WhisperResult("Admin", false).Bytes()
		if !bytes.Equal(alice.sent[len(alice.sent)-1], wantAck) {
			t.Fatalf("sender should get success=false for hidden higher GM")
		}
	})

	t.Run("blocked_whisper_hides_hidden_gm", func(t *testing.T) {
		in := packet.NewWriter()
		in.WriteByteInt(int(WhisperFlagWhisper | WhisperFlagBlocked))
		in.WriteMapleString("Alice")
		out, err := HandleWhisper(now, gm, lookup, packet.NewReader(in.Bytes()))
		if err != nil || out != WhisperOutcomeBlocked {
			t.Fatalf("out=(%v,%v), want WhisperOutcomeBlocked", out, err)
		}
		want := WhisperBlocked("Admin", true).Bytes()
		if !bytes.Equal(alice.sent[len(alice.sent)-1], want) {
			t.Fatalf("blocked whisper from hidden GM must set notFound=true")
		}
	})

	t.Run("whisper_length_over_127_disconnects_even_gm", func(t *testing.T) {
		in := packet.NewWriter()
		in.WriteByteInt(int(WhisperFlagWhisper | WhisperFlagRequest))
		in.WriteMapleString("Bob")
		in.WriteMapleString(strings.Repeat("z", 128))
		out, err := HandleWhisper(now.Add(time.Second), gm, lookup, packet.NewReader(in.Bytes()))
		if err != nil || out != WhisperOutcomePacketEdit || !gm.disconnected {
			t.Fatalf("expected packet-edit disconnect, got out=%v err=%v dc=%v", out, err, gm.disconnected)
		}
	})
}

type recordingMultiRouter struct {
	buddyCalls    int
	partyCalls    int
	guildCalls    int
	allianceCalls int
	lastText      string
	lastRecips    []int32
}

func (r *recordingMultiRouter) BuddyChat(recips []int32, _ int32, _, text string) {
	r.buddyCalls++
	r.lastRecips = recips
	r.lastText = text
}
func (r *recordingMultiRouter) PartyChat(_ int32, _, text string) { r.partyCalls++; r.lastText = text }
func (r *recordingMultiRouter) GuildChat(_, _ int32, _, text string) {
	r.guildCalls++
	r.lastText = text
}
func (r *recordingMultiRouter) AllianceChat(_, _ int32, _, text string) {
	r.allianceCalls++
	r.lastText = text
}

func TestMultiChatBuddyAndSpouseChat(t *testing.T) {
	now := time.Date(2026, 12, 26, 21, 10, 0, 0, time.UTC)
	alice := &mockPlayer{id: 1, name: "Alice", hasParty: true, guildID: 10, allianceID: 20, partnerID: 2}
	bob := &mockPlayer{id: 2, name: "Bob", buddies: map[int32]bool{1: true}}
	stranger := &mockPlayer{id: 3, name: "Stranger", buddies: map[int32]bool{}}
	lookup := newMockLookup(alice, bob, stranger)

	// DeliverBuddyChat sends only to recipients with sender visible on buddylist.
	n := DeliverBuddyChat(lookup, []int32{2, 3, 999}, 1, "Alice", "hey buddies")
	if n != 1 || len(bob.sent) != 1 || len(stranger.sent) != 0 {
		t.Fatalf("DeliverBuddyChat delivered=%d bob=%d stranger=%d", n, len(bob.sent), len(stranger.sent))
	}
	if !bytes.Equal(bob.sent[0], MultiChat("Alice", "hey buddies", MultiChatBuddy).Bytes()) {
		t.Fatalf("unexpected buddy chat packet")
	}

	// HandleMultiChat decodes recipients and routes buddy/party/guild/alliance.
	router := &recordingMultiRouter{}
	in := packet.NewWriter()
	in.WriteByteInt(int(MultiChatBuddy))
	in.WriteByteInt(2)
	in.WriteInt(2)
	in.WriteInt(3)
	in.WriteMapleString("hi all")
	out, err := HandleMultiChat(now, alice, router, packet.NewReader(in.Bytes()))
	if err != nil || out != MultiChatOutcomeDelivered || router.buddyCalls != 1 || len(router.lastRecips) != 2 {
		t.Fatalf("buddy multichat failed: out=%v err=%v calls=%d", out, err, router.buddyCalls)
	}

	// SpouseChat online -> sent to both.
	inSpouse := packet.NewWriter()
	inSpouse.WriteMapleString("Bob")
	inSpouse.WriteMapleString("love u")
	sent, err := HandleSpouseChat(alice, lookup, packet.NewReader(inSpouse.Bytes()))
	if err != nil || !sent {
		t.Fatalf("HandleSpouseChat = (%v, %v), want (true, nil)", sent, err)
	}
	wantSpouse := SpouseChat("Alice", "love u", true).Bytes()
	if !bytes.Equal(bob.sent[len(bob.sent)-1], wantSpouse) || !bytes.Equal(alice.sent[len(alice.sent)-1], wantSpouse) {
		t.Fatalf("spouse chat packet mismatch")
	}

	// SpouseChat without spouse -> pink error.
	single := &mockPlayer{id: 9, name: "Solo", partnerID: 0}
	sent, err = HandleSpouseChat(single, lookup, packet.NewReader(inSpouse.Bytes()))
	if err != nil || sent {
		t.Fatalf("single spouse chat = (%v, %v), want (false, nil)", sent, err)
	}
	if !bytes.Equal(single.sent[0], ServerNotice(NoticePinkText, "You don't have a spouse.").Bytes()) {
		t.Fatalf("unexpected no-spouse notice")
	}
}

// ---------------------------------------------------------------------------
// Command parser, dispatcher, and gm0 command tests
// ---------------------------------------------------------------------------

func TestParseCommandAndPrefixRules(t *testing.T) {
	if !IsCommand(0, "@help") || IsCommand(0, "!warp") || !IsCommand(2, "!warp") || IsCommand(2, "hello") || IsCommand(2, "") {
		t.Fatal("IsCommand prefix rules mismatch")
	}

	p, ok := ParseCommand("@Points RP Extra")
	if !ok || p.Heading != '@' || p.Name != "points" || p.RawArgs != "RP Extra" {
		t.Fatalf("ParseCommand = (%+v, %v)", p, ok)
	}
	if len(p.Args) != 2 || p.Args[0] != "rp" || p.Args[1] != "extra" {
		t.Fatalf("unexpected args: %v", p.Args)
	}
	if got := JoinArgs(p.Args, 1); got != "extra" {
		t.Fatalf("JoinArgs = %q, want %q", got, "extra")
	}

	p2, ok := ParseCommand("@time")
	if !ok || p2.Name != "time" || p2.RawArgs != "" || len(p2.Args) != 0 {
		t.Fatalf("ParseCommand(@time) = (%+v, %v)", p2, ok)
	}
}

type mockCommandEnv struct {
	busy          bool
	openedNPC     int32
	openedScript  string
	disposed      bool
	expToggled    bool
	remainingAP   int
	stats         map[StatKind]int
	assignedKind  StatKind
	assignedAmt   int
	assignSuccess bool
	rp, vp        int
	rates         RateInfo
	dropCount     int
	dropLimit     int
	online        []OnlineChannel
	stubCalled    string
}

func (e *mockCommandEnv) TryAcquire() bool                { return !e.busy }
func (e *mockCommandEnv) Release()                        {}
func (e *mockCommandEnv) OpenNPC(id int32, script string) { e.openedNPC = id; e.openedScript = script }
func (e *mockCommandEnv) DisposeScripts()                 { e.disposed = true }
func (e *mockCommandEnv) ToggleExpGain()                  { e.expToggled = true }
func (e *mockCommandEnv) RemainingAP() int                { return e.remainingAP }
func (e *mockCommandEnv) StatValue(k StatKind) int        { return e.stats[k] }
func (e *mockCommandEnv) AssignStat(k StatKind, amt int) bool {
	e.assignedKind = k
	e.assignedAmt = amt
	return e.assignSuccess
}
func (e *mockCommandEnv) RewardPoints() int               { return e.rp }
func (e *mockCommandEnv) VotePoints() int                 { return e.vp }
func (e *mockCommandEnv) Rates() RateInfo                 { return e.rates }
func (e *mockCommandEnv) MapDropCount() int               { return e.dropCount }
func (e *mockCommandEnv) MapItemLimit() int               { return e.dropLimit }
func (e *mockCommandEnv) OnlineChannels() []OnlineChannel { return e.online }
func (e *mockCommandEnv) HandleGameCommand(name string, _ *CommandContext, _ []string) bool {
	e.stubCalled = name
	return true
}

func decodeYellowTip(t *testing.T, raw []byte) string {
	t.Helper()
	r := packet.NewReader(raw)
	if opcodes.SendOpcode(r.ReadShort()) != opcodes.Send_SET_WEEK_EVENT_MESSAGE {
		t.Fatalf("expected SET_WEEK_EVENT_MESSAGE, got %x", raw)
	}
	_ = r.ReadUnsignedByte()
	return r.ReadLengthPrefixedString()
}

func decodeHint(t *testing.T, raw []byte) string {
	t.Helper()
	r := packet.NewReader(raw)
	if opcodes.SendOpcode(r.ReadShort()) != opcodes.Send_PLAYER_HINT {
		t.Fatalf("expected PLAYER_HINT, got %x", raw)
	}
	return r.ReadLengthPrefixedString()
}

func decodeServerNotice(t *testing.T, raw []byte) (NoticeType, string) {
	t.Helper()
	r := packet.NewReader(raw)
	if opcodes.SendOpcode(r.ReadShort()) != opcodes.Send_SERVERMESSAGE {
		t.Fatalf("expected SERVERMESSAGE, got %x", raw)
	}
	nt := NoticeType(r.ReadUnsignedByte())
	return nt, r.ReadLengthPrefixedString()
}

func TestDispatcherGuardsAndGM0Commands(t *testing.T) {
	d := NewDefaultDispatcher()
	d.Register(3, "GM test command.", func(ctx *CommandContext, _ []string) {
		ctx.YellowMessage("gm-ok")
	}, "gmtest")

	fixedNow := time.Date(2026, 12, 26, 14, 5, 9, 0, time.UTC)
	started := fixedNow.Add(-(2*24*time.Hour + 3*time.Hour + 4*time.Minute + 5*time.Second))

	newCtx := func(gmLevel int) (*mockPlayer, *mockCommandEnv, *CommandContext) {
		p := &mockPlayer{id: 1, name: "Alice", gmLevel: gmLevel, mapID: 100000000}
		env := &mockCommandEnv{
			remainingAP:   25,
			stats:         map[StatKind]int{StatStr: 10, StatDex: 5, StatInt: 4, StatLuk: 4},
			assignSuccess: true,
			rp:            150,
			vp:            42,
			dropCount:     50,
			dropLimit:     200,
			rates: RateInfo{
				WorldExpRate: 2, WorldMesoRate: 3, WorldDropRate: 4, WorldBossDropRate: 5,
				WorldQuestRate: 2, WorldTravelRate: 1, UseQuestRate: true,
				RawExpRate: 1, RawMesoRate: 1, RawDropRate: 1,
				CouponExpRate: 2, CouponMesoRate: 1, CouponDropRate: 1,
				EffectiveExpRate: 4, EffectiveMesoRate: 3, EffectiveDropRate: 4, EffectiveBossDropRate: 5,
				HasNoviceExpRate: true,
			},
			online: []OnlineChannel{
				{
					ChannelID: 1,
					Players: []OnlinePlayer{
						{Name: "Illrn", GMLevel: 0, MapName: "Henesys"},
						{Name: "SecretGM", GMLevel: 6, MapName: "GM Map"},
					},
				},
			},
		}
		ctx := &CommandContext{
			Player:        p,
			Lock:          env,
			NPCs:          env,
			Disposer:      env,
			ExpToggle:     env,
			Stats:         env,
			Points:        env,
			Rates:         env,
			Drops:         env,
			Online:        env,
			GameStub:      env,
			ServerStarted: started,
			Now:           func() time.Time { return fixedNow },
		}
		return p, env, ctx
	}

	t.Run("busy_jail_unknown_forbidden", func(t *testing.T) {
		p, env, ctx := newCtx(0)
		env.busy = true
		if st := d.Execute(ctx, "@time"); st != CommandBusy {
			t.Fatalf("status = %v, want CommandBusy", st)
		}
		env.busy = false

		p.mapID = JailMapID
		if st := d.Execute(ctx, "@time"); st != CommandInJail {
			t.Fatalf("status = %v, want CommandInJail", st)
		}
		p.mapID = 100000000

		if st := d.Execute(ctx, "@nosuchcmd"); st != CommandUnknown {
			t.Fatalf("status = %v, want CommandUnknown", st)
		}
		if got := decodeYellowTip(t, p.sent[len(p.sent)-1]); !strings.Contains(got, "nosuchcmd") {
			t.Fatalf("unexpected unknown msg: %q", got)
		}

		if st := d.Execute(ctx, "@gmtest"); st != CommandForbidden {
			t.Fatalf("status = %v, want CommandForbidden", st)
		}
	})

	t.Run("help_credits_checkgm_time_uptime", func(t *testing.T) {
		p, env, ctx := newCtx(3)

		if d.Execute(ctx, "@help") != CommandExecuted || env.openedNPC != StewardNPCID || env.openedScript != "commands" {
			t.Fatalf("@help did not open Steward/commands: npc=%d script=%q", env.openedNPC, env.openedScript)
		}
		// Fallback when NPCOpener is nil.
		ctx.NPCs = nil
		if d.Execute(ctx, "@commands") != CommandExecuted {
			t.Fatal("@commands fallback failed")
		}
		if got := decodeYellowTip(t, p.sent[len(p.sent)-1]); !strings.Contains(got, "@help") || !strings.Contains(got, "@str") {
			t.Fatalf("unexpected @commands fallback text: %q", got)
		}
		ctx.NPCs = env

		if d.Execute(ctx, "@credits") != CommandExecuted || env.openedNPC != HeracleNPCID || env.openedScript != "credits" {
			t.Fatalf("@credits did not open Heracle/credits")
		}

		if d.Execute(ctx, "@checkgm") != CommandExecuted {
			t.Fatal("@checkgm failed")
		}
		if got := decodeYellowTip(t, p.sent[len(p.sent)-1]); got != "GM level: 3" {
			t.Fatalf("@checkgm = %q, want %q", got, "GM level: 3")
		}

		if d.Execute(ctx, "@time") != CommandExecuted {
			t.Fatal("@time failed")
		}
		if got := decodeYellowTip(t, p.sent[len(p.sent)-1]); got != "Voyage-Server Time: 14:05:09" {
			t.Fatalf("@time = %q", got)
		}

		if d.Execute(ctx, "@uptime") != CommandExecuted {
			t.Fatal("@uptime failed")
		}
		wantUp := "Server has been online for 2 days 3 hours 4 minutes and 5 seconds."
		if got := decodeYellowTip(t, p.sent[len(p.sent)-1]); got != wantUp {
			t.Fatalf("@uptime = %q, want %q", got, wantUp)
		}
	})

	t.Run("points_variants", func(t *testing.T) {
		p, _, ctx := newCtx(0)
		cases := []struct {
			cmd  string
			want string
		}{
			{"@points", "RewardPoints: 150 | VotePoints: 42"},
			{"@points rp", "RewardPoints: 150"},
			{"@points vp", "VotePoints: 42"},
			{"@points all", "RewardPoints: 150 | VotePoints: 42"},
			{"@points a b c", "Syntax: @points (rp|vp|all)"},
		}
		for _, tc := range cases {
			d.Execute(ctx, tc.cmd)
			if got := decodeYellowTip(t, p.sent[len(p.sent)-1]); got != tc.want {
				t.Fatalf("%s = %q, want %q", tc.cmd, got, tc.want)
			}
		}
	})

	t.Run("stat_ap_commands", func(t *testing.T) {
		p, env, ctx := newCtx(0)

		d.Execute(ctx, "@str 10")
		if env.assignedKind != StatStr || env.assignedAmt != 10 {
			t.Fatalf("@str 10 assigned (%v, %d)", env.assignedKind, env.assignedAmt)
		}
		// Clamps to remainingAP (25).
		d.Execute(ctx, "@dex 100")
		if env.assignedKind != StatDex || env.assignedAmt != 25 {
			t.Fatalf("@dex 100 assigned (%v, %d), want (StatDex, 25)", env.assignedKind, env.assignedAmt)
		}
		// No arg distributes up to remainingAP / MaxAP-current.
		d.Execute(ctx, "@int")
		if env.assignedKind != StatInt || env.assignedAmt != 25 {
			t.Fatalf("@int assigned (%v, %d), want (StatInt, 25)", env.assignedKind, env.assignedAmt)
		}
		// Invalid number sends blue dropMessage.
		d.Execute(ctx, "@luk abc")
		nt, msg := decodeServerNotice(t, p.sent[len(p.sent)-1])
		if nt != NoticeBlue || msg != "That is not a valid number!" {
			t.Fatalf("@luk abc = (%v, %q)", nt, msg)
		}
		// Failed assignment sends AP cap message.
		env.assignSuccess = false
		d.Execute(ctx, "@str 5")
		nt, msg = decodeServerNotice(t, p.sent[len(p.sent)-1])
		if nt != NoticeBlue || !strings.Contains(msg, "32767") {
			t.Fatalf("failed @str = (%v, %q)", nt, msg)
		}
	})

	t.Run("rates_showrates_droplimit_dispose_toggleexp_online_stub", func(t *testing.T) {
		p, env, ctx := newCtx(0)

		d.Execute(ctx, "@rates")
		ratesMsg := decodeHint(t, p.sent[len(p.sent)-1])
		if !strings.Contains(ratesMsg, "EXP Rate: #e#b4x#k#n - novice rate") || !strings.Contains(ratesMsg, "QUEST Rate: #e#b2x#k#n") {
			t.Fatalf("unexpected @rates hint:\n%s", ratesMsg)
		}

		d.Execute(ctx, "@showrates")
		showMsg := decodeHint(t, p.sent[len(p.sent)-1])
		if !strings.Contains(showMsg, "Coupon EXP Rate: #k2x#k") || !strings.Contains(showMsg, "World TRAVEL Rate: #e#b1x#k#n") {
			t.Fatalf("unexpected @showrates hint:\n%s", showMsg)
		}

		// Below 75% -> blue (#b); at/above 75% -> red (#r).
		d.Execute(ctx, "@droplimit")
		if got := decodeHint(t, p.sent[len(p.sent)-1]); got != "Current drop count: #b50#k / #e200#n" {
			t.Fatalf("@droplimit low = %q", got)
		}
		env.dropCount = 150
		d.Execute(ctx, "@droplimit")
		if got := decodeHint(t, p.sent[len(p.sent)-1]); got != "Current drop count: #r150#k / #e200#n" {
			t.Fatalf("@droplimit high = %q", got)
		}

		d.Execute(ctx, "@toggleexp")
		if !env.expToggled {
			t.Fatal("@toggleexp did not call ToggleExpGain")
		}

		d.Execute(ctx, "@dispose")
		if !env.disposed {
			t.Fatal("@dispose did not call DisposeScripts")
		}
		if !bytes.Equal(p.sent[len(p.sent)-2], EnableActions().Bytes()) {
			t.Fatal("@dispose did not send EnableActions")
		}
		nt, msg := decodeServerNotice(t, p.sent[len(p.sent)-1])
		if nt != NoticePinkText || msg != "You've been disposed." {
			t.Fatalf("@dispose message = (%v, %q)", nt, msg)
		}

		// @online skips GMs and formats names with MakeMapleReadable.
		before := len(p.sent)
		d.Execute(ctx, "@online")
		onlinePkts := p.sent[before:]
		if len(onlinePkts) != 2 {
			t.Fatalf("@online sent %d packets, want 2 (header + 1 non-GM player)", len(onlinePkts))
		}
		if got := decodeYellowTip(t, onlinePkts[0]); got != "Players in Channel 1:" {
			t.Fatalf("@online header = %q", got)
		}
		if _, got := decodeServerNotice(t, onlinePkts[1]); got != " >> iLLRn is at Henesys." {
			t.Fatalf("@online player line = %q", got)
		}

		// Game-state stub command delegates to GameStub.
		d.Execute(ctx, "@bosshp")
		if env.stubCalled != "bosshp" {
			t.Fatalf("@bosshp did not invoke GameStub, got %q", env.stubCalled)
		}
	})
}
