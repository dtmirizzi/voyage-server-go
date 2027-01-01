package opcodes

import "strconv"

// SendOpcode is a server-to-client packet opcode.
// Port of net/opcodes/SendOpcode.java; the zero-argument getValue() is int(op).
type SendOpcode int

// Every value of SendOpcode.java, in declaration order. Names are the Java names
// behind a Send_ prefix, because both enums share names such as WHISPER.
const (
	Send_LOGIN_STATUS                                  SendOpcode = 0x00
	Send_GUEST_ID_LOGIN                                SendOpcode = 0x01
	Send_ACCOUNT_INFO                                  SendOpcode = 0x02
	Send_SERVERSTATUS                                  SendOpcode = 0x03
	Send_GENDER_DONE                                   SendOpcode = 0x04
	Send_CONFIRM_EULA_RESULT                           SendOpcode = 0x05
	Send_CHECK_PINCODE                                 SendOpcode = 0x06
	Send_UPDATE_PINCODE                                SendOpcode = 0x07
	Send_VIEW_ALL_CHAR                                 SendOpcode = 0x08
	Send_SELECT_CHARACTER_BY_VAC                       SendOpcode = 0x09
	Send_SERVERLIST                                    SendOpcode = 0x0A
	Send_CHARLIST                                      SendOpcode = 0x0B
	Send_SERVER_IP                                     SendOpcode = 0x0C
	Send_CHAR_NAME_RESPONSE                            SendOpcode = 0x0D
	Send_ADD_NEW_CHAR_ENTRY                            SendOpcode = 0x0E
	Send_DELETE_CHAR_RESPONSE                          SendOpcode = 0x0F
	Send_CHANGE_CHANNEL                                SendOpcode = 0x10
	Send_PING                                          SendOpcode = 0x11
	Send_KOREAN_INTERNET_CAFE_SHIT                     SendOpcode = 0x12
	Send_CHANNEL_SELECTED                              SendOpcode = 0x14
	Send_HACKSHIELD_REQUEST                            SendOpcode = 0x15
	Send_RELOG_RESPONSE                                SendOpcode = 0x16
	Send_CHECK_CRC_RESULT                              SendOpcode = 0x19
	Send_LAST_CONNECTED_WORLD                          SendOpcode = 0x1A
	Send_RECOMMENDED_WORLD_MESSAGE                     SendOpcode = 0x1B
	Send_CHECK_SPW_RESULT                              SendOpcode = 0x1C
	Send_INVENTORY_OPERATION                           SendOpcode = 0x1D
	Send_INVENTORY_GROW                                SendOpcode = 0x1E
	Send_STAT_CHANGED                                  SendOpcode = 0x1F
	Send_GIVE_BUFF                                     SendOpcode = 0x20
	Send_CANCEL_BUFF                                   SendOpcode = 0x21
	Send_FORCED_STAT_SET                               SendOpcode = 0x22
	Send_FORCED_STAT_RESET                             SendOpcode = 0x23
	Send_UPDATE_SKILLS                                 SendOpcode = 0x24
	Send_SKILL_USE_RESULT                              SendOpcode = 0x25
	Send_FAME_RESPONSE                                 SendOpcode = 0x26
	Send_SHOW_STATUS_INFO                              SendOpcode = 0x27
	Send_OPEN_FULL_CLIENT_DOWNLOAD_LINK                SendOpcode = 0x28
	Send_MEMO_RESULT                                   SendOpcode = 0x29
	Send_MAP_TRANSFER_RESULT                           SendOpcode = 0x2A
	Send_WEDDING_PHOTO                                 SendOpcode = 0x2B
	Send_CLAIM_RESULT                                  SendOpcode = 0x2D
	Send_CLAIM_AVAILABLE_TIME                          SendOpcode = 0x2E
	Send_CLAIM_STATUS_CHANGED                          SendOpcode = 0x2F
	Send_SET_TAMING_MOB_INFO                           SendOpcode = 0x30
	Send_QUEST_CLEAR                                   SendOpcode = 0x31
	Send_ENTRUSTED_SHOP_CHECK_RESULT                   SendOpcode = 0x32
	Send_SKILL_LEARN_ITEM_RESULT                       SendOpcode = 0x33
	Send_GATHER_ITEM_RESULT                            SendOpcode = 0x34
	Send_SORT_ITEM_RESULT                              SendOpcode = 0x35
	Send_SUE_CHARACTER_RESULT                          SendOpcode = 0x37
	Send_TRADE_MONEY_LIMIT                             SendOpcode = 0x39
	Send_SET_GENDER                                    SendOpcode = 0x3A
	Send_GUILD_BBS_PACKET                              SendOpcode = 0x3B
	Send_CHAR_INFO                                     SendOpcode = 0x3D
	Send_PARTY_OPERATION                               SendOpcode = 0x3E
	Send_BUDDYLIST                                     SendOpcode = 0x3F
	Send_GUILD_OPERATION                               SendOpcode = 0x41
	Send_ALLIANCE_OPERATION                            SendOpcode = 0x42
	Send_SPAWN_PORTAL                                  SendOpcode = 0x43
	Send_SERVERMESSAGE                                 SendOpcode = 0x44
	Send_INCUBATOR_RESULT                              SendOpcode = 0x45
	Send_SHOP_SCANNER_RESULT                           SendOpcode = 0x46
	Send_SHOP_LINK_RESULT                              SendOpcode = 0x47
	Send_MARRIAGE_REQUEST                              SendOpcode = 0x48
	Send_MARRIAGE_RESULT                               SendOpcode = 0x49
	Send_WEDDING_GIFT_RESULT                           SendOpcode = 0x4A
	Send_NOTIFY_MARRIED_PARTNER_MAP_TRANSFER           SendOpcode = 0x4B
	Send_CASH_PET_FOOD_RESULT                          SendOpcode = 0x4C
	Send_SET_WEEK_EVENT_MESSAGE                        SendOpcode = 0x4D
	Send_SET_POTION_DISCOUNT_RATE                      SendOpcode = 0x4E
	Send_BRIDLE_MOB_CATCH_FAIL                         SendOpcode = 0x4F
	Send_IMITATED_NPC_RESULT                           SendOpcode = 0x50
	Send_IMITATED_NPC_DATA                             SendOpcode = 0x51
	Send_LIMITED_NPC_DISABLE_INFO                      SendOpcode = 0x52
	Send_MONSTER_BOOK_SET_CARD                         SendOpcode = 0x53
	Send_MONSTER_BOOK_SET_COVER                        SendOpcode = 0x54
	Send_HOUR_CHANGED                                  SendOpcode = 0x55
	Send_MINIMAP_ON_OFF                                SendOpcode = 0x56
	Send_CONSULT_AUTHKEY_UPDATE                        SendOpcode = 0x57
	Send_CLASS_COMPETITION_AUTHKEY_UPDATE              SendOpcode = 0x58
	Send_WEB_BOARD_AUTHKEY_UPDATE                      SendOpcode = 0x59
	Send_SESSION_VALUE                                 SendOpcode = 0x5A
	Send_PARTY_VALUE                                   SendOpcode = 0x5B
	Send_FIELD_SET_VARIABLE                            SendOpcode = 0x5C
	Send_BONUS_EXP_CHANGED                             SendOpcode = 0x5D
	Send_FAMILY_CHART_RESULT                           SendOpcode = 0x5E
	Send_FAMILY_INFO_RESULT                            SendOpcode = 0x5F
	Send_FAMILY_RESULT                                 SendOpcode = 0x60
	Send_FAMILY_JOIN_REQUEST                           SendOpcode = 0x61
	Send_FAMILY_JOIN_REQUEST_RESULT                    SendOpcode = 0x62
	Send_FAMILY_JOIN_ACCEPTED                          SendOpcode = 0x63
	Send_FAMILY_PRIVILEGE_LIST                         SendOpcode = 0x64
	Send_FAMILY_REP_GAIN                               SendOpcode = 0x65
	Send_FAMILY_NOTIFY_LOGIN_OR_LOGOUT                 SendOpcode = 0x66
	Send_FAMILY_SET_PRIVILEGE                          SendOpcode = 0x67
	Send_FAMILY_SUMMON_REQUEST                         SendOpcode = 0x68
	Send_NOTIFY_LEVELUP                                SendOpcode = 0x69
	Send_NOTIFY_MARRIAGE                               SendOpcode = 0x6A
	Send_NOTIFY_JOB_CHANGE                             SendOpcode = 0x6B
	Send_MAPLE_TV_USE_RES                              SendOpcode = 0x6D
	Send_AVATAR_MEGAPHONE_RESULT                       SendOpcode = 0x6E
	Send_SET_AVATAR_MEGAPHONE                          SendOpcode = 0x6F
	Send_CLEAR_AVATAR_MEGAPHONE                        SendOpcode = 0x70
	Send_CANCEL_NAME_CHANGE_RESULT                     SendOpcode = 0x71
	Send_CANCEL_TRANSFER_WORLD_RESULT                  SendOpcode = 0x72
	Send_DESTROY_SHOP_RESULT                           SendOpcode = 0x73
	Send_FAKE_GM_NOTICE                                SendOpcode = 0x74
	Send_SUCCESS_IN_USE_GACHAPON_BOX                   SendOpcode = 0x75
	Send_NEW_YEAR_CARD_RES                             SendOpcode = 0x76
	Send_RANDOM_MORPH_RES                              SendOpcode = 0x77
	Send_CANCEL_NAME_CHANGE_BY_OTHER                   SendOpcode = 0x78
	Send_SET_EXTRA_PENDANT_SLOT                        SendOpcode = 0x79
	Send_SCRIPT_PROGRESS_MESSAGE                       SendOpcode = 0x7A
	Send_DATA_CRC_CHECK_FAILED                         SendOpcode = 0x7B
	Send_MACRO_SYS_DATA_INIT                           SendOpcode = 0x7C
	Send_SET_FIELD                                     SendOpcode = 0x7D
	Send_SET_ITC                                       SendOpcode = 0x7E
	Send_SET_CASH_SHOP                                 SendOpcode = 0x7F
	Send_SET_BACK_EFFECT                               SendOpcode = 0x80
	Send_SET_MAP_OBJECT_VISIBLE                        SendOpcode = 0x81
	Send_CLEAR_BACK_EFFECT                             SendOpcode = 0x82
	Send_BLOCKED_MAP                                   SendOpcode = 0x83
	Send_BLOCKED_SERVER                                SendOpcode = 0x84
	Send_FORCED_MAP_EQUIP                              SendOpcode = 0x85
	Send_MULTICHAT                                     SendOpcode = 0x86
	Send_WHISPER                                       SendOpcode = 0x87
	Send_SPOUSE_CHAT                                   SendOpcode = 0x88
	Send_SUMMON_ITEM_INAVAILABLE                       SendOpcode = 0x89
	Send_FIELD_EFFECT                                  SendOpcode = 0x8A
	Send_FIELD_OBSTACLE_ONOFF                          SendOpcode = 0x8B
	Send_FIELD_OBSTACLE_ONOFF_LIST                     SendOpcode = 0x8C
	Send_FIELD_OBSTACLE_ALL_RESET                      SendOpcode = 0x8D
	Send_BLOW_WEATHER                                  SendOpcode = 0x8E
	Send_PLAY_JUKEBOX                                  SendOpcode = 0x8F
	Send_ADMIN_RESULT                                  SendOpcode = 0x90
	Send_OX_QUIZ                                       SendOpcode = 0x91
	Send_GMEVENT_INSTRUCTIONS                          SendOpcode = 0x92
	Send_CLOCK                                         SendOpcode = 0x93
	Send_CONTI_MOVE                                    SendOpcode = 0x94
	Send_CONTI_STATE                                   SendOpcode = 0x95
	Send_SET_QUEST_CLEAR                               SendOpcode = 0x96
	Send_SET_QUEST_TIME                                SendOpcode = 0x97
	Send_ARIANT_RESULT                                 SendOpcode = 0x98
	Send_SET_OBJECT_STATE                              SendOpcode = 0x99
	Send_STOP_CLOCK                                    SendOpcode = 0x9A
	Send_ARIANT_ARENA_SHOW_RESULT                      SendOpcode = 0x9B
	Send_PYRAMID_GAUGE                                 SendOpcode = 0x9D
	Send_PYRAMID_SCORE                                 SendOpcode = 0x9E
	Send_QUICKSLOT_INIT                                SendOpcode = 0x9F
	Send_SPAWN_PLAYER                                  SendOpcode = 0xA0
	Send_REMOVE_PLAYER_FROM_MAP                        SendOpcode = 0xA1
	Send_CHATTEXT                                      SendOpcode = 0xA2
	Send_CHATTEXT1                                     SendOpcode = 0xA3
	Send_CHALKBOARD                                    SendOpcode = 0xA4
	Send_UPDATE_CHAR_BOX                               SendOpcode = 0xA5
	Send_SHOW_CONSUME_EFFECT                           SendOpcode = 0xA6
	Send_SHOW_SCROLL_EFFECT                            SendOpcode = 0xA7
	Send_SPAWN_PET                                     SendOpcode = 0xA8
	Send_MOVE_PET                                      SendOpcode = 0xAA
	Send_PET_CHAT                                      SendOpcode = 0xAB
	Send_PET_NAMECHANGE                                SendOpcode = 0xAC
	Send_PET_EXCEPTION_LIST                            SendOpcode = 0xAD
	Send_PET_COMMAND                                   SendOpcode = 0xAE
	Send_SPAWN_SPECIAL_MAPOBJECT                       SendOpcode = 0xAF
	Send_REMOVE_SPECIAL_MAPOBJECT                      SendOpcode = 0xB0
	Send_MOVE_SUMMON                                   SendOpcode = 0xB1
	Send_SUMMON_ATTACK                                 SendOpcode = 0xB2
	Send_SUMMON_SKILL                                  SendOpcode = 0xB3
	Send_DAMAGE_SUMMON                                 SendOpcode = 0xB4
	Send_SPAWN_DRAGON                                  SendOpcode = 0xB5
	Send_MOVE_DRAGON                                   SendOpcode = 0xB6
	Send_REMOVE_DRAGON                                 SendOpcode = 0xB7
	Send_MOVE_PLAYER                                   SendOpcode = 0xB9
	Send_CLOSE_RANGE_ATTACK                            SendOpcode = 0xBA
	Send_RANGED_ATTACK                                 SendOpcode = 0xBB
	Send_MAGIC_ATTACK                                  SendOpcode = 0xBC
	Send_ENERGY_ATTACK                                 SendOpcode = 0xBD
	Send_SKILL_EFFECT                                  SendOpcode = 0xBE
	Send_CANCEL_SKILL_EFFECT                           SendOpcode = 0xBF
	Send_DAMAGE_PLAYER                                 SendOpcode = 0xC0
	Send_FACIAL_EXPRESSION                             SendOpcode = 0xC1
	Send_SHOW_ITEM_EFFECT                              SendOpcode = 0xC2
	Send_SHOW_CHAIR                                    SendOpcode = 0xC4
	Send_UPDATE_CHAR_LOOK                              SendOpcode = 0xC5
	Send_SHOW_FOREIGN_EFFECT                           SendOpcode = 0xC6
	Send_GIVE_FOREIGN_BUFF                             SendOpcode = 0xC7
	Send_CANCEL_FOREIGN_BUFF                           SendOpcode = 0xC8
	Send_UPDATE_PARTYMEMBER_HP                         SendOpcode = 0xC9
	Send_GUILD_NAME_CHANGED                            SendOpcode = 0xCA
	Send_GUILD_MARK_CHANGED                            SendOpcode = 0xCB
	Send_THROW_GRENADE                                 SendOpcode = 0xCC
	Send_CANCEL_CHAIR                                  SendOpcode = 0xCD
	Send_SHOW_ITEM_GAIN_INCHAT                         SendOpcode = 0xCE
	Send_DOJO_WARP_UP                                  SendOpcode = 0xCF
	Send_LUCKSACK_PASS                                 SendOpcode = 0xD0
	Send_LUCKSACK_FAIL                                 SendOpcode = 0xD1
	Send_MESO_BAG_MESSAGE                              SendOpcode = 0xD2
	Send_UPDATE_QUEST_INFO                             SendOpcode = 0xD3
	Send_PLAYER_HINT                                   SendOpcode = 0xD6
	Send_MAKER_RESULT                                  SendOpcode = 0xD9
	Send_KOREAN_EVENT                                  SendOpcode = 0xDB
	Send_OPEN_UI                                       SendOpcode = 0xDC
	Send_LOCK_UI                                       SendOpcode = 0xDD
	Send_DISABLE_UI                                    SendOpcode = 0xDE
	Send_SPAWN_GUIDE                                   SendOpcode = 0xDF
	Send_TALK_GUIDE                                    SendOpcode = 0xE0
	Send_SHOW_COMBO                                    SendOpcode = 0xE1
	Send_COOLDOWN                                      SendOpcode = 0xEA
	Send_SPAWN_MONSTER                                 SendOpcode = 0xEC
	Send_KILL_MONSTER                                  SendOpcode = 0xED
	Send_SPAWN_MONSTER_CONTROL                         SendOpcode = 0xEE
	Send_MOVE_MONSTER                                  SendOpcode = 0xEF
	Send_MOVE_MONSTER_RESPONSE                         SendOpcode = 0xF0
	Send_APPLY_MONSTER_STATUS                          SendOpcode = 0xF2
	Send_CANCEL_MONSTER_STATUS                         SendOpcode = 0xF3
	Send_RESET_MONSTER_ANIMATION                       SendOpcode = 0xF4
	Send_DAMAGE_MONSTER                                SendOpcode = 0xF6
	Send_ARIANT_THING                                  SendOpcode = 0xF9
	Send_SHOW_MONSTER_HP                               SendOpcode = 0xFA
	Send_CATCH_MONSTER                                 SendOpcode = 0xFB
	Send_CATCH_MONSTER_WITH_ITEM                       SendOpcode = 0xFC
	Send_SHOW_MAGNET                                   SendOpcode = 0xFD
	Send_SPAWN_NPC                                     SendOpcode = 0x101
	Send_REMOVE_NPC                                    SendOpcode = 0x102
	Send_SPAWN_NPC_REQUEST_CONTROLLER                  SendOpcode = 0x103
	Send_NPC_ACTION                                    SendOpcode = 0x104
	Send_SET_NPC_SCRIPTABLE                            SendOpcode = 0x107
	Send_SPAWN_HIRED_MERCHANT                          SendOpcode = 0x109
	Send_DESTROY_HIRED_MERCHANT                        SendOpcode = 0x10A
	Send_UPDATE_HIRED_MERCHANT                         SendOpcode = 0x10B
	Send_DROP_ITEM_FROM_MAPOBJECT                      SendOpcode = 0x10C
	Send_REMOVE_ITEM_FROM_MAP                          SendOpcode = 0x10D
	Send_CANNOT_SPAWN_KITE                             SendOpcode = 0x10E
	Send_SPAWN_KITE                                    SendOpcode = 0x10F
	Send_REMOVE_KITE                                   SendOpcode = 0x110
	Send_SPAWN_MIST                                    SendOpcode = 0x111
	Send_REMOVE_MIST                                   SendOpcode = 0x112
	Send_SPAWN_DOOR                                    SendOpcode = 0x113
	Send_REMOVE_DOOR                                   SendOpcode = 0x114
	Send_REACTOR_HIT                                   SendOpcode = 0x115
	Send_REACTOR_SPAWN                                 SendOpcode = 0x117
	Send_REACTOR_DESTROY                               SendOpcode = 0x118
	Send_SNOWBALL_STATE                                SendOpcode = 0x119
	Send_HIT_SNOWBALL                                  SendOpcode = 0x11A
	Send_SNOWBALL_MESSAGE                              SendOpcode = 0x11B
	Send_LEFT_KNOCK_BACK                               SendOpcode = 0x11C
	Send_COCONUT_HIT                                   SendOpcode = 0x11D
	Send_COCONUT_SCORE                                 SendOpcode = 0x11E
	Send_GUILD_BOSS_HEALER_MOVE                        SendOpcode = 0x11F
	Send_GUILD_BOSS_PULLEY_STATE_CHANGE                SendOpcode = 0x120
	Send_MONSTER_CARNIVAL_START                        SendOpcode = 0x121
	Send_MONSTER_CARNIVAL_OBTAINED_CP                  SendOpcode = 0x122
	Send_MONSTER_CARNIVAL_PARTY_CP                     SendOpcode = 0x123
	Send_MONSTER_CARNIVAL_SUMMON                       SendOpcode = 0x124
	Send_MONSTER_CARNIVAL_MESSAGE                      SendOpcode = 0x125
	Send_MONSTER_CARNIVAL_DIED                         SendOpcode = 0x126
	Send_MONSTER_CARNIVAL_LEAVE                        SendOpcode = 0x127
	Send_MONSTER_CARNIVAL_RESULT                       SendOpcode = 0x128
	Send_ARIANT_ARENA_USER_SCORE                       SendOpcode = 0x129
	Send_SHEEP_RANCH_INFO                              SendOpcode = 0x12B
	Send_SHEEP_RANCH_CLOTHES                           SendOpcode = 0x12C
	Send_WITCH_TOWER_SCORE_UPDATE                      SendOpcode = 0x12D
	Send_HORNTAIL_CAVE                                 SendOpcode = 0x12E
	Send_ZAKUM_SHRINE                                  SendOpcode = 0x12F
	Send_NPC_TALK                                      SendOpcode = 0x130
	Send_OPEN_NPC_SHOP                                 SendOpcode = 0x131
	Send_CONFIRM_SHOP_TRANSACTION                      SendOpcode = 0x132
	Send_ADMIN_SHOP_MESSAGE                            SendOpcode = 0x133
	Send_ADMIN_SHOP                                    SendOpcode = 0x134
	Send_STORAGE                                       SendOpcode = 0x135
	Send_FREDRICK_MESSAGE                              SendOpcode = 0x136
	Send_FREDRICK                                      SendOpcode = 0x137
	Send_RPS_GAME                                      SendOpcode = 0x138
	Send_MESSENGER                                     SendOpcode = 0x139
	Send_PLAYER_INTERACTION                            SendOpcode = 0x13A
	Send_TOURNAMENT                                    SendOpcode = 0x13B
	Send_TOURNAMENT_MATCH_TABLE                        SendOpcode = 0x13C
	Send_TOURNAMENT_SET_PRIZE                          SendOpcode = 0x13D
	Send_TOURNAMENT_UEW                                SendOpcode = 0x13E
	Send_TOURNAMENT_CHARACTERS                         SendOpcode = 0x13F
	Send_WEDDING_PROGRESS                              SendOpcode = 0x140
	Send_WEDDING_CEREMONY_END                          SendOpcode = 0x141
	Send_PARCEL                                        SendOpcode = 0x142
	Send_CHARGE_PARAM_RESULT                           SendOpcode = 0x143
	Send_QUERY_CASH_RESULT                             SendOpcode = 0x144
	Send_CASHSHOP_OPERATION                            SendOpcode = 0x145
	Send_CASHSHOP_PURCHASE_EXP_CHANGED                 SendOpcode = 0x146
	Send_CASHSHOP_GIFT_INFO_RESULT                     SendOpcode = 0x147
	Send_CASHSHOP_CHECK_NAME_CHANGE                    SendOpcode = 0x148
	Send_CASHSHOP_CHECK_NAME_CHANGE_POSSIBLE_RESULT    SendOpcode = 0x149
	Send_CASHSHOP_REGISTER_NEW_CHARACTER_RESULT        SendOpcode = 0x14A
	Send_CASHSHOP_CHECK_TRANSFER_WORLD_POSSIBLE_RESULT SendOpcode = 0x14B
	Send_CASHSHOP_GACHAPON_STAMP_RESULT                SendOpcode = 0x14C
	Send_CASHSHOP_CASH_ITEM_GACHAPON_RESULT            SendOpcode = 0x14D
	Send_CASHSHOP_CASH_GACHAPON_OPEN_RESULT            SendOpcode = 0x14E
	Send_KEYMAP                                        SendOpcode = 0x14F
	Send_AUTO_HP_POT                                   SendOpcode = 0x150
	Send_AUTO_MP_POT                                   SendOpcode = 0x151
	Send_SEND_TV                                       SendOpcode = 0x155
	Send_REMOVE_TV                                     SendOpcode = 0x156
	Send_ENABLE_TV                                     SendOpcode = 0x157
	Send_MTS_CHARGE_RESULT                             SendOpcode = 0x15A
	Send_MTS_OPERATION2                                SendOpcode = 0x15B
	Send_MTS_OPERATION                                 SendOpcode = 0x15C
	Send_MAPLELIFE_RESULT                              SendOpcode = 0x15D
	Send_MAPLELIFE_ERROR                               SendOpcode = 0x15E
	Send_VICIOUS_HAMMER                                SendOpcode = 0x162
	Send_VEGA_SCROLL                                   SendOpcode = 0x166
	Send_HIT_NUMBERS                                   SendOpcode = 0x200
	Send_DIRECTION_STATUS                              SendOpcode = 0x158
	Send_DIRECTION_INFO                                SendOpcode = 0x159
)

