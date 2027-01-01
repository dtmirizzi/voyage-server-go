package channel

import (
	"context"
	"encoding/hex"
	"maps"
	"math"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Port of client/command/commands/gm3.

var gm3Commands map[string]cmdFunc

// The table is filled here because !reloadevents and !pe lead back to it.
func init() {
	gm3Commands = map[string]cmdFunc{
		"debuff": (*cmdCall).debuff, "fly": (*cmdCall).fly, "spawn": (*cmdCall).spawn,
		"mutemap": (*cmdCall).muteMap, "checkdmg": (*cmdCall).checkDmg, "inmap": (*cmdCall).inMap,
		"reloadevents": (*cmdCall).reloadEvents, "reloaddrops": (*cmdCall).reloadDrops,
		"reloadportals": (*cmdCall).reloadPortals, "reloadmap": (*cmdCall).reloadMap,
		"reloadshops": (*cmdCall).reloadShops, "hpmp": (*cmdCall).hpMp, "maxhpmp": (*cmdCall).maxHpMp,
		"music": (*cmdCall).music, "monitor": (*cmdCall).monitor, "monitors": (*cmdCall).monitors,
		"ignore": (*cmdCall).ignore, "ignored": (*cmdCall).ignored, "pos": (*cmdCall).pos,
		"togglewhitechat": (*cmdCall).toggleWhiteChat, "fame": (*cmdCall).fame, "givenx": (*cmdCall).giveNX,
		"givevp": (*cmdCall).giveVP, "givems": (*cmdCall).giveMesos, "giverp": (*cmdCall).giveRP,
		"expeds": (*cmdCall).expeds, "kill": (*cmdCall).kill, "seed": (*cmdCall).seed,
		"maxenergy": (*cmdCall).maxEnergy, "killall": (*cmdCall).killAll, "notice": (*cmdCall).notice,
		"rip": (*cmdCall).rip, "openportal": (*cmdCall).openPortal, "closeportal": (*cmdCall).closePortal,
		"pe": (*cmdCall).pe, "startevent": (*cmdCall).startEvent, "endevent": (*cmdCall).endEvent,
		"startmapevent": (*cmdCall).startMapEvent, "stopmapevent": (*cmdCall).stopMapEvent,
		"togglecoupon": (*cmdCall).toggleCoupon,
		"online2":      (*cmdCall).online2, "ban": (*cmdCall).ban, "unban": (*cmdCall).unban,
		"healmap": (*cmdCall).healMap, "healperson": (*cmdCall).healPerson, "hurt": (*cmdCall).hurt,
		"killmap": (*cmdCall).killMap, "night": (*cmdCall).night, "npc": (*cmdCall).npc,
		"face": (*cmdCall).face, "hair": (*cmdCall).hair, "startquest": (*cmdCall).startQuest,
		"completequest": (*cmdCall).completeQuest, "resetquest": (*cmdCall).resetQuest,
		"timer": (*cmdCall).timer, "timermap": (*cmdCall).timerMap, "timerall": (*cmdCall).timerAll,
		"warpmap": (*cmdCall).warpMap, "warparea": (*cmdCall).warpArea,
	}
}

// Port of StartEventCommand.java. As there, the number of players counts only when
// something follows it.
func (c *cmdCall) startEvent() {
	players := int32(eventDefaultPlayers)
	if len(c.args) > 1 {
		n, ok := c.int(0)
		if !ok {
			return
		}
		players = n
	}
	c.srv.setGMEvent(c.p, &gmEvent{srv: c.srv, mapID: c.p.Map.ID(), limit: players})
	name := ""
	if m := mapData(c.p.Map); m != nil {
		name = m.Name
	}
	text := "[Event] An event has started on " + name + " and will allow " + decimal(players) + " players to join. Type @joinevent to participate."
	// Port of tools/PacketCreator.java earnTitleMessage.
	title := packet.NewOpcodeWriter(opcodes.Send_SCRIPT_PROGRESS_MESSAGE)
	title.WriteMapleString(text)
	c.srv.toWorld(c.p.world, title)
	c.srv.toWorld(c.p.world, chat.ServerNotice(chat.NoticeLightBlue, text))
}

// Port of EndEventCommand.java.
func (c *cmdCall) endEvent() {
	c.srv.setGMEvent(c.p, nil)
	c.message("You have ended the event. No more players may join.")
}

// ---- Players ----

// someone returns the player of the world that the first parameter names, or says that
// there is none. Without a parameter Java throws, and says nothing.
func (c *cmdCall) someone(ending string) *member {
	if len(c.args) < 1 {
		return nil
	}
	v := c.find(c.args[0])
	if v == nil {
		c.message("Player '" + c.args[0] + "' could not be found" + ending)
	}
	return v
}

// setPools is AbstractCharacterObject.updateHpMp with a value for each.
func (s *session) setPools(hp, mp int32) {
	c := s.player.Char
	s.applyDamageHPMP(hp-c.HP, mp-c.MP)
	s.player.publishPosition() // whether it lives
}

// Port of HealMapCommand.java.
func (c *cmdCall) healMap() {
	for _, m := range c.sameMap() {
		c.on(m, func(s *session, _ *Player) { s.healPools() })
	}
}

// Port of HealPersonCommand.java.
func (c *cmdCall) healPerson() {
	if v := c.someone("."); v != nil {
		c.on(v, func(s *session, _ *Player) { s.healPools() })
	}
}

// Port of HurtCommand.java.
func (c *cmdCall) hurt() {
	if v := c.someone("."); v != nil {
		c.on(v, func(s *session, p *Player) { s.setPools(1, p.Char.MP) })
	}
}

// Port of KillCommand.java.
func (c *cmdCall) kill() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !kill <playername>")
		return
	}
	v := c.someone(".")
	if v == nil {
		return
	}
	note := chat.ServerNotice(chat.NoticePinkText, c.p.Char.Name+" used !kill on "+v.name)
	c.on(v, func(s *session, _ *Player) { s.setPools(0, 0) })
	c.srv.mu.Lock()
	defer c.srv.mu.Unlock()
	c.srv.broadcastGM(c.p.world, note)
}

