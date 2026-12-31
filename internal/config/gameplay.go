package config

// Gameplay holds the rules of config.yaml's server section that the channel plays by.
// Ported from config/ServerConfig.java; the defaults are those of the shipped config.yaml.
type Gameplay struct {
	PartyForStarters bool `yaml:"USE_PARTY_FOR_STARTERS"`

	// Infraction detection (client/autoban). UseAutobanLog is on in config.yaml.
	UseAutoban    bool `yaml:"USE_AUTOBAN"`
	UseAutobanLog bool `yaml:"USE_AUTOBAN_LOG"`

	// Off in config.yaml.
	UseFishing          bool `yaml:"USE_FISHING_SYSTEM"`
	UseMapOwnership     bool `yaml:"USE_MAP_OWNERSHIP_SYSTEM"`
	UseDailyExpeditions bool `yaml:"USE_ENABLE_DAILY_EXPEDITIONS"`
	UseRecallEvent      bool `yaml:"USE_ENABLE_RECALL_EVENT"`
	UseChatLog          bool `yaml:"USE_ENABLE_CHAT_LOG"`
	UseExpGainLog       bool `yaml:"USE_EXP_GAIN_LOG"`
	UseChairExtraHeal   bool `yaml:"USE_CHAIR_EXTRAHEAL"`
	UseAddRatesByLevel  bool `yaml:"USE_ADD_RATES_BY_LEVEL"`
	UsePerfectScrolling bool `yaml:"USE_PERFECT_SCROLLING"`
	UseEnhancedChaos    bool `yaml:"USE_ENHANCED_CHSCROLL"`

	ChairExtraHealMultiplier int32 `yaml:"CHAIR_EXTRA_HEAL_MULTIPLIER"`
	ChairExtraHealMaxDelay   int32 `yaml:"CHAIR_EXTRA_HEAL_MAX_DELAY"` // seconds

	UsePerfectGMScroll bool  `yaml:"USE_PERFECT_GM_SCROLL"`
	ScrollChanceRolls  int32 `yaml:"SCROLL_CHANCE_ROLLS"`
	ChaosStatRolls     int32 `yaml:"CHSCROLL_STAT_RATE"`
	ChaosStatRange     int32 `yaml:"CHSCROLL_STAT_RANGE"`

	// Quest points; a requirement of 0 turns them off, as shipped.
	QuestPointRepeatableInterval int32 `yaml:"QUEST_POINT_REPEATABLE_INTERVAL"` // hours
	QuestPointRequirement        int32 `yaml:"QUEST_POINT_REQUIREMENT"`
	QuestPointPerQuest           int32 `yaml:"QUEST_POINT_PER_QUEST_COMPLETE"`
	QuestPointPerEventClear      int32 `yaml:"QUEST_POINT_PER_EVENT_CLEAR"`

	UseAnnounceShopItemSold bool `yaml:"USE_ANNOUNCE_SHOPITEMSOLD"`
	UseAnnounceChangeJob    bool `yaml:"USE_ANNOUNCE_CHANGEJOB"`
	UseAnnounceNxCouponLoot bool `yaml:"USE_ANNOUNCE_NX_COUPON_LOOT"`
	UseAddSlotsByLevel      bool `yaml:"USE_ADD_SLOTS_BY_LEVEL"`
	UseEnableFullRespawn    bool `yaml:"USE_ENABLE_FULL_RESPAWN"`

	CreateGuildMinPartners int   `yaml:"CREATE_GUILD_MIN_PARTNERS"`
	CreateGuildCost        int32 `yaml:"CREATE_GUILD_COST"`
	ChangeEmblemCost       int32 `yaml:"CHANGE_EMBLEM_COST"`
	ExpandGuildBaseCost    int32 `yaml:"EXPAND_GUILD_BASE_COST"`
	ExpandGuildTierCost    int32 `yaml:"EXPAND_GUILD_TIER_COST"`
	ExpandGuildMaxCost     int32 `yaml:"EXPAND_GUILD_MAX_COST"`

	FamilyRepPerKill     int32 `yaml:"FAMILY_REP_PER_KILL"`
	FamilyRepPerBossKill int32 `yaml:"FAMILY_REP_PER_BOSS_KILL"`
	FamilyRepPerLevelUp  int32 `yaml:"FAMILY_REP_PER_LEVELUP"`
	FamilyMaxGenerations int32 `yaml:"FAMILY_MAX_GENERATIONS"`

	ExpSplitLevelInterval int32   `yaml:"EXP_SPLIT_LEVEL_INTERVAL"`
	ExpSplitLeechInterval int32   `yaml:"EXP_SPLIT_LEECH_INTERVAL"`
	ExpSplitMVPMod        float32 `yaml:"EXP_SPLIT_MVP_MOD"`
	ExpSplitCommonMod     float32 `yaml:"EXP_SPLIT_COMMON_MOD"`
	PartyBonusExpRate     float32 `yaml:"PARTY_BONUS_EXP_RATE"`
	EnforceMobLevelRange  bool    `yaml:"USE_ENFORCE_MOB_LEVEL_RANGE"`

	DojoEnergyAttack int32 `yaml:"DOJO_ENERGY_ATK"`
	DojoEnergyHurt   int32 `yaml:"DOJO_ENERGY_DMG"`
	DeadlyDojo       bool  `yaml:"USE_DEADLY_DOJO"`

	// ItemExpireTime is how long a drop lies, in milliseconds.
	ItemExpireTime int64 `yaml:"ITEM_EXPIRE_TIME"`
	ItemLimitOnMap int   `yaml:"ITEM_LIMIT_ON_MAP"`

	MinGMLevelToUseStorage int32 `yaml:"MINIMUM_GM_LEVEL_TO_USE_STORAGE"`
	MinGMLevelToUseDuey    int32 `yaml:"MINIMUM_GM_LEVEL_TO_USE_DUEY"`
	MinGMLevelToDrop       int32 `yaml:"MINIMUM_GM_LEVEL_TO_DROP"`

	WeddingReservationDelay int `yaml:"WEDDING_RESERVATION_DELAY"`
	// The wedding times are in minutes.
	WeddingReservationTimeout  int32 `yaml:"WEDDING_RESERVATION_TIMEOUT"`
	WeddingReservationInterval int32 `yaml:"WEDDING_RESERVATION_INTERVAL"`
	WeddingBlessExp            int32 `yaml:"WEDDING_BLESS_EXP"`
	WeddingGiftLimit           int32 `yaml:"WEDDING_GIFT_LIMIT"`
	WeddingBlesserShowFX       bool  `yaml:"WEDDING_BLESSER_SHOWFX"`

	// What the scripts ask about.
	AutoAssignStartersAP bool `yaml:"USE_AUTOASSIGN_STARTERS_AP"`
	OldPartyQuestNPCs    bool `yaml:"USE_OLD_GMS_STYLED_PQ_NPCS"`
	PlayerNPCAutoDeploy  bool `yaml:"PLAYERNPC_AUTODEPLOY"`
	UseCPQ               bool `yaml:"USE_CPQ"`
	SoloExpeditions      bool `yaml:"USE_ENABLE_SOLO_EXPEDITIONS"`
	FastDojoUpgrade      bool `yaml:"USE_FAST_DOJO_UPGRADE"`
	FullAranSkillset     bool `yaml:"USE_FULL_ARAN_SKILLSET"`
	HolidayPQ            bool `yaml:"USE_HOLIDAY_PQ"`
}

