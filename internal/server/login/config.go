// Package login is the login server: the TCP listener, the per-connection session
// and the login handlers, ported from net/netty and net/server/handlers/login.
package login

import (
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/server/coordinator"
)

// basePort is the first channel's port. Port of net/server/channel/Channel.java BASE_PORT.
const basePort = 7575

// worldNames are the names by world id. Port of constants/game/GameConstants.java WORLD_NAMES.
var worldNames = []string{
	"Scania", "Bera", "Broa", "Windia", "Khaini", "Bellocan", "Mardia", "Kradia", "Yellonde", "Demethos", "Galicia",
	"El Nido", "Zenith", "Arcenia", "Kastia", "Judis", "Plana", "Kalluna", "Stius", "Croa", "Medere",
}

// World is one entry of config.yaml's worlds; its index is the world id.
type World struct {
	Flag         int // 0 nothing, 1 event, 2 new, 3 hot
	EventMessage string
	Recommended  string // why_am_i_recommended
	Channels     int
}

// capacityStatus returns 0 (normal), 1 (over 80% full) or 2 (full), with that many
// players in the world.
// Port of net/server/world/World.java getWorldCapacityStatus.
func (w *World) capacityStatus(channelLoad, players int) int {
	limit := w.Channels * channelLoad
	switch {
	case players >= limit:
		return 2
	case players*10 >= limit*8:
		return 1
	}
	return 0
}

// Config holds the settings the login flow reads. The names in the comments are
// config.yaml's.
type Config struct {
	Port        int
	Worlds      []World
	ChannelLoad int // CHANNEL_LOAD
	// ChannelPortOverride, when non-zero, takes the place of 7575: it is the port of the
	// first channel of the first world (VOYAGE_CHANNEL_PORT), and the others follow it
	// as they follow 7575.
	ChannelPortOverride int
	// ShowPackets logs what goes over the wire (USE_DEBUG_SHOW_PACKET).
	ShowPackets bool
	// SharedChannelPort, when non-zero, is the one port of every channel of every world
	// (VOYAGE_CHANNEL_ADVERTISE_PORT), which then routes each client by what Routed said.
	SharedChannelPort int
	// Routed, if not nil, hears which channel a character is sent to.
	Routed func(characterID int32, world, channel int)
	// Live, if not nil, returns the worlds as they are now: !addworld and the like change
	// them.
	Live func() []World

	CollectiveCharSlot    bool // COLLECTIVE_CHARSLOT
	CharacterAccountCheck bool // USE_CHARACTER_ACCOUNT_CHECK
	EnforceAdminAccount   bool // USE_ENFORCE_ADMIN_ACCOUNT

	// ChannelPlayers counts the players on a channel. Without it there are none.
	ChannelPlayers func(world, channel int) int
	// KickAccount disconnects the characters of an account that are in the game, for
	// CharacterAccountCheck.
	KickAccount func(accountID int32)
	// Coordinator holds DETERRED_MULTICLIENT and USE_IP_VALIDATION; the channels share
	// it. nil is both off.
	Coordinator *coordinator.Coordinator

	EnablePIC bool          // ENABLE_PIC
	EnablePIN bool          // ENABLE_PIN
	BypassPIC time.Duration // BYPASS_PIC_EXPIRATION, 0 is off
	BypassPIN time.Duration // BYPASS_PIN_EXPIRATION, 0 is off

	AutomaticRegister bool // AUTOMATIC_REGISTER
	BcryptMigration   bool // BCRYPT_MIGRATION

	Host      string // HOST, sent to clients from the internet
	LANHost   string // LANHOST
	LocalHost string // LOCALHOST

	AuthenticatedClient bool   // AUTHENTICATED_CLIENT
	ClientKey           string // CLIENT_KEY

	// ValidLooks reports whether a new character may look so, see LoadLooks. Without it
	// any look is taken.
	ValidLooks func(Looks) bool

	// NewEquip makes a piece of a new character's equipment, see LoadStartingEquips.
	// Without it the equipment has no stats.
	NewEquip func(itemID int32) *character.Item

	// CharacterCreated tells the game masters of a world of a new character.
	CharacterCreated func(world int, account, name string)

	// BotTokens verifies a one-use bot token. Port of BotApi.useToken in Java.
	BotTokens interface {
		Use(accountID int32, token string) bool
	}
}

// DefaultConfig returns the values of the Java server's config.yaml.
func DefaultConfig() Config {
	return Config{
		Port: 8484,
		Worlds: []World{
			{Flag: 2, EventMessage: "Scania!", Recommended: "Welcome to Scania!", Channels: 3},
		},
		ChannelLoad:       100,
		BypassPIC:         20 * time.Minute,
		BypassPIN:         15 * time.Minute,
		AutomaticRegister: true,
		BcryptMigration:   true,
		Host:              "127.0.0.1",
		LANHost:           "127.0.0.1",
		LocalHost:         "127.0.0.1",
	}
}

