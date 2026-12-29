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

// capacityStatus returns 0 (normal), 1 (over 80% full) or 2 (full). This process has no
// channel servers, so there are no players to count until phase 4.
// Port of net/server/world/World.java getWorldCapacityStatus.
func (w *World) capacityStatus(channelLoad int) int {
	const players = 0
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
// config.yaml's. Settings the Java server also has but this port does not support are
// fixed at the shipped values: DETERRED_MULTICLIENT, COLLECTIVE_CHARSLOT,
// USE_CHARACTER_ACCOUNT_CHECK, USE_IP_VALIDATION and USE_ENFORCE_ADMIN_ACCOUNT are off.
type Config struct {
	Port        int
	Worlds      []World
	ChannelLoad int // CHANNEL_LOAD
	// ChannelPortOverride, when non-zero, is the port enterChannel sends clients
	// to for EVERY channel (dev mode: one channel server on VOYAGE_CHANNEL_PORT).
	ChannelPortOverride int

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
	cfg := DefaultConfig()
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
	if id < 0 || id >= len(c.Worlds) {
		return nil
	}
	return &c.Worlds[id]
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
	// Dev override (VOYAGE_CHANNEL_PORT): one channel server on another port, so the
	// address clients are sent to is the one it actually listens on.
	if c.ChannelPortOverride != 0 {
		return addr.IP.To4(), c.ChannelPortOverride, nil
	}
	return addr.IP.To4(), basePort + channel - 1 + world*100, nil
}
