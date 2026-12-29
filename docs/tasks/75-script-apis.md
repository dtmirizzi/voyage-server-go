# Task 75 — port the remaining script APIs (grouped by subsystem)

The full, usage-driven inventory is `docs/API-PARITY.md`: 329 host methods the 1,921
scripts call, 207 provided, **122 missing**. Each agent takes ONE group below.

**Rules.** Owning agent edits only: the Go side of the API (`script/*.go`, and where a
method must actually DO something, the channel-side host file), plus its own tests.
Do NOT edit `parity/`, and do not `git add -A` (use explicit paths). For each method:

- read the Java it ports (`~/voyage-monorepo/apps/Voyage-Server`), cite the file+method;
- implement it so the script behaves as on Java (packets, DB, state);
- remove the name from its `*NotPorted` list once ported;
- add a test (the `script/` fixtures + `newGame`, or a channel-side test);
- re-run `go test ./script/... ./server/channel/...`.

Where a method needs a subsystem Go does not have yet (guilds/alliances, CPQ, marriage,
pyramids, dungeons), port the SUBSYSTEM core the method needs, the way `party`/`event`
already exist, rather than faking the method. If a method is genuinely impossible without
a large unrelated subsystem, say so in the commit and leave it in the list with a note.

## A — EventInstance (eim) & EventManager (33 methods)

- `allowSummonState` — 9 script(s), e.g. `event/Cygnus_Magic_Library.js`
- `applyEventPlayersItemBuff` — 5 script(s), e.g. `event/GuildQuest.js`
- `attemptStartGuildInstance` — 1 script(s), e.g. `event/GuildQuest.js`
- `checkEventTeamLacking` — 1 script(s), e.g. `event/GuildQuest.js`
- `clearDrops` — 2 script(s), e.g. `event/q3239.js`
- `createMapMonitor` — 3 script(s), e.g. `reactor/2111001.js`
- `dispatchRaiseQuestMobCount` — 3 script(s), e.g. `event/BalrogBattle.js`
- `dispelAllMonsters` — 2 script(s), e.g. `reactor/9980000.js`
- `disposeIfPlayerBelow` — 1 script(s), e.g. `event/s4aWorld.js`
- `dropFrom` — 12 script(s), e.g. `reactor/2002014.js`
- `forceStartReactor` — 1 script(s), e.g. `npc/2141000.js`
- `getEventPlayersJobs` — 1 script(s), e.g. `event/GuildQuest.js`
- `getLobbyDelay` — 1 script(s), e.g. `event/GuildQuest.js`
- `getObjectProperty` — 2 script(s), e.g. `event/BalrogBattle.js`
- `getReactorsByIdRange` — 1 script(s), e.g. `event/OrbisPQ.js`
- `giveEventPlayersClearExp` — 2 script(s), e.g. `npc/2013001.js`
- `instanceMapRespawn` — 3 script(s), e.g. `event/Cygnus_Magic_Library.js`
- `isEventTeamLackingNow` — 42 script(s), e.g. `event/AmoriaPQ.js`
- `isExpeditionTeamLackingNow` — 8 script(s), e.g. `event/BalrogBattle.js`
- `isTimerStarted` — 2 script(s), e.g. `event/BossRushPQ.js`
- `killAllMonstersNotFriendly` — 2 script(s), e.g. `event/MagatiaPQ_A.js`
- `newInstance` — 70 script(s), e.g. `event/3rdJob_bowman.js`
- `registerMonster` — 2 script(s), e.g. `event/CWKPQ.js`
- `resetReactors` — 3 script(s), e.g. `event/q3239.js`
- `scheduleAtTimestamp` — 1 script(s), e.g. `event/2xEvent.js`
- `setEventClearStageExp` — 39 script(s), e.g. `event/AmoriaPQ.js`
- `setEventClearStageMeso` — 6 script(s), e.g. `event/CWKPQ.js`
- `setEventRewards` — 39 script(s), e.g. `event/AmoriaPQ.js`
- `setExclusiveItems` — 44 script(s), e.g. `event/AmoriaPQ.js`
- `setObjectProperty` — 2 script(s), e.g. `event/BalrogBattle.js`
- `setRepeatExpShare` — 2 script(s), e.g. `event/LudiPQ.js`
- `spawnFakeMonster` — 2 script(s), e.g. `reactor/2111001.js`
- `toArray` — 40 script(s), e.g. `event/AmoriaPQ.js`

