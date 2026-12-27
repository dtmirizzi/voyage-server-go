package main

import (
	"os"
	"path/filepath"
	"testing"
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
