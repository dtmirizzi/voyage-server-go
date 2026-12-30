package channel

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/chat"
)

// compile-time assertions for command context interfaces
var (
	_ chat.ClientLocker      = (*chatPlayerAdapter)(nil)
	_ chat.NPCOpener         = (*chatPlayerAdapter)(nil)
	_ chat.ScriptDisposer    = (*chatPlayerAdapter)(nil)
	_ chat.PointsProvider    = (*chatPlayerAdapter)(nil)
	_ chat.RatesProvider     = (*chatPlayerAdapter)(nil)
	_ chat.DropLimitProvider = (*chatPlayerAdapter)(nil)
)

// ---- ClientLocker (TryAcquire / Release) ----

// TryAcquire attempts to lock the client for command execution.
// Port of Client.tryacquireClient / releaseClient.
func (a *chatPlayerAdapter) TryAcquire() bool {
	return a.s.cmdLock.CompareAndSwap(false, true)
}

// Release unlocks the client after command execution.
func (a *chatPlayerAdapter) Release() {
	a.s.cmdLock.Store(false)
}

// ---- NPCOpener (OpenNPC) ----

// OpenNPC starts an NPC script for the player. Returns false if NPCs are not available.
// Port of NPCScriptManager.start.
func (a *chatPlayerAdapter) OpenNPC(npcID int32, script string) bool {
	game, ok := a.s.srv.data.(*NPCs)
	if !ok {
		return false
	}
	talk := a.s.npcTalk()
	if script == "" {
		script = game.name(npcID)
	}
	return game.scripts.StartNPC(talk.client, npcID, -1, script)
}

// ---- ScriptDisposer (DisposeScripts) ----

// DisposeScripts disposes the player's active NPC/quest scripts.
// Port of client/command/commands/gm0/DisposeCommand.java.
func (a *chatPlayerAdapter) DisposeScripts() {
	game, ok := a.s.srv.data.(*NPCs)
	if ok {
		game.scripts.Close(a.s.npcTalk().client)
	}
}

// ---- PointsProvider (RewardPoints / VotePoints) ----

// RewardPoints returns the player's reward points (NX credit item 5077000 count).
// Port of client/Character.java getRewardPoints.
// Not yet ported: the Java code counts item 5077000 in cash inventory.
func (a *chatPlayerAdapter) RewardPoints() int { return 0 }

// VotePoints returns the player's vote points (item 4031865 count).
// Port of client/Character.java getVotePoints.
// Not yet ported: the Java code counts item 4031865 in inventory.
func (a *chatPlayerAdapter) VotePoints() int { return 0 }

// ---- RatesProvider (Rates) ----

// Rates returns the world and character rate info.
// Port of client/command/commands/gm0/RatesCommand.java and ShowRatesCommand.java.
func (a *chatPlayerAdapter) Rates() chat.RateInfo {
	wr := a.s.ch.World().Rates()
	return chat.RateInfo{
		WorldExpRate:          wr.Exp,
		WorldMesoRate:         wr.Meso,
		WorldDropRate:         wr.Drop,
		WorldBossDropRate:     wr.BossDrop,
		WorldQuestRate:        wr.Quest,
		WorldTravelRate:       wr.Travel,
		RawExpRate:            wr.Exp,
		RawMesoRate:           wr.Meso,
		RawDropRate:           wr.Drop,
		EffectiveExpRate:      wr.Exp,
		EffectiveMesoRate:     wr.Meso,
		EffectiveDropRate:     wr.Drop,
		EffectiveBossDropRate: wr.BossDrop,
	}
}

// ---- DropLimitProvider (MapDropCount / MapItemLimit) ----

// MapDropCount returns how many drops are on the player's map.
// Port of server/maps/MapleMap.java getNumItems.
func (a *chatPlayerAdapter) MapDropCount() int {
	srv := a.s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f := srv.fields[a.p.field()]
	if f == nil {
		return 0
	}
	return len(f.drops)
}

