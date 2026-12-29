# Voyage-Go Roadmap: Remaining Gameplay Gap Analysis

- **Baseline commit:** `540a3d2` (`2026-12-26`)
- **Reference Java codebase:** `~/voyage-monorepo/apps/Voyage-Server/src/main/java` (**873 files, 139,046 LOC**, **176** registered packet handlers in `internal/net/PacketProcessor.java`)
- **Current Go codebase:** **23,952 prod LOC** + **14,714 test LOC** (**38,666 total LOC**); **24** packet handlers wired (**14** login, **10** channel)

## Executive Summary: "80% Done, 80% to Go"

The hardest architectural work is complete and verified:
- Bit-exact MapleAES-256-OFB + Shanda crypto (`internal/crypto/`, `internal/crypto/golden/`)
- Little-endian packet codec and full v83 opcode tables (`internal/net/packet/`, `internal/net/opcodes/`)
- Direct `.wz` binary reader/writer (`internal/wz/`, `internal/data/wzsrc/`, parity-verified on 364,681 real nodes) and JSON asset provider (`internal/data/`)
- Login server + MySQL persistence (`internal/server/login/`, `internal/database/`), actor-restructured channel server (`internal/server/channel/`), map/foothold/spawn model (`internal/gamemap/`), movement (`internal/movement/`), chat + gm0 commands (`internal/chat/`), goja scripting runtime (`internal/script/`), synthetic client + load generator (`internal/testclient/`, `internal/loadgen/`)

What remains is the **gameplay breadth**: ~152 packet handlers, ~149 GM/stubbed commands, combat/buff/quest/inventory state machines, social systems, Cash Shop/MTS, and ~235 host-coupled JavaScript scripts. Java's remaining gameplay code totals **~105k LOC** (heavily inflated by boilerplate, getters, and lock webs — expect **~30k–40k prod Go LOC** for full v83 parity).

### Macro Progress by Java Package

| Java Package | Java Files | Java LOC | Go Status |
|---|---:|---:|---|
| `client/` (incl. `Character.java` 10,958 LOC, `inventory/`, `command/`) | 242 | 36,140 | Partial (`internal/character/` 2,200 prod LOC; `internal/chat/commands.go` 16 gm0 cmds) |
| `internal/net/` (incl. 151 channel handlers 17,757 LOC, 20 login handlers 1,527 LOC, `guild/`, `internal/world/`) | 298 | 38,112 | Partial (`internal/crypto/`, `internal/net/`, `internal/world/`, `internal/server/login/`, `internal/server/channel/`) |
| `internal/server/` (incl. `MapleMap.java` 4,471 LOC, `ItemInformationProvider` 2,330 LOC, `StatEffect` 1,978 LOC, `life/` 5,547 LOC, `quest/`, `CashShop`) | 169 | 32,866 | Early (`internal/gamemap/` 1,152 prod LOC; mobs/combat/items/buffs/quests/shops unported) |
| `scripting/` (incl. `AbstractPlayerInteraction` 1,227, `NPCConversationManager` 1,111, `EventInstanceManager` 1,408) | 21 | 6,663 | Core runtime + NPC/quest/portal `cm` done (`internal/script/` 1,700 prod LOC); not wired to channel; events/reactors/26 `Java.type` shims pending |
| `tools/` (`PacketCreator.java` 7,870 LOC + helpers) | 50 | 18,948 | Ported per-feature as needed |
| `constants/`, `internal/database/`, `provider/` | 88 | 5,828 | Largely ported (`internal/data/`, `internal/data/wzsrc/`, `internal/database/`, `internal/net/opcodes/`, `internal/config/`) |

---

## 1. Remaining Login Handlers & Side-by-Side Relay Fixes

### What Exists in Go
- `internal/server/login/` implements **14** recv opcodes: `PONG`, `LOGIN_PASSWORD`, `ACCEPT_TOS`, `RELOG`, `SET_GENDER`, `AFTER_LOGIN`, `REGISTER_PIN`, `SERVERLIST_REQUEST`, `SERVERLIST_REREQUEST`, `SERVERSTATUS_REQUEST`, `CHARLIST_REQUEST`, `CHAR_SELECT`, `CHAR_SELECT_WITH_PIC`, `REGISTER_PIC`.
- Character creation, deletion, name check, guest login, and View-All-Characters are ignored.
- `internal/server/login/config.go:137` hardcodes `basePort = 7575` when building `Send_SERVER_IP` (preventing side-by-side dev login → channel `7585` handoff; see `docs/RUNNING.md`).

### Java Reference (`internal/net/server/handlers/login/` — 20 files, 1,527 LOC total; 7 files, 658 LOC unported)
| File | LOC | Status |
|---|---:|---|
| `CheckCharNameHandler.java` | 37 | Unported |
| `CreateCharHandler.java` | 72 | Unported (+ `Character.createNew` / starter equips / `Etc/ForbiddenName.img`) |
| `DeleteCharHandler.java` | 96 | Unported (+ PIC/birthday validation, guild/party/DB cleanup) |
| `GuestLoginHandler.java` | 40 | Unported |
| `ViewAllCharHandler.java` | 133 | Unported |
| `ViewAllCharRegisterPicHandler.java` | 98 | Unported |
| `ViewAllCharSelectedHandler.java` | 121 | Unported |
| `ViewAllCharSelectedWithPicHandler.java` | 101 | Unported |

### Parity Risks
- **Starter gear & class rules (`CreateCharHandler`):** Explorer / Cygnus (`1000`) / Aran (`2000`) have distinct starter maps, weapons, faces, hairs, shoes, and forbidden-name validation (`Etc/ForbiddenName.img`). A single wrong starter equip ID or gender mismatch rejects creation or crashes the client.
- **Character deletion:** Must check PIC/birthday, refuse if guild leader or married, and cascade-delete dependent rows matching Java's `Client.deleteCharacter`.
- **View-All-Characters packet framing:** Multi-packet burst (`VIEW_ALL_CHAR` count packet followed by per-world character lists) has subtle empty-world edge cases.

