package opcodes

import "strconv"

// RecvOpcode is a client-to-server packet opcode.
// Port of net/opcodes/RecvOpcode.java; the zero-argument getValue() is int(op).
type RecvOpcode int

// Every value of RecvOpcode.java, in declaration order. Names are the Java names
// behind a Recv_ prefix, because both enums share names such as WHISPER.
const (
	Recv_CUSTOM_PACKET             RecvOpcode = 0x3713
	Recv_LOGIN_PASSWORD            RecvOpcode = 0x01
	Recv_GUEST_LOGIN               RecvOpcode = 0x02
	Recv_SERVERLIST_REREQUEST      RecvOpcode = 0x04
	Recv_CHARLIST_REQUEST          RecvOpcode = 0x05
	Recv_SERVERSTATUS_REQUEST      RecvOpcode = 0x06
	Recv_ACCEPT_TOS                RecvOpcode = 0x07
	Recv_SET_GENDER                RecvOpcode = 0x08
	Recv_AFTER_LOGIN               RecvOpcode = 0x09
	Recv_REGISTER_PIN              RecvOpcode = 0x0A
	Recv_SERVERLIST_REQUEST        RecvOpcode = 0x0B
	Recv_PLAYER_DC                 RecvOpcode = 0x0C
	Recv_VIEW_ALL_CHAR             RecvOpcode = 0x0D
	Recv_PICK_ALL_CHAR             RecvOpcode = 0x0E
	Recv_NAME_TRANSFER             RecvOpcode = 0x10
	Recv_WORLD_TRANSFER            RecvOpcode = 0x12
	Recv_CHAR_SELECT               RecvOpcode = 0x13
	Recv_PLAYER_LOGGEDIN           RecvOpcode = 0x14
	Recv_CHECK_CHAR_NAME           RecvOpcode = 0x15
	Recv_CREATE_CHAR               RecvOpcode = 0x16
	Recv_DELETE_CHAR               RecvOpcode = 0x17
	Recv_PONG                      RecvOpcode = 0x18
	Recv_CLIENT_START_ERROR        RecvOpcode = 0x19
	Recv_CLIENT_ERROR              RecvOpcode = 0x1A
	Recv_STRANGE_DATA              RecvOpcode = 0x1B
	Recv_RELOG                     RecvOpcode = 0x1C
	Recv_REGISTER_PIC              RecvOpcode = 0x1D
	Recv_CHAR_SELECT_WITH_PIC      RecvOpcode = 0x1E
	Recv_VIEW_ALL_PIC_REGISTER     RecvOpcode = 0x1F
	Recv_VIEW_ALL_WITH_PIC         RecvOpcode = 0x20
	Recv_CHANGE_MAP                RecvOpcode = 0x26
	Recv_CHANGE_CHANNEL            RecvOpcode = 0x27
	Recv_ENTER_CASHSHOP            RecvOpcode = 0x28
	Recv_MOVE_PLAYER               RecvOpcode = 0x29
	Recv_CANCEL_CHAIR              RecvOpcode = 0x2A
	Recv_USE_CHAIR                 RecvOpcode = 0x2B
	Recv_CLOSE_RANGE_ATTACK        RecvOpcode = 0x2C
	Recv_RANGED_ATTACK             RecvOpcode = 0x2D
	Recv_MAGIC_ATTACK              RecvOpcode = 0x2E
	Recv_TOUCH_MONSTER_ATTACK      RecvOpcode = 0x2F
	Recv_TAKE_DAMAGE               RecvOpcode = 0x30
	Recv_GENERAL_CHAT              RecvOpcode = 0x31
	Recv_CLOSE_CHALKBOARD          RecvOpcode = 0x32
	Recv_FACE_EXPRESSION           RecvOpcode = 0x33
	Recv_USE_ITEMEFFECT            RecvOpcode = 0x34
	Recv_USE_DEATHITEM             RecvOpcode = 0x35
	Recv_MOB_BANISH_PLAYER         RecvOpcode = 0x38
	Recv_MONSTER_BOOK_COVER        RecvOpcode = 0x39
	Recv_NPC_TALK                  RecvOpcode = 0x3A
	Recv_REMOTE_STORE              RecvOpcode = 0x3B
	Recv_NPC_TALK_MORE             RecvOpcode = 0x3C
	Recv_NPC_SHOP                  RecvOpcode = 0x3D
	Recv_STORAGE                   RecvOpcode = 0x3E
	Recv_HIRED_MERCHANT_REQUEST    RecvOpcode = 0x3F
	Recv_FREDRICK_ACTION           RecvOpcode = 0x40
	Recv_DUEY_ACTION               RecvOpcode = 0x41
	Recv_OWL_ACTION                RecvOpcode = 0x42
	Recv_OWL_WARP                  RecvOpcode = 0x43
	Recv_ADMIN_SHOP                RecvOpcode = 0x44
	Recv_ITEM_SORT                 RecvOpcode = 0x45
	Recv_ITEM_SORT2                RecvOpcode = 0x46
	Recv_ITEM_MOVE                 RecvOpcode = 0x47
	Recv_USE_ITEM                  RecvOpcode = 0x48
	Recv_CANCEL_ITEM_EFFECT        RecvOpcode = 0x49
	Recv_USE_SUMMON_BAG            RecvOpcode = 0x4B
	Recv_PET_FOOD                  RecvOpcode = 0x4C
	Recv_USE_MOUNT_FOOD            RecvOpcode = 0x4D
	Recv_SCRIPTED_ITEM             RecvOpcode = 0x4E
	Recv_USE_CASH_ITEM             RecvOpcode = 0x4F
	Recv_USE_CATCH_ITEM            RecvOpcode = 0x51
	Recv_USE_SKILL_BOOK            RecvOpcode = 0x52
	Recv_USE_TELEPORT_ROCK         RecvOpcode = 0x54
	Recv_USE_RETURN_SCROLL         RecvOpcode = 0x55
	Recv_USE_UPGRADE_SCROLL        RecvOpcode = 0x56
	Recv_DISTRIBUTE_AP             RecvOpcode = 0x57
	Recv_AUTO_DISTRIBUTE_AP        RecvOpcode = 0x58
	Recv_HEAL_OVER_TIME            RecvOpcode = 0x59
	Recv_DISTRIBUTE_SP             RecvOpcode = 0x5A
	Recv_SPECIAL_MOVE              RecvOpcode = 0x5B
	Recv_CANCEL_BUFF               RecvOpcode = 0x5C
	Recv_SKILL_EFFECT              RecvOpcode = 0x5D
	Recv_MESO_DROP                 RecvOpcode = 0x5E
	Recv_GIVE_FAME                 RecvOpcode = 0x5F
	Recv_CHAR_INFO_REQUEST         RecvOpcode = 0x61
	Recv_SPAWN_PET                 RecvOpcode = 0x62
	Recv_CANCEL_DEBUFF             RecvOpcode = 0x63
	Recv_CHANGE_MAP_SPECIAL        RecvOpcode = 0x64
	Recv_USE_INNER_PORTAL          RecvOpcode = 0x65
	Recv_TROCK_ADD_MAP             RecvOpcode = 0x66
	Recv_REPORT                    RecvOpcode = 0x6A
	Recv_QUEST_ACTION              RecvOpcode = 0x6B
	Recv_GRENADE_EFFECT            RecvOpcode = 0x6D
	Recv_SKILL_MACRO               RecvOpcode = 0x6E
	Recv_USE_ITEM_REWARD           RecvOpcode = 0x70
	Recv_MAKER_SKILL               RecvOpcode = 0x71
	Recv_USE_REMOTE                RecvOpcode = 0x74
	Recv_WATER_OF_LIFE             RecvOpcode = 0x75
	Recv_ADMIN_CHAT                RecvOpcode = 0x76
	Recv_MULTI_CHAT                RecvOpcode = 0x77
	Recv_WHISPER                   RecvOpcode = 0x78
	Recv_SPOUSE_CHAT               RecvOpcode = 0x79
	Recv_MESSENGER                 RecvOpcode = 0x7A
	Recv_PLAYER_INTERACTION        RecvOpcode = 0x7B
	Recv_PARTY_OPERATION           RecvOpcode = 0x7C
	Recv_DENY_PARTY_REQUEST        RecvOpcode = 0x7D
	Recv_GUILD_OPERATION           RecvOpcode = 0x7E
	Recv_DENY_GUILD_REQUEST        RecvOpcode = 0x7F
	Recv_ADMIN_COMMAND             RecvOpcode = 0x80
	Recv_ADMIN_LOG                 RecvOpcode = 0x81
	Recv_BUDDYLIST_MODIFY          RecvOpcode = 0x82
	Recv_NOTE_ACTION               RecvOpcode = 0x83
	Recv_USE_DOOR                  RecvOpcode = 0x85
	Recv_CHANGE_KEYMAP             RecvOpcode = 0x87
	Recv_RPS_ACTION                RecvOpcode = 0x88
	Recv_RING_ACTION               RecvOpcode = 0x89
	Recv_WEDDING_ACTION            RecvOpcode = 0x8A
	Recv_WEDDING_TALK              RecvOpcode = 0x8B
	Recv_WEDDING_TALK_MORE         RecvOpcode = 0x8C
	Recv_ALLIANCE_OPERATION        RecvOpcode = 0x8F
	Recv_DENY_ALLIANCE_REQUEST     RecvOpcode = 0x90
	Recv_OPEN_FAMILY_PEDIGREE      RecvOpcode = 0x91
	Recv_OPEN_FAMILY               RecvOpcode = 0x92
	Recv_ADD_FAMILY                RecvOpcode = 0x93
	Recv_SEPARATE_FAMILY_BY_SENIOR RecvOpcode = 0x94
	Recv_SEPARATE_FAMILY_BY_JUNIOR RecvOpcode = 0x95
	Recv_ACCEPT_FAMILY             RecvOpcode = 0x96
	Recv_USE_FAMILY                RecvOpcode = 0x97
	Recv_CHANGE_FAMILY_MESSAGE     RecvOpcode = 0x98
	Recv_FAMILY_SUMMON_RESPONSE    RecvOpcode = 0x99
	Recv_BBS_OPERATION             RecvOpcode = 0x9B
	Recv_ENTER_MTS                 RecvOpcode = 0x9C
	Recv_USE_SOLOMON_ITEM          RecvOpcode = 0x9D
	Recv_USE_GACHA_EXP             RecvOpcode = 0x9E
	Recv_NEW_YEAR_CARD_REQUEST     RecvOpcode = 0x9F
	Recv_CASHSHOP_SURPRISE         RecvOpcode = 0xA1
	Recv_CLICK_GUIDE               RecvOpcode = 0xA2
	Recv_ARAN_COMBO_COUNTER        RecvOpcode = 0xA3
	Recv_MOVE_PET                  RecvOpcode = 0xA7
	Recv_PET_CHAT                  RecvOpcode = 0xA8
	Recv_PET_COMMAND               RecvOpcode = 0xA9
	Recv_PET_LOOT                  RecvOpcode = 0xAA
	Recv_PET_AUTO_POT              RecvOpcode = 0xAB
	Recv_PET_EXCLUDE_ITEMS         RecvOpcode = 0xAC
	Recv_MOVE_SUMMON               RecvOpcode = 0xAF
	Recv_SUMMON_ATTACK             RecvOpcode = 0xB0
	Recv_DAMAGE_SUMMON             RecvOpcode = 0xB1
	Recv_BEHOLDER                  RecvOpcode = 0xB2
	Recv_MOVE_DRAGON               RecvOpcode = 0xB5
	Recv_CHANGE_QUICKSLOT          RecvOpcode = 0xB7
	Recv_MOVE_LIFE                 RecvOpcode = 0xBC
	Recv_AUTO_AGGRO                RecvOpcode = 0xBD
	Recv_FIELD_DAMAGE_MOB          RecvOpcode = 0xBF
	Recv_MOB_DAMAGE_MOB_FRIENDLY   RecvOpcode = 0xC0
	Recv_MONSTER_BOMB              RecvOpcode = 0xC1
	Recv_MOB_DAMAGE_MOB            RecvOpcode = 0xC2
	Recv_NPC_ACTION                RecvOpcode = 0xC5
	Recv_ITEM_PICKUP               RecvOpcode = 0xCA
	Recv_DAMAGE_REACTOR            RecvOpcode = 0xCD
	Recv_TOUCHING_REACTOR          RecvOpcode = 0xCE
	Recv_PLAYER_MAP_TRANSFER       RecvOpcode = 0xCF
	Recv_MAPLETV                   RecvOpcode = 0xFFFE
	Recv_SNOWBALL                  RecvOpcode = 0xD3
	Recv_LEFT_KNOCKBACK            RecvOpcode = 0xD4
	Recv_COCONUT                   RecvOpcode = 0xD5
	Recv_GUILD_BOSS_PULLEY_HIT                         RecvOpcode = 0xD7
	Recv_MATCH_TABLE               RecvOpcode = 0xD6
	Recv_MONSTER_CARNIVAL          RecvOpcode = 0xDA
	Recv_PARTY_SEARCH_REGISTER     RecvOpcode = 0xDC
	Recv_PARTY_SEARCH_START        RecvOpcode = 0xDE
	Recv_PARTY_SEARCH_UPDATE       RecvOpcode = 0xDF
	Recv_CHECK_CASH                RecvOpcode = 0xE4
	Recv_CASHSHOP_OPERATION        RecvOpcode = 0xE5
	Recv_COUPON_CODE               RecvOpcode = 0xE6
	Recv_OPEN_ITEMUI               RecvOpcode = 0xEC
	Recv_CLOSE_ITEMUI              RecvOpcode = 0xED
	Recv_USE_ITEMUI                RecvOpcode = 0xEE
	Recv_MTS_CHARGE                RecvOpcode = 0xFB
	Recv_MTS_CHECK_CASH            RecvOpcode = 0xFC
	Recv_MTS_OPERATION             RecvOpcode = 0xFD
	Recv_USE_MAPLELIFE             RecvOpcode = 0x100
	Recv_USE_HAMMER                RecvOpcode = 0x104
)