// MapItemLimit returns the item limit for the current map.
func (a *chatPlayerAdapter) MapItemLimit() int {
	return chat.DefaultItemLimitOnMap
}

// ---- GameCommandStub (HandleGameCommand) ----

// HandleGameCommand runs gm0 commands that need live game state.
// Port of client/command/CommandsExecutor.java registerLv0Commands.
func (a *chatPlayerAdapter) HandleGameCommand(name string, ctx *chat.CommandContext, args []string) bool {
	switch name {
	case "gacha":
		a.cmdGacha(ctx, args)
	case "changel":
		a.cmdChangeLanguage(ctx, args)
	case "equiplv":
		a.cmdEquipLv(ctx, args)
	case "gm":
		a.cmdGm(ctx, args)
	case "reportbug":
		a.cmdReportBug(ctx, args)
	case "joinevent":
		a.joinEvent()
	case "leaveevent":
		a.leaveEvent()
	case "ranks":
		a.cmdRanks(ctx, args)
	case "enableauth":
		a.cmdEnableAuth(ctx, args)
	case "mylawn":
		a.cmdMapOwnerClaim(ctx, args)
	case "bosshp":
		a.cmdBossHp(ctx, args)
	case "mobhp":
		a.cmdMobHp(ctx, args)
	default:
		return false
	}
	return true
}

// ---- gm0 command implementations ----

// cmdGacha ports client/command/commands/gm0/GachaCommand.java.
func (a *chatPlayerAdapter) cmdGacha(_ *chat.CommandContext, _ []string) {
	game, ok := a.s.srv.data.(*NPCs)
	if !ok {
		a.s.tell(chat.NoticePinkText, "Gachapon is not available.")
		return
	}
	search := a.p.chat.lastCommandMessage
	names := []string{"Henesys", "Ellinia", "Perion", "Kerning City", "Sleepywood", "Mushroom Shrine", "Showa Spa Male", "Showa Spa Female", "New Leaf City", "Nautilus Harbor"}
	ids := []int32{9100100, 9100101, 9100102, 9100103, 9100104, 9100105, 9100106, 9100107, 9100108, 9100109}
	for i, name := range names {
		if strings.EqualFold(search, name) {
			a.s.npcTalk().AnnounceGachapon(ids[i], 0, 0)
			return
		}
	}
	// No match: open the NPC script for the search term
	talk := a.s.npcTalk()
	game.scripts.StartNPC(talk.client, chat.StewardNPCID, -1, "gachapon")
}

// cmdChangeLanguage ports client/command/commands/gm0/ChangeLanguageCommand.java.
func (a *chatPlayerAdapter) cmdChangeLanguage(_ *chat.CommandContext, _ []string) {
	// Java toggles USE_LANGUAGE_CMD and saves config. Not portable in Go.
	a.s.tell(chat.NoticePinkText, "Language change is not available.")
}

// cmdEquipLv ports client/command/commands/gm0/EquipLvCommand.java.
func (a *chatPlayerAdapter) cmdEquipLv(_ *chat.CommandContext, _ []string) {
	// Java calls c.getPlayer().showAllEquipFeatures() which sends equip level-up packets.
	// Not yet ported.
	a.s.tell(chat.NoticePinkText, "Equip level display is not available yet.")
}

// cmdGm ports client/command/commands/gm0/GmCommand.java.
func (a *chatPlayerAdapter) cmdGm(_ *chat.CommandContext, args []string) {
	if len(args) < 1 || len(args[0]) < 3 {
		a.s.tell(chat.NoticePinkText, "Your message was too short. Please provide as much detail as possible.")
		return
	}
	message := a.p.chat.lastCommandMessage
	name := chat.MakeMapleReadable(a.p.Char.Name)
	a.s.srv.broadcastGM(a.p.world, chat.YellowTip("[GM Message]:"+name+": "+message))
	a.s.srv.broadcastGM(a.p.world, chat.ServerNotice(chat.NoticeBlue, message))
	a.s.log.Info("GM message", "name", name, "message", message)
	a.s.tell(chat.NoticePinkText, "Your message '"+message+"' was sent to GMs.")
	a.s.tell(chat.NoticePinkText, "Please only use @gm in emergencies or to report somebody.")
}