Commit as `script: port A APIs`.

## B — MapScriptMethods (ms): directions & intros (18 methods)

- `displayAranIntro` — 1 script(s), e.g. `map/onUserEnter/aranDirection.js`
- `displayCygnusIntro` — 1 script(s), e.g. `map/onUserEnter/cygnusJobTutorial.js`
- `explorerQuest` — 1 script(s), e.g. `map/onUserEnter/explorationPoint.js`
- `getDocked` — 2 script(s), e.g. `map/onUserEnter/200090000.js`
- `getTransportationTime` — 9 script(s), e.g. `event/AirPlane.js`
- `goAdventure` — 1 script(s), e.g. `map/onUserEnter/goAdventure.js`
- `goLith` — 1 script(s), e.g. `map/onUserEnter/goLith.js`
- `lockUI2` — 3 script(s), e.g. `map/onUserEnter/cannon_tuto_01.js`
- `sendDirectionInfo` — 4 script(s), e.g. `map/onUserEnter/cannon_tuto_direction1.js`
- `setBoss` — 1 script(s), e.g. `map/onFirstUserEnter/dojang_1st.js`
- `setDirection` — 1 script(s), e.g. `map/onUserEnter/cannon_tuto_01.js`
- `setDirectionMode` — 3 script(s), e.g. `map/onUserEnter/Resi_tutor50.js`
- `setDirectionStatus` — 6 script(s), e.g. `map/onUserEnter/cannon_tuto_01.js`
- `setMobGen` — 1 script(s), e.g. `npc/2094002.js`
- `setStandAloneMode` — 1 script(s), e.g. `map/onUserEnter/Resi_tutor10.js`
- `startDirection` — 1 script(s), e.g. `map/onUserEnter/cannon_tuto_01.js`
- `startExplorerExperience` — 5 script(s), e.g. `map/onUserEnter/goArcher.js`
- `touchTheSky` — 1 script(s), e.g. `map/onUserEnter/highposition.js`

Commit as `script: port B APIs`.

## C — appearance, job & character (23 methods)

- `changeJobById` — 23 script(s), e.g. `npc/1012100.js`
- `gainRandomItem` — 1 script(s), e.g. `npc/2040020.js`
- `gainTameness` — 2 script(s), e.g. `npc/1012007.js`
- `getAvailableMasteryBooks` — 1 script(s), e.g. `npc/9209000.js`
- `getAvailableSkillBooks` — 1 script(s), e.g. `npc/9209000.js`
- `getNamesWhoDropsItem` — 1 script(s), e.g. `npc/9209000.js`
- `getQuestRecord` — 2 script(s), e.g. `npc/1052115.js`
- `getSkillBookInfo` — 1 script(s), e.g. `npc/9209000.js`
- `maxMastery` — 1 script(s), e.g. `npc/9000021_old.js`
- `removeEquipFromSlot` — 1 script(s), e.g. `quest/21001.js`
- `removeNPC` — 1 script(s), e.g. `npc/1096005.js`
- `removeNpc` — 1 script(s), e.g. `npc/2141000.js`
- `sendImage` — 10 script(s), e.g. `portal/DragonEggNotice.js`
- `sendNoExit` — 1 script(s), e.g. `quest/21200.js`
- `setFace` — 26 script(s), e.g. `npc/1052004.js`
- `setHair` — 23 script(s), e.g. `npc/1012103.js`
- `setNPCValue` — 1 script(s), e.g. `portal/cannon_tuto_07.js`
- `showItemGain` — 2 script(s), e.g. `quest/23011.js`
- `showVideo` — 2 script(s), e.g. `quest/21200.js`
- `showWZEffect` — 1 script(s), e.g. `portal/metro_Chat00.js`
- `spawnNPC` — 1 script(s), e.g. `portal/cannon_tuto_07.js`
- `unequipPet` — 1 script(s), e.g. `quest/8185.js`
- `updateInfo` — 2 script(s), e.g. `npc/1096005.js`