// Port of KillMapCommand.java.
func (c *cmdCall) killMap() {
	for _, m := range c.sameMap() {
		c.on(m, func(s *session, p *Player) { s.setPools(0, p.Char.MP) })
	}
}

// Port of HpMpCommand.java.
func (c *cmdCall) hpMp() {
	v, value := c.p.member, int32(1)
	switch len(c.args) {
	case 2:
		n, ok := c.int(1)
		if !ok {
			return
		}
		v, value = c.find(c.args[0]), n
	case 1:
		n, ok := c.int(0)
		if !ok {
			return
		}
		value = n
	default:
		c.yellow("Syntax: !hpmp [<playername>] <value>")
	}
	if v == nil {
		c.message("Player '" + c.args[0] + "' could not be found on this world.")
		return
	}
	c.on(v, func(s *session, _ *Player) { s.setPools(value, value) })
}

// Port of MaxHpMpCommand.java, and of client/Character.java updateMaxHpMaxMp, whose lows
// are 50 and 5.
func (c *cmdCall) maxHpMp() {
	v, value := c.p.member, int32(1)
	switch {
	case len(c.args) >= 2:
		n, ok := c.int(1)
		if !ok {
			return
		}
		v, value = c.find(c.args[0]), n
	case len(c.args) == 1:
		n, ok := c.int(0)
		if !ok {
			return
		}
		value = n
	default:
		c.yellow("Syntax: !maxhpmp [<playername>] <value>")
	}
	if v == nil {
		c.message("Player '" + c.args[0] + "' could not be found on this world.")
		return
	}
	c.on(v, func(s *session, p *Player) {
		ch := p.Char
		localHP, localMP := p.maxPools()
		extraHP, extraMP := localHP-ch.MaxHP, localMP-ch.MaxMP // what is not the character's own
		n := max(1+max(extraHP, extraMP), value)
		ch.MaxHP = min(max(n-extraHP, 50), maxPool)
		ch.MaxMP = min(max(n-extraMP, 5), maxPool)
		p.clampPools()
		p.unsaved = true
		p.publishPosition()
		s.send(statChanged(p, false,
			statValue{character.StatMaxHP, ch.MaxHP}, statValue{character.StatHP, ch.HP},
			statValue{character.StatMaxMP, ch.MaxMP}, statValue{character.StatMP, ch.MP}))
	})
}

// Port of FameCommand.java.
func (c *cmdCall) fame() {
	if len(c.args) < 2 {
		c.yellow("Syntax: !fame <playername> <gainfame>")
		return
	}
	v := c.someone(".")
	if v == nil {
		return
	}
	n, ok := c.int(1)
	if !ok {
		return
	}
	c.on(v, func(s *session, p *Player) {
		p.Char.Fame, p.unsaved = n, true
		s.send(statChanged(p, false, statValue{character.StatFame, n}))
		c.message("FAME given.")
	})
}

// Port of GiveMesosCommand.java.
func (c *cmdCall) giveMesos() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !givems [<playername>] <gainmeso>")
		return
	}
	to, value := c.p.Char.Name, c.args[0]
	if len(c.args) == 2 {
		to, value = c.args[0], c.args[1]
	}
	mesos, err := strconv.ParseInt(value, 10, 64)
	switch {
	case err == nil:
		mesos = min(max(mesos, math.MinInt32), math.MaxInt32)
	case value == "max":
		mesos = math.MaxInt32
	case value == "min":
		mesos = math.MinInt32
	default:
		mesos = 0
	}
	v := c.find(to)
	if v == nil {
		c.message("Player '" + to + "' could not be found.")
		return
	}
	c.on(v, func(s *session, _ *Player) {
		s.npcTalk().GainMeso(int32(mesos))
		c.message("MESO given.")
	})
}