### Suggested Task Decomposition
1. **Task L1 — Login channel port config:** Add `ChannelBasePort` to `internal/server/login.Config` and wire `cmd/voyaged -all` so dev login (`8485`) advertises channel `7585`.
2. **Task L2 — Char create/delete/name-check:** Port `CheckCharNameHandler`, `CreateCharHandler`, `DeleteCharHandler` + DB inserts/deletes + `Etc/ForbiddenName.img` check, with golden packet parity tests against Java.
3. **Task L3 — View-All-Characters & Guest login:** Port the 4 `ViewAllChar*` handlers and `GuestLoginHandler`.

---

## 2. Inventory Operations (Use / Move / Equip / Arrange / Sort / Drop / Pickup)

### What Exists in Go
- `internal/character/inventory.go` + `internal/character/rows.go` already model `InventoryType` (EQUIPPED/EQUIP/USE/SETUP/ETC/CASH), `Item`, `Equip`, slot containers, and SQL read/write row codecs.
- `internal/server/channel/store.go` loads inventories for `SET_FIELD` (`enterworld`) and saves core character stats/position, **not** mutated inventory rows yet.
- Zero inventory packet handlers are wired in `internal/server/channel/`. No `ItemInformationProvider` (WZ item metadata cache) or map drops (`MapItem`) exist yet.

### Java Reference (~8,133 LOC across 4 areas)
| Area / File | LOC | Notes |
|---|---:|---|
| `internal/server/ItemInformationProvider.java` | 2,330 | Lazy WZ loader for `Item.wz` + `Character.wz` + `String.wz` (slotMax, equip stats, scroll rules, cash items, summon bags) |
| `client/inventory/*.java` + `manipulator/*.java` | 3,744 | Includes `InventoryManipulator.java` (831 LOC), `ItemFactory.java`, `CashIdGenerator.java` (94 LOC), `Equip.java`, `Pet.java` |
| `internal/server/maps/MapItem.java` | 224 | Ground drops, ownership/FFA timers, meso drops, quest drops |
| `internal/net/server/channel/handlers/ItemMoveHandler.java` | 59 | Move, stack merge, equip/unequip, drop to map |
| `internal/net/server/channel/handlers/InventorySortHandler.java` | 344 | Both `ITEM_SORT` (gather/stack) and `ITEM_SORT2` (sort by ID/name) |
| `internal/net/server/channel/handlers/ItemPickupHandler.java` | 67 | Ground item/meso pickup + pet pickup |
| `internal/net/server/channel/handlers/MesoDropHandler.java` | 76 | Drop mesos to map |
| `internal/net/server/channel/handlers/UseItemHandler.java` | 103 | Potions, return scrolls, town scrolls, buff consumables |
| `internal/net/server/channel/handlers/ScrollHandler.java` | 208 | Upgrade scrolls, white scroll, chaos scroll, legendary spirit |
| `internal/net/server/channel/handlers/CancelItemEffectHandler.java` | 38 | Cancel consumable buff |
| `internal/net/server/channel/handlers/UseItemEffectHandler.java` | 50 | Active visual item effect |
| `internal/net/server/channel/handlers/ScriptedItemHandler.java` | 57 | Script-backed items (`scripts/item/`) |
| `internal/net/server/channel/handlers/ItemRewardHandler.java` | 85 | Mystery/reward boxes |
| `internal/net/server/channel/handlers/UseCatchItemHandler.java` | 230 | Capture items (APQ/PQ/mob catch) |
| `internal/net/server/channel/handlers/UseDeathItemHandler.java` | 36 | Wheel of Destiny / Safety Charm |
| `internal/net/server/channel/handlers/StorageHandler.java` | 36 | Storage NPC ops (backed by `internal/server/Storage.java`) |
| `internal/net/server/channel/handlers/MakerSkillHandler.java` | 38 | Maker crafting skill |

### Parity Risks
- **`MODIFY_INVENTORY_ITEM` packet framing (`PacketCreator.modifyInventory`):** Batched multi-operation deltas (add=0, updateQty=1, move=2, remove=3) with a trailing `enableActions` flag; getting the byte layout or signed equip slots (`-1`..-`100`, cash `-101`..) wrong permanently locks the client UI ("client stuck" requiring `@dispose`).
- **Equip stat recalculation & appearance broadcast:** Equipping/unequipping must recompute maxHP/maxMP/watk/matk/avoid/acc/speed/jump, validate job/level/stat requirements, and broadcast `UPDATE_CHAR_LOOK` to the map actor.
- **Drop ownership & anti-dupe atomicity:** Pickup must be serialized inside the map actor (`gamemap`) so two players on the same map can never pick up the same `MapItem` object ID simultaneously.
- **Inventory SQL persistence:** `internal/server/channel/save.go` currently saves only `characters` columns; full inventory/equip diff-or-replace persistence must be atomic inside a transaction (matching `ItemFactory.saveItems`).

### Suggested Task Decomposition
1. **Task I1 — `iteminfo/` WZ provider:** Port core `ItemInformationProvider` (`slotMax`, equip base stats, `ItemEffect`/consume stats, `isCash`, `isDropRestricted`, `isQuestItem`, prices) backed by `data.Provider` / `wzsrc.DataSource`.
2. **Task I2 — Map drops & pickup:** Add `MapItem` drop table + expiration ticker to the map actor; implement `MODIFY_INVENTORY_ITEM`, `DROP_ITEM_FROM_MAPOBJECT`, `REMOVE_ITEM_FROM_MAP`; wire `ItemMoveHandler`, `MesoDropHandler`, `ItemPickupHandler`, `InventorySortHandler`.
3. **Task I3 — Equip stats, consumables & scrolls:** Equip stat recalc + `UPDATE_CHAR_LOOK`, `UseItemHandler`, `ScrollHandler`, and transactional inventory/equip persistence in `internal/server/channel/save.go`.
4. **Task I4 — Storage & Maker:** Port `Storage` DB table + `StorageHandler`, `ScriptedItemHandler`, `ItemRewardHandler`, `MakerSkillHandler`.

