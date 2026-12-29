package testclient

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/movement"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	// DefaultMACs is a synthetic client MAC address string matching
	// net/server/handlers/login/CharSelectedHandler.java.
	DefaultMACs = "00-11-22-33-44-55"

	// DefaultHost matches net/server/coordinator/session/Hwid.java
	// VALID_HOST_STRING_PATTERN (12 hex digits + "_" + 8 hex digits).
	DefaultHost = "001122334455_01020304"

	// DefaultMoveStance is the default standing/walking stance byte used by Move.
	DefaultMoveStance int8 = 2

	// DefaultMoveDuration is the movement step duration (ms) used by Move.
	DefaultMoveDuration int16 = 120
)

// ServerIP is the parsed Send_SERVER_IP (0x0C) handoff packet sent by the login
// server after character selection.
// Port of tools/PacketCreator.java:getServerIP.
type ServerIP struct {
	ErrorCode uint16
	IP        net.IP
	Port      uint16
	CharID    int32
}

// Addr returns the "ip:port" dial address encoded in the packet.
func (s *ServerIP) Addr() string {
	return net.JoinHostPort(s.IP.String(), strconv.Itoa(int(s.Port)))
}

// ReceivedPacket holds one decrypted server-to-client packet collected during a
// multi-packet exchange such as entering the world.
type ReceivedPacket struct {
	Opcode  opcodes.SendOpcode
	Payload []byte
}

// MoveBroadcast is a parsed Send_MOVE_PLAYER (0xB9) packet broadcast to other
// players on the same map.
// Port of tools/PacketCreator.java:movePlayer.
type MoveBroadcast struct {
	CharID      int32
	StartX      int16
	StartY      int16
	Commands    []movement.Command
	RawMovement []byte
}

// ChatMessage is a parsed Send_CHATTEXT (0xA2) map chat broadcast packet.
// Port of tools/PacketCreator.java:getChatText.
type ChatMessage struct {
	CharID  int32
	WhiteBG bool
	Text    string
	Show    byte
}

// E2ESessionCapture extends SessionCapture with the channel server address and
// handshake metadata so a full login -> channel -> move -> chat session can be
// written to testclient/captures/go_e2e.json while remaining readable by ReadCapture.
type E2ESessionCapture struct {
	SessionCapture
	ChannelAddr  string        `json:"channel_addr,omitempty"`
	ChannelHello *CaptureHello `json:"channel_hello,omitempty"`
}

// BuildCharSelectPayload builds a Recv_CHAR_SELECT (0x13) payload.
// Port of net/server/handlers/login/CharSelectedHandler.java.
func BuildCharSelectPayload(charID int32, macs, host string) []byte {
	if macs == "" {
		macs = DefaultMACs
	}
	if host == "" {
		host = DefaultHost
	}
	w := packet.NewWriter()
	w.WriteInt(charID)
	w.WriteMapleString(macs)
	w.WriteMapleString(host)
	return w.Bytes()
}

// BuildCharSelectWithPICPayload builds a Recv_CHAR_SELECT_WITH_PIC (0x1E) payload.
// Port of net/server/handlers/login/CharSelectedWithPicHandler.java.
func BuildCharSelectWithPICPayload(pic string, charID int32, macs, host string) []byte {
	if macs == "" {
		macs = DefaultMACs
	}
	if host == "" {
		host = DefaultHost
	}
	w := packet.NewWriter()
	w.WriteMapleString(pic)
	w.WriteInt(charID)
	w.WriteMapleString(macs)
	w.WriteMapleString(host)
	return w.Bytes()
}