// Port of GiveNxCommand.java. The kinds of cash are those of server/CashShop.java.
func (c *cmdCall) giveNX() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !givenx [nx, mp, np] [<playername>] <gainnx>")
		return
	}
	to, name, kind, at := c.p.Char.Name, "nx", int32(cashNXCredit), 0
	switch {
	case len(c.args) > 1 && len(c.args[0]) == 2:
		switch c.args[0] {
		case "mp":
			kind = cashMaplePoint
		case "np":
			kind = cashNXPrepaid
		}
		name, at = c.args[0], 1
		if len(c.args) > 2 {
			to, at = c.args[1], 2
		}
	case len(c.args) > 1:
		to, at = c.args[0], 1
	}
	amount, ok := c.int(at)
	if !ok {
		return
	}
	v := c.find(to)
	if v == nil {
		c.message("Player '" + to + "' could not be found.")
		return
	}
	c.on(v, func(s *session, _ *Player) {
		s.npcTalk().GainCash(kind, amount)
		c.message(strings.ToUpper(name) + " given.")
	})
}

// points runs do for the player that !giverp and !givevp name, with the number they give.
func (c *cmdCall) givePoints(syntax string, do func(s *session, p *Player, n int32)) {
	if len(c.args) < 2 {
		c.yellow(syntax)
		return
	}
	v := c.someone(".")
	if v == nil {
		return
	}
	if n, ok := c.int(1); ok {
		c.on(v, func(s *session, p *Player) { do(s, p, n) })
	}
}

// Port of GiveRpCommand.java.
func (c *cmdCall) giveRP() {
	name := c.arg(0)
	c.givePoints("Syntax: !giverp <playername> <gainrewardpoint>", func(s *session, p *Player, n int32) {
		store, ok := s.srv.store.(rewardStore)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		have, err := store.RewardPoints(ctx, p.Char.AccountID)
		if err == nil {
			err = store.SetRewardPoints(ctx, p.Char.AccountID, have+n)
		}
		if err != nil {
			s.log.Error("could not give reward points", "account", p.Char.AccountID, "err", err)
			return
		}
		c.message("RP given. Player " + name + " now has " + decimal(have+n) + " reward points.")
	})
}

// Port of GiveVpCommand.java.
func (c *cmdCall) giveVP() {
	c.givePoints("Syntax: !givevp <playername> <gainvotepoint>", func(s *session, p *Player, n int32) {
		store, ok := s.srv.store.(voteStore)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		have, err := store.VotePoints(ctx, p.Char.AccountID)
		if err == nil {
			err = store.SetVotePoints(ctx, p.Char.AccountID, have+n)
		}
		if err != nil {
			s.log.Error("could not give vote points", "account", p.Char.AccountID, "err", err)
			return
		}
		c.message("VP given.")
	})
}

// look is !hair and !face: they differ in which ids are theirs, and !face goes on to the
// player after it has said that there is no such face.
func (c *cmdCall) look(what string, is func(int32) bool, set func(*npcTalk, int32), stops bool) {
	if len(c.args) < 1 {
		c.yellow("Syntax: !" + strings.ToLower(what) + " [<playername>] <" + strings.ToLower(what) + "id>")
		return
	}
	at := 0
	if len(c.args) > 1 {
		at = 1
	}
	id, ok := c.int(at)
	if !ok {
		return
	}
	if c.srv.book() == nil {
		return
	}
	if _, named := c.srv.book().ItemName(id); !is(id) || !named {
		c.yellow(what + " id '" + c.args[at] + "' does not exist.")
		if stops || at == 0 {
			return
		}
	}
	v := c.p.member
	if at == 1 {
		if v = c.findHere(c.args[0]); v == nil {
			c.yellow("Player '" + c.args[0] + "' has not been found on this channel.")
			return
		}
	}
	c.on(v, func(s *session, _ *Player) { set(s.npcTalk(), id) })
}

// Port of HairCommand.java, and of constants/inventory/ItemConstants.java isHair.
func (c *cmdCall) hair() {
	c.look("Hair", func(id int32) bool { return id >= 30000 && id < 40000 }, (*npcTalk).SetHair, true)
}

// Port of FaceCommand.java, and of constants/inventory/ItemConstants.java isFace.
func (c *cmdCall) face() {
	c.look("Face", func(id int32) bool { return id >= 20000 && id < 30000 }, (*npcTalk).SetFace, false)
}

// Port of CheckDmgCommand.java, and of the totals of client/Character.java
// reapplyLocalStats. Of the buffs only those of weapon attack are in the damage.
func (c *cmdCall) checkDmg() {
	v := c.someone(" on this world.")
	if v == nil {
		return
	}
	job := c.p.Char.Job.Type()
	c.on(v, func(s *session, p *Player) {
		ch := p.Char
		str, dex, luk, watk := s.fightingStats()
		intel, magic := ch.Int, ch.Int
		for _, it := range ch.Inventory(character.InventoryEquipped).Items() {
			if e := it.Equip; e != nil {
				intel += int32(e.Int)
				magic += int32(e.MAtk) + int32(e.Int)
			}
		}
		magic = min(magic, 2000)
		watkBuff, _ := p.buffValue(buffWAtk)
		matkBuff, _ := p.buffValue(buffMAtk)
		blessing, _ := ch.Skills.Get(10000000*job + 12)
		magic += matkBuff + 2*int32(blessing.Level)
		c.message("Cur Str: " + decimal(str) + " Cur Dex: " + decimal(dex) + " Cur Int: " + decimal(intel) + " Cur Luk: " + decimal(luk))
		c.message("Cur WATK: " + decimal(watk) + " Cur MATK: " + decimal(magic))
		c.message("Cur WATK Buff: " + decimal(watkBuff) + " Cur MATK Buff: " + decimal(matkBuff) +
			" Cur Blessing Level: " + decimal(int32(blessing.Level)))
		c.message(ch.Name + "'s maximum base damage (before skills) is " +
			strconv.FormatInt(maxBaseDamage(ch, str, dex, luk, watk), 10))
	})
}

