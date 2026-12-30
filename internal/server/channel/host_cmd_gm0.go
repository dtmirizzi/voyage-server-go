package channel

import (
	"context"
	"slices"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
)

// Port of client/command/commands/gm0. Those that need no server are in package chat;
// what they ask of a player is here.

var (
	_ chat.NPCOpener         = (*chatPlayerAdapter)(nil)
	_ chat.ScriptDisposer    = (*chatPlayerAdapter)(nil)
	_ chat.PointsProvider    = (*chatPlayerAdapter)(nil)
	_ chat.RatesProvider     = (*chatPlayerAdapter)(nil)
	_ chat.DropLimitProvider = (*chatPlayerAdapter)(nil)
)

// Port of constants/id/NpcId.java.
var gachaponMachines = []struct {
	name string
	npc  int32
}{
	{"Henesys", 9100100}, {"Ellinia", 9100101}, {"Perion", 9100102}, {"Kerning City", 9100103},
	{"Sleepywood", 9100104}, {"Mushroom Shrine", 9100105}, {"Showa Spa Male", 9100106},
	{"Showa Spa Female", 9100107}, {"New Leaf City", 9100109}, {"Nautilus Harbor", 9100117},
}

// OpenNPC is AbstractPlayerInteraction.openNpc.
func (a *chatPlayerAdapter) OpenNPC(npcID int32, script string) bool {
	game, ok := a.s.srv.data.(*NPCs)
	if !ok {
		return false
	}
	talk := a.s.npcTalk()
	return game.scripts.StartNPC(talk.client, npcID, -1, script)
}

// DisposeScripts ends the player's NPC and quest conversations.
func (a *chatPlayerAdapter) DisposeScripts() {
	if game, ok := a.s.srv.data.(*NPCs); ok {
		game.scripts.Close(a.s.npcTalk().client)
	}
}

// RewardPoints is client/Character.java getRewardPoints: -1 where there is no account.
func (a *chatPlayerAdapter) RewardPoints() int {
	store, ok := a.s.srv.store.(rewardStore)
	if !ok {
		return -1
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	points, err := store.RewardPoints(ctx, a.p.Char.AccountID)
	if err != nil {
		a.s.log.Error("could not read reward points", "account", a.p.Char.AccountID, "err", err)
		return -1
	}
	return int(points)
}

// VotePoints is client/Client.java getVotePoints.
func (a *chatPlayerAdapter) VotePoints() int {
	store, ok := a.s.srv.store.(voteStore)
	if !ok {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	points, err := store.VotePoints(ctx, a.p.Char.AccountID)
	if err != nil {
		a.s.log.Error("could not read vote points", "account", a.p.Char.AccountID, "err", err)
		return 0
	}
	return int(points)
}

// Rates are the world's, and the character's with its coupons and, with
// USE_ADD_RATES_BY_LEVEL, its level.
func (a *chatPlayerAdapter) Rates() chat.RateInfo {
	wr := a.s.ch.World().Rates()
	exp, drop := a.s.couponRates()
	e, d := int(exp), int(drop)
	levelExp, levelMeso, levelDrop := a.s.levelRates()
	le, lm, ld := int(levelExp), int(levelMeso), int(levelDrop)
	return chat.RateInfo{
		WorldExpRate: wr.Exp, WorldMesoRate: wr.Meso, WorldDropRate: wr.Drop, WorldBossDropRate: wr.BossDrop,
		WorldQuestRate: wr.Quest, WorldTravelRate: wr.Travel,
		RawExpRate: le, RawMesoRate: lm, RawDropRate: ld,
		CouponExpRate: e, CouponMesoRate: d, CouponDropRate: d,
		EffectiveExpRate: wr.Exp * e * le, EffectiveMesoRate: wr.Meso * d * lm,
		EffectiveDropRate: wr.Drop * d * ld, EffectiveBossDropRate: wr.BossDrop * d * ld,
	}
}

// MapDropCount is server/maps/MapleMap.java getDroppedItemCount.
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

// MapItemLimit is ITEM_LIMIT_ON_MAP.
func (a *chatPlayerAdapter) MapItemLimit() int { return a.s.srv.cfg.game().ItemLimitOnMap }

var gm0Commands = map[string]cmdFunc{
	"gacha":      (*cmdCall).gacha,
	"changel":    (*cmdCall).changeLanguage,
	"equiplv":    (*cmdCall).equipLevels,
	"gm":         (*cmdCall).messageGMs,
	"reportbug":  (*cmdCall).reportBug,
	"joinevent":  func(c *cmdCall) { c.a.joinEvent() },
	"leaveevent": func(c *cmdCall) { c.a.leaveEvent() },
	"ranks":      (*cmdCall).ranks,
	"enableauth": (*cmdCall).enableAuth,
	// USE_MAP_OWNERSHIP_SYSTEM is off in config.yaml, so this is all that
	// MapOwnerClaimCommand.java does.
	"mylawn": func(c *cmdCall) { c.message("Feature unavailable.") },
	"bosshp": (*cmdCall).bossHP,
	"mobhp":  (*cmdCall).mobHP,
}

// Port of GachaCommand.java.
func (c *cmdCall) gacha() {
	var names []string
	for _, m := range gachaponMachines {
		names = append(names, m.name)
		if !strings.EqualFold(c.last(), m.name) {
			continue
		}
		table := gachaponTables[gachaponNPCs[m.npc]]
		var text strings.Builder
		text.WriteString("The #b" + m.name + "#k Gachapon contains the following items.\r\n\r\n")
		for _, id := range slices.Concat(table.commonItems, table.uncommonItems) {
			text.WriteString("-" + c.itemName(id) + "\r\n")
		}
		text.WriteString("\r\nPlease keep in mind that there are items that are in all gachapons and are not listed here.")
		c.talk(npcMapleAdministrator, text.String())
		return
	}
	c.yellow("Please use @gacha <name> where name corresponds to one of the below:")
	for _, name := range names {
		c.yellow(name)
	}
}

// itemName is ItemInformationProvider.getName as Java prints it, "null" for none.
func (c *cmdCall) itemName(id int32) string {
	if book := c.srv.book(); book != nil {
		if name, ok := book.ItemName(id); ok {
			return name
		}
	}
	return "null"
}

// Port of ChangeLanguageCommand.java. The language picks between translations of the
// scripts and of server texts, and there is only the English one here.
func (c *cmdCall) changeLanguage() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !changel <0=ptb, 1=esp, 2=eng>")
	}
}