---

## 3. Attacks, Damage & Monsters

### What Exists in Go
- `internal/gamemap/` parses map life entries (`MobSpawns`, `NPCSpawns`) and `FootholdTree` (`FindBelow`).
- `internal/movement/` parses and applies `Mob` movement paths (`ApplyMob`) and re-encodes them.
- **None** of the following exist yet: live monster entities in maps, spawn/respawn scheduler, mob controller assignment, `MOVE_LIFE` handler, attack handlers, damage/EXP/drop formulas, player damage intake, or summons.

### Java Reference (~8,354 LOC across handlers + `internal/server/life/`)
| Area / File | LOC | Notes |
|---|---:|---|
| `internal/net/server/channel/handlers/AbstractDealDamageHandler.java` | 964 | Shared attack packet parsing (`AttackInfo`), multi-hit/AoE, Meso Explosion, Shadow Partner, Pickpocket, Drain, Combo, Aran combo, anti-cheat |
| `internal/net/server/channel/handlers/CloseRangeDamageHandler.java` | 198 | Melee attacks (`CLOSE_RANGE_ATTACK`) |
| `internal/net/server/channel/handlers/RangedAttackHandler.java` | 259 | Bow/crossbow/claw/gun + ammo deduction (`RANGED_ATTACK`) |
| `internal/net/server/channel/handlers/MagicDamageHandler.java` | 93 | Magic attacks (`MAGIC_ATTACK`) |
| `internal/net/server/channel/handlers/TakeDamageHandler.java` | 295 | Mob→player touch/attack damage, Magic Guard, Meso Guard, Power Guard, invincibility, death/EXP loss |
| `internal/net/server/channel/handlers/MoveLifeHandler.java` | 189 | Client-controlled mob movement + mob skill trigger |
| `internal/net/server/channel/handlers/SummonDamageHandler.java` | 146 | Summon attacks |
| `internal/net/server/channel/handlers/DamageSummonHandler.java` / `MoveSummonHandler.java` | 114 | Summon HP & movement |
| `internal/net/server/channel/handlers/MobDamageMobHandler.java` / `MobDamageMobFriendlyHandler.java` / `FieldDamageMobHandler.java` / `TouchMonsterDamageHandler.java` / `MobBanishPlayerHandler.java` | 364 | Special mob-vs-mob / escort / banish / field damage |
| `internal/server/life/Monster.java` | 2,245 | Live mob state, HP/MP, aggro/controller, damage map for EXP split, status effects, death/drops/respawn, boss HP bar |
| `internal/server/life/LifeFactory.java` + `MonsterStats.java` + `MonsterInformationProvider.java` | 1,027 | WZ `Mob.wz` stats loader + MySQL `drop_data` / `drop_data_global` drop tables |
| `internal/server/life/MobSkill.java` + `MobSkillFactory.java` + enums | 672 | Mob buffs/debuffs (seal, darkness, seduce, banish, summon, reflect) |
| `internal/server/life/SpawnPoint.java` + `OverrideMonsterStats.java` + `NPC.java` + `PlayerNPC.java` | 982 | Respawn timers, map NPCs, Hall of Fame PlayerNPCs |

### Parity Risks
- **`AttackInfo` wire format (`AbstractDealDamageHandler.parseDamage`):** Packed `tbyte` (`numAttacked << 4 | numDamage`), variable padding bytes per attack type (ranged adds star slot/cash star/AoE flag; magic adds charge; melee adds Meso Explosion extra bytes). Getting even 1 byte off desynchronizes the entire attack packet for all clients on the map!
- **Client-authoritative damage vs server sanity:** In v83, the client calculates and sends the hit numbers inside the attack packet; the server parses them, applies them to mob HP, validates energy/ammo/MP/cooldowns, and broadcasts the attack animation + damage numbers to other map players.
- **Mob controller handoff:** Every spawned mob has one player designated as its AI controller (`CHANGE_MOB_CONTROLLER`). When that player leaves the map or dies, the map actor must reassign controller ownership to another player (or park the mob) so mobs never freeze.
- **EXP split & party leeching:** `Monster.distributeExp()` implements exact damage-share weighting, `EXP_SPLIT_LEVEL_INTERVAL` (5), `EXP_SPLIT_LEECH_INTERVAL` (5), Holy Symbol, family/coupon multipliers, and level-up stat/HP/MP randomization.
- **Mob drops (`drop_data`):** Loaded from MySQL `drop_data` + `drop_data_global` tables with `drop_rate` / `boss_drop_rate` overrides and quest-conditional drops.

### Suggested Task Decomposition
1. **Task C1 — `mob/` WZ + DB loader:** Port `LifeFactory`, `MonsterStats`, `MonsterInformationProvider` (`drop_data` / `drop_data_global`), and `SpawnPoint`.
2. **Task C2 — Map mob lifecycle & `MOVE_LIFE`:** Spawn mobs on map load, controller assignment/reassignment inside the map actor, `SPAWN_MONSTER`, `SPAWN_MONSTER_CONTROL`, `MOVE_LIFE` handler + broadcast, 10 s respawn ticker.
3. **Task C3 — `AbstractDealDamageHandler` + melee/ranged/magic:** Port `AttackInfo` parser with golden captures from Java for all 3 attack opcodes; apply mob HP damage, mob death (`KILL_MONSTER`), EXP gain + level-up (`UPDATE_STATS`, `SHOW_FOREIGN_EFFECT`), and map drop spawning.
4. **Task C4 — `TakeDamageHandler` & mob skills:** Player incoming damage, death/revive warp, `MobSkillFactory`/`MobSkill` debuffs, and summons (`SummonDamageHandler`/`MoveSummonHandler`).

---

## 4. Buffs & Skills In-Channel