// The diseases of !debuff, and the level of the monster skill that gives each.
var debuffs = map[string]struct {
	kind  disease
	level int32
}{
	"SLOW": {diseaseSlow, 7}, "SEDUCE": {diseaseSeduce, 7}, "ZOMBIFY": {diseaseZombify, 1},
	"CONFUSE": {diseaseConfuse, 2}, "STUN": {diseaseStun, 7}, "POISON": {diseasePoison, 5},
	"SEAL": {diseaseSeal, 1}, "DARKNESS": {diseaseDarkness, 1}, "WEAKEN": {diseaseWeaken, 1},
	"CURSE": {diseaseCurse, 1},
}

// Port of DebuffCommand.java.
func (c *cmdCall) debuff() {
	const syntax = "Syntax: !debuff SLOW|SEDUCE|ZOMBIFY|CONFUSE|STUN|POISON|SEAL|DARKNESS|WEAKEN|CURSE"
	d, ok := debuffs[strings.ToUpper(c.arg(0))]
	var skill *MobSkill
	if game := c.s.npcTalk().game(); ok && game != nil {
		skill, ok = game.mobSkillLevel(diseases[d.kind].skill, d.level)
	}
	if !ok || skill == nil {
		c.yellow(syntax)
		return
	}
	for _, m := range c.sameMap() {
		if m != c.p.member {
			c.on(m, func(s *session, _ *Player) { s.giveDebuff(d.kind, skill) })
		}
	}
}

// ---- Watching ----

// toggleName puts a player on a list of names by id, or takes it off.
func (c *cmdCall) toggleName(list *map[int32]string, v *member) bool {
	c.srv.cmds.mu.Lock()
	defer c.srv.cmds.mu.Unlock()
	if _, on := (*list)[v.id]; on {
		delete(*list, v.id)
		return false
	}
	if *list == nil {
		*list = map[int32]string{}
	}
	(*list)[v.id] = v.name
	return true
}

func (c *cmdCall) listNames(list *map[int32]string, ending string) {
	c.srv.cmds.mu.Lock()
	defer c.srv.cmds.mu.Unlock()
	for _, id := range slices.Sorted(maps.Keys(*list)) {
		c.yellow((*list)[id] + ending)
	}
}

// Port of IgnoreCommand.java.
func (c *cmdCall) ignore() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !ignore <ign>")
		return
	}
	v := c.someone(" on this world.")
	if v == nil {
		return
	}
	state, started := "no longer being ignored.", " has stopped ignoring "
	if c.toggleName(&c.srv.cmds.ignored, v) {
		state, started = "now being ignored.", " has started ignoring "
	}
	c.yellow(v.name + " is " + state)
	c.noteGMs(c.p.Char.Name + started + v.name + ".")
}

// Port of MonitorCommand.java, which names the player by its id.
func (c *cmdCall) monitor() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !monitor <ign>")
		return
	}
	v := c.someone(" on this world.")
	if v == nil {
		return
	}
	state, started := "no longer being monitored.", " has stopped monitoring "
	if c.toggleName(&c.srv.cmds.monitored, v) {
		state, started = "now being monitored.", " has started monitoring "
	}
	c.yellow(decimal(v.id) + " is " + state)
	c.noteGMs(c.p.Char.Name + started + decimal(v.id) + ".")
}

// noteGMs is a pink notice for the game masters of the world.
func (c *cmdCall) noteGMs(text string) {
	c.srv.mu.Lock()
	defer c.srv.mu.Unlock()
	c.srv.broadcastGM(c.p.world, chat.ServerNotice(chat.NoticePinkText, text))
}

// Port of IgnoredCommand.java.
func (c *cmdCall) ignored() { c.listNames(&c.srv.cmds.ignored, " is being ignored.") }

// Port of MonitorsCommand.java.
func (c *cmdCall) monitors() { c.listNames(&c.srv.cmds.monitored, " is being monitored.") }

// Port of ChatCommand.java.
func (c *cmdCall) toggleWhiteChat() {
	c.p.chat.whiteChat = !c.p.chat.whiteChat
	kind := "normal"
	if c.p.chat.whiteChat {
		kind = " white"
	}
	c.message("Your chat is now " + kind + ".")
}

// Port of FlyCommand.java.
func (c *cmdCall) fly() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !fly <on/off>")
		return
	}
	l := c.srv.cmds.login.Load()
	if l == nil { // no login server runs beside this one, so nobody can be told
		c.s.log.Warn("!fly needs the login server")
		return
	}
	account, on := c.p.Char.AccountID, c.args[0] == "on"
	text := "Disabled Fly feature. You can now attack."
	if on {
		text = "Enabled Fly feature (F1). With fly active, you cannot attack."
	}
	if (*l).CanFly(account) != on {
		text += " Re-login to take effect."
	}
	(*l).SetFly(account, on)
	c.drop(chat.NoticeLightBlue, text)
}

