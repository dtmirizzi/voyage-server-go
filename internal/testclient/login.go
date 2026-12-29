package testclient

import (
	"bytes"
	"context"
	"fmt"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// DefaultHWID is a deterministic 4-byte hardware ID used when callers do not
// specify one in LoginFlowOptions.
var DefaultHWID = [4]byte{0x01, 0x02, 0x03, 0x04}

// AuthInfo contains the account metadata returned inside a successful
// Send_LOGIN_STATUS packet (tools/PacketCreator.java:getAuthSuccess).
type AuthInfo struct {
	AccountID       int32
	Gender          uint8
	GM              bool
	AdminByte       uint8
	CountryCode     uint8
	AccountName     string
	QuietBan        uint8
	QuietBanTime    int64
	CreationTime    int64
	WorldSelectHint int32
	PinMode         uint8
	PicMode         uint8
}

// LoginStatus is the parsed Send_LOGIN_STATUS (0x00) response.
type LoginStatus struct {
	OK        bool
	Reason    uint8
	RegStatus uint8
	Auth      *AuthInfo
	BanReason uint8
	BanUntil  int64
}

// ChannelInfo describes one channel entry inside a Send_SERVERLIST packet.
type ChannelInfo struct {
	Name      string
	Load      int32
	WorldByte uint8
	ChannelID uint8 // 0-based channel index on the wire
	Adult     bool
}

// WorldBalloon is an optional world-select tooltip balloon sent in Send_SERVERLIST.
type WorldBalloon struct {
	X    int16
	Y    int16
	Text string
}

// WorldInfo describes one world entry inside a Send_SERVERLIST packet.
type WorldInfo struct {
	ID           uint8
	Name         string
	Flag         uint8
	EventMessage string
	ExpRateMod   uint16
	DropRateMod  uint16
	BlockCreate  bool
	Channels     []ChannelInfo
	Balloons     []WorldBalloon
}

// RecommendedWorld describes one entry in Send_RECOMMENDED_WORLD_MESSAGE (0x1B).
type RecommendedWorld struct {
	WorldID int32
	Message string
}

// ServerListResponse groups the full packet sequence emitted by
// ServerlistRequestHandler: N×SERVERLIST, 0xFF terminator, LAST_CONNECTED_WORLD,
// and RECOMMENDED_WORLD_MESSAGE.
type ServerListResponse struct {
	Worlds      []WorldInfo
	LastWorld   int32
	Recommended []RecommendedWorld
}

// SPTableEntry is a per-job-level SP pair for Evan characters.
type SPTableEntry struct {
	JobLevel uint8
	SP       uint8
}

// CharStats mirrors tools/PacketCreator.java:addCharStats.
type CharStats struct {
	ID         int32
	Name       string
	Gender     uint8
	Skin       uint8
	Face       int32
	Hair       int32
	Pets       [3]int64
	Level      uint8
	Job        int16
	Str        int16
	Dex        int16
	Int        int16
	Luk        int16
	HP         int16
	MaxHP      int16
	MP         int16
	MaxMP      int16
	AP         int16
	SP         int16
	SPTable    []SPTableEntry
	Exp        int32
	Fame       int16
	GachaExp   int32
	MapID      int32
	SpawnPoint uint8
}

// CharLook mirrors tools/PacketCreator.java:addCharLook.
type CharLook struct {
	Gender       uint8
	Skin         uint8
	Face         int32
	Mega         bool
	Hair         int32
	Equips       map[uint8]int32
	MaskedEquips map[uint8]int32
	CashWeapon   int32
	Pets         [3]int32
}

// CharRank holds ranking fields when a character entry is ranked.
type CharRank struct {
	WorldRank     int32
	WorldRankMove int32
	JobRank       int32
	JobRankMove   int32
}

// CharEntry mirrors tools/PacketCreator.java:addCharEntry.
type CharEntry struct {
	Stats    CharStats
	Look     CharLook
	InFamily bool
	Rank     *CharRank
}

// CharListResponse is the parsed Send_CHARLIST (0x0B) (or fallback Send_SERVERSTATUS) response.
type CharListResponse struct {
	Full         bool
	ServerStatus uint16
	Status       uint8
	Characters   []CharEntry
	PicMode      uint8
	Slots        int32
}

// LoginFlowOptions customizes RunLoginFlow.
type LoginFlowOptions struct {
	HWID                [4]byte
	HasHWID             bool
	World               uint8
	Channel             uint8 // 0-based channel index (0 = channel 1)
	SkipServerStatusReq bool
}

// LoginSessionResult collects all parsed responses from a full login→charlist flow.
type LoginSessionResult struct {
	Hello        Hello
	Login        *LoginStatus
	ServerList   *ServerListResponse
	ServerStatus *uint16
	CharList     *CharListResponse
}

// BuildLoginPasswordPayload builds the Recv_LOGIN_PASSWORD (0x01) payload
// matching Voyage-Client/src/net/login.js and LoginPasswordHandler.java.
func BuildLoginPasswordPayload(username, password string, hwid [4]byte) []byte {
	w := packet.NewWriter()
	w.WriteMapleString(username)
	w.WriteMapleString(password)
	w.WriteZeroBytes(6)
	w.WriteBytes(hwid[:])
	w.WriteZeroBytes(4)
	return w.Bytes()
}

// BuildServerStatusPayload builds the Recv_SERVERSTATUS_REQUEST (0x06) payload.
func BuildServerStatusPayload(world uint8) []byte {
	w := packet.NewWriter()
	w.WriteShort(int(world))
	return w.Bytes()
}

// BuildCharListPayload builds the Recv_CHARLIST_REQUEST (0x05) payload
// matching Voyage-Client/src/net/login.js and CharlistRequestHandler.java.
// channel is 0-based (0 = channel 1).
func BuildCharListPayload(world, channel uint8) []byte {
	w := packet.NewWriter()
	w.WriteByteInt(2)
	w.WriteByteInt(int(world))
	w.WriteByteInt(int(channel))
	w.WriteInt(0)
	return w.Bytes()
}

// LoginPassword sends Recv_LOGIN_PASSWORD and parses the Send_LOGIN_STATUS reply.
func (c *Client) LoginPassword(ctx context.Context, username, password string, hwid [4]byte) (*LoginStatus, error) {
	payload := BuildLoginPasswordPayload(username, password, hwid)
	if err := c.SendContext(ctx, opcodes.Recv_LOGIN_PASSWORD, payload); err != nil {
		return nil, err
	}
	_, reply, err := c.Expect(ctx, opcodes.Send_LOGIN_STATUS)
	if err != nil {
		return nil, err
	}
	return ParseLoginStatus(reply)
}

// AcceptToS sends Recv_ACCEPT_TOS(1) and parses the resulting Send_LOGIN_STATUS reply.
func (c *Client) AcceptToS(ctx context.Context) (*LoginStatus, error) {
	w := packet.NewWriter()
	w.WriteByteInt(1)
	if err := c.SendContext(ctx, opcodes.Recv_ACCEPT_TOS, w.Bytes()); err != nil {
		return nil, err
	}
	_, reply, err := c.Expect(ctx, opcodes.Send_LOGIN_STATUS)
	if err != nil {
		return nil, err
	}
	return ParseLoginStatus(reply)
}

// RequestServerList sends Recv_SERVERLIST_REQUEST and reads all world entries,
// the 0xFF terminator, Send_LAST_CONNECTED_WORLD, and Send_RECOMMENDED_WORLD_MESSAGE.
func (c *Client) RequestServerList(ctx context.Context) (*ServerListResponse, error) {
	return c.requestServerList(ctx, opcodes.Recv_SERVERLIST_REQUEST)
}

// RerequestServerList sends Recv_SERVERLIST_REREQUEST (optionally preceded by Recv_PLAYER_DC)
// and reads the full server list sequence.
func (c *Client) RerequestServerList(ctx context.Context, sendPlayerDC bool) (*ServerListResponse, error) {
	if sendPlayerDC {
		if err := c.SendContext(ctx, opcodes.Recv_PLAYER_DC, nil); err != nil {
			return nil, err
		}
	}
	return c.requestServerList(ctx, opcodes.Recv_SERVERLIST_REREQUEST)
}

func (c *Client) requestServerList(ctx context.Context, opcode opcodes.RecvOpcode) (*ServerListResponse, error) {
	if err := c.SendContext(ctx, opcode, nil); err != nil {
		return nil, err
	}

	resp := &ServerListResponse{}
	for {
		_, body, err := c.Expect(ctx, opcodes.Send_SERVERLIST)
		if err != nil {
			return nil, err
		}
		world, done, err := ParseServerListEntry(body)
		if err != nil {
			return nil, err
		}
		if done {
			break
		}
		resp.Worlds = append(resp.Worlds, *world)
	}

	_, lastBody, err := c.Expect(ctx, opcodes.Send_LAST_CONNECTED_WORLD)
	if err != nil {
		return nil, err
	}
	lastWorld, err := ParseLastConnectedWorld(lastBody)
	if err != nil {
		return nil, err
	}
	resp.LastWorld = lastWorld

	_, recBody, err := c.Expect(ctx, opcodes.Send_RECOMMENDED_WORLD_MESSAGE)
	if err != nil {
		return nil, err
	}
	recommended, err := ParseRecommendedWorlds(recBody)
	if err != nil {
		return nil, err
	}
	resp.Recommended = recommended
	return resp, nil
}

// RequestServerStatus sends Recv_SERVERSTATUS_REQUEST for world and returns the status
// (0 = normal, 1 = busy, 2 = full).
func (c *Client) RequestServerStatus(ctx context.Context, world uint8) (uint16, error) {
	if err := c.SendContext(ctx, opcodes.Recv_SERVERSTATUS_REQUEST, BuildServerStatusPayload(world)); err != nil {
		return 0, err
	}
	_, body, err := c.Expect(ctx, opcodes.Send_SERVERSTATUS)
	if err != nil {
		return 0, err
	}
	return ParseServerStatus(body)
}

// RequestCharList sends Recv_CHARLIST_REQUEST for world and 0-based channel and parses
// Send_CHARLIST (or Send_SERVERSTATUS when the server rejects the selection).
func (c *Client) RequestCharList(ctx context.Context, world, channel uint8) (*CharListResponse, error) {
	if err := c.SendContext(ctx, opcodes.Recv_CHARLIST_REQUEST, BuildCharListPayload(world, channel)); err != nil {
		return nil, err
	}
	op, body, err := c.Expect(ctx, opcodes.Send_CHARLIST, opcodes.Send_SERVERSTATUS)
	if err != nil {
		return nil, err
	}
	if op == opcodes.Send_SERVERSTATUS {
		status, err := ParseServerStatus(body)
		if err != nil {
			return nil, err
		}
		return &CharListResponse{Full: true, ServerStatus: status}, nil
	}
	return ParseCharList(body)
}

// RunLoginFlow executes the standard scripted login sequence:
// LoginPassword -> ServerList -> (optional ServerStatus) -> CharList.
func (c *Client) RunLoginFlow(ctx context.Context, username, password string, opts LoginFlowOptions) (*LoginSessionResult, error) {
	hwid := DefaultHWID
	if opts.HasHWID {
		hwid = opts.HWID
	}

	res := &LoginSessionResult{
		Hello: c.Hello(),
	}

	loginStatus, err := c.LoginPassword(ctx, username, password, hwid)
	if err != nil {
		return res, fmt.Errorf("testclient: login password: %w", err)
	}
	res.Login = loginStatus
	if !loginStatus.OK {
		return res, fmt.Errorf("testclient: login rejected with reason %d", loginStatus.Reason)
	}

	serverList, err := c.RequestServerList(ctx)
	if err != nil {
		return res, fmt.Errorf("testclient: server list: %w", err)
	}
	res.ServerList = serverList

	if !opts.SkipServerStatusReq {
		status, err := c.RequestServerStatus(ctx, opts.World)
		if err != nil {
			return res, fmt.Errorf("testclient: server status: %w", err)
		}
		res.ServerStatus = &status
	}

	charList, err := c.RequestCharList(ctx, opts.World, opts.Channel)
	if err != nil {
		return res, fmt.Errorf("testclient: char list: %w", err)
	}
	res.CharList = charList
	return res, nil
}

// ParseLoginStatus parses a Send_LOGIN_STATUS (0x00) payload.
func ParseLoginStatus(payload []byte) (st *LoginStatus, err error) {
	defer packet.Recover(&err)

	r := packet.NewReader(payload)
	reason := r.ReadUnsignedByte()
	regStatus := r.ReadUnsignedByte()
	_ = r.ReadInt()

	st = &LoginStatus{
		Reason:    reason,
		RegStatus: regStatus,
	}

	if reason == 2 {
		if r.Available() >= 9 {
			st.BanReason = r.ReadUnsignedByte()
			st.BanUntil = r.ReadLong()
		}
		return st, nil
	}
	if reason != 0 && reason != 12 {
		return st, nil
	}

	auth := &AuthInfo{
		AccountID:       r.ReadInt(),
		Gender:          r.ReadUnsignedByte(),
		GM:              r.ReadUnsignedByte() != 0,
		AdminByte:       r.ReadUnsignedByte(),
		CountryCode:     r.ReadUnsignedByte(),
		AccountName:     r.ReadLengthPrefixedString(),
		QuietBan:        0,
		QuietBanTime:    0,
		CreationTime:    0,
		WorldSelectHint: 0,
	}
	_ = r.ReadUnsignedByte()
	auth.QuietBan = r.ReadUnsignedByte()
	auth.QuietBanTime = r.ReadLong()
	auth.CreationTime = r.ReadLong()
	auth.WorldSelectHint = r.ReadInt()
	auth.PinMode = r.ReadUnsignedByte()
	auth.PicMode = r.ReadUnsignedByte()

	st.OK = true
	st.Auth = auth
	return st, nil
}

// ParseServerListEntry parses a single Send_SERVERLIST (0x0A) payload.
// When the entry is the 0xFF end-of-list marker, done is true and world is nil.
func ParseServerListEntry(payload []byte) (world *WorldInfo, done bool, err error) {
	defer packet.Recover(&err)

	r := packet.NewReader(payload)
	id := r.ReadUnsignedByte()
	if id == 0xFF {
		return nil, true, nil
	}

	w := &WorldInfo{
		ID:           id,
		Name:         r.ReadLengthPrefixedString(),
		Flag:         r.ReadUnsignedByte(),
		EventMessage: r.ReadLengthPrefixedString(),
		ExpRateMod:   uint16(r.ReadShort()),
		DropRateMod:  uint16(r.ReadShort()),
		BlockCreate:  r.ReadUnsignedByte() != 0,
	}

	chCount := int(r.ReadUnsignedByte())
	w.Channels = make([]ChannelInfo, 0, chCount)
	for range chCount {
		ch := ChannelInfo{
			Name:      r.ReadLengthPrefixedString(),
			Load:      r.ReadInt(),
			WorldByte: r.ReadUnsignedByte(),
			ChannelID: r.ReadUnsignedByte(),
			Adult:     r.ReadUnsignedByte() != 0,
		}
		w.Channels = append(w.Channels, ch)
	}

	if r.Available() >= 2 {
		balloonCount := int(uint16(r.ReadShort()))
		w.Balloons = make([]WorldBalloon, 0, balloonCount)
		for range balloonCount {
			w.Balloons = append(w.Balloons, WorldBalloon{
				X:    r.ReadShort(),
				Y:    r.ReadShort(),
				Text: r.ReadLengthPrefixedString(),
			})
		}
	}
	return w, false, nil
}

// ParseLastConnectedWorld parses a Send_LAST_CONNECTED_WORLD (0x1A) payload.
func ParseLastConnectedWorld(payload []byte) (world int32, err error) {
	defer packet.Recover(&err)
	return packet.NewReader(payload).ReadInt(), nil
}

// ParseRecommendedWorlds parses a Send_RECOMMENDED_WORLD_MESSAGE (0x1B) payload.
func ParseRecommendedWorlds(payload []byte) (list []RecommendedWorld, err error) {
	defer packet.Recover(&err)

	r := packet.NewReader(payload)
	count := int(r.ReadUnsignedByte())
	list = make([]RecommendedWorld, 0, count)
	for range count {
		list = append(list, RecommendedWorld{
			WorldID: r.ReadInt(),
			Message: r.ReadLengthPrefixedString(),
		})
	}
	return list, nil
}

// ParseServerStatus parses a Send_SERVERSTATUS (0x03) payload.
func ParseServerStatus(payload []byte) (status uint16, err error) {
	defer packet.Recover(&err)
	r := packet.NewReader(payload)
	if r.Available() == 1 {
		return uint16(r.ReadUnsignedByte()), nil
	}
	return uint16(r.ReadShort()), nil
}

// ParseCharList parses a Send_CHARLIST (0x0B) payload.
func ParseCharList(payload []byte) (resp *CharListResponse, err error) {
	defer packet.Recover(&err)

	r := packet.NewReader(payload)
	status := r.ReadUnsignedByte()
	resp = &CharListResponse{Status: status}
	if status != 0 && status != 0x0C && status != 0x17 {
		return resp, nil
	}

	count := int(r.ReadUnsignedByte())
	resp.Characters = make([]CharEntry, 0, count)
	for range count {
		resp.Characters = append(resp.Characters, readCharEntry(r))
	}
	resp.PicMode = r.ReadUnsignedByte()
	resp.Slots = r.ReadInt()
	return resp, nil
}

func readCharEntry(r *packet.Reader) CharEntry {
	entry := CharEntry{
		Stats:    readCharStats(r),
		Look:     readCharLook(r),
		InFamily: r.ReadUnsignedByte() != 0,
	}
	if r.ReadUnsignedByte() != 0 {
		entry.Rank = &CharRank{
			WorldRank:     r.ReadInt(),
			WorldRankMove: r.ReadInt(),
			JobRank:       r.ReadInt(),
			JobRankMove:   r.ReadInt(),
		}
	}
	return entry
}

func readCharStats(r *packet.Reader) CharStats {
	var s CharStats
	s.ID = r.ReadInt()
	s.Name = readPaddedString(r, 13)
	s.Gender = r.ReadUnsignedByte()
	s.Skin = r.ReadUnsignedByte()
	s.Face = r.ReadInt()
	s.Hair = r.ReadInt()
	for i := range 3 {
		s.Pets[i] = r.ReadLong()
	}
	s.Level = r.ReadUnsignedByte()
	s.Job = r.ReadShort()
	s.Str = r.ReadShort()
	s.Dex = r.ReadShort()
	s.Int = r.ReadShort()
	s.Luk = r.ReadShort()
	s.HP = r.ReadShort()
	s.MaxHP = r.ReadShort()
	s.MP = r.ReadShort()
	s.MaxMP = r.ReadShort()
	s.AP = r.ReadShort()
	if hasSPTable(s.Job) {
		n := int(r.ReadUnsignedByte())
		s.SPTable = make([]SPTableEntry, 0, n)
		for range n {
			s.SPTable = append(s.SPTable, SPTableEntry{
				JobLevel: r.ReadUnsignedByte(),
				SP:       r.ReadUnsignedByte(),
			})
		}
	} else {
		s.SP = r.ReadShort()
	}
	s.Exp = r.ReadInt()
	s.Fame = r.ReadShort()
	s.GachaExp = r.ReadInt()
	s.MapID = r.ReadInt()
	s.SpawnPoint = r.ReadUnsignedByte()
	_ = r.ReadInt()
	return s
}

func readCharLook(r *packet.Reader) CharLook {
	look := CharLook{
		Gender:       r.ReadUnsignedByte(),
		Skin:         r.ReadUnsignedByte(),
		Face:         r.ReadInt(),
		Mega:         r.ReadUnsignedByte() == 0,
		Hair:         r.ReadInt(),
		Equips:       make(map[uint8]int32),
		MaskedEquips: make(map[uint8]int32),
	}
	for slot := r.ReadUnsignedByte(); slot != 0xFF; slot = r.ReadUnsignedByte() {
		look.Equips[slot] = r.ReadInt()
	}
	for slot := r.ReadUnsignedByte(); slot != 0xFF; slot = r.ReadUnsignedByte() {
		look.MaskedEquips[slot] = r.ReadInt()
	}
	look.CashWeapon = r.ReadInt()
	for i := range 3 {
		look.Pets[i] = r.ReadInt()
	}
	return look
}

func readPaddedString(r *packet.Reader, width int) string {
	raw := r.ReadBytes(width)
	if idx := bytes.IndexByte(raw, 0); idx >= 0 {
		raw = raw[:idx]
	}
	return string(raw)
}

func hasSPTable(job int16) bool {
	return job == 2001 || (job >= 2200 && job <= 2218)
}
