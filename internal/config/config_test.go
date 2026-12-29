package config

import (
	"os"
	"path/filepath"
	"testing"
)

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"ASSETS_PATH",
		"DB_HOST",
		"DB_PORT",
		"DB_USER",
		"DB_PASS",
		"DB_NAME",
		"VOYAGE_DB",
		"VOYAGE_LOGIN_PORT",
		"VOYAGE_CLIENT_KEY",
		"ADMIN_PORT",
		"ADMIN_HOST",
		"ADMIN_PASSWORD",
		"BOT_API_KEY",
	} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unsetenv %s: %v", key, err)
		}
	}
}

func TestDefaultMatchesDockerJavaServer(t *testing.T) {
	clearConfigEnv(t)

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load(\"\"): %v", err)
	}

	if cfg.Server.LoginPort != 8484 {
		t.Fatalf("LoginPort = %d, want 8484", cfg.Server.LoginPort)
	}
	if got, want := cfg.DSN(), "root@tcp(127.0.0.1:3307)/voyage"; got != want {
		t.Fatalf("DSN() = %q, want %q", got, want)
	}
	if cfg.Server.DBPoolSize != 30 {
		t.Fatalf("DBPoolSize = %d, want 30", cfg.Server.DBPoolSize)
	}
	if cfg.Server.Worlds != 1 {
		t.Fatalf("Server.Worlds = %d, want 1", cfg.Server.Worlds)
	}
	if cfg.Server.ChannelLoad != 100 {
		t.Fatalf("ChannelLoad = %d, want 100", cfg.Server.ChannelLoad)
	}
	if !cfg.Server.UseAutosave {
		t.Fatal("UseAutosave = false, want true")
	}
	if !cfg.Server.AutomaticRegister || !cfg.Server.BcryptMigration {
		t.Fatal("expected AutomaticRegister and BcryptMigration to default true")
	}
	if cfg.Server.Host != "127.0.0.1" || cfg.Server.LANHost != "127.0.0.1" || cfg.Server.LocalHost != "127.0.0.1" {
		t.Fatalf("hosts = (%q, %q, %q), want all 127.0.0.1", cfg.Server.Host, cfg.Server.LANHost, cfg.Server.LocalHost)
	}

	worlds := cfg.ActiveWorlds()
	if len(worlds) != 1 {
		t.Fatalf("len(ActiveWorlds()) = %d, want 1", len(worlds))
	}
	w := worlds[0]
	if w.Flag != 2 || w.Channels != 3 {
		t.Fatalf("Scania world = {Flag:%d Channels:%d}, want {Flag:2 Channels:3}", w.Flag, w.Channels)
	}
	if w.ExpRate != 1 || w.MesoRate != 1 || w.DropRate != 1 || w.BossDropRate != 1 ||
		w.QuestRate != 1 || w.TravelRate != 1 || w.FishingRate != 1 {
		t.Fatalf("Scania rates = %+v, want all 1", w)
	}
	if w.ServerMessage != "Welcome to Scania!" || w.EventMessage != "Scania!" || w.WhyAmIRecommended != "Welcome to Scania!" {
		t.Fatalf("Scania messages = %+v", w)
	}
}

func TestLoadYAMLFixture(t *testing.T) {
	clearConfigEnv(t)

	fixture := `
worlds:
  - flag: 3
    server_message: Welcome to Scania Test!
    event_message: Double EXP!
    why_am_i_recommended: Play Scania!
    channels: 4
    exp_rate: 2
    meso_rate: 3
    drop_rate: 4
    boss_drop_rate: 5
    quest_rate: 2
    fishing_rate: 3
    travel_rate: 2
  - flag: 1
    server_message: Welcome to Bera!
    event_message: Bera!
    why_am_i_recommended: Play Bera!
    channels: 2

server:
  DB_URL_FORMAT: "jdbc:mysql://%s:3306/voyage_test"
  DB_HOST: "db.internal"
  DB_USER: "maple"
  DB_PASS: "secret"
  DB_POOL_SIZE: 50
  ASSETS_PATH: "/opt/server/assets"
  ADMIN_PORT: 8585
  ADMIN_HOST: "127.0.0.1"
  ADMIN_PASSWORD: "adminpw"
  BOT_API_KEY: "botkey"
  WORLDS: 2
  CHANNEL_LOAD: 150
  ENABLE_PIC: true
  USE_AUTOSAVE: false
  USE_UNKNOWN_GAMEPLAY_FLAG: true
  HOST: "203.0.113.10"
  LANHOST: "192.168.1.5"
  LOCALHOST: "127.0.0.1"
`
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load(%q): %v", path, err)
	}

	if got, want := cfg.DSN(), "maple:secret@tcp(db.internal:3306)/voyage_test"; got != want {
		t.Fatalf("DSN() = %q, want %q", got, want)
	}
	if cfg.Server.DBPoolSize != 50 {
		t.Fatalf("DBPoolSize = %d, want 50", cfg.Server.DBPoolSize)
	}
	if cfg.Server.AssetsPath != "/opt/server/assets" {
		t.Fatalf("AssetsPath = %q, want /opt/server/assets", cfg.Server.AssetsPath)
	}
	if cfg.Server.AdminPort != 8585 || cfg.Server.AdminHost != "127.0.0.1" || cfg.Server.AdminPassword != "adminpw" {
		t.Fatalf("Admin config = (%d, %q, %q)", cfg.Server.AdminPort, cfg.Server.AdminHost, cfg.Server.AdminPassword)
	}
	if cfg.Server.BotAPIKey != "botkey" {
		t.Fatalf("BotAPIKey = %q, want botkey", cfg.Server.BotAPIKey)
	}
	if !cfg.Server.EnablePIC || cfg.Server.UseAutosave {
		t.Fatalf("flags EnablePIC=%v UseAutosave=%v, want true/false", cfg.Server.EnablePIC, cfg.Server.UseAutosave)
	}
	if cfg.Server.Host != "203.0.113.10" || cfg.Server.LANHost != "192.168.1.5" {
		t.Fatalf("hosts = (%q, %q)", cfg.Server.Host, cfg.Server.LANHost)
	}

	worlds := cfg.ActiveWorlds()
	if len(worlds) != 2 {
		t.Fatalf("len(ActiveWorlds()) = %d, want 2", len(worlds))
	}
	if worlds[0].Channels != 4 || worlds[0].ExpRate != 2 || worlds[0].MesoRate != 3 ||
		worlds[0].DropRate != 4 || worlds[0].BossDropRate != 5 || worlds[0].QuestRate != 2 ||
		worlds[0].FishingRate != 3 || worlds[0].TravelRate != 2 {
		t.Fatalf("world[0] = %+v", worlds[0])
	}
	// World 1 omits rate fields in YAML — must inherit Java WorldConfig default of 1.
	if worlds[1].Channels != 2 || worlds[1].ExpRate != 1 || worlds[1].MesoRate != 1 ||
		worlds[1].DropRate != 1 || worlds[1].BossDropRate != 1 || worlds[1].QuestRate != 1 ||
		worlds[1].FishingRate != 1 || worlds[1].TravelRate != 1 {
		t.Fatalf("world[1] omitted rates did not default to 1: %+v", worlds[1])
	}
}