var recvNames = map[RecvOpcode]string{
	Recv_CUSTOM_PACKET:             "CUSTOM_PACKET",
	Recv_LOGIN_PASSWORD:            "LOGIN_PASSWORD",
	Recv_GUEST_LOGIN:               "GUEST_LOGIN",
	Recv_SERVERLIST_REREQUEST:      "SERVERLIST_REREQUEST",
	Recv_CHARLIST_REQUEST:          "CHARLIST_REQUEST",
	Recv_SERVERSTATUS_REQUEST:      "SERVERSTATUS_REQUEST",
	Recv_ACCEPT_TOS:                "ACCEPT_TOS",
	Recv_SET_GENDER:                "SET_GENDER",
	Recv_AFTER_LOGIN:               "AFTER_LOGIN",
	Recv_REGISTER_PIN:              "REGISTER_PIN",
	Recv_SERVERLIST_REQUEST:        "SERVERLIST_REQUEST",
	Recv_PLAYER_DC:                 "PLAYER_DC",
	Recv_VIEW_ALL_CHAR:             "VIEW_ALL_CHAR",
	Recv_PICK_ALL_CHAR:             "PICK_ALL_CHAR",
	Recv_NAME_TRANSFER:             "NAME_TRANSFER",
	Recv_WORLD_TRANSFER:            "WORLD_TRANSFER",
	Recv_CHAR_SELECT:               "CHAR_SELECT",
	Recv_PLAYER_LOGGEDIN:           "PLAYER_LOGGEDIN",
	Recv_CHECK_CHAR_NAME:           "CHECK_CHAR_NAME",
	Recv_CREATE_CHAR:               "CREATE_CHAR",
	Recv_DELETE_CHAR:               "DELETE_CHAR",
	Recv_PONG:                      "PONG",
	Recv_CLIENT_START_ERROR:        "CLIENT_START_ERROR",
	Recv_CLIENT_ERROR:              "CLIENT_ERROR",
	Recv_STRANGE_DATA:              "STRANGE_DATA",
	Recv_RELOG:                     "RELOG",
	Recv_REGISTER_PIC:              "REGISTER_PIC",
	Recv_CHAR_SELECT_WITH_PIC:      "CHAR_SELECT_WITH_PIC",
	Recv_VIEW_ALL_PIC_REGISTER:     "VIEW_ALL_PIC_REGISTER",
	Recv_VIEW_ALL_WITH_PIC:         "VIEW_ALL_WITH_PIC",
	Recv_CHANGE_MAP:                "CHANGE_MAP",
	Recv_CHANGE_CHANNEL:            "CHANGE_CHANNEL",
	Recv_ENTER_CASHSHOP:            "ENTER_CASHSHOP",
	Recv_MOVE_PLAYER:               "MOVE_PLAYER",
	Recv_CANCEL_CHAIR:              "CANCEL_CHAIR",
	Recv_USE_CHAIR:                 "USE_CHAIR",
	Recv_CLOSE_RANGE_ATTACK:        "CLOSE_RANGE_ATTACK",
	Recv_RANGED_ATTACK:             "RANGED_ATTACK",
	Recv_MAGIC_ATTACK:              "MAGIC_ATTACK",
	Recv_TOUCH_MONSTER_ATTACK:      "TOUCH_MONSTER_ATTACK",
	Recv_TAKE_DAMAGE:               "TAKE_DAMAGE",
	Recv_GENERAL_CHAT:              "GENERAL_CHAT",
	Recv_CLOSE_CHALKBOARD:          "CLOSE_CHALKBOARD",
	Recv_FACE_EXPRESSION:           "FACE_EXPRESSION",
	Recv_USE_ITEMEFFECT:            "USE_ITEMEFFECT",
	Recv_USE_DEATHITEM:             "USE_DEATHITEM",
	Recv_MOB_BANISH_PLAYER:         "MOB_BANISH_PLAYER",
	Recv_MONSTER_BOOK_COVER:        "MONSTER_BOOK_COVER",
	Recv_NPC_TALK:                  "NPC_TALK",
	Recv_REMOTE_STORE:              "REMOTE_STORE",
	Recv_NPC_TALK_MORE:             "NPC_TALK_MORE",
	Recv_NPC_SHOP:                  "NPC_SHOP",
	Recv_STORAGE:                   "STORAGE",
	Recv_HIRED_MERCHANT_REQUEST:    "HIRED_MERCHANT_REQUEST",
	Recv_FREDRICK_ACTION:           "FREDRICK_ACTION",
	Recv_DUEY_ACTION:               "DUEY_ACTION",
	Recv_OWL_ACTION:                "OWL_ACTION",
	Recv_OWL_WARP:                  "OWL_WARP",
	Recv_ADMIN_SHOP:                "ADMIN_SHOP",
	Recv_ITEM_SORT:                 "ITEM_SORT",
	Recv_ITEM_SORT2:                "ITEM_SORT2",
	Recv_ITEM_MOVE:                 "ITEM_MOVE",
	Recv_USE_ITEM:                  "USE_ITEM",
	Recv_CANCEL_ITEM_EFFECT:        "CANCEL_ITEM_EFFECT",
	Recv_USE_SUMMON_BAG:            "USE_SUMMON_BAG",
	Recv_PET_FOOD:                  "PET_FOOD",
	Recv_USE_MOUNT_FOOD:            "USE_MOUNT_FOOD",
	Recv_SCRIPTED_ITEM:             "SCRIPTED_ITEM",
	Recv_USE_CASH_ITEM:             "USE_CASH_ITEM",
	Recv_USE_CATCH_ITEM:            "USE_CATCH_ITEM",
	Recv_USE_SKILL_BOOK:            "USE_SKILL_BOOK",
	Recv_USE_TELEPORT_ROCK:         "USE_TELEPORT_ROCK",
	Recv_USE_RETURN_SCROLL:         "USE_RETURN_SCROLL",
	Recv_USE_UPGRADE_SCROLL:        "USE_UPGRADE_SCROLL",
	Recv_DISTRIBUTE_AP:             "DISTRIBUTE_AP",
	Recv_AUTO_DISTRIBUTE_AP:        "AUTO_DISTRIBUTE_AP",
	Recv_HEAL_OVER_TIME:            "HEAL_OVER_TIME",
	Recv_DISTRIBUTE_SP:             "DISTRIBUTE_SP",
	Recv_SPECIAL_MOVE:              "SPECIAL_MOVE",
	Recv_CANCEL_BUFF:               "CANCEL_BUFF",
	Recv_SKILL_EFFECT:              "SKILL_EFFECT",
	Recv_MESO_DROP:                 "MESO_DROP",
	Recv_GIVE_FAME:                 "GIVE_FAME",
	Recv_CHAR_INFO_REQUEST:         "CHAR_INFO_REQUEST",
	Recv_SPAWN_PET:                 "SPAWN_PET",
	Recv_CANCEL_DEBUFF:             "CANCEL_DEBUFF",
	Recv_CHANGE_MAP_SPECIAL:        "CHANGE_MAP_SPECIAL",
	Recv_USE_INNER_PORTAL:          "USE_INNER_PORTAL",
	Recv_TROCK_ADD_MAP:             "TROCK_ADD_MAP",
	Recv_REPORT:                    "REPORT",
	Recv_QUEST_ACTION:              "QUEST_ACTION",
	Recv_GRENADE_EFFECT:            "GRENADE_EFFECT",
	Recv_SKILL_MACRO:               "SKILL_MACRO",
	Recv_USE_ITEM_REWARD:           "USE_ITEM_REWARD",
	Recv_MAKER_SKILL:               "MAKER_SKILL",
	Recv_USE_REMOTE:                "USE_REMOTE",
	Recv_WATER_OF_LIFE:             "WATER_OF_LIFE",
	Recv_ADMIN_CHAT:                "ADMIN_CHAT",
	Recv_MULTI_CHAT:                "MULTI_CHAT",
	Recv_WHISPER:                   "WHISPER",
	Recv_SPOUSE_CHAT:               "SPOUSE_CHAT",
	Recv_MESSENGER:                 "MESSENGER",
	Recv_PLAYER_INTERACTION:        "PLAYER_INTERACTION",
	Recv_PARTY_OPERATION:           "PARTY_OPERATION",
	Recv_DENY_PARTY_REQUEST:        "DENY_PARTY_REQUEST",
	Recv_GUILD_OPERATION:           "GUILD_OPERATION",
	Recv_DENY_GUILD_REQUEST:        "DENY_GUILD_REQUEST",
	Recv_ADMIN_COMMAND:             "ADMIN_COMMAND",
	Recv_ADMIN_LOG:                 "ADMIN_LOG",
	Recv_BUDDYLIST_MODIFY:          "BUDDYLIST_MODIFY",
	Recv_NOTE_ACTION:               "NOTE_ACTION",
	Recv_USE_DOOR:                  "USE_DOOR",
	Recv_CHANGE_KEYMAP:             "CHANGE_KEYMAP",
	Recv_RPS_ACTION:                "RPS_ACTION",
	Recv_RING_ACTION:               "RING_ACTION",
	Recv_WEDDING_ACTION:            "WEDDING_ACTION",
	Recv_WEDDING_TALK:              "WEDDING_TALK",
	Recv_WEDDING_TALK_MORE:         "WEDDING_TALK_MORE",
	Recv_ALLIANCE_OPERATION:        "ALLIANCE_OPERATION",
	Recv_DENY_ALLIANCE_REQUEST:     "DENY_ALLIANCE_REQUEST",
	Recv_OPEN_FAMILY_PEDIGREE:      "OPEN_FAMILY_PEDIGREE",
	Recv_OPEN_FAMILY:               "OPEN_FAMILY",
	Recv_ADD_FAMILY:                "ADD_FAMILY",
	Recv_SEPARATE_FAMILY_BY_SENIOR: "SEPARATE_FAMILY_BY_SENIOR",
	Recv_SEPARATE_FAMILY_BY_JUNIOR: "SEPARATE_FAMILY_BY_JUNIOR",
	Recv_ACCEPT_FAMILY:             "ACCEPT_FAMILY",
	Recv_USE_FAMILY:                "USE_FAMILY",
	Recv_CHANGE_FAMILY_MESSAGE:     "CHANGE_FAMILY_MESSAGE",
	Recv_FAMILY_SUMMON_RESPONSE:    "FAMILY_SUMMON_RESPONSE",
	Recv_BBS_OPERATION:             "BBS_OPERATION",
	Recv_ENTER_MTS:                 "ENTER_MTS",
	Recv_USE_SOLOMON_ITEM:          "USE_SOLOMON_ITEM",
	Recv_USE_GACHA_EXP:             "USE_GACHA_EXP",
	Recv_NEW_YEAR_CARD_REQUEST:     "NEW_YEAR_CARD_REQUEST",
	Recv_CASHSHOP_SURPRISE:         "CASHSHOP_SURPRISE",
	Recv_CLICK_GUIDE:               "CLICK_GUIDE",
	Recv_ARAN_COMBO_COUNTER:        "ARAN_COMBO_COUNTER",
	Recv_MOVE_PET:                  "MOVE_PET",
	Recv_PET_CHAT:                  "PET_CHAT",
	Recv_PET_COMMAND:               "PET_COMMAND",
	Recv_PET_LOOT:                  "PET_LOOT",
	Recv_PET_AUTO_POT:              "PET_AUTO_POT",
	Recv_PET_EXCLUDE_ITEMS:         "PET_EXCLUDE_ITEMS",
	Recv_MOVE_SUMMON:               "MOVE_SUMMON",
	Recv_SUMMON_ATTACK:             "SUMMON_ATTACK",
	Recv_DAMAGE_SUMMON:             "DAMAGE_SUMMON",
	Recv_BEHOLDER:                  "BEHOLDER",
	Recv_MOVE_DRAGON:               "MOVE_DRAGON",
	Recv_CHANGE_QUICKSLOT:          "CHANGE_QUICKSLOT",
	Recv_MOVE_LIFE:                 "MOVE_LIFE",
	Recv_AUTO_AGGRO:                "AUTO_AGGRO",
	Recv_FIELD_DAMAGE_MOB:          "FIELD_DAMAGE_MOB",
	Recv_MOB_DAMAGE_MOB_FRIENDLY:   "MOB_DAMAGE_MOB_FRIENDLY",
	Recv_MONSTER_BOMB:              "MONSTER_BOMB",
	Recv_MOB_DAMAGE_MOB:            "MOB_DAMAGE_MOB",
	Recv_NPC_ACTION:                "NPC_ACTION",
	Recv_ITEM_PICKUP:               "ITEM_PICKUP",
	Recv_DAMAGE_REACTOR:            "DAMAGE_REACTOR",
	Recv_TOUCHING_REACTOR:          "TOUCHING_REACTOR",
	Recv_PLAYER_MAP_TRANSFER:       "PLAYER_MAP_TRANSFER",
	Recv_MAPLETV:                   "MAPLETV",
	Recv_SNOWBALL:                  "SNOWBALL",
	Recv_LEFT_KNOCKBACK:            "LEFT_KNOCKBACK",
	Recv_COCONUT:                   "COCONUT",
	Recv_GUILD_BOSS_PULLEY_HIT:                         "GUILD_BOSS_PULLEY_HIT",
	Recv_MATCH_TABLE:               "MATCH_TABLE",
	Recv_MONSTER_CARNIVAL:          "MONSTER_CARNIVAL",
	Recv_PARTY_SEARCH_REGISTER:     "PARTY_SEARCH_REGISTER",
	Recv_PARTY_SEARCH_START:        "PARTY_SEARCH_START",
	Recv_PARTY_SEARCH_UPDATE:       "PARTY_SEARCH_UPDATE",
	Recv_CHECK_CASH:                "CHECK_CASH",
	Recv_CASHSHOP_OPERATION:        "CASHSHOP_OPERATION",
	Recv_COUPON_CODE:               "COUPON_CODE",
	Recv_OPEN_ITEMUI:               "OPEN_ITEMUI",
	Recv_CLOSE_ITEMUI:              "CLOSE_ITEMUI",
	Recv_USE_ITEMUI:                "USE_ITEMUI",
	Recv_MTS_CHARGE:                "MTS_CHARGE",
	Recv_MTS_CHECK_CASH:            "MTS_CHECK_CASH",
	Recv_MTS_OPERATION:             "MTS_OPERATION",
	Recv_USE_MAPLELIFE:             "USE_MAPLELIFE",
	Recv_USE_HAMMER:                "USE_HAMMER",
}

// String returns the Java enum name, or the hex value for an unknown opcode.
// Port of OpcodeConstants.java generateOpcodeNames (recvOpcodeNames).
func (op RecvOpcode) String() string {
	if name, ok := recvNames[op]; ok {
		return name
	}
	return "0x" + strconv.FormatInt(int64(op), 16)
}