// cmdReportBug ports client/command/commands/gm0/ReportBugCommand.java.
func (a *chatPlayerAdapter) cmdReportBug(_ *chat.CommandContext, args []string) {
	if len(args) < 1 {
		a.s.tell(chat.NoticePinkText, "Message too short and not sent. Please do @bug <bug>")
		return
	}
	message := a.p.chat.lastCommandMessage
	name := chat.MakeMapleReadable(a.p.Char.Name)
	a.s.srv.broadcastGM(a.p.world, chat.YellowTip("[Bug]:"+name+": "+message))
	a.s.srv.broadcastGM(a.p.world, chat.ServerNotice(chat.NoticeBlue, message))
	a.s.log.Info("bug report", "name", name, "message", message)
	a.s.tell(chat.NoticePinkText, "Your bug '"+message+"' was submitted successfully to our developers. Thank you!")
}

// cmdRanks ports client/command/commands/gm0/RanksCommand.java.
func (a *chatPlayerAdapter) cmdRanks(_ *chat.CommandContext, _ []string) {
	// Java sends GuildPackets.showPlayerRanks with world ranking from Server.
	// World ranking is not yet ported.
	a.s.tell(chat.NoticePinkText, "Player rankings are not available yet.")
}

// cmdEnableAuth ports client/command/commands/gm0/EnableAuthCommand.java.
func (a *chatPlayerAdapter) cmdEnableAuth(_ *chat.CommandContext, _ []string) {
	// Java calls LoginBypassCoordinator.unregisterLoginBypassEntry.
	// Login bypass is not yet ported.
	a.s.tell(chat.NoticePinkText, "PIC reset is not available yet.")
}

// cmdMapOwnerClaim ports client/command/commands/gm0/MapOwnerClaimCommand.java.
func (a *chatPlayerAdapter) cmdMapOwnerClaim(_ *chat.CommandContext, _ []string) {
	// Java implements map ownership with USE_MAP_OWNERSHIP_SYSTEM config.
	// Map ownership is not yet ported.
	a.s.tell(chat.NoticePinkText, "Map ownership is not available yet.")
}

// cmdBossHp ports client/command/commands/gm1/BossHpCommand.java.
func (a *chatPlayerAdapter) cmdBossHp(_ *chat.CommandContext, _ []string) {
	srv := a.s.srv
	srv.mu.Lock()
	f := srv.fields[a.p.field()]
	srv.mu.Unlock()
	if f == nil {
		return
	}
	game, _ := a.s.srv.data.(*NPCs)
	for _, m := range f.mobs {
		if m == nil || !m.info.Boss || m.hp <= 0 {
			continue
		}
		percent := m.hp * 100 / m.info.HP
		bar := "["
		for i := int32(0); i < 100; i++ {
			if i < percent {
				bar += "|"
			} else {
				bar += "."
			}
		}
		bar += "]"
		name := strconv.Itoa(int(m.id))
		if game != nil {
			name = game.mobName(m.id)
		}
		a.s.send(chat.YellowTip(name + " (" + strconv.Itoa(int(m.id)) + ") has " + strconv.Itoa(int(percent)) + "% HP left."))
		a.s.send(chat.YellowTip("HP: " + bar))
	}
}

// cmdMobHp ports client/command/commands/gm1/MobHpCommand.java.
func (a *chatPlayerAdapter) cmdMobHp(_ *chat.CommandContext, _ []string) {
	srv := a.s.srv
	srv.mu.Lock()
	f := srv.fields[a.p.field()]
	srv.mu.Unlock()
	if f == nil {
		return
	}
	game, _ := a.s.srv.data.(*NPCs)
	for _, m := range f.mobs {
		if m == nil || m.hp <= 0 {
			continue
		}
		name := strconv.Itoa(int(m.id))
		if game != nil {
			name = game.mobName(m.id)
		}
		a.s.send(chat.YellowTip(name + " (" + strconv.Itoa(int(m.id)) + ") has " + strconv.Itoa(int(m.hp)) + " / " + strconv.Itoa(int(m.info.HP)) + " HP."))
	}
}