// ConfigFromEnv returns DefaultConfig with VOYAGE_LOGIN_PORT applied, and with the
// client key required when VOYAGE_CLIENT_KEY is set.
func ConfigFromEnv() (Config, error) {
	return withEnv(DefaultConfig())
}

// ConfigFrom returns the settings of a config.yaml, with the environment variables of
// ConfigFromEnv applied over them.
func ConfigFrom(game *config.Config) (Config, error) {
	s := game.Server
	cfg := DefaultConfig()
	if s.LoginPort != 0 {
		cfg.Port = s.LoginPort
	}
	worlds := game.ActiveWorlds()
	worlds = worlds[:min(len(worlds), len(worldNames))]
	cfg.Worlds = make([]World, len(worlds))
	for i, w := range worlds {
		cfg.Worlds[i] = World{Flag: w.Flag, EventMessage: w.EventMessage, Recommended: w.WhyAmIRecommended, Channels: w.Channels}
	}
	cfg.ChannelLoad = s.ChannelLoad
	cfg.ShowPackets = s.UseDebugShowPacket
	cfg.EnablePIC, cfg.EnablePIN = s.EnablePIC, s.EnablePIN
	cfg.BypassPIC = time.Duration(s.BypassPICExpiration) * time.Minute
	cfg.BypassPIN = time.Duration(s.BypassPINExpiration) * time.Minute
	cfg.AutomaticRegister, cfg.BcryptMigration = s.AutomaticRegister, s.BcryptMigration
	cfg.Host, cfg.LANHost, cfg.LocalHost = s.Host, s.LANHost, s.LocalHost
	cfg.AuthenticatedClient, cfg.ClientKey = s.AuthenticatedClient, s.ClientKey
	cfg.CollectiveCharSlot = s.CollectiveCharSlot
	cfg.CharacterAccountCheck = s.UseCharacterAccountCheck
	cfg.EnforceAdminAccount = s.UseEnforceAdminAccount
	return withEnv(cfg)
}

func withEnv(cfg Config) (Config, error) {
	if v := os.Getenv("VOYAGE_LOGIN_PORT"); v != "" {
		port, err := strconv.ParseUint(v, 10, 16)
		if err != nil {
			return cfg, fmt.Errorf("login: bad VOYAGE_LOGIN_PORT %q", v)
		}
		cfg.Port = int(port)
	}
	if key := os.Getenv("VOYAGE_CLIENT_KEY"); key != "" {
		cfg.AuthenticatedClient = true
		cfg.ClientKey = key
	}
	// The hosts the login tells clients the channels are at. A remote deployment
	// (Railway, a VPS behind a proxy) sets these to the address clients reach.
	if v := os.Getenv("VOYAGE_HOST"); v != "" {
		cfg.Host = v
	}
	if v := os.Getenv("VOYAGE_LANHOST"); v != "" {
		cfg.LANHost = v
	}
	if v := os.Getenv("VOYAGE_LOCALHOST"); v != "" {
		cfg.LocalHost = v
	}
	return cfg, nil
}

// world returns a world, or nil when the id has none.
// Port of net/server/Server.java getWorld.
func (c *Config) world(id int) *World {
	worlds := c.worlds()
	if id < 0 || id >= len(worlds) {
		return nil
	}
	return &worlds[id]
}

// worlds are the worlds being served.
func (c *Config) worlds() []World {
	if c.Live != nil {
		return c.Live()
	}
	return c.Worlds
}

// lanAddress matches anywhere in the address, as the Java patterns do.
// Port of net/server/coordinator/session/IpAddresses.java isLanAddress.
var lanAddress = regexp.MustCompile(`10\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[0-1])\.`)

// ChannelAddr returns where a client reaches a channel server.
// Port of net/server/Server.java getInetSocket and getIP.
func (c *Config) ChannelAddr(remoteIP string, world, channel int) (net.IP, int, error) {
	w := c.world(world)
	if w == nil || channel < 1 || channel > w.Channels {
		return nil, 0, fmt.Errorf("login: no channel %d in world %d", channel, world)
	}
	host := c.Host
	if strings.HasPrefix(remoteIP, "127.") {
		host = c.LocalHost
	} else if lanAddress.MatchString(remoteIP) {
		host = c.LANHost
	}
	addr, err := net.ResolveIPAddr("ip4", host)
	if err != nil {
		return nil, 0, fmt.Errorf("login: channel host: %w", err)
	}
	base := basePort
	if c.ChannelPortOverride != 0 {
		base = c.ChannelPortOverride
	}
	if c.SharedChannelPort != 0 {
		return addr.IP.To4(), c.SharedChannelPort, nil
	}
	return addr.IP.To4(), base + channel - 1 + world*100, nil
}