// ---- The map ----

// Port of InMapCommand.java.
func (c *cmdCall) inMap() {
	var names strings.Builder
	for _, m := range c.sameMap() {
		names.WriteString(m.name + " ")
	}
	c.message(names.String())
}

// Port of MuteMapCommand.java.
func (c *cmdCall) muteMap() {
	c.srv.mu.Lock()
	muted := c.srv.mutedMaps[c.p.Map.ID()]
	c.srv.mu.Unlock()
	c.srv.setMapMuted(c.p.Map.ID(), !muted)
	if muted {
		c.message("The map you are in has been un-muted.")
	} else {
		c.message("The map you are in has been muted.")
	}
}

// Port of PosCommand.java, whose numbers are floats.
func (c *cmdCall) pos() {
	m := mapData(c.p.Map)
	if m == nil {
		return
	}
	at := c.p.Position
	below := m.FindFootholdBelow(data.Point{X: int(at.X), Y: int(at.Y)})
	if below == nil {
		return
	}
	float := func(n int) string { return strconv.Itoa(n) + ".0" }
	c.drop(chat.NoticeLightBlue, "Position: ("+float(int(at.X))+", "+float(int(at.Y))+")")
	c.drop(chat.NoticeLightBlue, "Foothold ID: "+float(below.ID))
}

// Port of SpawnCommand.java.
func (c *cmdCall) spawn() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !spawn <mobid> [<mobqty>]")
		return
	}
	id, ok := c.int(0)
	n := int32(1)
	if ok && len(c.args) == 2 {
		n, ok = c.int(1)
	}
	if !ok || n <= 0 {
		return
	}
	if err := c.s.summonMobs(id, int(n)); err != nil {
		c.s.log.Debug("no monster to spawn", "err", err)
	}
}

// Port of KillAllCommand.java: all but the friendly ones and Horntail's parts.
func (c *cmdCall) killAll() {
	var rewards []reward
	killed := 0
	func() {
		c.srv.mu.Lock()
		defer c.srv.mu.Unlock()
		f := c.srv.fields[c.p.field()]
		if f == nil {
			return
		}
		for _, m := range slices.Clone(f.mobs) {
			if m.info.Friendly || m.id >= mobDeadHorntailMin && m.id <= mobHorntail || !slices.Contains(f.mobs, m) {
				continue
			}
			rewards = append(rewards, c.srv.killMobBy(f, m, c.p, 1, 0)...)
			killed++
		}
	}()
	for _, r := range rewards {
		r.give()
	}
	c.message("Killed " + strconv.Itoa(killed) + " monsters.")
}

// Port of constants/id/MobId.java DEAD_HORNTAIL_MIN and HORNTAIL.
const (
	mobDeadHorntailMin = 8810010
	mobHorntail        = 8810018
)

// Port of NpcCommand.java.
func (c *cmdCall) npc() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !npc <npcid>")
		return
	}
	id, ok := c.int(0)
	if !ok {
		return
	}
	c.srv.mu.Lock()
	f := c.srv.fields[c.p.field()]
	c.srv.mu.Unlock()
	if f != nil {
		c.srv.spawnMapNPC(f, id, c.p.Position.X, c.p.Position.Y)
	}
}

func (c *cmdCall) setPortal(syntax string, open bool) {
	if len(c.args) < 1 {
		c.yellow(syntax)
		return
	}
	if m := c.s.liveMap(c.p.field()); m != nil {
		if portal := m.Portal(c.args[0]); portal != nil {
			portal.SetState(open)
		}
	}
}

// Port of OpenPortalCommand.java.
func (c *cmdCall) openPortal() { c.setPortal("Syntax: !openportal <portalid>", true) }

// Port of ClosePortalCommand.java.
func (c *cmdCall) closePortal() { c.setPortal("Syntax: !closeportal <portalid>", false) }

// Port of NightCommand.java.
func (c *cmdCall) night() {
	c.srv.broadcastNightEffect(c.p)
	c.yellow("Done.")
}

// Port of SeedCommand.java: the seeds of the Henesys party quest, one each tenth of a second.
func (c *cmdCall) seed() {
	const henesysPQ = 910010000
	if c.p.Map.ID() != henesysPQ {
		c.yellow("This command can only be used in HPQ.")
		return
	}
	places := []script.Point{{X: 7, Y: -207}, {X: 179, Y: -447}, {X: -3, Y: -687}, {X: -357, Y: -687}, {X: -538, Y: -447}, {X: -359, Y: -207}}
	seeds := []int32{4001097, 4001096, 4001095, 4001100, 4001099, 4001098}
	key, from := c.p.field(), script.Point{X: c.p.Position.X, Y: c.p.Position.Y}
	s, owner := c.s, c.s.npcTalk().client
	for i, place := range places {
		drop := func(*Player) {
			if m := s.liveMap(key); m != nil {
				m.SpawnItemDrop(from, owner, script.ItemStack{ID: seeds[i], Quantity: 1}, place, false, true)
			}
		}
		if i == 0 {
			drop(c.p)
			continue
		}
		c.srv.after(time.Duration(i)*100*time.Millisecond, func() { s.later(drop) })
	}
}

