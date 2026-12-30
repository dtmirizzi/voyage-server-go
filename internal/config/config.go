// Package config loads Voyage-Server YAML configuration with environment
// overrides and defaults matching the dockerized Java server.
//
// Ported from config/YamlConfig.java, config/ServerConfig.java,
// config/WorldConfig.java, tools/DatabaseConnection.java,
// provider/DataProviderFactory.java, and net/server/admin/AdminServer.java.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// DefaultLoginPort is the login server's TCP listen port.
	// Ported from net/server/Server.java:init (initLoginServer(8484)).
	DefaultLoginPort = 8484

	// DefaultDBHost, DefaultDBPort, DefaultDBName, and DefaultDBUser match
	// the dockerized Java server's exposed MySQL instance and database.DefaultDSN.
	DefaultDBHost = "127.0.0.1"
	DefaultDBPort = 3307
	DefaultDBName = "voyage"
	DefaultDBUser = "root"
)

// Config is the top-level server configuration.
// Ported from config/YamlConfig.java.
type Config struct {
	Worlds []WorldConfig `yaml:"worlds"`
	Server ServerConfig  `yaml:"server"`
}

// WorldConfig holds per-world settings from config.yaml.
// Ported from config/WorldConfig.java.
type WorldConfig struct {
	Flag              int    `yaml:"flag"`
	ServerMessage     string `yaml:"server_message"`
	EventMessage      string `yaml:"event_message"`
	WhyAmIRecommended string `yaml:"why_am_i_recommended"`
	Channels          int    `yaml:"channels"`
	ExpRate           int    `yaml:"exp_rate"`
	MesoRate          int    `yaml:"meso_rate"`
	DropRate          int    `yaml:"drop_rate"`
	BossDropRate      int    `yaml:"boss_drop_rate"`
	QuestRate         int    `yaml:"quest_rate"`
	TravelRate        int    `yaml:"travel_rate"`
	FishingRate       int    `yaml:"fishing_rate"`
}

// DefaultWorldConfig returns a WorldConfig populated with Java's field defaults.
// Ported from config/WorldConfig.java.
func DefaultWorldConfig() WorldConfig {
	return WorldConfig{
		Flag:          0,
		ServerMessage: "Welcome!",
		Channels:      1,
		ExpRate:       1,
		MesoRate:      1,
		DropRate:      1,
		BossDropRate:  1,
		QuestRate:     1,
		TravelRate:    1,
		FishingRate:   1,
	}
}

// UnmarshalYAML applies Java's WorldConfig field defaults before decoding a
// YAML world entry so omitted rate or channel fields default to 1.
func (w *WorldConfig) UnmarshalYAML(value *yaml.Node) error {
	type rawWorldConfig WorldConfig
	def := rawWorldConfig(DefaultWorldConfig())
	if err := value.Decode(&def); err != nil {
		return err
	}
	*w = WorldConfig(def)
	return nil
}