// ParseServerIP parses a Send_SERVER_IP (0x0C) payload.
// Port of tools/PacketCreator.java:getServerIP.
func ParseServerIP(payload []byte) (out *ServerIP, err error) {
	defer packet.Recover(&err)

	r := packet.NewReader(payload)
	code := uint16(r.ReadShort())
	ipBytes := r.ReadBytes(4)
	port := uint16(r.ReadShort())
	charID := r.ReadInt()
	return &ServerIP{
		ErrorCode: code,
		IP:        net.IPv4(ipBytes[0], ipBytes[1], ipBytes[2], ipBytes[3]),
		Port:      port,
		CharID:    charID,
	}, nil
}

// SelectChar sends Recv_CHAR_SELECT on a logged-in login connection and parses
// the returned Send_SERVER_IP handoff packet.
func (c *Client) SelectChar(ctx context.Context, charID int32, macs, host string) (*ServerIP, error) {
	payload := BuildCharSelectPayload(charID, macs, host)
	if err := c.SendContext(ctx, opcodes.Recv_CHAR_SELECT, payload); err != nil {
		return nil, err
	}
	_, body, err := c.Expect(ctx, opcodes.Send_SERVER_IP)
	if err != nil {
		return nil, err
	}
	return ParseServerIP(body)
}

// SelectCharWithPIC sends Recv_CHAR_SELECT_WITH_PIC on a logged-in login
// connection and parses the returned Send_SERVER_IP handoff packet.
func (c *Client) SelectCharWithPIC(ctx context.Context, pic string, charID int32, macs, host string) (*ServerIP, error) {
	payload := BuildCharSelectWithPICPayload(pic, charID, macs, host)
	if err := c.SendContext(ctx, opcodes.Recv_CHAR_SELECT_WITH_PIC, payload); err != nil {
		return nil, err
	}
	_, body, err := c.Expect(ctx, opcodes.Send_SERVER_IP)
	if err != nil {
		return nil, err
	}
	return ParseServerIP(body)
}

// BuildPlayerLoggedInPayload builds the Recv_PLAYER_LOGGEDIN (0x14) migration
// packet sent immediately after completing the channel handshake.
// Port of net/server/channel/handlers/PlayerLoggedinHandler.java:handlePacket
// and server/channel/migrate.go:handleLoggedIn.
func BuildPlayerLoggedInPayload(charID int32) []byte {
	w := packet.NewWriter()
	w.WriteInt(charID)
	return w.Bytes()
}

// Migrate sends Recv_PLAYER_LOGGEDIN for charID on a channel connection.
func (c *Client) Migrate(ctx context.Context, charID int32) error {
	return c.SendContext(ctx, opcodes.Recv_PLAYER_LOGGEDIN, BuildPlayerLoggedInPayload(charID))
}

// DialChannel connects to a channel server at addr, completes the Voyage/MapleAES
// hello handshake, and sends the Recv_PLAYER_LOGGEDIN migration packet for charID.
func DialChannel(ctx context.Context, addr string, charID int32, opts ...Option) (*Client, error) {
	c, err := Dial(ctx, addr, opts...)
	if err != nil {
		return nil, err
	}
	if err := c.Migrate(ctx, charID); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("testclient: channel migrate char %d: %w", charID, err)
	}
	return c, nil
}

// ReceiveEnterWorld reads the channel enter-world packet burst until the server
// stays quiet for quiet (or ctx expires). Auto-pongs Send_PING if enabled.
func (c *Client) ReceiveEnterWorld(ctx context.Context, quiet time.Duration) ([]ReceivedPacket, error) {
	if quiet <= 0 {
		quiet = 200 * time.Millisecond
	}
	var pkts []ReceivedPacket
	for {
		// Wait longer for the very first packet (DB + map load), then use quiet.
		wait := quiet
		if len(pkts) == 0 {
			wait = max(quiet, 3*time.Second)
		}
		readCtx, cancel := context.WithTimeout(ctx, wait)
		op, body, err := c.RecvContext(readCtx)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return pkts, ctx.Err()
			}
			if errors.Is(err, context.DeadlineExceeded) && len(pkts) > 0 {
				return pkts, nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() && len(pkts) > 0 {
				return pkts, nil
			}
			return pkts, err
		}
		if op == opcodes.Send_PING && c.opts.autoPong {
			if err := c.SendContext(ctx, opcodes.Recv_PONG, nil); err != nil {
				return pkts, fmt.Errorf("testclient: auto-pong: %w", err)
			}
			continue
		}
		pkts = append(pkts, ReceivedPacket{Opcode: op, Payload: body})
	}
}