### What Exists in Go
- `internal/character/skills.go` stores skill level / master level / expiration per skill ID and `internal/character/rows.go` decodes `skills` SQL rows (sent in `SET_FIELD`).
- **Not yet ported:** WZ `Skill.wz` loader (`SkillFactory`), `StatEffect` calculation & buff mask encoding, `BuffStat` bitmask/order, active buff storage & expiry timers, AP/SP distribution handlers, skill macros, or cooldown tracking.

### Java Reference (~3,480 LOC)
| File | LOC | Notes |
|---|---:|---|
| `internal/server/StatEffect.java` | 1,978 | Parses skill/item WZ effects (`hp`, `mp`, `watk`, `speed`, `time`, `mobCount`, `damage`, `x`, `y`, `morph`, `monsterStatus`, `summon`, `door`, `party`) and applies them |
| `client/SkillFactory.java` + `Skill.java` + `SkillMacro.java` | 580 | Lazy `Skill.wz` loader + skill level effects + macro slots |
| `client/BuffStat.java` | 149 | 128-bit buff bitmask (`long[2]` / `int[4]` wire encoding) |
| `internal/net/server/channel/handlers/SpecialMoveHandler.java` | 166 | Active buff/heal/door/summon skill cast (`SPECIAL_MOVE`) |
| `internal/net/server/channel/handlers/CancelBuffHandler.java` | 63 | Cancel active skill buff (`CANCEL_BUFF`) |
| `internal/net/server/channel/handlers/CancelDebuffHandler.java` | 44 | All-Cure / Dispel debuff removal |
| `internal/net/server/channel/handlers/SkillEffectHandler.java` | 84 | Keydown/charge skill visual broadcast (`SKILL_EFFECT`) |
| `internal/net/server/channel/handlers/SkillMacroHandler.java` | 57 | Save skill macros (`SKILL_MACRO`) |
| `internal/net/server/channel/handlers/SkillBookHandler.java` | 109 | 4th job mastery book (`SKILL_BOOK`) |
| `internal/net/server/channel/handlers/DistributeAPHandler.java` | 38 | Spend AP on STR/DEX/INT/LUK/HP/MP |
| `internal/net/server/channel/handlers/DistributeSPHandler.java` | 36 | Spend SP on a skill |
| `internal/net/server/channel/handlers/AutoAssignAPHandler.java` | 65 | Auto-assign AP (`AUTO_ASSIGN_AP`) |

### Parity Risks
- **128-bit `GIVE_BUFF` / `GIVE_FOREIGN_BUFF` mask ordering:** `PacketCreator.giveBuff` writes the 4 `int32` mask words in a specific word order and then writes stat values in exact `BuffStat` order, with special extra trailers for `MONSTER_RIDING`, `ENERGY_CHARGE`, `DASH_SPEED`, `HOMING_BEACON`, and `COMBO`. Any misalignment crashes the client immediately.
- **Buff stacking & persistence across channel change:** Java stores active buffs in `PlayerBuffStorage` on channel transfer and keeps "dormant" buffs (`MAX_MONITORED_BUFFSTATS = 5`, `USE_BUFF_MOST_SIGNIFICANT = true`) so expiring a stronger buff restores the underlying weaker buff.
- **Skill level formulas:** WZ v83 stores explicit per-level nodes (`level/1`..`level/30`) — simpler than post-BigBang formula strings, but many skills still have hardcoded Java overrides inside `StatEffect.java` (Haste, Sharp Eyes, Holy Symbol, Echo of Hero, Morph, Mounts, Mystic Door).

### Suggested Task Decomposition
1. **Task B1 — `skill/` WZ loader + AP/SP distribution:** Port `SkillFactory`, `Skill`, `DistributeAPHandler`, `DistributeSPHandler`, `AutoAssignAPHandler`, `SkillMacroHandler`, and skill persistence in `save.go`.
2. **Task B2 — `BuffStat` + `StatEffect` core:** Port `BuffStat` mask encoder (with golden packet tests against Java `PacketCreator.giveBuff`/`cancelBuff`), `StatEffect` for standard stat buffs & consumables, `SpecialMoveHandler`, `CancelBuffHandler`, `SkillEffectHandler`.
3. **Task B3 — Complex skill effects:** Party buffs, cooldowns, Mystic Door, Monster Riding, Combo/Energy/Aran states, `SkillBookHandler`, `CancelDebuffHandler`.

---

## 5. Quests In-Channel (`queststatus` Writes)

### What Exists in Go
- `internal/character/rows.go` reads `queststatus` / `queststatusmobs` rows for `SET_FIELD` (`enterworld`).
- `internal/script/` implements `QuestActionManager` (`qm`) methods (`startQuest`, `completeQuest`, `forceStartQuest`, `forceCompleteQuest`, `forfeitQuest`) against an in-memory interface, **not** yet wired to `internal/server/channel/` or MySQL writes.

### Java Reference (~1,364 LOC)
| File | LOC | Notes |
|---|---:|---|
| `internal/server/quest/Quest.java` | 732 | Loads `Quest.wz` (`Check.img`, `Act.img`, `QuestInfo.img`), evaluates start/complete requirements & grants rewards |
| `internal/server/quest/QuestActionType.java` | 94 | EXP, item, nextQuest, money, quest, skill, pop (fame), buffItemID, infoNumber, sp |
| `internal/server/quest/QuestRequirementType.java` | 120 | Job, item, quest, lvmin, lvmax, end, mob, npc, fieldEnter, interval, startscript, endscript, pet, minTameness, normalAutoStart, infoNumber |
| `client/QuestStatus.java` | 282 | Per-character quest state (`NOT_STARTED=0`, `STARTED=1`, `COMPLETED=2`), mob kill counters, custom data, completion time |
| `internal/net/server/channel/handlers/QuestActionHandler.java` | 136 | Handles `QUEST_ACTION` modes: 0=restore lost item, 1=start, 2=complete, 3=forfeit, 4=scripted start, 5=scripted end |