// ======== gm1 command implementations ========

// cmdBuffMe ports client/command/commands/gm1/BuffMeCommand.java.
// Java applies skill 9101002 (GM Blessing) at max level.
// Skill/buff system is not fully ported (WP5).
func (a *chatPlayerAdapter) cmdBuffMe(_ *chat.CommandContext, _ []string) {
	a.s.tell(chat.NoticePinkText, "GM buff is not available yet (skill system not fully ported).")
}

// cmdGoto ports client/command/commands/gm1/GotoCommand.java.
// Java uses GameConstants.GOTO_TOWNS and GOTO_AREAS maps.
// Not yet ported: goto town data.
func (a *chatPlayerAdapter) cmdGoto(ctx *chat.CommandContext, args []string) {
	if len(args) < 1 {
		ctx.YellowMessage("Syntax: @goto <map name>")
		return
	}
	ctx.YellowMessage("Goto command is not available yet (town data not ported).")
}

// cmdWhatDropsFrom ports client/command/commands/gm1/WhatDropsFromCommand.java.
func (a *chatPlayerAdapter) cmdWhatDropsFrom(_ *chat.CommandContext, args []string) {
	if len(args) < 1 {
		a.s.send(chat.YellowTip("Syntax: @whatdropsfrom <mob name or id>"))
		return
	}
	// Java uses ItemInformationProvider.getWhatDropsFrom.
	// Not yet ported.
	a.s.tell(chat.NoticePinkText, "WhatDropsFrom is not available yet (drop data not fully ported).")
}

// cmdWhoDrops ports client/command/commands/gm1/WhoDropsCommand.java.
func (a *chatPlayerAdapter) cmdWhoDrops(_ *chat.CommandContext, args []string) {
	if len(args) < 1 {
		a.s.send(chat.YellowTip("Syntax: @whodrops <item id>"))
		return
	}
	// Java uses ItemInformationProvider.getWhoDrops.
	// Not yet ported.
	a.s.tell(chat.NoticePinkText, "WhoDrops is not available yet (drop data not fully ported).")
}

// ======== gm2 command implementations ========

// cmdHide ports client/command/commands/gm2/HideCommand.java.
func (a *chatPlayerAdapter) cmdHide(_ *chat.CommandContext, _ []string) {
	// Java applies Skill 9101004 (GM Hide) at max level.
	a.p.chat.hidden = true
	a.s.srv.publish(a.p)
	a.s.tell(chat.NoticePinkText, "You are now hidden.")
}

// cmdUnHide ports client/command/commands/gm2/UnHideCommand.java.
func (a *chatPlayerAdapter) cmdUnHide(_ *chat.CommandContext, _ []string) {
	a.p.chat.hidden = false
	a.s.srv.publish(a.p)
	a.s.tell(chat.NoticePinkText, "You are now visible.")
}

// cmdHeal ports client/command/commands/gm2/HealCommand.java.
func (a *chatPlayerAdapter) cmdHeal(_ *chat.CommandContext, _ []string) {
	maxHP, maxMP := a.p.maxPools()
	a.p.Char.HP = maxHP
	a.p.Char.MP = maxMP
	a.s.srv.publish(a.p)
	a.s.tell(chat.NoticePinkText, "You have been healed.")
}