var sendNames = map[SendOpcode]string{
	Send_LOGIN_STATUS:                                  "LOGIN_STATUS",
	Send_GUEST_ID_LOGIN:                                "GUEST_ID_LOGIN",
	Send_ACCOUNT_INFO:                                  "ACCOUNT_INFO",
	Send_SERVERSTATUS:                                  "SERVERSTATUS",
	Send_GENDER_DONE:                                   "GENDER_DONE",
	Send_CONFIRM_EULA_RESULT:                           "CONFIRM_EULA_RESULT",
	Send_CHECK_PINCODE:                                 "CHECK_PINCODE",
	Send_UPDATE_PINCODE:                                "UPDATE_PINCODE",
	Send_VIEW_ALL_CHAR:                                 "VIEW_ALL_CHAR",
	Send_SELECT_CHARACTER_BY_VAC:                       "SELECT_CHARACTER_BY_VAC",
	Send_SERVERLIST:                                    "SERVERLIST",
	Send_CHARLIST:                                      "CHARLIST",
	Send_SERVER_IP:                                     "SERVER_IP",
	Send_CHAR_NAME_RESPONSE:                            "CHAR_NAME_RESPONSE",
	Send_ADD_NEW_CHAR_ENTRY:                            "ADD_NEW_CHAR_ENTRY",
	Send_DELETE_CHAR_RESPONSE:                          "DELETE_CHAR_RESPONSE",
	Send_CHANGE_CHANNEL:                                "CHANGE_CHANNEL",
	Send_PING:                                          "PING",
	Send_KOREAN_INTERNET_CAFE_SHIT:                     "KOREAN_INTERNET_CAFE_SHIT",
	Send_CHANNEL_SELECTED:                              "CHANNEL_SELECTED",
	Send_HACKSHIELD_REQUEST:                            "HACKSHIELD_REQUEST",
	Send_RELOG_RESPONSE:                                "RELOG_RESPONSE",
	Send_CHECK_CRC_RESULT:                              "CHECK_CRC_RESULT",
	Send_LAST_CONNECTED_WORLD:                          "LAST_CONNECTED_WORLD",
	Send_RECOMMENDED_WORLD_MESSAGE:                     "RECOMMENDED_WORLD_MESSAGE",
	Send_CHECK_SPW_RESULT:                              "CHECK_SPW_RESULT",
	Send_INVENTORY_OPERATION:                           "INVENTORY_OPERATION",
	Send_INVENTORY_GROW:                                "INVENTORY_GROW",
	Send_STAT_CHANGED:                                  "STAT_CHANGED",
	Send_GIVE_BUFF:                                     "GIVE_BUFF",
	Send_CANCEL_BUFF:                                   "CANCEL_BUFF",
	Send_FORCED_STAT_SET:                               "FORCED_STAT_SET",
	Send_FORCED_STAT_RESET:                             "FORCED_STAT_RESET",
	Send_UPDATE_SKILLS:                                 "UPDATE_SKILLS",
	Send_SKILL_USE_RESULT:                              "SKILL_USE_RESULT",
	Send_FAME_RESPONSE:                                 "FAME_RESPONSE",
	Send_SHOW_STATUS_INFO:                              "SHOW_STATUS_INFO",
	Send_OPEN_FULL_CLIENT_DOWNLOAD_LINK:                "OPEN_FULL_CLIENT_DOWNLOAD_LINK",
	Send_MEMO_RESULT:                                   "MEMO_RESULT",
	Send_MAP_TRANSFER_RESULT:                           "MAP_TRANSFER_RESULT",
	Send_WEDDING_PHOTO:                                 "WEDDING_PHOTO",
	Send_CLAIM_RESULT:                                  "CLAIM_RESULT",
	Send_CLAIM_AVAILABLE_TIME:                          "CLAIM_AVAILABLE_TIME",
	Send_CLAIM_STATUS_CHANGED:                          "CLAIM_STATUS_CHANGED",
	Send_SET_TAMING_MOB_INFO:                           "SET_TAMING_MOB_INFO",
	Send_QUEST_CLEAR:                                   "QUEST_CLEAR",
	Send_ENTRUSTED_SHOP_CHECK_RESULT:                   "ENTRUSTED_SHOP_CHECK_RESULT",
	Send_SKILL_LEARN_ITEM_RESULT:                       "SKILL_LEARN_ITEM_RESULT",
	Send_GATHER_ITEM_RESULT:                            "GATHER_ITEM_RESULT",
	Send_SORT_ITEM_RESULT:                              "SORT_ITEM_RESULT",
	Send_SUE_CHARACTER_RESULT:                          "SUE_CHARACTER_RESULT",
	Send_TRADE_MONEY_LIMIT:                             "TRADE_MONEY_LIMIT",
	Send_SET_GENDER:                                    "SET_GENDER",
	Send_GUILD_BBS_PACKET:                              "GUILD_BBS_PACKET",
	Send_CHAR_INFO:                                     "CHAR_INFO",
	Send_PARTY_OPERATION:                               "PARTY_OPERATION",
	Send_BUDDYLIST:                                     "BUDDYLIST",
	Send_GUILD_OPERATION:                               "GUILD_OPERATION",
	Send_ALLIANCE_OPERATION:                            "ALLIANCE_OPERATION",
	Send_SPAWN_PORTAL:                                  "SPAWN_PORTAL",
	Send_SERVERMESSAGE:                                 "SERVERMESSAGE",
	Send_INCUBATOR_RESULT:                              "INCUBATOR_RESULT",
	Send_SHOP_SCANNER_RESULT:                           "SHOP_SCANNER_RESULT",
	Send_SHOP_LINK_RESULT:                              "SHOP_LINK_RESULT",
	Send_MARRIAGE_REQUEST:                              "MARRIAGE_REQUEST",
	Send_MARRIAGE_RESULT:                               "MARRIAGE_RESULT",
	Send_WEDDING_GIFT_RESULT:                           "WEDDING_GIFT_RESULT",
	Send_NOTIFY_MARRIED_PARTNER_MAP_TRANSFER:           "NOTIFY_MARRIED_PARTNER_MAP_TRANSFER",
	Send_CASH_PET_FOOD_RESULT:                          "CASH_PET_FOOD_RESULT",
	Send_SET_WEEK_EVENT_MESSAGE:                        "SET_WEEK_EVENT_MESSAGE",
	Send_SET_POTION_DISCOUNT_RATE:                      "SET_POTION_DISCOUNT_RATE",
	Send_BRIDLE_MOB_CATCH_FAIL:                         "BRIDLE_MOB_CATCH_FAIL",
	Send_IMITATED_NPC_RESULT:                           "IMITATED_NPC_RESULT",
	Send_IMITATED_NPC_DATA:                             "IMITATED_NPC_DATA",
	Send_LIMITED_NPC_DISABLE_INFO:                      "LIMITED_NPC_DISABLE_INFO",
	Send_MONSTER_BOOK_SET_CARD:                         "MONSTER_BOOK_SET_CARD",
	Send_MONSTER_BOOK_SET_COVER:                        "MONSTER_BOOK_SET_COVER",
	Send_HOUR_CHANGED:                                  "HOUR_CHANGED",
	Send_MINIMAP_ON_OFF:                                "MINIMAP_ON_OFF",
	Send_CONSULT_AUTHKEY_UPDATE:                        "CONSULT_AUTHKEY_UPDATE",
	Send_CLASS_COMPETITION_AUTHKEY_UPDATE:              "CLASS_COMPETITION_AUTHKEY_UPDATE",
	Send_WEB_BOARD_AUTHKEY_UPDATE:                      "WEB_BOARD_AUTHKEY_UPDATE",
	Send_SESSION_VALUE:                                 "SESSION_VALUE",
	Send_PARTY_VALUE:                                   "PARTY_VALUE",
	Send_FIELD_SET_VARIABLE:                            "FIELD_SET_VARIABLE",
	Send_BONUS_EXP_CHANGED:                             "BONUS_EXP_CHANGED",
	Send_FAMILY_CHART_RESULT:                           "FAMILY_CHART_RESULT",
	Send_FAMILY_INFO_RESULT:                            "FAMILY_INFO_RESULT",
	Send_FAMILY_RESULT:                                 "FAMILY_RESULT",
	Send_FAMILY_JOIN_REQUEST:                           "FAMILY_JOIN_REQUEST",
	Send_FAMILY_JOIN_REQUEST_RESULT:                    "FAMILY_JOIN_REQUEST_RESULT",
	Send_FAMILY_JOIN_ACCEPTED:                          "FAMILY_JOIN_ACCEPTED",
	Send_FAMILY_PRIVILEGE_LIST:                         "FAMILY_PRIVILEGE_LIST",
	Send_FAMILY_REP_GAIN:                               "FAMILY_REP_GAIN",
	Send_FAMILY_NOTIFY_LOGIN_OR_LOGOUT:                 "FAMILY_NOTIFY_LOGIN_OR_LOGOUT",
	Send_FAMILY_SET_PRIVILEGE:                          "FAMILY_SET_PRIVILEGE",
	Send_FAMILY_SUMMON_REQUEST:                         "FAMILY_SUMMON_REQUEST",
	Send_NOTIFY_LEVELUP:                                "NOTIFY_LEVELUP",
	Send_NOTIFY_MARRIAGE:                               "NOTIFY_MARRIAGE",
	Send_NOTIFY_JOB_CHANGE:                             "NOTIFY_JOB_CHANGE",
	Send_MAPLE_TV_USE_RES:                              "MAPLE_TV_USE_RES",
	Send_AVATAR_MEGAPHONE_RESULT:                       "AVATAR_MEGAPHONE_RESULT",
	Send_SET_AVATAR_MEGAPHONE:                          "SET_AVATAR_MEGAPHONE",
	Send_CLEAR_AVATAR_MEGAPHONE:                        "CLEAR_AVATAR_MEGAPHONE",
	Send_CANCEL_NAME_CHANGE_RESULT:                     "CANCEL_NAME_CHANGE_RESULT",
	Send_CANCEL_TRANSFER_WORLD_RESULT:                  "CANCEL_TRANSFER_WORLD_RESULT",
	Send_DESTROY_SHOP_RESULT:                           "DESTROY_SHOP_RESULT",
	Send_FAKE_GM_NOTICE:                                "FAKE_GM_NOTICE",
	Send_SUCCESS_IN_USE_GACHAPON_BOX:                   "SUCCESS_IN_USE_GACHAPON_BOX",
	Send_NEW_YEAR_CARD_RES:                             "NEW_YEAR_CARD_RES",
	Send_RANDOM_MORPH_RES:                              "RANDOM_MORPH_RES",
	Send_CANCEL_NAME_CHANGE_BY_OTHER:                   "CANCEL_NAME_CHANGE_BY_OTHER",
	Send_SET_EXTRA_PENDANT_SLOT:                        "SET_EXTRA_PENDANT_SLOT",
	Send_SCRIPT_PROGRESS_MESSAGE:                       "SCRIPT_PROGRESS_MESSAGE",
	Send_DATA_CRC_CHECK_FAILED:                         "DATA_CRC_CHECK_FAILED",
	Send_MACRO_SYS_DATA_INIT:                           "MACRO_SYS_DATA_INIT",
	Send_SET_FIELD:                                     "SET_FIELD",
	Send_SET_ITC:                                       "SET_ITC",
	Send_SET_CASH_SHOP:                                 "SET_CASH_SHOP",
	Send_SET_BACK_EFFECT:                               "SET_BACK_EFFECT",
	Send_SET_MAP_OBJECT_VISIBLE:                        "SET_MAP_OBJECT_VISIBLE",
	Send_CLEAR_BACK_EFFECT:                             "CLEAR_BACK_EFFECT",
	Send_BLOCKED_MAP:                                   "BLOCKED_MAP",
	Send_BLOCKED_SERVER:                                "BLOCKED_SERVER",
	Send_FORCED_MAP_EQUIP:                              "FORCED_MAP_EQUIP",
	Send_MULTICHAT:                                     "MULTICHAT",
	Send_WHISPER:                                       "WHISPER",
	Send_SPOUSE_CHAT:                                   "SPOUSE_CHAT",
	Send_SUMMON_ITEM_INAVAILABLE:                       "SUMMON_ITEM_INAVAILABLE",
	Send_FIELD_EFFECT:                                  "FIELD_EFFECT",
	Send_FIELD_OBSTACLE_ONOFF:                          "FIELD_OBSTACLE_ONOFF",
	Send_FIELD_OBSTACLE_ONOFF_LIST:                     "FIELD_OBSTACLE_ONOFF_LIST",
	Send_FIELD_OBSTACLE_ALL_RESET:                      "FIELD_OBSTACLE_ALL_RESET",
	Send_BLOW_WEATHER:                                  "BLOW_WEATHER",
	Send_PLAY_JUKEBOX:                                  "PLAY_JUKEBOX",
	Send_ADMIN_RESULT:                                  "ADMIN_RESULT",
	Send_OX_QUIZ:                                       "OX_QUIZ",
	Send_GMEVENT_INSTRUCTIONS:                          "GMEVENT_INSTRUCTIONS",
	Send_CLOCK:                                         "CLOCK",
	Send_CONTI_MOVE:                                    "CONTI_MOVE",
	Send_CONTI_STATE:                                   "CONTI_STATE",
	Send_SET_QUEST_CLEAR:                               "SET_QUEST_CLEAR",
	Send_SET_QUEST_TIME:                                "SET_QUEST_TIME",
	Send_ARIANT_RESULT:                                 "ARIANT_RESULT",
	Send_SET_OBJECT_STATE:                              "SET_OBJECT_STATE",
	Send_STOP_CLOCK:                                    "STOP_CLOCK",
	Send_ARIANT_ARENA_SHOW_RESULT:                      "ARIANT_ARENA_SHOW_RESULT",
	Send_PYRAMID_GAUGE:                                 "PYRAMID_GAUGE",
	Send_PYRAMID_SCORE:                                 "PYRAMID_SCORE",
	Send_QUICKSLOT_INIT:                                "QUICKSLOT_INIT",
	Send_SPAWN_PLAYER:                                  "SPAWN_PLAYER",
	Send_REMOVE_PLAYER_FROM_MAP:                        "REMOVE_PLAYER_FROM_MAP",
	Send_CHATTEXT:                                      "CHATTEXT",
	Send_CHATTEXT1:                                     "CHATTEXT1",
	Send_CHALKBOARD:                                    "CHALKBOARD",
	Send_UPDATE_CHAR_BOX:                               "UPDATE_CHAR_BOX",
	Send_SHOW_CONSUME_EFFECT:                           "SHOW_CONSUME_EFFECT",
	Send_SHOW_SCROLL_EFFECT:                            "SHOW_SCROLL_EFFECT",
	Send_SPAWN_PET:                                     "SPAWN_PET",
	Send_MOVE_PET:                                      "MOVE_PET",
	Send_PET_CHAT:                                      "PET_CHAT",
	Send_PET_NAMECHANGE:                                "PET_NAMECHANGE",
	Send_PET_EXCEPTION_LIST:                            "PET_EXCEPTION_LIST",
	Send_PET_COMMAND:                                   "PET_COMMAND",
	Send_SPAWN_SPECIAL_MAPOBJECT:                       "SPAWN_SPECIAL_MAPOBJECT",
	Send_REMOVE_SPECIAL_MAPOBJECT:                      "REMOVE_SPECIAL_MAPOBJECT",
	Send_MOVE_SUMMON:                                   "MOVE_SUMMON",
	Send_SUMMON_ATTACK:                                 "SUMMON_ATTACK",
	Send_SUMMON_SKILL:                                  "SUMMON_SKILL",
	Send_DAMAGE_SUMMON:                                 "DAMAGE_SUMMON",
	Send_SPAWN_DRAGON:                                  "SPAWN_DRAGON",
	Send_MOVE_DRAGON:                                   "MOVE_DRAGON",
	Send_REMOVE_DRAGON:                                 "REMOVE_DRAGON",
	Send_MOVE_PLAYER:                                   "MOVE_PLAYER",
	Send_CLOSE_RANGE_ATTACK:                            "CLOSE_RANGE_ATTACK",
	Send_RANGED_ATTACK:                                 "RANGED_ATTACK",
	Send_MAGIC_ATTACK:                                  "MAGIC_ATTACK",
	Send_ENERGY_ATTACK:                                 "ENERGY_ATTACK",
	Send_SKILL_EFFECT:                                  "SKILL_EFFECT",
	Send_CANCEL_SKILL_EFFECT:                           "CANCEL_SKILL_EFFECT",
	Send_DAMAGE_PLAYER:                                 "DAMAGE_PLAYER",
	Send_FACIAL_EXPRESSION:                             "FACIAL_EXPRESSION",
	Send_SHOW_ITEM_EFFECT:                              "SHOW_ITEM_EFFECT",
	Send_SHOW_CHAIR:                                    "SHOW_CHAIR",
	Send_UPDATE_CHAR_LOOK:                              "UPDATE_CHAR_LOOK",
	Send_SHOW_FOREIGN_EFFECT:                           "SHOW_FOREIGN_EFFECT",
	Send_GIVE_FOREIGN_BUFF:                             "GIVE_FOREIGN_BUFF",
	Send_CANCEL_FOREIGN_BUFF:                           "CANCEL_FOREIGN_BUFF",
	Send_UPDATE_PARTYMEMBER_HP:                         "UPDATE_PARTYMEMBER_HP",
	Send_GUILD_NAME_CHANGED:                            "GUILD_NAME_CHANGED",
	Send_GUILD_MARK_CHANGED:                            "GUILD_MARK_CHANGED",
	Send_THROW_GRENADE:                                 "THROW_GRENADE",
	Send_CANCEL_CHAIR:                                  "CANCEL_CHAIR",
	Send_SHOW_ITEM_GAIN_INCHAT:                         "SHOW_ITEM_GAIN_INCHAT",
	Send_DOJO_WARP_UP:                                  "DOJO_WARP_UP",
	Send_LUCKSACK_PASS:                                 "LUCKSACK_PASS",
	Send_LUCKSACK_FAIL:                                 "LUCKSACK_FAIL",
	Send_MESO_BAG_MESSAGE:                              "MESO_BAG_MESSAGE",
	Send_UPDATE_QUEST_INFO:                             "UPDATE_QUEST_INFO",
	Send_PLAYER_HINT:                                   "PLAYER_HINT",
	Send_MAKER_RESULT:                                  "MAKER_RESULT",
	Send_KOREAN_EVENT:                                  "KOREAN_EVENT",
	Send_OPEN_UI:                                       "OPEN_UI",
	Send_LOCK_UI:                                       "LOCK_UI",
	Send_DISABLE_UI:                                    "DISABLE_UI",
	Send_SPAWN_GUIDE:                                   "SPAWN_GUIDE",
	Send_TALK_GUIDE:                                    "TALK_GUIDE",
	Send_SHOW_COMBO:                                    "SHOW_COMBO",
	Send_COOLDOWN:                                      "COOLDOWN",
	Send_SPAWN_MONSTER:                                 "SPAWN_MONSTER",
	Send_KILL_MONSTER:                                  "KILL_MONSTER",
	Send_SPAWN_MONSTER_CONTROL:                         "SPAWN_MONSTER_CONTROL",
	Send_MOVE_MONSTER:                                  "MOVE_MONSTER",
	Send_MOVE_MONSTER_RESPONSE:                         "MOVE_MONSTER_RESPONSE",
	Send_APPLY_MONSTER_STATUS:                          "APPLY_MONSTER_STATUS",
	Send_CANCEL_MONSTER_STATUS:                         "CANCEL_MONSTER_STATUS",
	Send_RESET_MONSTER_ANIMATION:                       "RESET_MONSTER_ANIMATION",
	Send_DAMAGE_MONSTER:                                "DAMAGE_MONSTER",
	Send_ARIANT_THING:                                  "ARIANT_THING",
	Send_SHOW_MONSTER_HP:                               "SHOW_MONSTER_HP",
	Send_CATCH_MONSTER:                                 "CATCH_MONSTER",
	Send_CATCH_MONSTER_WITH_ITEM:                       "CATCH_MONSTER_WITH_ITEM",
	Send_SHOW_MAGNET:                                   "SHOW_MAGNET",
	Send_SPAWN_NPC:                                     "SPAWN_NPC",
	Send_REMOVE_NPC:                                    "REMOVE_NPC",
	Send_SPAWN_NPC_REQUEST_CONTROLLER:                  "SPAWN_NPC_REQUEST_CONTROLLER",
	Send_NPC_ACTION:                                    "NPC_ACTION",
	Send_SET_NPC_SCRIPTABLE:                            "SET_NPC_SCRIPTABLE",
	Send_SPAWN_HIRED_MERCHANT:                          "SPAWN_HIRED_MERCHANT",
	Send_DESTROY_HIRED_MERCHANT:                        "DESTROY_HIRED_MERCHANT",
	Send_UPDATE_HIRED_MERCHANT:                         "UPDATE_HIRED_MERCHANT",
	Send_DROP_ITEM_FROM_MAPOBJECT:                      "DROP_ITEM_FROM_MAPOBJECT",
	Send_REMOVE_ITEM_FROM_MAP:                          "REMOVE_ITEM_FROM_MAP",
	Send_CANNOT_SPAWN_KITE:                             "CANNOT_SPAWN_KITE",
	Send_SPAWN_KITE:                                    "SPAWN_KITE",
	Send_REMOVE_KITE:                                   "REMOVE_KITE",
	Send_SPAWN_MIST:                                    "SPAWN_MIST",
	Send_REMOVE_MIST:                                   "REMOVE_MIST",
	Send_SPAWN_DOOR:                                    "SPAWN_DOOR",
	Send_REMOVE_DOOR:                                   "REMOVE_DOOR",
	Send_REACTOR_HIT:                                   "REACTOR_HIT",
	Send_REACTOR_SPAWN:                                 "REACTOR_SPAWN",
	Send_REACTOR_DESTROY:                               "REACTOR_DESTROY",
	Send_SNOWBALL_STATE:                                "SNOWBALL_STATE",
	Send_HIT_SNOWBALL:                                  "HIT_SNOWBALL",
	Send_SNOWBALL_MESSAGE:                              "SNOWBALL_MESSAGE",
	Send_LEFT_KNOCK_BACK:                               "LEFT_KNOCK_BACK",
	Send_COCONUT_HIT:                                   "COCONUT_HIT",
	Send_COCONUT_SCORE:                                 "COCONUT_SCORE",
	Send_GUILD_BOSS_HEALER_MOVE:                        "GUILD_BOSS_HEALER_MOVE",
	Send_GUILD_BOSS_PULLEY_STATE_CHANGE:                "GUILD_BOSS_PULLEY_STATE_CHANGE",
	Send_MONSTER_CARNIVAL_START:                        "MONSTER_CARNIVAL_START",
	Send_MONSTER_CARNIVAL_OBTAINED_CP:                  "MONSTER_CARNIVAL_OBTAINED_CP",
	Send_MONSTER_CARNIVAL_PARTY_CP:                     "MONSTER_CARNIVAL_PARTY_CP",
	Send_MONSTER_CARNIVAL_SUMMON:                       "MONSTER_CARNIVAL_SUMMON",
	Send_MONSTER_CARNIVAL_MESSAGE:                      "MONSTER_CARNIVAL_MESSAGE",
	Send_MONSTER_CARNIVAL_DIED:                         "MONSTER_CARNIVAL_DIED",
	Send_MONSTER_CARNIVAL_LEAVE:                        "MONSTER_CARNIVAL_LEAVE",
	Send_MONSTER_CARNIVAL_RESULT:                       "MONSTER_CARNIVAL_RESULT",
	Send_ARIANT_ARENA_USER_SCORE:                       "ARIANT_ARENA_USER_SCORE",
	Send_SHEEP_RANCH_INFO:                              "SHEEP_RANCH_INFO",
	Send_SHEEP_RANCH_CLOTHES:                           "SHEEP_RANCH_CLOTHES",
	Send_WITCH_TOWER_SCORE_UPDATE:                      "WITCH_TOWER_SCORE_UPDATE",
	Send_HORNTAIL_CAVE:                                 "HORNTAIL_CAVE",
	Send_ZAKUM_SHRINE:                                  "ZAKUM_SHRINE",
	Send_NPC_TALK:                                      "NPC_TALK",
	Send_OPEN_NPC_SHOP:                                 "OPEN_NPC_SHOP",
	Send_CONFIRM_SHOP_TRANSACTION:                      "CONFIRM_SHOP_TRANSACTION",
	Send_ADMIN_SHOP_MESSAGE:                            "ADMIN_SHOP_MESSAGE",
	Send_ADMIN_SHOP:                                    "ADMIN_SHOP",
	Send_STORAGE:                                       "STORAGE",
	Send_FREDRICK_MESSAGE:                              "FREDRICK_MESSAGE",
	Send_FREDRICK:                                      "FREDRICK",
	Send_RPS_GAME:                                      "RPS_GAME",
	Send_MESSENGER:                                     "MESSENGER",
	Send_PLAYER_INTERACTION:                            "PLAYER_INTERACTION",
	Send_TOURNAMENT:                                    "TOURNAMENT",
	Send_TOURNAMENT_MATCH_TABLE:                        "TOURNAMENT_MATCH_TABLE",
	Send_TOURNAMENT_SET_PRIZE:                          "TOURNAMENT_SET_PRIZE",
	Send_TOURNAMENT_UEW:                                "TOURNAMENT_UEW",
	Send_TOURNAMENT_CHARACTERS:                         "TOURNAMENT_CHARACTERS",
	Send_WEDDING_PROGRESS:                              "WEDDING_PROGRESS",
	Send_WEDDING_CEREMONY_END:                          "WEDDING_CEREMONY_END",
	Send_PARCEL:                                        "PARCEL",
	Send_CHARGE_PARAM_RESULT:                           "CHARGE_PARAM_RESULT",
	Send_QUERY_CASH_RESULT:                             "QUERY_CASH_RESULT",
	Send_CASHSHOP_OPERATION:                            "CASHSHOP_OPERATION",
	Send_CASHSHOP_PURCHASE_EXP_CHANGED:                 "CASHSHOP_PURCHASE_EXP_CHANGED",
	Send_CASHSHOP_GIFT_INFO_RESULT:                     "CASHSHOP_GIFT_INFO_RESULT",
	Send_CASHSHOP_CHECK_NAME_CHANGE:                    "CASHSHOP_CHECK_NAME_CHANGE",
	Send_CASHSHOP_CHECK_NAME_CHANGE_POSSIBLE_RESULT:    "CASHSHOP_CHECK_NAME_CHANGE_POSSIBLE_RESULT",
	Send_CASHSHOP_REGISTER_NEW_CHARACTER_RESULT:        "CASHSHOP_REGISTER_NEW_CHARACTER_RESULT",
	Send_CASHSHOP_CHECK_TRANSFER_WORLD_POSSIBLE_RESULT: "CASHSHOP_CHECK_TRANSFER_WORLD_POSSIBLE_RESULT",
	Send_CASHSHOP_GACHAPON_STAMP_RESULT:                "CASHSHOP_GACHAPON_STAMP_RESULT",
	Send_CASHSHOP_CASH_ITEM_GACHAPON_RESULT:            "CASHSHOP_CASH_ITEM_GACHAPON_RESULT",
	Send_CASHSHOP_CASH_GACHAPON_OPEN_RESULT:            "CASHSHOP_CASH_GACHAPON_OPEN_RESULT",
	Send_KEYMAP:                                        "KEYMAP",
	Send_AUTO_HP_POT:                                   "AUTO_HP_POT",
	Send_AUTO_MP_POT:                                   "AUTO_MP_POT",
	Send_SEND_TV:                                       "SEND_TV",
	Send_REMOVE_TV:                                     "REMOVE_TV",
	Send_ENABLE_TV:                                     "ENABLE_TV",
	Send_MTS_CHARGE_RESULT:                             "MTS_CHARGE_RESULT",
	Send_MTS_OPERATION2:                                "MTS_OPERATION2",
	Send_MTS_OPERATION:                                 "MTS_OPERATION",
	Send_MAPLELIFE_RESULT:                              "MAPLELIFE_RESULT",
	Send_MAPLELIFE_ERROR:                               "MAPLELIFE_ERROR",
	Send_VICIOUS_HAMMER:                                "VICIOUS_HAMMER",
	Send_VEGA_SCROLL:                                   "VEGA_SCROLL",
	Send_HIT_NUMBERS:                                   "HIT_NUMBERS",
	Send_DIRECTION_STATUS:                              "DIRECTION_STATUS",
	Send_DIRECTION_INFO:                                "DIRECTION_INFO",
}

// String returns the Java enum name, or the hex value for an unknown opcode.
// Port of OpcodeConstants.java generateOpcodeNames (sendOpcodeNames).
func (op SendOpcode) String() string {
	if name, ok := sendNames[op]; ok {
		return name
	}
	return "0x" + strconv.FormatInt(int64(op), 16)
}