// ServerConfig holds the server-relevant subset of Java's ServerConfig.
// Field tags match config.yaml keys directly; unknown gameplay flags in a full
// Java config.yaml are ignored by yaml.v3.
// Ported from config/ServerConfig.java.
type ServerConfig struct {
	Gameplay `yaml:",inline"`

	// Ports
	LoginPort int `yaml:"LOGIN_PORT"`

	// Database Configuration
	DBURLFormat               string `yaml:"DB_URL_FORMAT"`
	DBHost                    string `yaml:"DB_HOST"`
	DBPort                    int    `yaml:"DB_PORT"`
	DBName                    string `yaml:"DB_NAME"`
	DBUser                    string `yaml:"DB_USER"`
	DBPass                    string `yaml:"DB_PASS"`
	DBDSN                     string `yaml:"DB_DSN"`
	InitConnectionPoolTimeout int    `yaml:"INIT_CONNECTION_POOL_TIMEOUT"`
	DBPoolSize                int    `yaml:"DB_POOL_SIZE"`

	// Game data
	AssetsPath string `yaml:"ASSETS_PATH"`

	// Admin page
	AdminPort     int    `yaml:"ADMIN_PORT"`
	AdminHost     string `yaml:"ADMIN_HOST"`
	AdminPassword string `yaml:"ADMIN_PASSWORD"`
	BotAPIKey     string `yaml:"BOT_API_KEY"`

	// Login / World / Channel Configuration
	Worlds        int `yaml:"WORLDS"`
	WorldListSize int `yaml:"WLDLIST_SIZE"`
	ChannelSize   int `yaml:"CHANNEL_SIZE"`
	ChannelLoad   int `yaml:"CHANNEL_LOAD"`
	ChannelLocks  int `yaml:"CHANNEL_LOCKS"`

	// Scheduled task intervals (milliseconds)
	RespawnInterval int64 `yaml:"RESPAWN_INTERVAL"`
	PurgingInterval int64 `yaml:"PURGING_INTERVAL"`
	RankingInterval int64 `yaml:"RANKING_INTERVAL"`
	CouponInterval  int64 `yaml:"COUPON_INTERVAL"`
	UpdateInterval  int64 `yaml:"UPDATE_INTERVAL"`
	TimeoutDuration int64 `yaml:"TIMEOUT_DURATION"`

	// Login / Auth flags
	EnablePIC              bool `yaml:"ENABLE_PIC"`
	EnablePIN              bool `yaml:"ENABLE_PIN"`
	BypassPICExpiration    int  `yaml:"BYPASS_PIC_EXPIRATION"`
	BypassPINExpiration    int  `yaml:"BYPASS_PIN_EXPIRATION"`
	AutomaticRegister      bool `yaml:"AUTOMATIC_REGISTER"`
	BcryptMigration        bool `yaml:"BCRYPT_MIGRATION"`
	CollectiveCharSlot     bool `yaml:"COLLECTIVE_CHARSLOT"`
	DeterredMulticlient    bool `yaml:"DETERRED_MULTICLIENT"`
	MaxAllowedAccountHWID  int  `yaml:"MAX_ALLOWED_ACCOUNT_HWID"`
	MaxAccountLoginAttempt int  `yaml:"MAX_ACCOUNT_LOGIN_ATTEMPT"`
	LoginAttemptDuration   int  `yaml:"LOGIN_ATTEMPT_DURATION"`

	// IP Configuration
	Host      string `yaml:"HOST"`
	LANHost   string `yaml:"LANHOST"`
	LocalHost string `yaml:"LOCALHOST"`
	GMServer  bool   `yaml:"GMSERVER"`

	// Operational / Server Flags
	ShutdownHook          bool   `yaml:"SHUTDOWNHOOK"`
	AuthenticatedClient   bool   `yaml:"AUTHENTICATED_CLIENT"`
	ClientKey             string `yaml:"CLIENT_KEY"`
	UseAutosave           bool   `yaml:"USE_AUTOSAVE"`
	UseDebug              bool   `yaml:"USE_DEBUG"`
	UseDebugShowPacket    bool   `yaml:"USE_DEBUG_SHOW_PACKET"`
	MinimumGMLevelToTrade int    `yaml:"MINIMUM_GM_LEVEL_TO_TRADE"`
	UseFamilySystem       bool   `yaml:"USE_FAMILY_SYSTEM"`
	UseIPValidation       bool   `yaml:"USE_IP_VALIDATION"`
	UseQuestRate          bool   `yaml:"USE_QUEST_RATE"`
	UseWholeServerRanking bool   `yaml:"USE_WHOLE_SERVER_RANKING"`

	// Gameplay switches the channel reads
	UseCharacterAccountCheck bool `yaml:"USE_CHARACTER_ACCOUNT_CHECK"`
	UseEnforceAdminAccount   bool `yaml:"USE_ENFORCE_ADMIN_ACCOUNT"`
	UseDuey                  bool `yaml:"USE_DUEY"`
	UseMTS                   bool `yaml:"USE_MTS"`
	UseItemSort              bool `yaml:"USE_ITEM_SORT"`
	UseItemSortByName        bool `yaml:"USE_ITEM_SORT_BY_NAME"`
	UseStorageItemSort       bool `yaml:"USE_STORAGE_ITEM_SORT"`
	UseSpawnRelevantLoot     bool `yaml:"USE_SPAWN_RELEVANT_LOOT"`
	UseClearOutdatedCoupons  bool `yaml:"USE_CLEAR_OUTDATED_COUPONS"`

	// Coupons, hunger and equipment leveling
	UseStackCouponRates        bool    `yaml:"USE_STACK_COUPON_RATES"`
	PetExhaustCount            int     `yaml:"PET_EXHAUST_COUNT"`
	MountExhaustCount          int     `yaml:"MOUNT_EXHAUST_COUNT"`
	PetsNeverHungry            bool    `yaml:"PETS_NEVER_HUNGRY"`
	GMPetsNeverHungry          bool    `yaml:"GM_PETS_NEVER_HUNGRY"`
	EquipExpRate               float64 `yaml:"EQUIP_EXP_RATE"`
	UseEquipmentLvlup          int     `yaml:"USE_EQUIPMNT_LVLUP"`
	UseEquipmentLvlupSlot      bool    `yaml:"USE_EQUIPMNT_LVLUP_SLOTS"`
	UseEquipmentLvlupPow       bool    `yaml:"USE_EQUIPMNT_LVLUP_POWER"`
	UseEquipmentLvlupCash      bool    `yaml:"USE_EQUIPMNT_LVLUP_CASH"`
	MaxEquipmentLvlupUp        int     `yaml:"MAX_EQUIPMNT_LVLUP_STAT_UP"`
	MaxEquipmentStat           int     `yaml:"MAX_EQUIPMNT_STAT"`
	AllowCashShopNameChange    bool    `yaml:"ALLOW_CASHSHOP_NAME_CHANGE"`
	AllowCashShopWorldTransfer bool    `yaml:"ALLOW_CASHSHOP_WORLD_TRANSFER"`
	NameChangeCooldown         int64   `yaml:"NAME_CHANGE_COOLDOWN"`
	WorldTransferCooldown      int64   `yaml:"WORLD_TRANSFER_COOLDOWN"`

	// Miscellaneous
	Timezone string `yaml:"TIMEZONE"`
	Charset  string `yaml:"CHARSET"`
}