// Port of ReloadMapCommand.java: the map is made anew and everybody on it goes there.
func (c *cmdCall) reloadMap() {
	key, m := c.p.field(), c.p.Map
	all := c.sameMap()
	func() {
		c.srv.mu.Lock()
		defer c.srv.mu.Unlock()
		delete(c.srv.fields, key)
		k := &c.srv.npcKeepers
		k.mu.Lock()
		defer k.mu.Unlock()
		delete(k.gone, key)
	}()
	c.srv.loadField(key, m)
	caller := c.p.member
	for _, o := range all {
		c.on(o, func(s *session, p *Player) {
			p.rememberOnWarp()
			if err := s.changeMap(key.mapID, randomSpawnPoint); err != nil {
				s.log.Warn("could not reload the map", "map", key.mapID, "err", err)
				return
			}
			if p.member != caller {
				s.tell(chat.NoticePopup, "You have been relocated due to map reloading. Sorry for the inconvenience.")
			}
		})
	}
}

// warpThose moves those on the map that the filter takes, each to a random spawn point.
func (c *cmdCall) warpThose(syntax string, take func(*Player) bool) {
	id, ok := c.mapArg(syntax)
	if !ok {
		return
	}
	for _, m := range c.sameMap() {
		c.on(m, func(s *session, p *Player) {
			if !take(p) {
				return
			}
			p.rememberOnWarp()
			if err := s.changeMap(id, randomSpawnPoint); err != nil {
				s.log.Warn("could not be warped", "map", id, "err", err)
			}
		})
	}
}

// Port of gm2/WarpMapCommand.java, a level 3 command.
func (c *cmdCall) warpMap() {
	c.warpThose("Syntax: !warpmap <mapid>", func(*Player) bool { return true })
}

// Port of gm2/WarpAreaCommand.java, a level 3 command.
func (c *cmdCall) warpArea() {
	from := c.p.Position
	c.warpThose("Syntax: !warparea <mapid>", func(p *Player) bool {
		dx, dy := int64(p.Position.X-from.X), int64(p.Position.Y-from.Y)
		return dx*dx+dy*dy <= 50000
	})
}

// ---- Quests ----

// quest runs !startquest, !completequest or !resetquest on the player's quest.
func (c *cmdCall) quest(syntax string, do func(t *npcTalk, id int32)) {
	if len(c.args) < 1 {
		c.yellow(syntax)
		return
	}
	if id, ok := c.int(0); ok && c.s.npcTalk().game() != nil {
		do(c.s.npcTalk(), id)
	}
}

// npcFor is Quest.getNpcRequirement, or MapleAdministrator where there is none.
func npcFor(t *npcTalk, id int16, part int) int32 {
	if npc := t.game().book.def(id).npcs[part]; npc != 0 {
		return npc
	}
	return npcMapleAdministrator
}

// Port of QuestStartCommand.java.
func (c *cmdCall) startQuest() {
	c.quest("Syntax: !startquest <questid>", func(t *npcTalk, id int32) {
		if t.QuestStatus(id) != 0 {
			c.message("QUESTID " + decimal(id) + " already started/completed.")
			return
		}
		t.changing()
		t.forceStart(int16(id), npcFor(t, int16(id), 0))
		c.message("QUEST " + decimal(id) + " started.")
	})
}

// Port of QuestCompleteCommand.java.
func (c *cmdCall) completeQuest() {
	c.quest("Syntax: !completequest <questid>", func(t *npcTalk, id int32) {
		if t.QuestStatus(id) != questStarted {
			c.message("QUESTID " + decimal(id) + " not started or already completed.")
			return
		}
		t.changing()
		t.forceComplete(int16(id), npcFor(t, int16(id), 1))
		c.message("QUEST " + decimal(id) + " completed.")
	})
}

// Port of QuestResetCommand.java, and of server/quest/Quest.java reset.
func (c *cmdCall) resetQuest() {
	c.quest("Syntax: !resetquest <questid>", func(t *npcTalk, id int32) {
		if t.QuestStatus(id) == 0 {
			return
		}
		t.changing()
		t.updateQuest(t.newQuest(int16(id), 0, 0))
		c.message("QUEST " + decimal(id) + " reseted.")
	})
}

// ---- Events ----

// Port of StartMapEventCommand.java and server/maps/MapleMap.java startEvent.
func (c *cmdCall) startMapEvent() {
	const coconutHarvest, snowballMap = 109080000, 109060000
	key, hub := c.p.field(), misc2Of(c.srv)
	hub.mu.Lock()
	coconuts := hub.coconuts[key] != nil
	hub.mu.Unlock()
	switch {
	case key.mapID == coconutHarvest && !coconuts:
		c.srv.startCoconut(key)
	case key.mapID == eventFitness:
		c.s.startFitness()
	case key.mapID >= eventOlaOla1 && key.mapID <= eventOlaOla4 && key.mapID%100 == 1:
		c.s.startOla()
	case key.mapID == eventOxQuiz:
		c.srv.startOxQuiz(key)
	case key.mapID == snowballMap:
		c.srv.startSnowball(key, c.p.misc2.team)
	}
}