### Parity Risks
- **DB schema (`queststatus`, `queststatusmobs`, `questprogress`):** Must match Java's `Character.saveQuests` exact columns (`status`, `time`, `forfeited`, `customData`, `mob` kill counts) so characters can switch cleanly between Java and Go servers.
- **Mob-kill quest progress hooks:** Killing a mob must increment active `QuestStatus` mob counters and send `UPDATE_QUEST_INFO` (`Send_SHOW_STATUS_INFO` mode 1) in real time.
- **Scripted quests (`scripts/quest/`):** 253 quest scripts exist; 33 use `Java.type` (mostly `Point`, `LifeFactory`, `PacketCreator`).

### Suggested Task Decomposition
1. **Task Q1 — `quest/` WZ loader & evaluator:** Port `Quest.wz` loader (`Check.img` + `Act.img`) and requirement/action evaluation.
2. **Task Q2 — `QuestActionHandler` + DB persistence:** Wire `Recv_QUEST_ACTION` (modes 0–5), `UPDATE_QUEST_INFO` packets, `qm` script dispatch, mob-kill hook, and transactional `queststatus` / `queststatusmobs` writes in `save.go`.

---

## 6. Social Systems: Party, Guild, Alliance, Messenger, Buddy, Family & Trade

### What Exists in Go
- `internal/chat/` parses and formats multi-chat (buddy/party/guild/alliance), whisper, and spouse chat, and `internal/server/channel/chathandler.go` routes buddy chat using loaded `buddies` rows and player lookup.
- **Not yet ported:** Buddy list mutations (`BuddylistModifyHandler`), party creation/invite/leave/HP bar sync, guild/alliance lifecycle & emblems, messenger rooms, family tree, player-to-player trade, minigames, and player shops / hired merchants.

### Java Reference (~6,320 LOC)
| Area / Files | LOC | Notes |
|---|---:|---|
| `internal/net/server/world/Party*.java` (3 files) + `PartyOperationHandler` + `DenyPartyRequestHandler` + `PartySearch*Handler` (3 files) | 941 | Party CRUD, leader transfer, silent/full HP bar updates, party search |
| `internal/net/server/guild/*.java` (all guild & alliance classes) + `GuildOperationHandler` + `DenyGuildRequestHandler` + `AllianceOperationHandler` + `DenyAllianceRequestHandler` | 2,790 | Guilds, ranks, emblems, BBS, alliances, DB tables (`guilds`, `alliances`, `bbs_*`) |
| `internal/net/server/world/Messenger*.java` (2 files) + `MessengerHandler.java` | 307 | 3-slot Maple Messenger chat rooms |
| `internal/net/server/channel/handlers/BuddylistModifyHandler.java` + `client/BuddyList.java` | ~520 | Add/accept/remove buddy, capacity upgrade, online notifications |
| `internal/net/server/channel/handlers/PlayerInteractionHandler.java` + `HiredMerchantRequest.java` + `NPCShopHandler.java` | 1,161 | Player-to-player trade (escrow/lock), minigames (Omok/Match Cards), personal shops, hired merchants, NPC buy/sell/recharge |
| `Family*Handler.java` (7 files) + `client/Family.java` | ~600 | Family tree, rep, entitlements |

### Parity Risks
- **Trade atomicity & anti-dupe (`PlayerInteractionHandler`):** Trade commits must swap items and mesos atomically across two players and immediately persist (or flush cleanly on disconnect) so disconnecting mid-trade cannot duplicate or void items.
- **Cross-channel state:** Party, Guild, Buddy online status, and Messenger span channels within a `World`. In the Go actor model, each needs a dedicated world-level actor (`partyActor`, `guildActor`, `buddyRouter`) rather than cross-channel locks.
- **Packet byte complexity:** `GuildPackets.java` and `PlayerInteractionHandler` have dense sub-opcode switches (20+ sub-actions in `PlayerInteractionHandler` alone).

### Suggested Task Decomposition
1. **Task S1 — Buddy list & NPC shops:** `BuddylistModifyHandler` + DB writes, `NPCShopHandler` (buy/sell/recharge using `ItemInformationProvider` + `shops`/`shopitems` DB tables).
2. **Task S2 — Party actor & handlers:** World-level `Party` actor, `PartyOperationHandler`, `DenyPartyRequestHandler`, map HP bar broadcasts, EXP split hook.
3. **Task S3 — Player-to-player trade:** Trade subset of `PlayerInteractionHandler` (atomic escrow swap + DB save).
4. **Task S4 — Guild, Alliance & Messenger:** World-level `Guild`/`Alliance`/`Messenger` actors + DB persistence + handlers.
5. **Task S5 — Hired merchants, player shops, minigames & Family** (lower priority / optional for core playability).

---

## 7. Cash Shop & MTS

### What Exists in Go
- `internal/character/rows.go` reads account/character NX fields and cash items; `internal/server/channel/` has **no** Cash Shop or MTS handlers or session transition.

### Java Reference (~3,600 LOC)
| File | LOC | Notes |
|---|---:|---|
| `internal/server/CashShop.java` | 588 | Account cash inventory, gifts, wishlists, DB persistence (`csitems`, `gifts`, `wishlist`) |
| `internal/server/CashShop/CashItemFactory.java` (in `internal/server/`) | ~300 | `Etc/Commodity.img` + `Etc/CashPackage.img` loader |
| `internal/net/server/channel/handlers/EnterCashShopHandler.java` + `TouchingCashShopHandler.java` | 134 | Channel → Cash Shop state transition (`SET_CASH_SHOP`) + return (`CHANGE_MAP`) |
| `internal/net/server/channel/handlers/CashOperationHandler.java` | 559 | Buy, gift, wishlist, inventory slot expand, storage expand, transfer to/from CS inventory, packages, rings |
| `internal/net/server/channel/handlers/UseCashItemHandler.java` | 686 | AP/SP resets, megaphones, VIP teleport rocks, chalkboards, owls, gachapon, cubes/scrolls, Meso sacks, avatar megaphones |
| `internal/net/server/channel/handlers/CashShopSurpriseHandler.java` + `CouponCodeHandler.java` | 338 | Surprise boxes + NX coupon codes (`nxcode`) |
| `internal/net/server/channel/handlers/MTSHandler.java` + `EnterMTSHandler.java` + `MTSChargeHandler.java` + `MTSCheckCashHandler.java` + `internal/server/MTSItemInfo.java` | 1,294 | Maple Trade System auction house (`mts_items`, `mts_cart`) + periodic settlement |