// cmdWarp ports client/command/commands/gm2/WarpCommand.java.
func (a *chatPlayerAdapter) cmdWarp(_ *chat.CommandContext, args []string) {
	if len(args) < 1 {
		a.s.send(chat.YellowTip("Syntax: !warp <mapid>"))
		return
	}
	mapID, err := strconv.Atoi(args[0])
	if err != nil {
		a.s.send(chat.YellowTip("Map ID " + args[0] + " is invalid."))
		return
	}
	if a.p.Char.HP <= 0 {
		a.s.tell(chat.NoticePopup, "This command cannot be used when you're dead.")
		return
	}
	a.p.rememberOnWarp()
	if err := a.s.changeMap(int32(mapID), randomSpawnPoint); err != nil {
		a.s.send(chat.YellowTip("Map ID " + args[0] + " is invalid: " + err.Error()))
	}
}

// cmdWarpHere / cmdSummon ports client/command/commands/gm2/SummonCommand.java.
func (a *chatPlayerAdapter) cmdWarpHere(_ *chat.CommandContext, args []string) {
	if len(args) < 1 {
		a.s.send(chat.YellowTip("Syntax: !warphere <player name>"))
		return
	}
	name := args[0]
	srv := a.s.srv
	srv.mu.Lock()
	var target *member
	for _, m := range srv.players {
		if m.world == a.p.world && strings.EqualFold(m.name, name) {
			target = m
			break
		}
	}
	srv.mu.Unlock()
	if target == nil {
		a.s.send(chat.YellowTip("Player '" + name + "' is not online."))
		return
	}
	target.session.post(func(p *Player) {
		p.rememberOnWarp()
		if err := target.session.changeMap(a.p.Map.ID(), randomSpawnPoint); err != nil {
			a.s.send(chat.YellowTip("Could not warp player: " + err.Error()))
		}
	})
}

// cmdWarpTo / cmdReach ports client/command/commands/gm2/ReachCommand.java.
func (a *chatPlayerAdapter) cmdWarpTo(_ *chat.CommandContext, args []string) {
	if len(args) < 1 {
		a.s.send(chat.YellowTip("Syntax: !warpto <player name>"))
		return
	}
	name := args[0]
	srv := a.s.srv
	srv.mu.Lock()
	var target *member
	for _, m := range srv.players {
		if m.world == a.p.world && strings.EqualFold(m.name, name) {
			target = m
			break
		}
	}
	srv.mu.Unlock()
	if target == nil {
		a.s.send(chat.YellowTip("Player '" + name + "' is not online."))
		return
	}
	v := target.now.Load()
	a.p.rememberOnWarp()
	if err := a.s.changeMap(v.mapID, randomSpawnPoint); err != nil {
		a.s.send(chat.YellowTip("Could not warp to player: " + err.Error()))
	}
}

// cmdWhereami ports client/command/commands/gm2/WhereaMiCommand.java.
func (a *chatPlayerAdapter) cmdWhereami(_ *chat.CommandContext, _ []string) {
	m := mapData(a.p.Map)
	mapName := "Unknown"
	if m != nil {
		mapName = m.Name
	}
	a.s.send(chat.YellowTip(fmt.Sprintf("You are on map %d (%s). Position: (%d, %d), Foothold: %d",
		a.p.Map.ID(), mapName, a.p.Position.X, a.p.Position.Y, a.p.Foothold)))
}

// cmdRecharge ports client/command/commands/gm2/RechargeCommand.java.
// Java uses ItemInformationProvider to find USE items and recharge them.
// Not yet ported.
func (a *chatPlayerAdapter) cmdRecharge(_ *chat.CommandContext, _ []string) {
	a.s.tell(chat.NoticePinkText, "Recharge is not available yet (item data not fully ported).")
}

// cmdSp ports client/command/commands/gm2/SpCommand.java.
func (a *chatPlayerAdapter) cmdSp(_ *chat.CommandContext, args []string) {
	if len(args) < 1 {
		a.s.send(chat.YellowTip("Syntax: !sp <amount>"))
		return
	}
	amount, err := strconv.Atoi(args[0])
	if err != nil {
		return
	}
	book := a.p.Char.Job.SkillBook()
	a.p.Char.RemainingSP[book] = int32(amount)
	a.s.srv.publish(a.p)
	a.s.tell(chat.NoticePinkText, fmt.Sprintf("SP set to %d.", amount))
}