func TestEnvOverridePrecedence(t *testing.T) {
	clearConfigEnv(t)

	fixture := `
server:
  LOGIN_PORT: 9000
  DB_URL_FORMAT: "jdbc:mysql://%s:3306/from_yaml"
  DB_HOST: "yaml-host"
  DB_USER: "yaml-user"
  DB_PASS: "yaml-pass"
  ASSETS_PATH: "/yaml/assets"
  ADMIN_PORT: 8500
  ADMIN_PASSWORD: "yaml-admin-pw"
  BOT_API_KEY: "yaml-bot-key"
`
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	t.Setenv("ASSETS_PATH", "/env/assets")
	t.Setenv("DB_HOST", "10.0.0.2")
	t.Setenv("DB_PORT", "3308")
	t.Setenv("DB_USER", "envuser")
	t.Setenv("DB_PASS", "envpass")
	t.Setenv("DB_NAME", "envdb")
	t.Setenv("VOYAGE_LOGIN_PORT", "8499")
	t.Setenv("VOYAGE_CLIENT_KEY", "secret-relay-key")
	t.Setenv("ADMIN_PORT", "8586")
	t.Setenv("ADMIN_HOST", "127.0.0.1")
	t.Setenv("ADMIN_PASSWORD", "env-admin-pw")
	t.Setenv("BOT_API_KEY", "env-bot-key")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Server.AssetsPath != "/env/assets" {
		t.Fatalf("AssetsPath = %q, want /env/assets", cfg.Server.AssetsPath)
	}
	if cfg.Server.LoginPort != 8499 {
		t.Fatalf("LoginPort = %d, want 8499", cfg.Server.LoginPort)
	}
	if !cfg.Server.AuthenticatedClient || cfg.Server.ClientKey != "secret-relay-key" {
		t.Fatalf("ClientKey = (%v, %q), want (true, secret-relay-key)", cfg.Server.AuthenticatedClient, cfg.Server.ClientKey)
	}
	if cfg.Server.AdminPort != 8586 || cfg.Server.AdminHost != "127.0.0.1" || cfg.Server.AdminPassword != "env-admin-pw" {
		t.Fatalf("Admin = (%d, %q, %q)", cfg.Server.AdminPort, cfg.Server.AdminHost, cfg.Server.AdminPassword)
	}
	if cfg.Server.BotAPIKey != "env-bot-key" {
		t.Fatalf("BotAPIKey = %q, want env-bot-key", cfg.Server.BotAPIKey)
	}
	if got, want := cfg.DSN(), "envuser:envpass@tcp(10.0.0.2:3308)/envdb"; got != want {
		t.Fatalf("DSN() = %q, want %q", got, want)
	}

	// VOYAGE_DB overrides the entire DSN.
	t.Setenv("VOYAGE_DB", "root@tcp(127.0.0.1:3307)/override_db")
	cfg2, err := Load(path)
	if err != nil {
		t.Fatalf("Load with VOYAGE_DB: %v", err)
	}
	if got, want := cfg2.DSN(), "root@tcp(127.0.0.1:3307)/override_db"; got != want {
		t.Fatalf("DSN() with VOYAGE_DB = %q, want %q", got, want)
	}
}

func TestLoadErrors(t *testing.T) {
	clearConfigEnv(t)

	if _, err := Load(filepath.Join(t.TempDir(), "does-not-exist.yaml")); err == nil {
		t.Fatal("expected error for missing file")
	}

	if _, err := LoadBytes([]byte("server:\n  WORLDS: [not-an-int\n")); err == nil {
		t.Fatal("expected error for malformed YAML")
	}

	t.Setenv("VOYAGE_LOGIN_PORT", "not-a-port")
	if _, err := Load(""); err == nil {
		t.Fatal("expected error for invalid VOYAGE_LOGIN_PORT")
	}
}