### Parity Risks
- **`SET_CASH_SHOP` & Cash Shop state isolation:** Entering CS hides the player from the map (`playersAway`), switches the client into Cash Shop UI mode, and exiting returns via a full `SET_FIELD` reload.
- **`CashIdGenerator` uniqueness:** Every cash item requires a globally unique 64-bit `cashId` persisted across restarts (Java seeds `CashIdGenerator` from `MAX(cashid)` across all item tables at boot).
- **`UseCashItemHandler` breadth (686 LOC):** Covers ~25 distinct cash item families (AP reset, SP reset, Smega, Teleport Rock, Chalkboard, Owl of Minerva, etc.) that touch nearly every other subsystem.

### Suggested Task Decomposition
1. **Task CS1 — Cash Shop core:** `Commodity.img` / `CashPackage.img` loader, `EnterCashShopHandler`, `CashShop` DB layer, basic buy + move-to/from-inventory in `CashOperationHandler`.
2. **Task CS2 — High-value cash items:** Subset of `UseCashItemHandler` (megaphones, AP/SP reset, teleport rocks, chalkboards, pet food).
3. **Task CS3 — Gifts, coupons & MTS:** `CouponCodeHandler`, gifting/rings, `EnterMTSHandler` + `MTSHandler` (optional / low priority for initial playability).

---

## 8. Remaining ~149 GM & Player Commands

### What Exists in Go
- `internal/chat/commands.go` implements the `@`/`!` command dispatcher and **16** fully wired `gm0` player commands (`@help`/`@commands`, `@droplimit`, `@checkgm`, `@time`, `@credits`, `@uptime`, `@dispose`, `@showrates`, `@rates`, `@online`, `@points`, `@str`, `@dex`, `@int`, `@luk`, `@toggleexp`) plus **12** `gm0` stub hooks (`@gacha`, `@changel`, `@equiplv`, `@gm`, `@reportbug`, `@joinevent`, `@leaveevent`, `@ranks`, `@enableauth`, `@mylawn`, `@bosshp`, `@mobhp`).
- **0** of the **149** `gm1`–`gm6` staff commands are ported yet.

### Java Reference (`client/command/` — 177 files, 10,881 LOC)
| Rank Tier | Java Files | Java LOC | Go Status | Representative Commands |
|---|---:|---:|---|---|
| `gm0` (Players) | 26 | 1,352 | **16 done, 12 stubbed** | `@str/@dex/@int/@luk`, `@dispose`, `@online`, `@mobhp`, `@bosshp`, `@ranks` |
| `gm1` (Donor / Intern) | 6 | 447 | 0 / 6 | `!say`, `!online`, `!mute`, `!jail` |
| `gm2` (Junior GM) | 39 | 2,556 | 0 / 39 | `!warp`, `!warphere`, `!goto`, `!hide`, `!heal`, `!healmap`, `!job`, `!level`, `!levelup`, `!sp`, `!ap`, `!mesos`, `!item`, `!drop`, `!map`, `!killall`, `!spawn` |
| `gm3` (GM) | 57 | 3,127 | 0 / 57 | `!ban`, `!tempban`, `!unban`, `!dc`, `!fame`, `!maxstats`, `!maxskills`, `!clearinv`, `!npc`, `!clock`, `!notice`, `!servermessage`, `!reloaddrops`, `!event` |
| `gm4` (Super GM) | 24 | 1,474 | 0 / 24 | `!exprate`, `!droprate`, `!mesorate`, `!startevent`, `!horntail`, `!zakum`, `!pinkbean`, `!togglecoupon` |
| `gm5` (Admin) | 6 | 389 | 0 / 6 | `!shutdown`, `!shutdownnow`, `!reloadops`, `!addchannel`, `!addworld` |
| `gm6` (Developer) | 17 | 907 | 0 / 17 | `!packet`, `!debug`, `!reloadscripts`, `!playernpc`, `!test` |
| Framework (`Command.java`, `CommandsExecutor.java`) | 2 | 629 | Ported in `internal/chat/commands.go` | Prefix/rank/jail dispatch |

### Parity Risks
- Most GM commands are thin wrappers over game APIs (`warp`, `spawn`, `gainItem`, `changeJob`, `killAll`) — trying to port them *before* inventory, mobs, and map transitions exist only produces dead stubs.
- `!goto` map lookup table (`GameConstants.GOTO_TOWNS` / `GOTO_AREAS`) should match Java's exact town/boss aliases so GMs and test scripts work identically.

### Suggested Task Decomposition
1. **Task G1 — Core dev/testing GM pack (~15 commands):** `!warp`, `!warphere`, `!goto`, `!map`, `!pos`, `!hide`, `!heal`, `!level`, `!job`, `!ap`, `!sp`, `!mesos`, `!notice`, `!dc`, `!online` — unlocks fast manual testing as soon as `CHANGE_MAP` works.
2. **Task G2 — Item & mob GM pack (~15 commands):** `!item`, `!drop`, `!clearinv`, `!spawn`, `!killall`, `!kill`, `!maxskills`, `!maxstats`, plus wiring `@mobhp`/`@bosshp` once inventory & mobs land.
3. **Task G3 — Moderation & server-ops pack (~20 commands):** `!ban`, `!tempban`, `!unban`, `!jail`, `!mute`, `!exprate`/`!droprate`/`!mesorate`, `!shutdown`, `!reloadscripts`.
4. **Task G4 — Long-tail GM commands (~100 remaining):** Port on demand by tier (`gm2`→`gm6`).

