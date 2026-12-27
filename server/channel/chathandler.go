package channel

import (
	"errors"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/dtmirizzi/voyage-go/chat"
	"github.com/dtmirizzi/voyage-go/net/packet"
)

// Per-player and per-server chat runtime state kept outside Player and Server
// structs so chat wiring does not contend with other channel-server tasks.
// Weak keys with runtime.AddCleanup ensure entries are reclaimed when a Player
// or Server is garbage-collected.

type playerChatState struct {
	mu                 sync.Mutex
	lastSpam           time.Time
	hidden             bool
	whiteChat          bool
	inCashShop         bool
	lastCommandMessage string
	expDisabled        bool
	chalkboard         string
}

type serverChatState struct {
	mu         sync.Mutex
	dispatcher *chat.Dispatcher
	startedAt  time.Time
	mutedMaps  map[int32]bool
}

var (
	playerChatMu     sync.Mutex
	playerChatStates = make(map[weak.Pointer[Player]]*playerChatState)

	serverChatMu     sync.Mutex
	serverChatStates = make(map[weak.Pointer[Server]]*serverChatState)
)

func getPlayerChatState(p *Player) *playerChatState {
	wp := weak.Make(p)
	playerChatMu.Lock()
	defer playerChatMu.Unlock()
	if st, ok := playerChatStates[wp]; ok {
		return st
	}
	st := &playerChatState{}
	playerChatStates[wp] = st
	runtime.AddCleanup(p, func(k weak.Pointer[Player]) {
		playerChatMu.Lock()
		delete(playerChatStates, k)
		playerChatMu.Unlock()
	}, wp)
	return st
}

func getServerChatState(srv *Server) *serverChatState {
	wp := weak.Make(srv)
	serverChatMu.Lock()
	defer serverChatMu.Unlock()
	if st, ok := serverChatStates[wp]; ok {
		return st
	}
	st := &serverChatState{
		dispatcher: chat.NewDefaultDispatcher(),
		startedAt:  srv.now(),
		mutedMaps:  make(map[int32]bool),
	}
	serverChatStates[wp] = st
	runtime.AddCleanup(srv, func(k weak.Pointer[Server]) {
		serverChatMu.Lock()
		delete(serverChatStates, k)
		serverChatMu.Unlock()
	}, wp)
	return st
}

// setHidden sets a player's GM hide visibility flag for chat routing.
func (p *Player) setHidden(hidden bool) {
	st := getPlayerChatState(p)
	st.mu.Lock()
	st.hidden = hidden
	st.mu.Unlock()
}

// setWhiteChat sets whether a GM player uses the white-background chat style.
func (p *Player) setWhiteChat(enabled bool) {
	st := getPlayerChatState(p)
	st.mu.Lock()
	st.whiteChat = enabled
	st.mu.Unlock()
}

// setMapMuted toggles whether general chat is muted for non-GMs on mapID.
func (srv *Server) setMapMuted(mapID int32, muted bool) {
	st := getServerChatState(srv)
	st.mu.Lock()
	if muted {
		st.mutedMaps[mapID] = true
	} else {
		delete(st.mutedMaps, mapID)
	}
	st.mu.Unlock()
}

// handleChat handles Recv_GENERAL_CHAT (0x0031): validates via chat/, routes @/!
// commands to the chat dispatcher (replying to the sender only), and broadcasts
// general chat to the map with Java GM/hidden visibility rules.
//
// Ported from net/server/channel/handlers/GeneralChatHandler.java.
func (s *session) handleChat(r *packet.Reader) (err error) {
	defer packet.Recover(&err)

	p := s.player
	if p == nil {
		return nil
	}

	// Peek the text first to enforce chat.ValidateText's control-character filter
	// before handing the unread packet to chat.HandleGeneralChat.
	startPos := r.Position()
	text := r.ReadLengthPrefixedString()
	r.Seek(startPos)

	gm := chat.IsGM(int(p.Char.GMLevel))
	if errors.Is(chat.ValidateText(text, gm), chat.ErrDisallowedControlChar) {
		s.log.Debug("blocked chat with disallowed control character", "character", p.Char.ID)
		return nil
	}

	srvChat := getServerChatState(s.srv)
	adapter := newChatPlayerAdapter(s, p)
	cmdCtx := s.newCommandContext(p, adapter, srvChat)

	_, err = chat.HandleGeneralChat(s.srv.now(), adapter, srvChat.dispatcher, cmdCtx, r)
	return err
}

