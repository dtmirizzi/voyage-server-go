package channel

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// chatState is what chat needs of a player and the character's row does not have. It is a
// part of the Player, so its owner's alone; what others look at is in the view.
type chatState struct {
	lastSpam           time.Time
	hidden             bool // from players, by a game master; in the view
	whiteChat          bool // a game master's white background
	inCashShop         bool // in the view
	lastCommandMessage string
	expDisabled        bool
	chalkboard         string
}

// setMapMuted toggles whether general chat is muted for non-GMs on mapID.
func (srv *Server) setMapMuted(mapID int32, muted bool) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if muted {
		srv.mutedMaps[mapID] = true
	} else {
		delete(srv.mutedMaps, mapID)
	}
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

	adapter := newChatPlayerAdapter(s, p)
	_, err = chat.HandleGeneralChat(s.srv.now(), adapter, s.srv.commands, s.newCommandContext(p, adapter), r)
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

func (s *session) newCommandContext(p *Player, adapter *chatPlayerAdapter) *chat.CommandContext {
	return &chat.CommandContext{
		Player:        adapter,
		NPCs:          adapter,
		Disposer:      adapter,
		ExpToggle:     adapter,
		Stats:         adapter,
		Points:        adapter,
		Rates:         adapter,
		Drops:         adapter,
		Online:        worldOnlineProvider{srv: s.srv, world: p.world},
		ServerStarted: s.srv.started,
		Now:           s.srv.now,
	}
}

// chatPlayerAdapter is the player whose packet is handled, for the chat package. It uses
// the Player itself, so it is only for the player's own goroutine. Others are a
// remotePlayer.
type chatPlayerAdapter struct {
	s *session
	p *Player
}

func newChatPlayerAdapter(s *session, p *Player) *chatPlayerAdapter {
	return &chatPlayerAdapter{s: s, p: p}
}

func (a *chatPlayerAdapter) ID() int32    { return a.p.Char.ID }
func (a *chatPlayerAdapter) Name() string { return a.p.Char.Name }

func (a *chatPlayerAdapter) GMLevel() int           { return int(a.p.Char.GMLevel) }
func (a *chatPlayerAdapter) Hidden() bool           { return a.p.chat.hidden }
func (a *chatPlayerAdapter) WhiteChat() bool        { return a.p.chat.whiteChat }
func (a *chatPlayerAdapter) Channel() int           { return a.p.channel }
func (a *chatPlayerAdapter) MapID() int32           { return a.p.Map.ID() }
func (a *chatPlayerAdapter) Position() packet.Point { return a.p.Position }
func (a *chatPlayerAdapter) InCashShop() bool       { return a.p.chat.inCashShop }
func (a *chatPlayerAdapter) PartnerID() int32       { return a.p.Char.PartnerID }
func (a *chatPlayerAdapter) HasParty() bool         { return a.p.Char.PartyID > 0 }
func (a *chatPlayerAdapter) GuildID() int32         { return a.p.Char.GuildID }

func (a *chatPlayerAdapter) MapMuted() bool {
	a.s.srv.mu.Lock()
	defer a.s.srv.mu.Unlock()
	return a.s.srv.mutedMaps[a.MapID()]
}

func (a *chatPlayerAdapter) AllianceID() int32 {
	// Alliance IDs are not tracked yet (Groups stub).
	return 0
}

func (a *chatPlayerAdapter) HasVisibleBuddy(charID int32) bool { return a.p.buddy(charID) != nil }

func (a *chatPlayerAdapter) LastChatSpam() time.Time          { return a.p.chat.lastSpam }
func (a *chatPlayerAdapter) RecordChatSpam(now time.Time)     { a.p.chat.lastSpam = now }
func (a *chatPlayerAdapter) SetLastCommandMessage(msg string) { a.p.chat.lastCommandMessage = msg }
func (a *chatPlayerAdapter) ToggleExpGain()                   { a.p.chat.expDisabled = !a.p.chat.expDisabled }
func (a *chatPlayerAdapter) ClearChalkboard() {
	a.p.chat.chalkboard = ""
	a.s.srv.publish(a.p) // who comes later does not see it
}

func (a *chatPlayerAdapter) SendPacket(w *packet.Writer) { a.p.send(w) }

// BroadcastMap sends w to everyone on p's map (self + others).
// Ported from server/maps/MapleMap.java:broadcastMessage(Packet).
func (a *chatPlayerAdapter) BroadcastMap(w *packet.Writer) {
	srv := a.s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.onMap(a.p, func(m *member, _ *view) { m.send(w) })
}

// BroadcastMapGM sends w only to GMs (GMLevel > 1) on p's map (including self if GM).
// Ported from server/maps/MapleMap.java:broadcastGMMessage(Packet).
func (a *chatPlayerAdapter) BroadcastMapGM(w *packet.Writer) {
	srv := a.s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.onMap(a.p, func(m *member, _ *view) {
		if chat.IsGM(int(m.gmLevel.Load())) {
			m.send(w)
		}
	})
}

func (a *chatPlayerAdapter) BroadcastWorld(w *packet.Writer) {
	srv := a.s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, m := range srv.players {
		if m.world == a.p.world {
			m.send(w)
		}
	}
}

func (a *chatPlayerAdapter) BroadcastChannel(w *packet.Writer) {
	srv := a.s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, m := range srv.players {
		if m.world == a.p.world && m.channel == a.p.channel {
			m.send(w)
		}
	}
}

func (a *chatPlayerAdapter) AlertPacketEdit(reason string) {
	a.s.log.Warn("packet edit detected", "character", a.p.Char.ID, "name", a.p.Char.Name, "reason", reason)
}