func defaultGameplay() Gameplay {
	return Gameplay{
		UseAutobanLog: true,

		ChairExtraHealMultiplier: 10,
		ChairExtraHealMaxDelay:   21,

		UsePerfectGMScroll: true,
		ScrollChanceRolls:  1,
		ChaosStatRolls:     1,
		ChaosStatRange:     5,

		QuestPointRepeatableInterval: 25,

		CreateGuildMinPartners: 2,
		CreateGuildCost:        1500000,
		ChangeEmblemCost:       5000000,
		ExpandGuildBaseCost:    500000,
		ExpandGuildTierCost:    1000000,
		ExpandGuildMaxCost:     5000000,
		FamilyRepPerKill:       4,
		FamilyRepPerBossKill:   20,
		FamilyRepPerLevelUp:    200,
		FamilyMaxGenerations:   1000,

		ExpSplitLevelInterval: 5,
		ExpSplitLeechInterval: 5,
		ExpSplitMVPMod:        0.2,
		ExpSplitCommonMod:     0.8,
		PartyBonusExpRate:     1,
		EnforceMobLevelRange:  true,

		DojoEnergyAttack: 100,
		DojoEnergyHurt:   20,
		DeadlyDojo:       true,

		ItemExpireTime: 180000,
		ItemLimitOnMap: 200,

		MinGMLevelToUseStorage: 4,
		MinGMLevelToUseDuey:    4,
		MinGMLevelToDrop:       4,

		WeddingReservationDelay:    3,
		WeddingReservationTimeout:  10,
		WeddingReservationInterval: 60,
		WeddingBlessExp:            30000,
		WeddingGiftLimit:           1,
		WeddingBlesserShowFX:       true,

		AutoAssignStartersAP: true,
		OldPartyQuestNPCs:    true,
		PlayerNPCAutoDeploy:  true,
		UseCPQ:               true,
	}
}