---

## 9. Goja Script Bridge Coverage Gaps (`internal/script/` & the 235 `Java.type` Scripts)

### What Exists in Go
- `internal/script/` (1,700 prod LOC, goja) implements `Runtime`, GraalJS-strict method overload binding (`bind.go`), `Manager`, `ConversationManager` (`cm`), `QuestActionManager` (`qm`), `PortalPlayerInteraction` (`pi`), and NPC dialog packets.
- **Not yet done:**
  1. **In-channel wiring (Task 30):** `NPC_TALK`, `NPC_TALK_MORE`, `CHANGE_MAP` / `CHANGE_MAP_SPECIAL` portal scripts, and `NPC` spawns on `enterMap` are not yet wired into `internal/server/channel/`.
  2. **111 `notPorted` host methods** in `internal/script/interaction.go` (54 on `AbstractPlayerInteraction`, 55 on `NPCConversationManager`, 2 on `PortalPlayerInteraction`) that panic cleanly if a script calls them because maps/mobs/parties/guilds/shops/events/pets don't exist yet.
  3. **Event & Reactor script managers:** `EventManager` (947 LOC), `EventInstanceManager` (1,408 LOC), `EventScriptManager` (141 LOC), `ReactorActionManager` (330 LOC), `ReactorScriptManager` (142 LOC) — **2,968 Java LOC** powering all PQs, boats/trains, boss expeditions, and reactors.
  4. **The 235 `Java.type(...)` scripts:** Goja currently has **no `Java.type` global shim** at all!

### Audit of All 1,916 JavaScript Scripts (`~/voyage-monorepo/apps/Voyage-Server/scripts/`)

| Script Category | Total Scripts | Using `Java.type` | Go Engine Status |
|---|---:|---:|---|
| `npc/` | 709 | 76 (10.7%) | `internal/script/` ready; needs channel wiring + shims |
| `portal/` | 458 | 9 (2.0%) | `internal/script/` ready; needs `CHANGE_MAP_SPECIAL` wiring |
| `reactor/` | 292 | 10 (3.4%) | `ReactorActionManager` / `ReactorHitHandler` unported |
| `quest/` | 253 | 33 (13.0%) | `internal/script/` ready; needs `QuestActionHandler` wiring |
| `event/` | 108 | 85 (78.7%) | `EventManager` / `EventInstanceManager` unported |
| `map/` | 90 | 22 (24.4%) | `onUserEnter` / `onFirstUserEnter` map scripts unported |
| `item/` | 2 | 0 (0.0%) | `ScriptedItemHandler` unported |
| **Total** | **1,916** | **235 (12.3%)** | **1,681 scripts (87.7%) use zero `Java.type`!** |

### Complete Breakdown of All 26 Distinct `Java.type(...)` Classes

| Uses | Java Class | Shim Difficulty & Notes |
|---:|---|---|
| 89 | `java.awt.Point` | **Trivial** — `new Point(x, y)` `{x, y}` constructor |
| 84 | `server.life.LifeFactory` | **Medium** — `getMonster(id)` (blocked on `mob/` package) |
| 69 | `tools.PacketCreator` | **Medium** — subset of packet builders (`serverNotice`, `getClock`, `showEffect`, `musicChange`, `playSound`) |
| 40 | `net.server.world.PartyCharacter[]` | **Trivial** — JS array wrapper once `Party` exists |
| 21 | `constants.game.GameConstants` | **Easy** — job/EXP/string helper constants |
| 20 | `client.Job` | **Trivial** — enum wrapper over `character.Job` |
| 19 | `config.YamlConfig` | **Trivial** — read-only view of `config.Config` |
| 15 | `client.inventory.InventoryType` | **Trivial** — enum wrapper over `character.InventoryType` |
| 11 | `client.inventory.Item` | **Easy** — item constructor over `character.Item` |
| 9 | `server.expeditions.ExpeditionType` | **Easy** — enum constants |
| 7 | `server.life.PlayerNPC` | **Hard** — Hall of Fame NPC spawning |
| 7 | `client.BuffStat` | **Easy** — enum wrapper once `BuffStat` lands |
| 6 | `tools.packets.WeddingPackets` | **Low priority** — Amoria weddings |
| 5 | `java.awt.Rectangle` | **Trivial** — `new Rectangle(x, y, w, h)` + `contains(x, y)` |
| 3 | `net.server.Server` | **Medium** — `getInstance()` world/channel lookup |
| 3 | `net.server.channel.handlers.RingActionHandler` | **Low priority** — wedding/couple rings |
| 3 | `net.server.channel.Channel` | **Medium** — channel lookup |
| 2 | `constants.id.MapId` | **Trivial** — integer constants |
| 1 each | `Guild`, `ShopFactory`, `ItemInformationProvider`, `Gachapon`, `ExpTable`, `InventoryManipulator`, `CommandsExecutor`, `Character` | **Easy–Medium** — thin wrappers as each owning package lands |

### Parity Risks
- **Top 8 classes cover 337 of 412 (82%) `Java.type` call sites:** Adding `Point`, `Rectangle`, `Job`, `InventoryType`, `YamlConfig`, `GameConstants`, `MapId`, `ExpTable` first is <300 LOC and immediately unblocks dozens of NPC/portal/quest scripts; `LifeFactory`, `PacketCreator`, and `PartyCharacter[]` unlock the rest once mobs & parties exist.
- **Event scripts (`85/108` use `Java.type`):** Event instances are long-lived, multi-map, timer-driven state machines (Kerning PQ, Ludibrium PQ, Zakum, Horntail, boats). Under Go's actor model, each `EventInstance` should run as its own goroutine actor rather than sharing locks across maps.
- **Independent review still pending:** `internal/script/` Pass 2 was a self-review (see `docs/STATUS.md`) and needs an independent concurrency/edge-case audit before wiring into live channel sessions.

