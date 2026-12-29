// Package world models MapleStory worlds and channels, including channel port
// assignment, world names/flags, rates, and capacity calculations.
//
// Ported from net/server/world/World.java, net/server/channel/Channel.java,
// net/server/Server.java, and constants/game/GameConstants.java.
package world

import (
	"fmt"
	"math"
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/config"
)

const (
	// BaseChannelPort is the TCP port for world 0, channel 1.
	// Ported from net/server/channel/Channel.java:BASE_PORT.
	BaseChannelPort = 7575

	// MaxWorlds is the maximum number of named worlds in MapleStory v83.
	// Matches constants/game/GameConstants.java:WORLD_NAMES.length.
	MaxWorlds = 21

	// MaxChannelsPerWorld is the maximum channel count supported by the v83
	// login world-list packet (config.yaml: CHANNEL_SIZE).
	MaxChannelsPerWorld = 20
)

// Flag identifies the badge shown next to a world on the login screen.
// Matches config.yaml flag types (0 = nothing, 1 = event, 2 = new, 3 = hot).
type Flag uint8

const (
	FlagNone  Flag = 0
	FlagEvent Flag = 1
	FlagNew   Flag = 2
	FlagHot   Flag = 3
)

// CapacityStatus represents a world's load status on the login screen.
// Ported from net/server/world/World.java:getWorldCapacityStatus.
type CapacityStatus int

const (
	CapacityNormal CapacityStatus = 0
	CapacityBusy   CapacityStatus = 1
	CapacityFull   CapacityStatus = 2
)

// ChannelState represents the lifecycle state of a channel server.
type ChannelState int

const (
	ChannelOffline ChannelState = iota
	ChannelOnline
	ChannelShuttingDown
)

// worldNames maps 0-based world IDs to their display names.
// Ported from constants/game/GameConstants.java:WORLD_NAMES.
var worldNames = [MaxWorlds]string{
	"Scania", "Bera", "Broa", "Windia", "Khaini", "Bellocan",
	"Mardia", "Kradia", "Yellonde", "Demethos", "Galicia",
	"El Nido", "Zenith", "Arcenia", "Kastia", "Judis",
	"Plana", "Kalluna", "Stius", "Croa", "Medere",
}

// Name returns the display name for a 0-based world ID, or "" if out of range.
// Ported from constants/game/GameConstants.java:WORLD_NAMES.
func Name(worldID int) string {
	if worldID < 0 || worldID >= len(worldNames) {
		return ""
	}
	return worldNames[worldID]
}

// Names returns a copy of all 21 MapleStory v83 world names indexed by world ID.
func Names() []string {
	out := make([]string, len(worldNames))
	copy(out, worldNames[:])
	return out
}

// ChannelPort computes the TCP port for a 0-indexed world and 1-indexed channel.
// Ported from net/server/channel/Channel.java:Channel:
//
//	this.port = BASE_PORT + (this.channel - 1) + (world * 100);
//
// For world 0, channels 1..3 map to 7575, 7576, 7577.
// For world 1, channels 1..3 map to 7675, 7676, 7677.
func ChannelPort(worldID, channelID int) int {
	return BaseChannelPort + (channelID - 1) + (worldID * 100)
}

// ChannelPortByIndex computes the TCP port for a 0-indexed world and 0-indexed
// channel offset (equivalent to ChannelPort(worldID, channelIndex+1)).
// Matches the docker-compose.yml WWCC formula (7575 + channelIndex + worldID*100).
func ChannelPortByIndex(worldID, channelIndex int) int {
	return ChannelPort(worldID, channelIndex+1)
}

// Rates holds a world's gameplay multipliers.
// Ported from net/server/world/World.java and config/WorldConfig.java.
type Rates struct {
	Exp      int
	Meso     int
	Drop     int
	BossDrop int
	Quest    int
	Travel   int
	Fishing  int
}

// DefaultRates returns 1x rates for all multipliers.
func DefaultRates() Rates {
	return Rates{
		Exp:      1,
		Meso:     1,
		Drop:     1,
		BossDrop: 1,
		Quest:    1,
		Travel:   1,
		Fishing:  1,
	}
}