// Default returns a Config matching the running dockerized Java server:
// login port 8484, MySQL at 127.0.0.1:3307/voyage, 1 world (Scania) with
// 3 channels and 1x rates.
func Default() *Config {
	return &Config{
		Worlds: []WorldConfig{
			{
				Flag:              2,
				ServerMessage:     "Welcome to Scania!",
				EventMessage:      "Scania!",
				WhyAmIRecommended: "Welcome to Scania!",
				Channels:          3,
				ExpRate:           1,
				MesoRate:          1,
				DropRate:          1,
				BossDropRate:      1,
				QuestRate:         1,
				TravelRate:        1,
				FishingRate:       1,
			},
		},
		Server: ServerConfig{
			Gameplay:                   defaultGameplay(),
			LoginPort:                  DefaultLoginPort,
			DBURLFormat:                fmt.Sprintf("jdbc:mysql://%%s:%d/%s", DefaultDBPort, DefaultDBName),
			DBHost:                     DefaultDBHost,
			DBPort:                     DefaultDBPort,
			DBName:                     DefaultDBName,
			DBUser:                     DefaultDBUser,
			DBPass:                     "",
			InitConnectionPoolTimeout:  90,
			DBPoolSize:                 30,
			AssetsPath:                 "../voyage-assets",
			AdminPort:                  0,
			AdminHost:                  "0.0.0.0",
			AdminPassword:              "",
			BotAPIKey:                  "",
			Worlds:                     1,
			WorldListSize:              21,
			ChannelSize:                20,
			ChannelLoad:                100,
			ChannelLocks:               20,
			RespawnInterval:            10000,
			PurgingInterval:            300000,
			RankingInterval:            3600000,
			CouponInterval:             3600000,
			UpdateInterval:             777,
			TimeoutDuration:            3600000,
			EnablePIC:                  false,
			EnablePIN:                  false,
			BypassPICExpiration:        20,
			BypassPINExpiration:        15,
			AutomaticRegister:          true,
			BcryptMigration:            true,
			CollectiveCharSlot:         false,
			DeterredMulticlient:        false,
			MaxAllowedAccountHWID:      10,
			MaxAccountLoginAttempt:     15,
			LoginAttemptDuration:       120,
			Host:                       "127.0.0.1",
			LANHost:                    "127.0.0.1",
			LocalHost:                  "127.0.0.1",
			GMServer:                   false,
			ShutdownHook:               true,
			AuthenticatedClient:        false,
			ClientKey:                  "",
			UseAutosave:                true,
			UseDebug:                   false,
			UseDebugShowPacket:         false,
			MinimumGMLevelToTrade:      4,
			UseFamilySystem:            true,
			UseIPValidation:            false,
			UseQuestRate:               false,
			UseWholeServerRanking:      false,
			UseCharacterAccountCheck:   false,
			UseEnforceAdminAccount:     false,
			UseDuey:                    true,
			UseMTS:                     true,
			UseItemSort:                true,
			UseItemSortByName:          false,
			UseStorageItemSort:         true,
			UseSpawnRelevantLoot:       true,
			UseClearOutdatedCoupons:    true,
			PetExhaustCount:            3,
			MountExhaustCount:          1,
			GMPetsNeverHungry:          true,
			EquipExpRate:               1,
			UseEquipmentLvlup:          1,
			MaxEquipmentLvlupUp:        10000,
			MaxEquipmentStat:           32767,
			AllowCashShopNameChange:    true,
			AllowCashShopWorldTransfer: true,
			NameChangeCooldown:         2592000000,
			WorldTransferCooldown:      2592000000,
			Timezone:                   "GMT",
			Charset:                    "US-ASCII",
		},
	}
}