Commit as `script: port C APIs`.

## D — guilds, alliances, marriage, CPQ & dungeons (35 methods)

- `addGuildToQueue` — 1 script(s), e.g. `npc/9040000.js`
- `canBeUsedAllianceName` — 1 script(s), e.g. `npc/2010009.js`
- `challengeParty` — 3 script(s), e.g. `npc/2042000.js`
- `challengeParty2` — 1 script(s), e.g. `npc/2042005.js`
- `cpqLobby` — 3 script(s), e.g. `npc/2042000.js`
- `cpqLobby2` — 1 script(s), e.g. `npc/2042005.js`
- `createAlliance` — 1 script(s), e.g. `npc/2010009.js`
- `createMarriageWishlist` — 2 script(s), e.g. `npc/9201006.js`
- `createPyramid` — 1 script(s), e.g. `npc/2103013.js`
- `disbandAlliance` — 1 script(s), e.g. `npc/2010009.js`
- `divideTeams` — 1 script(s), e.g. `npc/9000001.js`
- `doGachapon` — 4 script(s), e.g. `npc/9270043.js`
- `dojoEnergy` — 1 script(s), e.g. `map/onUserEnter/dojang_Eff.js`
- `fieldLobbied` — 3 script(s), e.g. `npc/2042000.js`
- `fieldLobbied2` — 1 script(s), e.g. `npc/2042005.js`
- `fieldTaken` — 3 script(s), e.g. `npc/2042000.js`
- `fieldTaken2` — 1 script(s), e.g. `npc/2042005.js`
- `getAllianceCapacity` — 1 script(s), e.g. `npc/2010009.js`
- `getMonsterLifeFactory` — 1 script(s), e.g. `map/onFirstUserEnter/dojang_1st.js`
- `getPyramid` — 1 script(s), e.g. `map/onUserEnter/Massacre_result.js`
- `getQueueSize` — 1 script(s), e.g. `npc/9040000.js`
- `hasMerchant` — 1 script(s), e.g. `npc/9030000.js`
- `initializeGiftItems` — 2 script(s), e.g. `event/WeddingCathedral.js`
- `isQueueFull` — 1 script(s), e.g. `npc/9040000.js`
- `logLeaf` — 1 script(s), e.g. `npc/1022101_old.js`
- `newMarriage` — 2 script(s), e.g. `event/WeddingCathedral.js`
- `resetDojoEnergy` — 2 script(s), e.g. `map/onUserEnter/dojang_Msg.js`
- `resetPartyDojoEnergy` — 1 script(s), e.g. `npc/2091005.js`
- `sendCPQMapLists` — 3 script(s), e.g. `npc/2042000.js`
- `sendCPQMapLists2` — 1 script(s), e.g. `npc/2042005.js`
- `sendMarriageGifts` — 1 script(s), e.g. `npc/9201014.js`
- `sendMarriageWishlist` — 1 script(s), e.g. `npc/9201014.js`
- `startAriantBattle` — 1 script(s), e.g. `npc/2101017.js`
- `startDungeonInstance` — 12 script(s), e.g. `portal/MD_drakeroom.js`
- `upgradeAlliance` — 1 script(s), e.g. `npc/2010009.js`

Commit as `script: port D APIs`.