// RatesFromConfig builds Rates from a config.WorldConfig, defaulting any
// non-positive value to 1.
func RatesFromConfig(wc config.WorldConfig) Rates {
	pos := func(v int) int {
		if v <= 0 {
			return 1
		}
		return v
	}
	return Rates{
		Exp:      pos(wc.ExpRate),
		Meso:     pos(wc.MesoRate),
		Drop:     pos(wc.DropRate),
		BossDrop: pos(wc.BossDropRate),
		Quest:    pos(wc.QuestRate),
		Travel:   pos(wc.TravelRate),
		Fishing:  pos(wc.FishingRate),
	}
}

// TransportationTime scales a travel duration by TravelRate.
// Ported from net/server/world/World.java:getTransportationTime.
func (r Rates) TransportationTime(travelTime int) int {
	rate := r.Travel
	if rate <= 0 {
		rate = 1
	}
	return int(math.Ceil(float64(travelTime) / float64(rate)))
}

// Channel represents a single game channel belonging to a World.
// Channel IDs are 1-indexed (1..20), matching Java.
// All methods are safe for concurrent use.
// Ported from net/server/channel/Channel.java.
type Channel struct {
	id    int
	port  int
	host  string
	world *World

	mu            sync.RWMutex
	loadLimit     int
	players       int
	awayPlayers   int
	serverMessage string
	state         ChannelState
}

// ID returns the 1-indexed channel ID.
// Ported from net/server/channel/Channel.java:getId.
func (c *Channel) ID() int {
	return c.id
}

// WorldID returns the 0-indexed owning world ID.
// Ported from net/server/channel/Channel.java:getWorld.
func (c *Channel) WorldID() int {
	return c.world.id
}

// World returns the owning World.
// Ported from net/server/channel/Channel.java:getWorldServer.
func (c *Channel) World() *World {
	return c.world
}

// Port returns the channel's TCP listen port.
func (c *Channel) Port() int {
	return c.port
}

// Addr returns the channel's "host:port" string.
// Ported from net/server/channel/Channel.java:getIP.
func (c *Channel) Addr() string {
	return fmt.Sprintf("%s:%d", c.host, c.port)
}

// LoadLimit returns CHANNEL_LOAD for this channel.
func (c *Channel) LoadLimit() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.loadLimit
}

// State returns the channel's lifecycle state.
func (c *Channel) State() ChannelState {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state
}

// SetState updates the channel's lifecycle state.
func (c *Channel) SetState(s ChannelState) {
	c.mu.Lock()
	c.state = s
	c.mu.Unlock()
}

// ServerMessage returns the channel's current banner message.
// Ported from net/server/channel/Channel.java:getServerMessage.
func (c *Channel) ServerMessage() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.serverMessage
}

// SetServerMessage updates the channel's banner message.
// Ported from net/server/channel/Channel.java:setServerMessage.
func (c *Channel) SetServerMessage(msg string) {
	c.mu.Lock()
	c.serverMessage = msg
	c.mu.Unlock()
}

// PlayerCount returns the number of currently connected players in this channel.
func (c *Channel) PlayerCount() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.players
}

// SetPlayerCount sets the channel's player count (clamped at 0).
func (c *Channel) SetPlayerCount(n int) {
	if n < 0 {
		n = 0
	}
	c.mu.Lock()
	c.players = n
	c.mu.Unlock()
}

// AddPlayer increments the channel's player count by 1.
func (c *Channel) AddPlayer() {
	c.mu.Lock()
	c.players++
	c.mu.Unlock()
}

// RemovePlayer decrements the channel's player count by 1 (clamped at 0).
func (c *Channel) RemovePlayer() {
	c.mu.Lock()
	if c.players > 0 {
		c.players--
	}
	c.mu.Unlock()
}

// SetAwayCount sets the count of players temporarily away (Cash Shop / MTS).
func (c *Channel) SetAwayCount(n int) {
	if n < 0 {
		n = 0
	}
	c.mu.Lock()
	c.awayPlayers = n
	c.mu.Unlock()
}