func (a *chatPlayerAdapter) Disconnect() {
	a.s.close()
}

func (a *chatPlayerAdapter) RemainingAP() int { return int(a.p.Char.RemainingAP) }

// stat returns where a stat is kept, or nil.
func (a *chatPlayerAdapter) stat(kind chat.StatKind) *int32 {
	switch kind {
	case chat.StatStr:
		return &a.p.Char.Str
	case chat.StatDex:
		return &a.p.Char.Dex
	case chat.StatInt:
		return &a.p.Char.Int
	case chat.StatLuk:
		return &a.p.Char.Luk
	default:
		return nil
	}
}

func (a *chatPlayerAdapter) StatValue(kind chat.StatKind) int {
	if stat := a.stat(kind); stat != nil {
		return int(*stat)
	}
	return 0
}

// AssignStat is client/AbstractCharacterObject.java assignStrDexIntLuk for one stat.
func (a *chatPlayerAdapter) AssignStat(kind chat.StatKind, amount int) bool {
	stat, c := a.stat(kind), a.p.Char
	if stat == nil || amount > int(c.RemainingAP) {
		return false
	}
	changed := int(*stat) + amount
	for _, k := range []chat.StatKind{chat.StatStr, chat.StatDex, chat.StatInt, chat.StatLuk} {
		v := int(*a.stat(k))
		if k == kind {
			v = changed
		}
		if v < 4 || v > chat.DefaultMaxAP {
			return false
		}
	}
	*stat = int32(changed)
	c.RemainingAP -= int32(amount)
	a.s.srv.publish(a.p) // it may now be able to wear more
	a.s.send(statChanged(a.p, true,
		statValue{character.StatStr, c.Str}, statValue{character.StatDex, c.Dex},
		statValue{character.StatInt, c.Int}, statValue{character.StatLuk, c.Luk},
		statValue{character.StatAvailableAP, c.RemainingAP}))
	return true
}

// remotePlayer is another player for the chat package, as it was when it was looked up.
// So where it is and on which map belong together.
type remotePlayer struct {
	*member
	v *view
}

func (r remotePlayer) ID() int32                         { return r.id }
func (r remotePlayer) Name() string                      { return r.name }
func (r remotePlayer) GMLevel() int                      { return int(r.gmLevel.Load()) }
func (r remotePlayer) Channel() int                      { return r.channel }
func (r remotePlayer) Hidden() bool                      { return r.v.hidden }
func (r remotePlayer) MapID() int32                      { return r.v.mapID }
func (r remotePlayer) Position() packet.Point            { return r.v.position }
func (r remotePlayer) InCashShop() bool                  { return r.v.inCashShop }
func (r remotePlayer) HasVisibleBuddy(charID int32) bool { return r.v.buddies[charID] }
func (r remotePlayer) SendPacket(w *packet.Writer)       { r.send(w) }

// The rest of chat.WhisperPlayer is about who talks, which a remotePlayer never does.

func (r remotePlayer) LastChatSpam() time.Time  { return time.Time{} }
func (r remotePlayer) RecordChatSpam(time.Time) {}
func (r remotePlayer) AlertPacketEdit(string)   {}
func (r remotePlayer) Disconnect()              { r.session.close() }

// worldPlayerLookup implements chat.PlayerLookup over Server.players for a single world.
// Name lookup is case-insensitive, matching net/server/PlayerStorage.java:getCharacterByName.
type worldPlayerLookup struct {
	srv   *Server
	world int
}

func (l worldPlayerLookup) FindByName(name string) chat.WhisperPlayer {
	l.srv.mu.Lock()
	defer l.srv.mu.Unlock()
	for _, m := range l.srv.players {
		if m.world == l.world && strings.EqualFold(m.name, name) {
			return remotePlayer{m, m.now.Load()}
		}
	}
	return nil
}

func (l worldPlayerLookup) FindByID(id int32) chat.WhisperPlayer {
	l.srv.mu.Lock()
	defer l.srv.mu.Unlock()
	m := l.srv.player(l.world, id)
	if m == nil {
		return nil
	}
	return remotePlayer{m, m.now.Load()}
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

// OnlineChannels lists every open channel of the world, with its players and the names of
// their maps. Port of client/command/commands/gm0/OnlineCommand.java.
func (w worldOnlineProvider) OnlineChannels() []chat.OnlineChannel {
	type here struct {
		chat.OnlinePlayer
		channel int
		mapID   int32
	}
	var players []here
	byChannel := map[int][]chat.OnlinePlayer{}
	func() {
		w.srv.mu.Lock()
		defer w.srv.mu.Unlock()
		for key, open := range w.srv.open {
			if open && key.world == w.world {
				byChannel[key.channel] = nil
			}
		}
		for _, o := range w.srv.players {
			if o.world == w.world {
				players = append(players, here{chat.OnlinePlayer{Name: o.name, GMLevel: int(o.gmLevel.Load())}, o.channel, o.now.Load().mapID})
			}
		}
	}()
	for _, p := range players {
		p.MapName = w.srv.mapName(p.mapID)
		byChannel[p.channel] = append(byChannel[p.channel], p.OnlinePlayer)
	}
	out := make([]chat.OnlineChannel, 0, len(byChannel))
	for _, id := range slices.Sorted(maps.Keys(byChannel)) {
		out = append(out, chat.OnlineChannel{ChannelID: id, Players: byChannel[id]})
	}
	return out
}

// mapName is MapleMap.getMapName, "" where the map is not known.
func (srv *Server) mapName(id int32) string {
	handle, err := srv.maps.Map(id)
	if err != nil || handle == nil {
		return ""
	}
	if m := mapData(handle); m != nil {
		return m.Name
	}
	return ""
}