// Port of StopMapEventCommand.java: the portal of a starting map closes again for who
// enters.
func (c *cmdCall) stopMapEvent() { c.srv.setEventStarted(c.p.field(), false) }

// ---- The world ----

// Port of NoticeCommand.java.
func (c *cmdCall) notice() {
	c.srv.toWorld(c.p.world, chat.ServerNotice(chat.NoticeLightBlue, "[Notice] "+c.last()))
}

// Port of RipCommand.java, which leaves out the first word.
func (c *cmdCall) rip() {
	c.srv.toWorld(c.p.world, chat.ServerNotice(chat.NoticeLightBlue, "[RIP]: "+c.join(1)))
}

// clocks shows or removes the clock of those, as !timer, !timermap and !timerall do.
func (c *cmdCall) clocks(syntax, value string, to []*member) {
	w := stopClock()
	if !strings.EqualFold(value, "remove") {
		n, err := strconv.ParseInt(value, 10, 32)
		if err != nil {
			c.yellow(syntax)
			return
		}
		w = clockShown(int32(n))
	}
	for _, m := range to {
		m.send(w)
	}
}

// Port of TimerCommand.java.
func (c *cmdCall) timer() {
	const syntax = "Syntax: !timer <playername> <seconds>|remove"
	if len(c.args) < 2 {
		c.yellow(syntax)
		return
	}
	if v := c.someone("."); v != nil {
		c.clocks(syntax, c.args[1], []*member{v})
	}
}

// Port of TimerMapCommand.java.
func (c *cmdCall) timerMap() {
	const syntax = "Syntax: !timermap <seconds>|remove"
	if len(c.args) < 1 {
		c.yellow(syntax)
		return
	}
	c.clocks(syntax, c.args[0], c.sameMap())
}

// Port of TimerAllCommand.java.
func (c *cmdCall) timerAll() {
	const syntax = "Syntax: !timerall <seconds>|remove"
	if len(c.args) < 1 {
		c.yellow(syntax)
		return
	}
	c.clocks(syntax, c.args[0], c.everyone(0))
}

// Port of MaxEnergyCommand.java.
func (c *cmdCall) maxEnergy() {
	c.s.npcTalk().SetDojoEnergy(10000)
	c.s.send(dojoEnergyPacket(10000))
}

// Port of MusicCommand.java.
func (c *cmdCall) music() {
	const billy = 1052015 // NpcId.BILLY
	list := "Song:\r\n"
	for _, song := range gameSongs {
		list += "  " + song + "\r\n"
	}
	if len(c.args) < 1 {
		c.talk(billy, "Syntax: #r!music <song>#k\r\n\r\n"+list)
		return
	}
	for _, song := range gameSongs {
		if strings.EqualFold(song, c.last()) {
			// Port of tools/PacketCreator.java musicChange, which is environmentChange(song, 6).
			w := packet.NewOpcodeWriter(opcodes.Send_FIELD_EFFECT)
			w.WriteByteInt(6)
			w.WriteMapleString(song)
			c.s.send(w)
			c.s.toMap(w)
			c.yellow("Now playing song " + song + ".")
			return
		}
	}
	c.talk(billy, "Song not found, please enter a song below.\r\n\r\n"+list)
}

// openChannels returns the channels of the world that are open, in order.
func (c *cmdCall) openChannels() []int {
	c.srv.mu.Lock()
	defer c.srv.mu.Unlock()
	var channels []int
	for key, open := range c.srv.open {
		if open && key.world == c.p.world {
			channels = append(channels, key.channel)
		}
	}
	slices.Sort(channels)
	return channels
}

// Port of OnlineTwoCommand.java.
func (c *cmdCall) online2() {
	total := 0
	for _, channel := range c.openChannels() {
		players := c.everyone(channel)
		total += len(players)
		if len(players) >= 50 {
			continue
		}
		line := "(Channel " + strconv.Itoa(channel) + " Online: " + strconv.Itoa(len(players)) + ") : "
		for _, m := range players {
			line += chat.MakeMapleReadable(m.name) + ", "
		}
		c.drop(chat.NoticeLightBlue, line[:len(line)-2])
	}
	// Port of client/Client.java announceHint.
	c.s.send(chat.Hint("Players online: #e#r"+strconv.Itoa(total)+"#k#n.", 300, 10))
	c.s.send(chat.EnableActions())
}