// cmdAp ports client/command/commands/gm2/ApCommand.java.
func (a *chatPlayerAdapter) cmdAp(_ *chat.CommandContext, args []string) {
	if len(args) < 1 {
		a.s.send(chat.YellowTip("Syntax: !ap <amount>"))
		return
	}
	amount, err := strconv.Atoi(args[0])
	if err != nil {
		return
	}
	a.p.Char.RemainingAP = int32(amount)
	a.s.srv.publish(a.p)
	a.s.tell(chat.NoticePinkText, fmt.Sprintf("AP set to %d.", amount))
}

// cmdMaxStat ports client/command/commands/gm2/MaxStatCommand.java.
// Java sets STR/DEX/INT/LUK to Short.MAX_VALUE (32767), level to 255, HP/MP to 30000.
func (a *chatPlayerAdapter) cmdMaxStat(_ *chat.CommandContext, _ []string) {
	p := a.p
	p.Char.Str = maxStat
	p.Char.Dex = maxStat
	p.Char.Int = maxStat
	p.Char.Luk = maxStat
	p.Char.RemainingAP = 0
	p.Char.MaxHP = 30000
	p.Char.MaxMP = 30000
	p.Char.HP = 30000
	p.Char.MP = 30000
	p.Char.Level = 255
	p.Char.Exp = 0
	p.Char.Fame = 13337
	a.s.srv.publish(a.p)
	a.s.tell(chat.NoticePinkText, "Stats maxed out.")
}

// cmdSetStat ports client/command/commands/gm2/SetStatCommand.java.
func (a *chatPlayerAdapter) cmdSetStat(_ *chat.CommandContext, args []string) {
	if len(args) < 2 {
		a.s.send(chat.YellowTip("Syntax: !setstat <str|dex|int|luk> <amount>"))
		return
	}
	amount, err := strconv.Atoi(args[1])
	if err != nil {
		return
	}
	n := int32(amount)
	p := a.p
	switch args[0] {
	case "str":
		p.Char.Str = n
	case "dex":
		p.Char.Dex = n
	case "int":
		p.Char.Int = n
	case "luk":
		p.Char.Luk = n
	default:
		a.s.send(chat.YellowTip("Syntax: !setstat <str|dex|int|luk> <amount>"))
		return
	}
	a.s.srv.publish(a.p)
	a.s.tell(chat.NoticePinkText, fmt.Sprintf("%s set to %d.", args[0], n))
}

// cmdJob ports client/command/commands/gm2/JobCommand.java.
func (a *chatPlayerAdapter) cmdJob(_ *chat.CommandContext, args []string) {
	if len(args) < 1 {
		a.s.send(chat.YellowTip("Syntax: !job <jobid>"))
		return
	}
	id, err := strconv.Atoi(args[0])
	if err != nil {
		return
	}
	a.s.npcTalk().ChangeJob(int32(id))
	a.s.tell(chat.NoticePinkText, fmt.Sprintf("Job changed to %d.", id))
}

// cmdLevel ports client/command/commands/gm2/LevelCommand.java.
func (a *chatPlayerAdapter) cmdLevel(_ *chat.CommandContext, args []string) {
	if len(args) < 1 {
		a.s.send(chat.YellowTip("Syntax: !level <level>"))
		return
	}
	level, err := strconv.Atoi(args[0])
	if err != nil {
		return
	}
	if level < 1 {
		level = 1
	}
	if level > 200 {
		level = 200
	}
	p := a.p
	p.Char.Level = int32(level)
	p.Char.Exp = 0
	p.clampPools()
	a.s.srv.publish(a.p)
	a.s.tell(chat.NoticePinkText, fmt.Sprintf("Level set to %d.", level))
}

// cmdClearDrops ports client/command/commands/gm2/ClearDropsCommand.java.
func (a *chatPlayerAdapter) cmdClearDrops(_ *chat.CommandContext, _ []string) {
	a.s.srv.mu.Lock()
	f := a.s.srv.fields[a.p.field()]
	a.s.srv.mu.Unlock()
	if f == nil {
		return
	}
	a.s.srv.mu.Lock()
	a.s.srv.clearDrops(f)
	a.s.srv.mu.Unlock()
	a.s.tell(chat.NoticePinkText, "All drops cleared from the map.")
}