// Load reads YAML configuration from path (if non-empty), overlays it onto
// Default(), and then applies environment variable overrides.
//
// Precedence (highest to lowest): environment variables > YAML file > defaults.
// Passing an empty path skips reading a file and applies env overrides to Default().
func Load(path string) (*Config, error) {
	if path == "" {
		cfg := Default()
		if err := applyEnv(cfg); err != nil {
			return nil, err
		}
		return cfg, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read %q: %w", path, err)
	}
	return LoadBytes(data)
}

// LoadBytes parses YAML configuration bytes on top of Default() and applies
// environment variable overrides.
func LoadBytes(data []byte) (*Config, error) {
	cfg := Default()

	// Track whether the YAML explicitly specifies DB_PORT, DB_NAME, or DB_URL_FORMAT
	// so Java's DB_URL_FORMAT ("jdbc:mysql://%s:3306/voyage") populates DBPort and
	// DBName unless the YAML explicitly overrides them.
	var presence struct {
		Server struct {
			DBURLFormat *string `yaml:"DB_URL_FORMAT"`
			DBPort      *int    `yaml:"DB_PORT"`
			DBName      *string `yaml:"DB_NAME"`
		} `yaml:"server"`
	}
	if err := yaml.Unmarshal(data, &presence); err != nil {
		return nil, fmt.Errorf("config: parse yaml: %w", err)
	}

	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("config: parse yaml: %w", err)
	}

	if presence.Server.DBURLFormat != nil {
		if port, dbName, ok := parseJDBCURL(*presence.Server.DBURLFormat); ok {
			if presence.Server.DBPort == nil && port > 0 {
				cfg.Server.DBPort = port
			}
			if presence.Server.DBName == nil && dbName != "" {
				cfg.Server.DBName = dbName
			}
		}
	}

	if err := applyEnv(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ActiveWorlds returns the configured worlds up to Server.Worlds (and capped
// by len(Worlds) and Server.WorldListSize when positive).
// Mirrors net/server/Server.java:init worldCount calculation.
func (c *Config) ActiveWorlds() []WorldConfig {
	n := c.Server.Worlds
	if n < 0 {
		n = 0
	}
	if n > len(c.Worlds) {
		n = len(c.Worlds)
	}
	if c.Server.WorldListSize > 0 && n > c.Server.WorldListSize {
		n = c.Server.WorldListSize
	}
	return c.Worlds[:n]
}

// DSN builds a go-sql-driver/mysql DSN matching database.DefaultDSN conventions
// ("root@tcp(127.0.0.1:3307)/voyage"). If Server.DBDSN (e.g. from VOYAGE_DB) is
// set, it is returned verbatim.
// Mirrors tools/DatabaseConnection.java:getDbUrl and database/database.go.
func (c *Config) DSN() string {
	if c.Server.DBDSN != "" {
		return c.Server.DBDSN
	}
	host := c.Server.DBHost
	if host == "" {
		host = DefaultDBHost
	}
	port := c.Server.DBPort
	if port <= 0 {
		port = DefaultDBPort
	}
	name := c.Server.DBName
	if name == "" {
		name = DefaultDBName
	}
	user := c.Server.DBUser
	if user == "" {
		user = DefaultDBUser
	}
	if c.Server.DBPass != "" {
		return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s", user, c.Server.DBPass, host, port, name)
	}
	return fmt.Sprintf("%s@tcp(%s:%d)/%s", user, host, port, name)
}

// applyEnv overlays environment variables onto cfg, mirroring Java's env
// overrides (DatabaseConnection, DataProviderFactory, AdminServer) and Go
// server conventions (VOYAGE_DB, VOYAGE_LOGIN_PORT, VOYAGE_CLIENT_KEY).
func applyEnv(cfg *Config) error {
	if v := strings.TrimSpace(os.Getenv("ASSETS_PATH")); v != "" {
		cfg.Server.AssetsPath = v
	}
	if v := os.Getenv("DB_HOST"); v != "" {
		cfg.Server.DBHost = v
	}
	if v := strings.TrimSpace(os.Getenv("DB_PORT")); v != "" {
		port, err := parsePort("DB_PORT", v)
		if err != nil {
			return err
		}
		cfg.Server.DBPort = port
	}
	if v := os.Getenv("DB_USER"); v != "" {
		cfg.Server.DBUser = v
	}
	if v, ok := os.LookupEnv("DB_PASS"); ok {
		cfg.Server.DBPass = v
	}
	if v := os.Getenv("DB_NAME"); v != "" {
		cfg.Server.DBName = v
	}
	if v := os.Getenv("VOYAGE_DB"); v != "" {
		cfg.Server.DBDSN = v
	}
	if v := strings.TrimSpace(os.Getenv("VOYAGE_LOGIN_PORT")); v != "" {
		port, err := parsePort("VOYAGE_LOGIN_PORT", v)
		if err != nil {
			return err
		}
		cfg.Server.LoginPort = port
	}
	if v := os.Getenv("VOYAGE_CLIENT_KEY"); v != "" {
		cfg.Server.AuthenticatedClient = true
		cfg.Server.ClientKey = v
	}
	if v := strings.TrimSpace(os.Getenv("ADMIN_PORT")); v != "" {
		port, err := parsePort("ADMIN_PORT", v)
		if err != nil {
			return err
		}
		cfg.Server.AdminPort = port
	}
	if v := strings.TrimSpace(os.Getenv("ADMIN_HOST")); v != "" {
		cfg.Server.AdminHost = v
	}
	if v := strings.TrimSpace(os.Getenv("ADMIN_PASSWORD")); v != "" {
		cfg.Server.AdminPassword = v
	}
	if v := strings.TrimSpace(os.Getenv("BOT_API_KEY")); v != "" {
		cfg.Server.BotAPIKey = v
	}
	return nil
}

func parsePort(envName, raw string) (int, error) {
	p, err := strconv.ParseUint(raw, 10, 16)
	if err != nil {
		return 0, fmt.Errorf("config: invalid %s %q: %w", envName, raw, err)
	}
	return int(p), nil
}

// parseJDBCURL extracts port and database name from a Java JDBC MySQL URL or
// format string like "jdbc:mysql://%s:3306/voyage".
func parseJDBCURL(raw string) (port int, dbName string, ok bool) {
	const prefix = "jdbc:mysql://"
	if !strings.HasPrefix(raw, prefix) {
		return 0, "", false
	}
	rest := raw[len(prefix):]
	slash := strings.IndexByte(rest, '/')
	if slash < 0 {
		return 0, "", false
	}
	hostPort := rest[:slash]
	dbPart := rest[slash+1:]
	if q := strings.IndexByte(dbPart, '?'); q >= 0 {
		dbPart = dbPart[:q]
	}
	if colon := strings.LastIndexByte(hostPort, ':'); colon >= 0 {
		p, err := strconv.Atoi(hostPort[colon+1:])
		if err == nil && p > 0 && p <= 65535 {
			port = p
		}
	}
	return port, dbPart, true
}