// Capacity returns the channel's login-list load gauge scaled to 800.
// Ported from net/server/channel/Channel.java:getChannelCapacity:
//
//	(int) Math.ceil(((float) players / CHANNEL_LOAD) * 800)
func (c *Channel) Capacity() int {
	c.mu.RLock()
	players := c.players
	limit := c.loadLimit
	c.mu.RUnlock()
	if limit <= 0 {
		return 0
	}
	return int(math.Ceil(float64((float32(players) / float32(limit)) * 800)))
}

// CanUninstall reports whether this channel has no active or away players.
// Ported from net/server/channel/Channel.java:canUninstall.
func (c *Channel) CanUninstall() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.players == 0 && c.awayPlayers == 0
}

// World represents a game world (e.g. Scania) owning a set of 1-indexed channels.
// All methods are safe for concurrent use.
// Ported from net/server/world/World.java and net/server/Server.java:initWorld.
type World struct {
	id          int
	name        string
	host        string
	channelLoad int
	maxChannels int

	mu            sync.RWMutex
	flag          Flag
	serverMessage string
	eventMessage  string
	recommended   string
	rates         Rates
	channels      []*Channel
}

// New constructs a World with 1-indexed channels 1..wc.Channels.
// Ported from net/server/Server.java:initWorld and net/server/world/World.java.
func New(id int, wc config.WorldConfig, srv config.ServerConfig) *World {
	host := srv.Host
	if host == "" {
		host = "127.0.0.1"
	}
	channelLoad := srv.ChannelLoad
	if channelLoad <= 0 {
		channelLoad = 100
	}
	maxCh := srv.ChannelSize
	if maxCh <= 0 {
		maxCh = MaxChannelsPerWorld
	}
	chCount := wc.Channels
	if chCount < 0 {
		chCount = 0
	}
	if chCount > maxCh {
		chCount = maxCh
	}

	w := &World{
		id:            id,
		name:          Name(id),
		host:          host,
		channelLoad:   channelLoad,
		maxChannels:   maxCh,
		flag:          Flag(wc.Flag),
		serverMessage: wc.ServerMessage,
		eventMessage:  wc.EventMessage,
		recommended:   wc.WhyAmIRecommended,
		rates:         RatesFromConfig(wc),
		channels:      make([]*Channel, 0, chCount),
	}

	for chID := 1; chID <= chCount; chID++ {
		w.channels = append(w.channels, &Channel{
			id:            chID,
			port:          ChannelPort(id, chID),
			host:          host,
			world:         w,
			loadLimit:     channelLoad,
			serverMessage: wc.ServerMessage,
			state:         ChannelOffline,
		})
	}
	return w
}

// FromConfig builds all active worlds described by cfg.
// Ported from net/server/Server.java:init.
func FromConfig(cfg *config.Config) []*World {
	if cfg == nil {
		cfg = config.Default()
	}
	active := cfg.ActiveWorlds()
	if len(active) > MaxWorlds {
		active = active[:MaxWorlds]
	}
	worlds := make([]*World, len(active))
	for i, wc := range active {
		worlds[i] = New(i, wc, cfg.Server)
	}
	return worlds
}

// ID returns the 0-indexed world ID.
// Ported from net/server/world/World.java:getId.
func (w *World) ID() int {
	return w.id
}

// Name returns the world's display name (e.g. "Scania").
func (w *World) Name() string {
	return w.name
}

// Flag returns the world's login screen badge flag.
// Ported from net/server/world/World.java:getFlag.
func (w *World) Flag() Flag {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.flag
}

// SetFlag updates the world's login screen badge flag.
// Ported from net/server/world/World.java:setFlag.
func (w *World) SetFlag(f Flag) {
	w.mu.Lock()
	w.flag = f
	w.mu.Unlock()
}

// EventMessage returns the world's event message.
// Ported from net/server/world/World.java:getEventMessage.
func (w *World) EventMessage() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.eventMessage
}

// RecommendedMessage returns the world's why_am_i_recommended blurb.
func (w *World) RecommendedMessage() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.recommended
}