// cmdKill ports client/command/commands/gm3/KillCommand.java.
func (a *chatPlayerAdapter) cmdKill(_ *chat.CommandContext, args []string) {
	if len(args) < 1 {
		a.s.send(chat.YellowTip("Syntax: !kill <player name>"))
		return
	}
	name := args[0]
	srv := a.s.srv
	srv.mu.Lock()
	var target *member
	for _, m := range srv.players {
		if m.world == a.p.world && strings.EqualFold(m.name, name) {
			target = m
			break
		}
	}
	srv.mu.Unlock()
	if target == nil {
		a.s.send(chat.YellowTip("Player '" + name + "' is not online."))
		return
	}
	target.session.post(func(p *Player) {
		p.Char.HP = 0
		target.session.send(chat.ServerNotice(chat.NoticePinkText, "You have been killed."))
	})
}

// cmdNotice ports client/command/commands/gm3/NoticeCommand.java.
func (a *chatPlayerAdapter) cmdNotice(_ *chat.CommandContext, args []string) {
	if len(args) < 1 {
		a.s.send(chat.YellowTip("Syntax: !notice <message>"))
		return
	}
	msg := a.p.chat.lastCommandMessage
	a.s.srv.toWorld(a.p.world, chat.ServerNotice(chat.NoticeBlue, msg))
	a.s.srv.toWorld(a.p.world, chat.ServerNotice(chat.NoticeLightBlue, msg))
}

// cmdNoticeType determines what kind of notice to send (0 for world message, 1 for popup).
// Java constants: 0 = notice, 1 = popup (modal).
func (a *chatPlayerAdapter) cmdServerMessage(_ *chat.CommandContext, args []string) {
	if len(args) < 2 {
		a.s.send(chat.YellowTip("Syntax: !servermessage <type> <message>"))
		return
	}
	typ, err := strconv.Atoi(args[0])
	if err != nil {
		return
	}
	msg := a.p.chat.lastCommandMessage
	var nt chat.NoticeType
	switch typ {
	case 0:
		nt = chat.NoticeBlue
	case 1:
		nt = chat.NoticePopup
	default:
		nt = chat.NoticeBlue
	}
	a.s.srv.toWorld(a.p.world, chat.ServerNotice(nt, msg))
}

// cmdSay ports client/command/commands/gm3/ChatCommand.java.
// Toggles white GM chat background.
func (a *chatPlayerAdapter) cmdToggleWhiteChat(_ *chat.CommandContext, _ []string) {
	a.p.chat.whiteChat = !a.p.chat.whiteChat
	status := "off"
	if a.p.chat.whiteChat {
		status = "on"
	}
	a.s.tell(chat.NoticePinkText, "White chat is now "+status+".")
}

// cmdPos ports client/command/commands/gm3/PosCommand.java.
func (a *chatPlayerAdapter) cmdPos(_ *chat.CommandContext, _ []string) {
	a.s.send(chat.YellowTip(fmt.Sprintf("Position: X=%d Y=%d Foothold=%d", a.p.Position.X, a.p.Position.Y, a.p.Foothold)))
}

// cmdMaxHpMp ports client/command/commands/gm3/MaxHpMpCommand.java.
func (a *chatPlayerAdapter) cmdMaxHpMp(_ *chat.CommandContext, args []string) {
	if len(args) < 2 {
		a.s.send(chat.YellowTip("Syntax: !maxhpmp <hp> <mp>"))
		return
	}
	hp, err1 := strconv.Atoi(args[0])
	mp, err2 := strconv.Atoi(args[1])
	if err1 != nil || err2 != nil {
		return
	}
	p := a.p
	p.Char.MaxHP = int32(hp)
	p.Char.MaxMP = int32(mp)
	p.Char.HP = int32(hp)
	p.Char.MP = int32(mp)
	a.s.srv.publish(a.p)
	a.s.tell(chat.NoticePinkText, fmt.Sprintf("Max HP/MP set to %d/%d.", hp, mp))
}

