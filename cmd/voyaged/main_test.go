package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/admin"
	"github.com/dtmirizzi/voyage-go/internal/server/login"
)

func TestLoginConfigFromEnvDefaultPort(t *testing.T) {
	t.Setenv("VOYAGE_LOGIN_PORT", "")
	if err := os.Unsetenv("VOYAGE_LOGIN_PORT"); err != nil {
		t.Fatal(err)
	}

	cfg, err := loginConfigFromEnv(devLoginPort)
	if err != nil {
		t.Fatalf("loginConfigFromEnv: %v", err)
	}
	if cfg.Port != devLoginPort {
		t.Fatalf("Port = %d, want %d", cfg.Port, devLoginPort)
	}

	t.Setenv("VOYAGE_LOGIN_PORT", "8484")
	cfg, err = loginConfigFromEnv(devLoginPort)
	if err != nil {
		t.Fatalf("loginConfigFromEnv with env: %v", err)
	}
	if cfg.Port != 8484 {
		t.Fatalf("Port = %d, want 8484", cfg.Port)
	}
}

func TestChannelPortFromEnv(t *testing.T) {
	t.Setenv("VOYAGE_CHANNEL_PORT", "")
	if err := os.Unsetenv("VOYAGE_CHANNEL_PORT"); err != nil {
		t.Fatal(err)
	}

	p, err := channelPortFromEnv(devChannelPort)
	if err != nil || p != devChannelPort {
		t.Fatalf("channelPortFromEnv default = (%d, %v), want (%d, nil)", p, err, devChannelPort)
	}

	t.Setenv("VOYAGE_CHANNEL_PORT", "7575")
	p, err = channelPortFromEnv(devChannelPort)
	if err != nil || p != 7575 {
		t.Fatalf("channelPortFromEnv 7575 = (%d, %v), want (7575, nil)", p, err)
	}

	t.Setenv("VOYAGE_CHANNEL_PORT", "0")
	if _, err := channelPortFromEnv(devChannelPort); err == nil {
		t.Fatal("expected error for VOYAGE_CHANNEL_PORT=0")
	}
}