// handleWhisper handles Recv_WHISPER (0x0078): /find, buddy-find, direct whispers,
// and blocked-whisper notifications across all channels of the player's world.
//
// Ported from net/server/channel/handlers/WhisperHandler.java.
func (s *session) handleWhisper(r *packet.Reader) error {
	p := s.player
	if p == nil {
		return nil
	}
	sender := newChatPlayerAdapter(s, p)
	lookup := worldPlayerLookup{srv: s.srv, world: p.world}
	_, err := chat.HandleWhisper(s.srv.now(), sender, lookup, r)
	return err
}

// handleMultiChat handles Recv_MULTI_CHAT (0x0077).
//
// Buddy chat (mode 0) is fully delivered to online mutual buddies via
// chat.DeliverBuddyChat. Party (mode 1), guild (mode 2), and alliance (mode 3)
// chat remain documented gaps until Groups exposes member rosters.
//
// Ported from net/server/channel/handlers/MultiChatHandler.java.
func (s *session) handleMultiChat(r *packet.Reader) error {
	p := s.player
	if p == nil {
		return nil
	}
	sender := newChatPlayerAdapter(s, p)
	router := channelMultiChatRouter{
		srv:    s.srv,
		world:  p.world,
		lookup: worldPlayerLookup{srv: s.srv, world: p.world},
	}
	_, err := chat.HandleMultiChat(s.srv.now(), sender, router, r)
	return err
}

// handleSpouseChat handles Recv_SPOUSE_CHAT (0x0079): delivers couple chat to
// both the sender and their online spouse.
//
// Ported from net/server/channel/handlers/SpouseChatHandler.java.
func (s *session) handleSpouseChat(r *packet.Reader) error {
	p := s.player
	if p == nil {
		return nil
	}
	sender := newChatPlayerAdapter(s, p)
	lookup := worldPlayerLookup{srv: s.srv, world: p.world}
	_, err := chat.HandleSpouseChat(sender, lookup, r)
	return err
}

// handleAdminChat handles Recv_ADMIN_CHAT (0x0076) for GMs (world, channel, or map notice).
//
// Ported from net/server/channel/handlers/AdminChatHandler.java.
func (s *session) handleAdminChat(r *packet.Reader) error {
	p := s.player
	if p == nil {
		return nil
	}
	sender := newChatPlayerAdapter(s, p)
	_, err := chat.HandleAdminChat(sender, r)
	return err
}

// handleCloseChalkboard handles Recv_CLOSE_CHALKBOARD (0x0032).
//
// Ported from net/server/channel/handlers/CloseChalkboardHandler.java.
func (s *session) handleCloseChalkboard() {
	p := s.player
	if p == nil {
		return
	}
	chat.HandleCloseChalkboard(newChatPlayerAdapter(s, p))
}

func (s *session) newCommandContext(p *Player, adapter *chatPlayerAdapter, srvChat *serverChatState) *chat.CommandContext {
	return &chat.CommandContext{
		Player:        adapter,
		ExpToggle:     adapter,
		Stats:         adapter,
		Online:        worldOnlineProvider{srv: s.srv, world: p.world},
		ServerStarted: srvChat.startedAt,
		Now:           s.srv.now,
	}
}

// chatPlayerAdapter bridges channel's session/Player to the chat package's handler
// and command interfaces.
type chatPlayerAdapter struct {
	s  *session
	p  *Player
	st *playerChatState
}

func newChatPlayerAdapter(s *session, p *Player) *chatPlayerAdapter {
	return &chatPlayerAdapter{
		s:  s,
		p:  p,
		st: getPlayerChatState(p),
	}
}

func (a *chatPlayerAdapter) ID() int32    { return a.p.Char.ID }
func (a *chatPlayerAdapter) Name() string { return a.p.Char.Name }

func (a *chatPlayerAdapter) GMLevel() int {
	a.s.srv.mu.Lock()
	defer a.s.srv.mu.Unlock()
	return int(a.p.Char.GMLevel)
}

func (a *chatPlayerAdapter) Hidden() bool {
	a.st.mu.Lock()
	defer a.st.mu.Unlock()
	return a.st.hidden
}

func (a *chatPlayerAdapter) WhiteChat() bool {
	a.st.mu.Lock()
	defer a.st.mu.Unlock()
	return a.st.whiteChat
}

func (a *chatPlayerAdapter) MapMuted() bool {
	mapID := a.MapID()
	srvChat := getServerChatState(a.s.srv)
	srvChat.mu.Lock()
	defer srvChat.mu.Unlock()
	return srvChat.mutedMaps[mapID]
}