// cmdHpMp ports client/command/commands/gm3/HpMpCommand.java.
func (a *chatPlayerAdapter) cmdHpMp(_ *chat.CommandContext, args []string) {
	if len(args) < 2 {
		a.s.send(chat.YellowTip("Syntax: !hpmp <hp> <mp>"))
		return
	}
	hp, err1 := strconv.Atoi(args[0])
	mp, err2 := strconv.Atoi(args[1])
	if err1 != nil || err2 != nil {
		return
	}
	p := a.p
	p.Char.HP = int32(hp)
	p.Char.MP = int32(mp)
	a.s.srv.publish(a.p)
	a.s.tell(chat.NoticePinkText, fmt.Sprintf("HP/MP set to %d/%d.", hp, mp))
}

// cmdMuteMap ports client/command/commands/gm3/MuteMapCommand.java.
func (a *chatPlayerAdapter) cmdMuteMap(_ *chat.CommandContext, _ []string) {
	srv := a.s.srv
	mapID := a.p.Map.ID()
	srv.mu.Lock()
	_, muted := srv.mutedMaps[mapID]
	if muted {
		delete(srv.mutedMaps, mapID)
	} else {
		srv.mutedMaps[mapID] = true
	}
	srv.mu.Unlock()
	status := "muted"
	if muted {
		status = "unmuted"
	}
	a.s.tell(chat.NoticePinkText, "Map "+strconv.Itoa(int(mapID))+" is now "+status+".")
}

// cmdDc ports client/command/commands/gm2/DcCommand.java.
func (a *chatPlayerAdapter) cmdDc(_ *chat.CommandContext, args []string) {
	if len(args) < 1 {
		a.s.send(chat.YellowTip("Syntax: !dc <player name>"))
		return
	}
	name := args[0]
	srv := a.s.srv
	srv.mu.Lock()
	var target *member
	for _, m := range srv.players {
		if m.world == a.p.world && strings.EqualFold(m.name, name) {
			target = m
			break
		}
	}
	srv.mu.Unlock()
	if target == nil {
		a.s.send(chat.YellowTip("Player '" + name + "' is not online."))
		return
	}
	target.session.close()
}

// cmdNight ports client/command/commands/gm3/NightCommand.java.
// Sets the client's sky background to black. In Java this sends SET_BACK_EFFECT.
// Not yet ported: SET_BACK_EFFECT packet not implemented.
func (a *chatPlayerAdapter) cmdNight(_ *chat.CommandContext, _ []string) {
	a.s.tell(chat.NoticePinkText, "Night mode is not available yet (SET_BACK_EFFECT not ported).")
}

// cmdKillAll ports client/command/commands/gm3/KillAllCommand.java.
func (a *chatPlayerAdapter) cmdKillAll(_ *chat.CommandContext, _ []string) {
	srv := a.s.srv
	srv.mu.Lock()
	f := srv.fields[a.p.field()]
	if f != nil {
		for _, m := range f.mobs {
			m.hp = 0
		}
	}
	srv.mu.Unlock()
	a.s.tell(chat.NoticePinkText, "All monsters killed.")
}

// cmdKillMap ports client/command/commands/gm3/KillMapCommand.java.
func (a *chatPlayerAdapter) cmdKillMap(_ *chat.CommandContext, _ []string) {
	a.s.srv.mu.Lock()
	for _, m := range a.s.srv.players {
		if m.world == a.p.world && m.channel == a.p.channel && m.now.Load().mapID == a.p.Map.ID() {
			m.session.post(func(p *Player) {
				p.Char.HP = 0
			})
		}
	}
	a.s.srv.mu.Unlock()
	a.s.tell(chat.NoticePinkText, "All players on the map have been killed.")
}