func TestResolveAssetsPathPrecedence(t *testing.T) {
	t.Setenv("VOYAGE_ASSETS", "")
	t.Setenv("ASSETS_PATH", "")
	_ = os.Unsetenv("VOYAGE_ASSETS")
	_ = os.Unsetenv("ASSETS_PATH")

	tmp := t.TempDir()
	fallback := filepath.Join(tmp, "fallback-assets")
	if err := os.MkdirAll(fallback, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := resolveAssetsPath(fallback); got != fallback {
		t.Fatalf("fallback = %q, want %q", got, fallback)
	}

	t.Setenv("ASSETS_PATH", "/from/assets_path")
	if got := resolveAssetsPath(fallback); got != "/from/assets_path" {
		t.Fatalf("ASSETS_PATH = %q, want /from/assets_path", got)
	}

	t.Setenv("VOYAGE_ASSETS", "/from/voyage_assets")
	if got := resolveAssetsPath(fallback); got != "/from/voyage_assets" {
		t.Fatalf("VOYAGE_ASSETS = %q, want /from/voyage_assets", got)
	}
}

func TestScriptsPath(t *testing.T) {
	t.Setenv("VOYAGE_SCRIPTS", "")
	if got, want := scriptsPath("/repo/voyage-assets"), "/repo/apps/Voyage-Server/scripts"; got != want {
		t.Errorf("default %q, want %q", got, want)
	}
	t.Setenv("VOYAGE_SCRIPTS", "/scripts")
	if got := scriptsPath("/repo/voyage-assets"); got != "/scripts" {
		t.Errorf("got %q, want /scripts", got)
	}
}

// Behind a proxy the public channel port differs from the one we listen on, so
// the login must advertise the proxy's port, not VOYAGE_CHANNEL_PORT.
func TestChannelAdvertisePortOverridesListenPort(t *testing.T) {
	t.Setenv("VOYAGE_CHANNEL_PORT", "7585")
	t.Setenv("VOYAGE_CHANNEL_ADVERTISE_PORT", "25140")

	cfg, err := loginConfigFromEnv(devLoginPort)
	if err != nil {
		t.Fatalf("loginConfigFromEnv: %v", err)
	}
	// every channel of every world is at the one advertised port
	cfg.Worlds = []login.World{{Channels: 3}, {Channels: 2}}
	for _, at := range [][2]int{{0, 1}, {0, 3}, {1, 2}} {
		if _, port, err := cfg.ChannelAddr("127.0.0.1", at[0], at[1]); err != nil || port != 25140 {
			t.Fatalf("world %d channel %d: port %d, %v", at[0], at[1], port, err)
		}
	}
}

func TestBadChannelAdvertisePortIsRejected(t *testing.T) {
	t.Setenv("VOYAGE_CHANNEL_PORT", "")
	t.Setenv("VOYAGE_CHANNEL_ADVERTISE_PORT", "not-a-port")
	if _, err := loginConfigFromEnv(devLoginPort); err == nil {
		t.Fatal("expected an error for a bad VOYAGE_CHANNEL_ADVERTISE_PORT")
	}
}

// The hosts the login tells clients to use come from the environment, so a
// remote deployment can point them at its public address.
func TestLoginHostsFromEnv(t *testing.T) {
	t.Setenv("VOYAGE_HOST", "shuttle-abc.proxy.rlwy.net")
	t.Setenv("VOYAGE_LANHOST", "10.0.0.5")
	t.Setenv("VOYAGE_LOCALHOST", "192.168.1.9")

	cfg, err := loginConfigFromEnv(devLoginPort)
	if err != nil {
		t.Fatalf("loginConfigFromEnv: %v", err)
	}
	if cfg.Host != "shuttle-abc.proxy.rlwy.net" || cfg.LANHost != "10.0.0.5" || cfg.LocalHost != "192.168.1.9" {
		t.Fatalf("hosts = %q/%q/%q, want the env values", cfg.Host, cfg.LANHost, cfg.LocalHost)
	}
}

func TestAdminConfigFromEnvDefaultPort(t *testing.T) {
	t.Setenv("ADMIN_PORT", "")
	t.Setenv("VOYAGE_ADMIN_PORT", "")
	_ = os.Unsetenv("ADMIN_PORT")
	_ = os.Unsetenv("VOYAGE_ADMIN_PORT")

	// Non-all mode: Java default 8585.
	cfg := adminConfigFromEnv(false)
	if cfg.Port != 8585 {
		t.Fatalf("non-all port = %d, want 8585", cfg.Port)
	}

	// -all mode: dev default 8586.
	cfg = adminConfigFromEnv(true)
	if cfg.Port != 8586 {
		t.Fatalf("-all port = %d, want 8586", cfg.Port)
	}
}

func TestAdminConfigFromEnvVoyageAdminPort(t *testing.T) {
	t.Setenv("ADMIN_PORT", "8585")
	t.Setenv("VOYAGE_ADMIN_PORT", "9999")

	cfg := adminConfigFromEnv(false)
	if cfg.Port != 9999 {
		t.Fatalf("VOYAGE_ADMIN_PORT port = %d, want 9999", cfg.Port)
	}

	t.Setenv("ADMIN_PORT", "")
	t.Setenv("VOYAGE_ADMIN_PORT", "7777")
	_ = os.Unsetenv("ADMIN_PORT")

	cfg = adminConfigFromEnv(true)
	if cfg.Port != 7777 {
		t.Fatalf("-all with VOYAGE_ADMIN_PORT = %d, want 7777", cfg.Port)
	}
}

func TestAdminConfigFromEnvPasswordFallback(t *testing.T) {
	t.Setenv("ADMIN_PASSWORD", "")
	t.Setenv("VOYAGE_ADMIN_PASSWORD", "")
	_ = os.Unsetenv("ADMIN_PASSWORD")
	_ = os.Unsetenv("VOYAGE_ADMIN_PASSWORD")

	// No password set.
	cfg := adminConfigFromEnv(false)
	if cfg.Password != "" {
		t.Fatalf("password = %q, want empty", cfg.Password)
	}

	// ADMIN_PASSWORD set.
	t.Setenv("ADMIN_PASSWORD", "direct-pw")
	cfg = adminConfigFromEnv(false)
	if cfg.Password != "direct-pw" {
		t.Fatalf("ADMIN_PASSWORD = %q, want direct-pw", cfg.Password)
	}

	// Only VOYAGE_ADMIN_PASSWORD set.
	t.Setenv("ADMIN_PASSWORD", "")
	t.Setenv("VOYAGE_ADMIN_PASSWORD", "fallback-pw")
	_ = os.Unsetenv("ADMIN_PASSWORD")
	cfg = adminConfigFromEnv(false)
	if cfg.Password != "fallback-pw" {
		t.Fatalf("VOYAGE_ADMIN_PASSWORD = %q, want fallback-pw", cfg.Password)
	}
}

func TestAdminConfigFromEnvBotKey(t *testing.T) {
	t.Setenv("BOT_API_KEY", "")
	_ = os.Unsetenv("BOT_API_KEY")

	cfg := adminConfigFromEnv(false)
	if cfg.BotKey != "" {
		t.Fatalf("BotKey = %q, want empty", cfg.BotKey)
	}

	t.Setenv("BOT_API_KEY", "my-bot-key")
	cfg = adminConfigFromEnv(false)
	if cfg.BotKey != "my-bot-key" {
		t.Fatalf("BotKey = %q, want my-bot-key", cfg.BotKey)
	}
}

func TestAdminConfigFromEnvHost(t *testing.T) {
	t.Setenv("ADMIN_HOST", "")
	_ = os.Unsetenv("ADMIN_HOST")

	cfg := adminConfigFromEnv(false)
	if cfg.Host != "0.0.0.0" {
		t.Fatalf("Host = %q, want 0.0.0.0", cfg.Host)
	}

	t.Setenv("ADMIN_HOST", "127.0.0.1")
	cfg = adminConfigFromEnv(false)
	if cfg.Host != "127.0.0.1" {
		t.Fatalf("Host = %q, want 127.0.0.1", cfg.Host)
	}
}

func TestAdminConfigImplementsBotTokens(t *testing.T) {
	// Verify admin.Tokens implements the BotTokens interface.
	tokens := admin.NewTokens()
	tok, _ := tokens.Mint(1)
	if !tokens.Use(1, tok) {
		t.Fatal("Use returned false for a valid token")
	}
	// Already consumed.
	if tokens.Use(1, tok) {
		t.Fatal("Use returned true for a consumed token")
	}
	// Wrong token.
	tok2, _ := tokens.Mint(1)
	if tokens.Use(1, "wrong") {
		t.Fatal("Use returned true for a wrong token")
	}
	_ = tok2
}