### Suggested Task Decomposition
1. **Task SC1 — In-channel NPC & portal wiring (Task 30):** Wire `NPC_TALK`, `NPC_TALK_MORE`, `CHANGE_MAP`, `CHANGE_MAP_SPECIAL`, and map NPC spawns into `internal/server/channel/`.
2. **Task SC2 — `Java.type` core shim registry:** Expose `Java.type(name)` in `internal/script/runtime.go` with shims for `Point`, `Rectangle`, `Job`, `InventoryType`, `YamlConfig`, `GameConstants`, `MapId`, `ExpTable`, and core `PacketCreator` methods; add a smoke test that parses/evaluates all 1,916 real scripts under goja.
3. **Task SC3 — Map & Reactor scripts:** Wire `onUserEnter`/`onFirstUserEnter` map scripts (`scripts/map/`) and port `ReactorHitHandler` + `ReactorActionManager` (`scripts/reactor/`).
4. **Task SC4 — Event script engine:** Port `EventManager` + `EventInstanceManager` as an actor-backed event scheduler (`scripts/event/`) + `LifeFactory` / `PartyCharacter[]` shims.

---

## 10. Java-vs-Go Full Load & Parity Comparison (Phase 8)

### What Exists in Go
- `internal/loadgen/` + `bin/loadgen` already runs 10 / 50 / 100 concurrent synthetic clients (login → migrate → 20 moves → 5 chats → logout) with full p50/p95/p99 latency, fan-out counts, and RSS tracking.
- `internal/loadgen/stress_test.go` validates 25 concurrent clients on one map under `-race` with zero goroutine leaks (used to verify the `F-5` actor restructure `d3ef895`).
- `docs/BENCHMARK.md` records Go's baseline (100 clients on Henesys: **0.41 ms p50 / 2.36 ms p99** chat round-trip, **50.4 MiB** peak RSS, **0%** errors).
- **Not yet done:** Side-by-side Java benchmark run, autosave-overlap latency test, saturation (zero-think-time) profile, and golden-packet diffing of full channel sessions against Java.

### Blockers & Risks
1. **Live DB isolation:** Running `loadgen` against Java `:8484` currently pollutes the live `voyage` DB (`docs/BENCHMARK.md`). Needs a throwaway MySQL instance (or seeded `bench00`–`bench99` snapshot + automated cleanup SQL).
2. **`testclient` Java channel migration:** `testclient` verifies Java login-to-charlist, but full `CHAR_SELECT` → Java channel `7575` (`PlayerLoggedinHandler` HWID/anti-multiclient checks + `SET_FIELD` parsing) needs verification against the live Java container.
3. **Autosave-overlap measurement:** Go's dialed benchmark ran with `VOYAGE_AUTOSAVE_INTERVAL=0`; the key thesis of Phase 7 (actor snapshot saves avoid Java's lock-web tail-latency spikes during autosave) has not yet been measured head-to-head against Java!
4. **Web client side-by-side relay (`docs/RUNNING.md`):** Unblocking browser login to `goserver` while Java runs requires the 2 small fixes documented in `docs/RUNNING.md` (`Voyage-Client` `host:port` relay support + `internal/server/login.Config.ChannelBasePort`).

### Suggested Task Decomposition
1. **Task P1 — Java channel migration in `testclient`:** Verify `testclient` login → Java channel `7575` → move → chat → logout and capture a Java `java_e2e.json` golden alongside `go_e2e.json`, adding a structural packet-diff test.
2. **Task P2 — Autosave-overlap & saturation benchmarks:** Add `-autosave-overlap` (5 s autosave interval under 100+ clients) and `-zero-think` saturation modes to `loadgen`, then run identical profiles against `bin/voyaged -all` and the Dockerized Java server (against an isolated MySQL) and publish side-by-side charts/tables in `docs/BENCHMARK.md`.

---

## Recommended Execution Order (Waves 5–8)

To reach a **playable MapleStory v83 server** as fast as possible (where a player can create a character, walk between maps, talk to NPCs, kill mobs, loot drops, equip gear, use potions/skills, complete quests, party up, and trade):

| Wave | Tasks | Unlocks | Est. Go Prod LOC |
|---|---|---|---:|
| **Wave 5 — World Interaction** | **L1** (channel port cfg), **SC1** (NPC/portal/`CHANGE_MAP` wiring), **SC2** (`Java.type` core shims), **L2** (char create/delete) | Create char, walk across maps via portals, talk to NPCs, run ~90% of NPC/portal scripts | ~3,500 |
| **Wave 6 — Items & Combat Core** | **I1** (`iteminfo`), **I2** (drops/move/sort/pickup), **I3** (equip stats/potions/scrolls/save), **C1** (`mob/`), **C2** (mob spawns/`MOVE_LIFE`), **C3** (attacks/damage/EXP/level-up) | Full core loop: kill mobs, gain EXP/level up, loot drops, equip gear, use potions & scrolls | ~9,000 |
| **Wave 7 — Skills, Quests & Social** | **B1–B2** (AP/SP, `SkillFactory`, `StatEffect`, buffs), **Q1–Q2** (`Quest`, `QuestActionHandler`, `queststatus` DB), **S1–S3** (buddy, NPC shops, party, trade), **C4** (`TakeDamageHandler`, mob skills), **G1–G2** (core GM cmds) | Playable multiplayer RPG: skills/buffs, quests, parties, trading, NPC shops, GM tooling | ~10,000 |
| **Wave 8 — Parity Polish & Head-to-Head** | **P1–P2** (Java-vs-Go load + autosave-overlap benchmark + E2E golden diff), **SC3–SC4** (map/reactor/event PQs & bosses), **S4** (guilds/alliances/messenger), **CS1–CS2** (Cash Shop), **B3**, **G3–G4**, **L3** | Full server parity, PQs/bosses, Cash Shop, guilds, proven Java-vs-Go benchmark advantage | ~12,000+ |