// ServerMessage returns the world's current server banner message.
func (w *World) ServerMessage() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.serverMessage
}

// SetServerMessage updates the world's banner message and propagates it to all channels.
// Mirrors net/server/Server.java:initWorld world.setServerMessage.
func (w *World) SetServerMessage(msg string) {
	w.mu.Lock()
	w.serverMessage = msg
	chs := make([]*Channel, len(w.channels))
	copy(chs, w.channels)
	w.mu.Unlock()

	for _, ch := range chs {
		ch.SetServerMessage(msg)
	}
}

// Rates returns a snapshot of the world's gameplay rates.
func (w *World) Rates() Rates {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.rates
}

// SetRates updates the world's gameplay rates.
func (w *World) SetRates(r Rates) {
	w.mu.Lock()
	w.rates = r
	w.mu.Unlock()
}

// Channel returns the 1-indexed channel, or nil if out of range.
// Ported from net/server/world/World.java:getChannel.
func (w *World) Channel(id int) *Channel {
	w.mu.RLock()
	defer w.mu.RUnlock()
	idx := id - 1
	if idx < 0 || idx >= len(w.channels) {
		return nil
	}
	return w.channels[idx]
}

// Channels returns a snapshot slice of all channels in this world.
// Ported from net/server/world/World.java:getChannels.
func (w *World) Channels() []*Channel {
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := make([]*Channel, len(w.channels))
	copy(out, w.channels)
	return out
}

// ChannelCount returns the number of channels in this world.
// Ported from net/server/world/World.java:getChannelsSize.
func (w *World) ChannelCount() int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return len(w.channels)
}

// AddChannel appends the next 1-indexed channel to the world, returning nil if
// the world is already at maxChannels.
// Ported from net/server/Server.java:addChannel and World.java:addChannel.
func (w *World) AddChannel() *Channel {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.channels) >= w.maxChannels {
		return nil
	}
	chID := len(w.channels) + 1
	ch := &Channel{
		id:            chID,
		port:          ChannelPort(w.id, chID),
		host:          w.host,
		world:         w,
		loadLimit:     w.channelLoad,
		serverMessage: w.serverMessage,
		state:         ChannelOffline,
	}
	w.channels = append(w.channels, ch)
	return ch
}

// RemoveChannel removes the highest-numbered channel if it can be uninstalled,
// returning the removed channel's 1-indexed ID, or -1 if none could be removed.
// Ported from net/server/world/World.java:removeChannel.
func (w *World) RemoveChannel() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.channels) == 0 {
		return -1
	}
	last := w.channels[len(w.channels)-1]
	if !last.CanUninstall() {
		return -1
	}
	w.channels = w.channels[:len(w.channels)-1]
	last.SetState(ChannelOffline)
	return last.id
}

// PlayerCount returns the sum of connected players across all channels.
func (w *World) PlayerCount() int {
	chs := w.Channels()
	total := 0
	for _, ch := range chs {
		total += ch.PlayerCount()
	}
	return total
}

// CapacityStatus returns 0 (normal), 1 (>= 80% full), or 2 (full).
// Ported from net/server/world/World.java:getWorldCapacityStatus.
func (w *World) CapacityStatus() CapacityStatus {
	chs := w.Channels()
	worldCap := len(chs) * w.channelLoad
	num := 0
	for _, ch := range chs {
		num += ch.PlayerCount()
	}
	if num >= worldCap {
		return CapacityFull
	}
	if float64(num) >= float64(worldCap)*0.8 {
		return CapacityBusy
	}
	return CapacityNormal
}

// IsFull reports whether the world has reached its player capacity.
// Ported from net/server/world/World.java:isWorldCapacityFull.
func (w *World) IsFull() bool {
	return w.CapacityStatus() == CapacityFull
}

// CanUninstall reports whether every channel in this world can be uninstalled.
// Ported from net/server/world/World.java:canUninstall.
func (w *World) CanUninstall() bool {
	for _, ch := range w.Channels() {
		if !ch.CanUninstall() {
			return false
		}
	}
	return true
}