func (a *chatPlayerAdapter) Channel() int { return a.p.channel }

func (a *chatPlayerAdapter) MapID() int32 {
	a.s.srv.mu.Lock()
	defer a.s.srv.mu.Unlock()
	if a.p.Map != nil {
		return a.p.Map.ID()
	}
	return a.p.Char.MapID
}

func (a *chatPlayerAdapter) Position() packet.Point {
	a.s.srv.mu.Lock()
	defer a.s.srv.mu.Unlock()
	return a.p.Position
}

func (a *chatPlayerAdapter) InCashShop() bool {
	a.st.mu.Lock()
	defer a.st.mu.Unlock()
	return a.st.inCashShop
}

func (a *chatPlayerAdapter) PartnerID() int32 {
	a.s.srv.mu.Lock()
	defer a.s.srv.mu.Unlock()
	return a.p.Char.PartnerID
}

func (a *chatPlayerAdapter) HasParty() bool {
	a.s.srv.mu.Lock()
	defer a.s.srv.mu.Unlock()
	return a.p.Char.PartyID > 0
}

func (a *chatPlayerAdapter) GuildID() int32 {
	a.s.srv.mu.Lock()
	defer a.s.srv.mu.Unlock()
	return a.p.Char.GuildID
}

func (a *chatPlayerAdapter) AllianceID() int32 {
	// Alliance IDs are not tracked yet (Groups stub).
	return 0
}

func (a *chatPlayerAdapter) HasVisibleBuddy(charID int32) bool {
	a.s.srv.mu.Lock()
	defer a.s.srv.mu.Unlock()
	return a.p.buddy(charID) != nil
}

func (a *chatPlayerAdapter) LastChatSpam() time.Time {
	a.st.mu.Lock()
	defer a.st.mu.Unlock()
	return a.st.lastSpam
}

func (a *chatPlayerAdapter) RecordChatSpam(now time.Time) {
	a.st.mu.Lock()
	a.st.lastSpam = now
	a.st.mu.Unlock()
}

func (a *chatPlayerAdapter) SetLastCommandMessage(msg string) {
	a.st.mu.Lock()
	a.st.lastCommandMessage = msg
	a.st.mu.Unlock()
}

func (a *chatPlayerAdapter) ToggleExpGain() {
	a.st.mu.Lock()
	a.st.expDisabled = !a.st.expDisabled
	a.st.mu.Unlock()
}

func (a *chatPlayerAdapter) ClearChalkboard() {
	a.st.mu.Lock()
	a.st.chalkboard = ""
	a.st.mu.Unlock()
}

func (a *chatPlayerAdapter) SendPacket(w *packet.Writer) {
	a.p.send(w)
}

// BroadcastMap sends w to everyone on p's map (self + others).
// Ported from server/maps/MapleMap.java:broadcastMessage(Packet).
func (a *chatPlayerAdapter) BroadcastMap(w *packet.Writer) {
	srv := a.s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, o := range srv.players {
		if sameMap(o, a.p) {
			o.send(w)
		}
	}
}

// BroadcastMapGM sends w only to GMs (GMLevel > 1) on p's map (including self if GM).
// Ported from server/maps/MapleMap.java:broadcastGMMessage(Packet).
func (a *chatPlayerAdapter) BroadcastMapGM(w *packet.Writer) {
	srv := a.s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, o := range srv.players {
		if sameMap(o, a.p) && chat.IsGM(int(o.Char.GMLevel)) {
			o.send(w)
		}
	}
}

func (a *chatPlayerAdapter) BroadcastWorld(w *packet.Writer) {
	srv := a.s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, o := range srv.players {
		if o.world == a.p.world {
			o.send(w)
		}
	}
}

func (a *chatPlayerAdapter) BroadcastChannel(w *packet.Writer) {
	srv := a.s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, o := range srv.players {
		if o.world == a.p.world && o.channel == a.p.channel {
			o.send(w)
		}
	}
}

func (a *chatPlayerAdapter) AlertPacketEdit(reason string) {
	a.s.log.Warn("packet edit detected", "character", a.p.Char.ID, "name", a.p.Char.Name, "reason", reason)
}

func (a *chatPlayerAdapter) Disconnect() {
	a.s.close()
}

func (a *chatPlayerAdapter) RemainingAP() int {
	a.s.srv.mu.Lock()
	defer a.s.srv.mu.Unlock()
	return int(a.p.Char.RemainingAP)
}