// Port of ExpedsCommand.java.
func (c *cmdCall) expeds() {
	for _, channel := range c.openChannels() {
		key := channelKey{c.p.world, channel}
		var lines []string
		func() {
			c.srv.expeditions.mu.Lock()
			defer c.srv.expeditions.mu.Unlock()
			var there []*expedition
			for k, e := range c.srv.expeditions.all {
				if k.channel == key {
					there = append(there, e)
				}
			}
			slices.SortFunc(there, func(a, b *expedition) int { return strings.Compare(a.key.kind, b.key.kind) })
			for i, e := range there {
				status := "UNDERWAY"
				if e.registering {
					status = "REGISTERING"
				}
				lines = append(lines, "> Expedition "+strconv.Itoa(i+1), ">> Type: "+e.key.kind, ">> Status: "+status,
					">> Size: "+strconv.Itoa(len(e.members)), ">> Leader: "+e.leaderName)
				for n, m := range e.members[min(1, len(e.members)):] {
					lines = append(lines, ">>> Member "+strconv.Itoa(n+2)+": "+m.Name)
				}
			}
		}()
		if len(lines) == 0 {
			c.yellow("No Expeditions in Channel " + strconv.Itoa(channel))
			continue
		}
		c.yellow("Expeditions in Channel " + strconv.Itoa(channel))
		for _, line := range lines {
			c.yellow(line)
		}
	}
}

// ---- Reloading ----

// Port of ReloadDropsCommand.java.
func (c *cmdCall) reloadDrops() {
	c.srv.loot.mobs.reset()
	c.srv.loot.global.reset()
	if book := c.srv.book(); book != nil {
		book.custom.reset()
		book.customReactors.reset()
	}
	c.message("Reloaded Drops")
}

// Port of ReloadShopsCommand.java.
func (c *cmdCall) reloadShops() {
	c.srv.shops.byID.reset()
	c.srv.shops.byNPC.reset()
}

// Port of ReloadPortalsCommand.java.
func (c *cmdCall) reloadPortals() {
	if game := c.s.npcTalk().game(); game != nil {
		game.scripts.ReloadPortals()
	}
	c.message("Reloaded Portals")
}

// Port of ReloadEventsCommand.java and net/server/channel/Channel.java
// reloadEventScriptManager.
func (c *cmdCall) reloadEvents() {
	var channels []*channelEvents
	func() {
		c.srv.events.mu.Lock()
		defer c.srv.events.mu.Unlock()
		for _, ce := range c.srv.events.channels {
			channels = append(channels, ce)
		}
	}()
	for _, ce := range channels {
		c.srv.stopEvents(channelKey{ce.ch.WorldID(), ce.ch.ID()})
		c.srv.startEvents(ce.ch)
	}
	c.message("Reloaded Events")
}

// ---- Bans ----

// Port of BanCommand.java. A player of this channel is banned with its network cards and
// put out; Java bans its address too only if it begins with a slash, which it never does.
func (c *cmdCall) ban() {
	if len(c.args) < 2 {
		c.yellow("Syntax: !ban <IGN> <Reason> (Please be descriptive)")
		return
	}
	store, ok := c.srv.store.(banStore)
	if !ok {
		return
	}
	ign, reason := c.args[0], c.join(1)
	srv, world := c.srv, c.p.world
	announce := func() {
		c.s.send(adminResult(4, 0))
		srv.toWorld(world, chat.ServerNotice(chat.NoticeLightBlue, "[RIP]: "+ign+" has been banned."))
	}
	target := c.findHere(ign)
	if target == nil {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		banned, err := store.Ban(ctx, ign, reason)
		if err != nil {
			c.s.log.Error("could not ban", "name", ign, "err", err)
		}
		if banned {
			announce()
		} else {
			c.s.send(adminResult(6, 1))
		}
		return
	}
	gm := c.p.Char.Name
	c.on(target, func(s *session, p *Player) {
		ip, _, err := net.SplitHostPort(s.conn.RemoteAddr().String())
		if err != nil {
			ip = s.conn.RemoteAddr().String()
		}
		full := gm + " banned " + chat.MakeMapleReadable(p.Char.Name) + " for " + reason + " (IP: " + ip + ") (MAC: [])"
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		if err := store.BanAccount(ctx, p.Char.AccountID, full); err != nil {
			s.log.Error("could not ban", "account", p.Char.AccountID, "err", err)
		}
		s.send(chat.YellowTip("You have been banned by #b" + gm + " #k."))
		s.send(chat.YellowTip("Reason: " + full))
		announce()
		srv.after(5*time.Second, s.close)
	})
}

// Port of UnBanCommand.java.
func (c *cmdCall) unban() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !unban <playername>")
		return
	}
	store, ok := c.srv.store.(banStore)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := store.Unban(ctx, c.args[0]); err != nil {
		c.s.log.Error("could not unban", "name", c.args[0], "err", err)
		c.message("Failed to unban " + c.args[0])
		return
	}
	c.message("Unbanned " + c.args[0])
}

// Port of PeCommand.java: the server takes the packet of pe.txt as if the client had sent
// it.
func (c *cmdCall) pe() {
	text, err := os.ReadFile("pe.txt")
	if err != nil {
		c.yellow("Failed to load pe.txt")
		return
	}
	var written string
	for line := range strings.Lines(string(text)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		if strings.TrimSpace(key) == "pe" {
			written = strings.TrimSpace(value)
		}
	}
	payload, err := hex.DecodeString(strings.ReplaceAll(written, " ", ""))
	if err != nil || len(payload) < 2 {
		return
	}
	c.yellow("Receiving: " + written)
	c.s.dispatch(context.Background(), payload)
}