// RecvUntil reads packets until one with opcode want arrives, skipping other
// packets (and auto-responding to Send_PING when enabled).
func (c *Client) RecvUntil(ctx context.Context, want opcodes.SendOpcode) ([]byte, error) {
	for {
		op, body, err := c.RecvContext(ctx)
		if err != nil {
			return nil, err
		}
		if op == want {
			return body, nil
		}
		if op == opcodes.Send_PING && c.opts.autoPong {
			if err := c.SendContext(ctx, opcodes.Recv_PONG, nil); err != nil {
				return nil, fmt.Errorf("testclient: auto-pong: %w", err)
			}
		}
	}
}

// BuildMovePlayerPayload builds a Recv_MOVE_PLAYER (0x29) payload:
// 5 skipped header bytes (field key + CRC), startX, startY, and encoded movement commands.
// Port of net/server/channel/handlers/MovePlayerHandler.java:handlePacket.
func BuildMovePlayerPayload(startX, startY int16, cmds []movement.Command) ([]byte, error) {
	w := packet.NewWriter()
	w.WriteZeroBytes(5) // field key + crc skipped by MovePlayerHandler
	w.WriteShort(int(startX))
	w.WriteShort(int(startY))
	if err := movement.Encode(w, cmds); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

// Move sends a single-step Recv_MOVE_PLAYER moving the player to (x, y).
func (c *Client) Move(ctx context.Context, x, y int16) error {
	return c.MoveFrom(ctx, x, y, x, y, 0, DefaultMoveStance)
}

// MoveFrom sends a single-step Recv_MOVE_PLAYER from (startX, startY) to (x, y)
// with the given foothold and stance.
func (c *Client) MoveFrom(ctx context.Context, startX, startY, x, y, foothold int16, stance int8) error {
	cmds := []movement.Command{
		movement.AbsoluteMove{
			Type:     movement.Normal,
			Pos:      packet.Point{X: int32(x), Y: int32(y)},
			Foothold: foothold,
			Stance:   stance,
			Duration: DefaultMoveDuration,
		},
	}
	return c.MoveCommands(ctx, startX, startY, cmds)
}

// MoveCommands sends Recv_MOVE_PLAYER with an explicit movement command list.
func (c *Client) MoveCommands(ctx context.Context, startX, startY int16, cmds []movement.Command) error {
	payload, err := BuildMovePlayerPayload(startX, startY, cmds)
	if err != nil {
		return err
	}
	return c.SendContext(ctx, opcodes.Recv_MOVE_PLAYER, payload)
}

// ParseMovePlayer parses a Send_MOVE_PLAYER (0xB9) broadcast payload.
// Port of tools/PacketCreator.java:movePlayer.
func ParseMovePlayer(payload []byte) (out *MoveBroadcast, err error) {
	defer packet.Recover(&err)

	r := packet.NewReader(payload)
	charID := r.ReadInt()
	startX := r.ReadShort()
	startY := r.ReadShort()
	raw := r.Bytes()
	cmds, err := movement.Parse(r)
	if err != nil {
		return nil, err
	}
	return &MoveBroadcast{
		CharID:      charID,
		StartX:      startX,
		StartY:      startY,
		Commands:    cmds,
		RawMovement: raw,
	}, nil
}

// BuildGeneralChatPayload builds a Recv_GENERAL_CHAT (0x31) payload.
// Port of net/server/channel/handlers/GeneralChatHandler.java:handlePacket.
func BuildGeneralChatPayload(text string, show byte) []byte {
	w := packet.NewWriter()
	w.WriteMapleString(text)
	w.WriteByteInt(int(show))
	return w.Bytes()
}

// Chat sends a Recv_GENERAL_CHAT packet with normal chat-box + balloon visibility.
func (c *Client) Chat(ctx context.Context, text string) error {
	return c.ChatWithShow(ctx, text, chat.BalloonNormal)
}

// ChatWithShow sends a Recv_GENERAL_CHAT packet with an explicit show byte.
func (c *Client) ChatWithShow(ctx context.Context, text string, show byte) error {
	return c.SendContext(ctx, opcodes.Recv_GENERAL_CHAT, BuildGeneralChatPayload(text, show))
}

// ParseChatText parses a Send_CHATTEXT (0xA2) payload.
// Port of tools/PacketCreator.java:getChatText.
func ParseChatText(payload []byte) (msg *ChatMessage, err error) {
	defer packet.Recover(&err)

	r := packet.NewReader(payload)
	return &ChatMessage{
		CharID:  r.ReadInt(),
		WhiteBG: r.ReadUnsignedByte() != 0,
		Text:    r.ReadLengthPrefixedString(),
		Show:    r.ReadUnsignedByte(),
	}, nil
}

// SpawnedNPC is the parsed Send_SPAWN_NPC (0x101) payload.
// Port of tools/PacketCreator.java:spawnNPC.
type SpawnedNPC struct {
	OID       int32
	ID        int32
	X         int16
	Y         int16
	FacesLeft bool
	Foothold  int16
	Rx0       int16
	Rx1       int16
	MiniMap   bool
}

// ParseSpawnNPC parses a Send_SPAWN_NPC (0x101) payload.
func ParseSpawnNPC(payload []byte) (out *SpawnedNPC, err error) {
	defer packet.Recover(&err)

	r := packet.NewReader(payload)
	return &SpawnedNPC{
		OID:       r.ReadInt(),
		ID:        r.ReadInt(),
		X:         r.ReadShort(),
		Y:         r.ReadShort(),
		FacesLeft: r.ReadUnsignedByte() != 0,
		Foothold:  r.ReadShort(),
		Rx0:       r.ReadShort(),
		Rx1:       r.ReadShort(),
		MiniMap:   r.ReadUnsignedByte() != 0,
	}, nil
}

// SpawnedMonster holds the header fields of Send_SPAWN_MONSTER (0xEC) or
// Send_SPAWN_MONSTER_CONTROL (0xEE).
// Port of tools/PacketCreator.java:spawnMonsterInternal.
type SpawnedMonster struct {
	OID      int32
	Control  uint8
	MobID    int32
	X        int16
	Y        int16
	Stance   uint8
	Foothold int16
}

// ParseSpawnMonster parses the leading fields of Send_SPAWN_MONSTER (0xEC) or
// Send_SPAWN_MONSTER_CONTROL (0xEE).
func ParseSpawnMonster(op opcodes.SendOpcode, payload []byte) (out *SpawnedMonster, err error) {
	defer packet.Recover(&err)

	r := packet.NewReader(payload)
	if op == opcodes.Send_SPAWN_MONSTER_CONTROL {
		_ = r.ReadUnsignedByte() // control mode (1=normal, 2=aggro)
	}
	m := &SpawnedMonster{
		OID:     r.ReadInt(),
		Control: r.ReadUnsignedByte(),
		MobID:   r.ReadInt(),
	}
	if r.Available() >= 23 {
		r.Skip(16) // 4x int32 status masks
		m.X = r.ReadShort()
		m.Y = r.ReadShort()
		m.Stance = r.ReadUnsignedByte()
		m.Foothold = r.ReadShort()
	}
	return m, nil
}

// NPCTalkDialog is the parsed Send_NPC_TALK (0x130) payload.
// Port of Voyage-Client/src/net/channel/quests.js and script/packets.go.
type NPCTalkDialog struct {
	SpeakerType uint8
	NPCID       int32
	MsgType     uint8
	Speaker     uint8
	Text        string
	Prev        bool
	Next        bool
}

// ParseNPCTalk parses a Send_NPC_TALK (0x130) payload.
func ParseNPCTalk(payload []byte) (out *NPCTalkDialog, err error) {
	defer packet.Recover(&err)

	r := packet.NewReader(payload)
	d := &NPCTalkDialog{
		SpeakerType: r.ReadUnsignedByte(),
		NPCID:       r.ReadInt(),
		MsgType:     r.ReadUnsignedByte(),
		Speaker:     r.ReadUnsignedByte(),
	}
	if d.MsgType == 0 && (d.Speaker&4) != 0 {
		d.NPCID = r.ReadInt()
	}
	if d.MsgType == 0x0E {
		_ = r.ReadInt()
	}
	d.Text = r.ReadLengthPrefixedString()
	if d.MsgType == 0 && r.Available() >= 2 {
		d.Prev = r.ReadUnsignedByte() == 1
		d.Next = r.ReadUnsignedByte() == 1
	}
	return d, nil
}

// BuildNPCTalkPayload builds a Recv_NPC_TALK (0x3A) payload.
// Port of net/server/channel/handlers/NPCTalkHandler.java and Voyage-Client/src/net/channel/quests.js.
func BuildNPCTalkPayload(oid int32, pos packet.Point) []byte {
	w := packet.NewWriter()
	w.WriteInt(oid)
	w.WritePos(pos)
	return w.Bytes()
}

// NPCTalk clicks the NPC with object ID oid at position pos.
func (c *Client) NPCTalk(ctx context.Context, oid int32, pos packet.Point) error {
	return c.SendContext(ctx, opcodes.Recv_NPC_TALK, BuildNPCTalkPayload(oid, pos))
}

// BuildNPCTalkMorePayload builds a Recv_NPC_TALK_MORE (0x3C) payload.
// Port of net/server/channel/handlers/NPCMoreTalkHandler.java and Voyage-Client/src/net/channel/quests.js.
func BuildNPCTalkMorePayload(lastType, action int8, selection *int32) []byte {
	w := packet.NewWriter()
	w.WriteByteInt(int(lastType))
	w.WriteByteInt(int(action))
	if selection != nil {
		w.WriteInt(*selection)
	}
	return w.Bytes()
}

// NPCTalkMore sends an answer to an open NPC dialog.
func (c *Client) NPCTalkMore(ctx context.Context, lastType, action int8, selection *int32) error {
	return c.SendContext(ctx, opcodes.Recv_NPC_TALK_MORE, BuildNPCTalkMorePayload(lastType, action, selection))
}

// AttackTarget describes one monster hit in a Recv_CLOSE_RANGE_ATTACK (0x2C) packet.
type AttackTarget struct {
	OID     int32
	Pos     packet.Point
	Delay   int16
	Damages []int32
}

// CloseRangeAttackRequest configures a Recv_CLOSE_RANGE_ATTACK (0x2C) packet.
type CloseRangeAttackRequest struct {
	Skill       int32
	Display     uint8
	Stance      uint16
	FacingLeft  bool
	AttackType  uint8
	Speed       uint8
	Tick        int32
	Lines       uint8
	Targets     []AttackTarget
	AttackerPos packet.Point
}

// BuildCloseRangeAttackPayload builds a Recv_CLOSE_RANGE_ATTACK (0x2C) payload
// matching Voyage-Client/src/net/channel/players.js and AbstractDealDamageHandler.java.
func BuildCloseRangeAttackPayload(req CloseRangeAttackRequest) []byte {
	lines := req.Lines
	if lines == 0 {
		lines = 1
	}
	speed := req.Speed
	if speed == 0 {
		speed = 4
	}
	w := packet.NewWriter()
	w.WriteByteInt(0)
	w.WriteByteInt((len(req.Targets) << 4) | int(lines&0x0F))
	w.WriteInt(req.Skill)
	w.WriteZeroBytes(8)
	w.WriteByteInt(int(req.Display))
	action := req.Stance & 0x7FFF
	if req.FacingLeft {
		action |= 0x8000
	}
	w.WriteShort(int(action))
	w.WriteByteInt(int(req.AttackType))
	w.WriteByteInt(int(speed))
	w.WriteInt(req.Tick)
	for _, tgt := range req.Targets {
		w.WriteInt(tgt.OID)
		w.WriteZeroBytes(4)
		w.WritePos(tgt.Pos)
		w.WritePos(tgt.Pos)
		w.WriteShort(int(tgt.Delay))
		for _, dmg := range tgt.Damages {
			w.WriteInt(dmg)
		}
		w.WriteInt(0) // per-target CRC trailer
	}
	w.WritePos(req.AttackerPos)
	return w.Bytes()
}

// CloseRangeAttack sends a Recv_CLOSE_RANGE_ATTACK (0x2C) packet.
func (c *Client) CloseRangeAttack(ctx context.Context, req CloseRangeAttackRequest) error {
	return c.SendContext(ctx, opcodes.Recv_CLOSE_RANGE_ATTACK, BuildCloseRangeAttackPayload(req))
}

// Drain reads packets until the connection stays quiet for quiet (using firstWait
// before the very first packet). Auto-pongs Send_PING when enabled.
func (c *Client) Drain(ctx context.Context, firstWait, quiet time.Duration) ([]ReceivedPacket, error) {
	if firstWait <= 0 {
		firstWait = 200 * time.Millisecond
	}
	if quiet <= 0 {
		quiet = 100 * time.Millisecond
	}
	var pkts []ReceivedPacket
	for {
		wait := quiet
		if len(pkts) == 0 {
			wait = firstWait
		}
		readCtx, cancel := context.WithTimeout(ctx, wait)
		op, body, err := c.RecvContext(readCtx)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return pkts, ctx.Err()
			}
			if errors.Is(err, context.DeadlineExceeded) {
				return pkts, nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return pkts, nil
			}
			return pkts, err
		}
		if op == opcodes.Send_PING && c.opts.autoPong {
			if err := c.SendContext(ctx, opcodes.Recv_PONG, nil); err != nil {
				return pkts, fmt.Errorf("testclient: auto-pong: %w", err)
			}
			continue
		}
		pkts = append(pkts, ReceivedPacket{Opcode: op, Payload: body})
	}
}

// SnapshotE2E builds an E2ESessionCapture from all exchanges recorded on r across
// both login and channel connections.
func (r *Recorder) SnapshotE2E(scenario, loginAddr, channelAddr, account string, loginHello, channelHello Hello) *E2ESessionCapture {
	base := r.Snapshot(scenario, loginAddr, account, loginHello)
	chHello := CaptureHello{
		Version:         channelHello.Version,
		Patch:           channelHello.Patch,
		Locale:          channelHello.Locale,
		ServerRecvIVHex: hex.EncodeToString(channelHello.ServerRecvIV[:]),
		ServerSendIVHex: hex.EncodeToString(channelHello.ServerSendIV[:]),
	}
	return &E2ESessionCapture{
		SessionCapture: *base,
		ChannelAddr:    channelAddr,
		ChannelHello:   &chHello,
	}
}

// WriteE2ECapture writes an E2ESessionCapture as indented JSON.
func WriteE2ECapture(path string, cap *E2ESessionCapture) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("testclient: create capture dir: %w", err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cap); err != nil {
		return fmt.Errorf("testclient: marshal e2e capture: %w", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("testclient: write e2e capture %s: %w", path, err)
	}
	return nil
}