func (a *chatPlayerAdapter) StatValue(kind chat.StatKind) int {
	a.s.srv.mu.Lock()
	defer a.s.srv.mu.Unlock()
	switch kind {
	case chat.StatStr:
		return int(a.p.Char.Str)
	case chat.StatDex:
		return int(a.p.Char.Dex)
	case chat.StatInt:
		return int(a.p.Char.Int)
	case chat.StatLuk:
		return int(a.p.Char.Luk)
	default:
		return 0
	}
}

func (a *chatPlayerAdapter) AssignStat(kind chat.StatKind, amount int) bool {
	if amount <= 0 {
		return false
	}
	a.s.srv.mu.Lock()
	defer a.s.srv.mu.Unlock()
	if int(a.p.Char.RemainingAP) < amount {
		return false
	}
	var field *int32
	switch kind {
	case chat.StatStr:
		field = &a.p.Char.Str
	case chat.StatDex:
		field = &a.p.Char.Dex
	case chat.StatInt:
		field = &a.p.Char.Int
	case chat.StatLuk:
		field = &a.p.Char.Luk
	default:
		return false
	}
	if int(*field)+amount > chat.DefaultMaxAP {
		return false
	}
	*field += int32(amount)
	a.p.Char.RemainingAP -= int32(amount)
	return true
}

func sameMap(a, b *Player) bool {
	if a.world != b.world || a.channel != b.channel {
		return false
	}
	if a.Map == nil || b.Map == nil {
		return a.Char.MapID == b.Char.MapID
	}
	return a.Map.ID() == b.Map.ID()
}

// worldPlayerLookup implements chat.PlayerLookup over Server.players for a single world.
// Name lookup is case-insensitive, matching net/server/PlayerStorage.java:getCharacterByName.
type worldPlayerLookup struct {
	srv   *Server
	world int
}

func (l worldPlayerLookup) FindByName(name string) chat.WhisperPlayer {
	l.srv.mu.Lock()
	defer l.srv.mu.Unlock()
	for _, o := range l.srv.players {
		if o.world == l.world && strings.EqualFold(o.Char.Name, name) {
			return newChatPlayerAdapter(o.session, o)
		}
	}
	return nil
}

func (l worldPlayerLookup) FindByID(id int32) chat.WhisperPlayer {
	l.srv.mu.Lock()
	defer l.srv.mu.Unlock()
	o := l.srv.player(l.world, id)
	if o == nil {
		return nil
	}
	return newChatPlayerAdapter(o.session, o)
}

// channelMultiChatRouter delivers buddy chat; party/guild/alliance chat are left
// as documented no-ops until channel.Groups exposes member rosters.
type channelMultiChatRouter struct {
	srv    *Server
	world  int
	lookup worldPlayerLookup
}

func (r channelMultiChatRouter) BuddyChat(recipients []int32, senderID int32, senderName, text string) {
	chat.DeliverBuddyChat(r.lookup, recipients, senderID, senderName, text)
}

func (channelMultiChatRouter) PartyChat(int32, string, string)           {}
func (channelMultiChatRouter) GuildChat(int32, int32, string, string)    {}
func (channelMultiChatRouter) AllianceChat(int32, int32, string, string) {}

// worldOnlineProvider implements chat.OnlineProvider for the @online command.
type worldOnlineProvider struct {
	srv   *Server
	world int
}

func (w worldOnlineProvider) OnlineChannels() []chat.OnlineChannel {
	w.srv.mu.Lock()
	defer w.srv.mu.Unlock()

	byChannel := make(map[int][]chat.OnlinePlayer)
	var channelIDs []int
	for _, o := range w.srv.players {
		if o.world != w.world {
			continue
		}
		if _, exists := byChannel[o.channel]; !exists {
			channelIDs = append(channelIDs, o.channel)
		}
		byChannel[o.channel] = append(byChannel[o.channel], chat.OnlinePlayer{
			Name:    o.Char.Name,
			GMLevel: int(o.Char.GMLevel),
			MapName: mapDisplayName(o),
		})
	}
	slices.Sort(channelIDs)
	out := make([]chat.OnlineChannel, 0, len(channelIDs))
	for _, chID := range channelIDs {
		out = append(out, chat.OnlineChannel{ChannelID: chID, Players: byChannel[chID]})
	}
	return out
}

func mapDisplayName(p *Player) string {
	if p.Map != nil {
		return stringMapID(p.Map.ID())
	}
	return stringMapID(p.Char.MapID)
}

func stringMapID(id int32) string {
	// Map names live in String/Map.img (not exposed by MapHandle yet); fall back to map ID.
	return "Map " + strconv.Itoa(int(id))
}