// Port of EquipLvCommand.java: Character.showAllEquipFeatures.
func (c *cmdCall) equipLevels() {
	book := c.srv.book()
	if book == nil {
		return
	}
	var text strings.Builder
	for _, it := range c.p.Char.Inventory(character.InventoryEquipped).Items() {
		name, ok := book.ItemName(it.ItemID)
		if !ok || it.Equip == nil {
			continue
		}
		text.WriteString(book.equipFeatures(name, it, int32(c.srv.cfg.game().UseEquipmentLvlup)))
	}
	if text.Len() > 0 {
		c.s.send(chat.Hint("#ePLAYER EQUIPMENTS:#n\r\n\r\n"+text.String(), 400, 0))
	}
}

// Port of GmCommand.java.
func (c *cmdCall) messageGMs() {
	tips := []string{
		"Please only use @gm in emergencies or to report somebody.",
		"To report a bug or make a suggestion, use the forum.",
		"Please do not use @gm to ask if a GM is online.",
		"Do not ask if you can receive help, just state your issue.",
		"Do not say 'I have a bug to report', just state it.",
	}
	if len(c.args) < 1 || len(c.args[0]) < 3 {
		c.message("Your message was too short. Please provide as much detail as possible.")
		return
	}
	c.toGMs("[GM Message]:")
	c.message("Your message '" + c.last() + "' was sent to GMs.")
	c.message(tips[c.s.random(int32(len(tips)))])
}

// Port of ReportBugCommand.java.
func (c *cmdCall) reportBug() {
	if len(c.args) < 1 {
		c.message("Message too short and not sent. Please do @bug <bug>")
		return
	}
	c.toGMs("[Bug]:")
	c.message("Your bug '" + c.last() + "' was submitted successfully to our developers. Thank you!")
}

func (c *cmdCall) toGMs(prefix string) {
	name := chat.MakeMapleReadable(c.p.Char.Name)
	func() {
		c.srv.mu.Lock()
		defer c.srv.mu.Unlock()
		c.srv.broadcastGM(c.p.world, chat.YellowTip(prefix+name+": "+c.last()))
		c.srv.broadcastGM(c.p.world, chat.ServerNotice(chat.NoticePopup, c.last()))
	}()
	c.s.log.Info(prefix, "name", name, "message", c.last())
}

// Port of RanksCommand.java. The ranking is the one that the server reads on its own.
func (c *cmdCall) ranks() { c.s.send(c.srv.playerRanks(c.p.world)) }

// Port of EnableAuthCommand.java. The bypass list is the login server's; where the two
// do not run together there is none here to take from.
func (c *cmdCall) enableAuth() {
	if b := c.srv.cmds.login.Load(); b != nil {
		(*b).Forget(c.s.hwid, c.p.Char.AccountID)
	}
}

// monsterHP is what is told of a monster on the map.
type monsterHP struct {
	id      int32
	hp, max int32
	boss    bool
}

// monsters returns the living ones on the player's map.
func (c *cmdCall) monsters() []monsterHP {
	c.srv.mu.Lock()
	defer c.srv.mu.Unlock()
	f := c.srv.fields[c.p.field()]
	if f == nil {
		return nil
	}
	var all []monsterHP
	for _, m := range f.mobs {
		if m != nil && m.hp > 0 {
			all = append(all, monsterHP{m.id, m.hp, m.info.HP, m.info.Boss})
		}
	}
	return all
}

// Port of BossHpCommand.java.
func (c *cmdCall) bossHP() {
	for _, m := range c.monsters() {
		if !m.boss || m.max <= 0 {
			continue
		}
		percent := int64(m.hp) * 100 / int64(m.max)
		filled := int(min(percent, 100))
		c.yellow(c.mobName(m.id) + " (" + decimal(m.id) + ") has " + decimal(int32(percent)) + "% HP left.")
		c.yellow("HP: [" + strings.Repeat("|", filled) + strings.Repeat(".", 100-filled) + "]")
	}
}

// Port of MobHpCommand.java.
func (c *cmdCall) mobHP() {
	for _, m := range c.monsters() {
		c.yellow(c.mobName(m.id) + " (" + decimal(m.id) + ") has " + decimal(m.hp) + " / " + decimal(m.max) + " HP.")
	}
}

// mobName is LifeFactory's name of a monster.
func (c *cmdCall) mobName(id int32) string {
	if game, ok := c.srv.data.(*NPCs); ok {
		return game.mobName(id)
	}
	return "MISSINGNO"
}
