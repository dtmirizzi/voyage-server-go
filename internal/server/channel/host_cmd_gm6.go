package channel

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
)

// Port of client/command/commands/gm6. !addchannel, !addworld, !removechannel and
// !removeworld are not here: this server's channels are fixed when it starts.

var gm6Commands = map[string]cmdFunc{
	"setgmlevel":       (*cmdCall).setGMLevel,
	"warpworld":        (*cmdCall).warpWorld,
	"saveall":          (*cmdCall).saveAll,
	"addchannel":       (*cmdCall).addChannel,
	"addworld":         (*cmdCall).addWorld,
	"removechannel":    (*cmdCall).removeChannel,
	"removeworld":      (*cmdCall).removeWorld,
	"dcall":            (*cmdCall).dcAll,
	"mapplayers":       (*cmdCall).mapPlayers,
	"getacc":           (*cmdCall).getAccount,
	"shutdown":         (*cmdCall).shutdown,
	"clearquestcache":  (*cmdCall).clearQuestCache,
	"clearquest":       (*cmdCall).clearQuest,
	"supplyratecoupon": (*cmdCall).supplyRateCoupon,
	"spawnallpnpcs":    (*cmdCall).spawnAllPlayerNPCs,
	"eraseallpnpcs":    (*cmdCall).eraseAllPlayerNPCs,
	"devtest":          (*cmdCall).devtest,
}

// SetShutdown gives !shutdown what ends the server.
func (srv *Server) SetShutdown(stop func()) { srv.cmds.shutdown.Store(&stop) }

// Port of SetGmLevelCommand.java.
func (c *cmdCall) setGMLevel() {
	if len(c.args) < 2 {
		c.yellow("Syntax: !setgmlevel <playername> <newlevel>")
		return
	}
	level, ok := c.int(1)
	if !ok {
		return
	}
	v := c.findHere(c.args[0])
	if v == nil {
		c.drop(chat.NoticeBlue, "Player '"+c.args[0]+"' was not found on this channel.")
		return
	}
	c.on(v, func(s *session, p *Player) {
		p.Char.GMLevel = level
		p.member.gmLevel.Store(level)
		p.unsaved = true
		s.tell(chat.NoticeBlue, "You are now a level "+decimal(level)+" GM. See @commands for a list of available commands.")
		c.s.tell(chat.NoticeBlue, p.Char.Name+" is now a level "+decimal(level)+" GM.")
	})
}

// Port of WarpWorldCommand.java. This server has one world, so to warp there is to enter
// the channel anew.
func (c *cmdCall) warpWorld() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !warpworld <worldid>")
		return
	}
	id, err := strconv.ParseInt(c.args[0], 10, 8)
	switch {
	case err != nil:
	case int(id) > c.p.world:
		c.message("Invalid world; highest number available: " + strconv.Itoa(c.p.world))
	case int(id) == c.p.world:
		c.s.changeChannel(context.Background(), c.p.channel)
	default:
		c.message("Unexpected error when changing worlds, are you sure the world you are trying to warp to has the same amount of channels?")
	}
}

// Port of SaveAllCommand.java. The saving goes on apart from the one who asked, as each
// player is asked for its own.
func (c *cmdCall) saveAll() {
	c.srv.mu.Lock()
	players := slices.Clone(c.srv.players)
	c.srv.mu.Unlock()
	srv, s, name, world := c.srv, c.s, c.p.Char.Name, c.p.world
	srv.after(0, func() {
		for _, m := range players {
			if err := srv.saveNow(context.Background(), m); err != nil {
				srv.log.Error("could not save", "character", m.name, "err", err)
			}
		}
		srv.mu.Lock()
		srv.broadcastGM(world, chat.ServerNotice(chat.NoticePinkText, name+" used !saveall."))
		srv.mu.Unlock()
		s.tell(chat.NoticePinkText, "All players saved successfully.")
	})
}

// Port of DCAllCommand.java: all but the game masters.
func (c *cmdCall) dcAll() {
	for _, m := range c.everyone(0) {
		if m.gmLevel.Load() <= 1 {
			m.session.close()
		}
	}
	c.message("All players successfully disconnected.")
}

// Port of MapPlayersCommand.java. Each player says its own HP, and the last to answer
// sends the list.
func (c *cmdCall) mapPlayers() {
	mapID := c.p.Map.ID()
	var there []*member
	for _, m := range c.everyone(0) {
		if m.now.Load().mapID == mapID {
			there = append(there, m)
		}
	}
	var mu sync.Mutex
	names, waiting := make([]string, len(there)), len(there)
	s := c.s
	answer := func(i int, text string) {
		mu.Lock()
		defer mu.Unlock()
		names[i] = text
		if waiting--; waiting == 0 {
			list := slices.DeleteFunc(names, func(n string) bool { return n == "" })
			s.tell(chat.NoticePinkText, "Players on mapid "+decimal(mapID)+": "+strings.Join(list, ", "))
		}
	}
	for i, m := range there {
		say := func(p *Player) {
			maxHP, _ := p.maxPools()
			answer(i, p.Char.Name+": "+decimal(p.Char.HP)+"/"+decimal(maxHP))
		}
		if m == c.p.member {
			say(c.p)
		} else if !m.session.post(say) {
			answer(i, "")
		}
	}
}

// Port of GetAccCommand.java.
func (c *cmdCall) getAccount() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !getacc <playername>")
		return
	}
	v := c.someone(" on this world.")
	store, ok := c.srv.store.(accountNamer)
	if v == nil || !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	name, err := store.AccountName(ctx, v.account)
	if err != nil {
		c.s.log.Error("could not read the account", "account", v.account, "err", err)
		return
	}
	c.message(v.name + "'s account name is " + name + ".")
}

// Port of ShutdownCommand.java. The time is in minutes.
func (c *cmdCall) shutdown() {
	if len(c.args) < 1 {
		c.yellow("Syntax: !shutdown [<time>|NOW]")
		return
	}
	stop := c.srv.cmds.shutdown.Load()
	if stop == nil {
		c.s.log.Warn("!shutdown has nothing to end the server with")
		return
	}
	wait := time.Millisecond
	if !strings.EqualFold(c.args[0], "now") {
		n, ok := c.int(0)
		if !ok {
			return
		}
		wait = time.Duration(n) * time.Minute
	}
	if wait > time.Millisecond {
		days, hours := int(wait/(24*time.Hour)), int(wait/time.Hour)%24
		left := ""
		if days > 0 {
			left += strconv.Itoa(days) + " days, "
		}
		if hours > 0 {
			left += strconv.Itoa(hours) + " hours, "
		}
		left += strconv.Itoa(int(wait/time.Minute)%60) + " minutes, " + strconv.Itoa(int(wait/time.Second)%60) + " seconds"
		note := chat.ServerNotice(chat.NoticeBlue, "Server is undergoing maintenance process, and will be shutdown in "+
			left+". Prepare yourself to quit safely in the mean time.")
		for _, m := range c.everyone(0) {
			m.send(note)
		}
	}
	c.srv.after(wait, *stop)
}

// Port of ClearQuestCacheCommand.java.
func (c *cmdCall) clearQuestCache() {
	if game := c.s.npcTalk().game(); game != nil {
		game.book.quests.reset()
	}
	c.message("Quest Cache Cleared.")
}

// Port of ClearQuestCommand.java.
func (c *cmdCall) clearQuest() {
	if len(c.args) < 1 {
		c.message("Please include a quest ID.")
		return
	}
	id, ok := c.int(0)
	if !ok {
		return
	}
	if game := c.s.npcTalk().game(); game != nil {
		game.book.quests.forget(int16(id))
	}
	c.message("Quest Cache for quest " + c.args[0] + " cleared.")
}

// Port of SupplyRateCouponCommand.java. It holds until the server stops.
func (c *cmdCall) supplyRateCoupon() {
	if len(c.args) < 1 {
		c.message("Syntax: !supplyratecoupon <yes|no>")
		return
	}
	no := strings.EqualFold(c.args[0], "no")
	c.srv.cmds.noRateCoupons.Store(no)
	state := "enabled"
	if no {
		state = "disabled"
	}
	c.message("Rate coupons are now " + state + " for purchase at the Cash Shop.")
}

// Port of constants/inventory/ItemConstants.java isRateCoupon.
func isRateCoupon(id int32) bool {
	kind := id / 1000
	return kind == 5211 || kind == 5360
}

// Port of SpawnAllPNpcsCommand.java and PlayerNPC.java multicastSpawnPlayerNPC.
func (c *cmdCall) spawnAllPlayerNPCs() {
	store, ok := c.srv.store.(playerNPCBulk)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	seeds, err := store.PlayerNPCSeeds(ctx, int32(c.p.world))
	if err != nil {
		c.s.log.Error("could not load the characters", "err", err)
		return
	}
	for _, seed := range seeds {
		c.srv.spawnPlayerNPC(c.p.Map.ID(), seed)
	}
}

// Port of EraseAllPNpcsCommand.java and PlayerNPC.java removeAllPlayerNPC.
func (c *cmdCall) eraseAllPlayerNPCs() {
	store, ok := c.srv.store.(playerNPCBulk)
	if !ok {
		return
	}
	c.srv.loadPlayerNPCs()
	all := &c.srv.playerNPCs
	all.create.Lock()
	defer all.create.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := store.EraseAllPlayerNPCs(ctx); err != nil {
		c.s.log.Error("could not erase the player NPCs", "err", err)
		return
	}
	var gone []playerNPC
	c.srv.everyPlayerNPC(func(n playerNPC) { gone = append(gone, n) })
	func() {
		all.mu.Lock()
		defer all.mu.Unlock()
		clear(all.maps)
	}()
	clear(all.step) // the crowding of the maps, World.java resetPlayerNpcMapData
	clear(all.podium)
	for _, n := range gone {
		c.srv.toPlayerNPCMap(n.World, n.Map, removeNPCController(n.ID), removePlayerNPC(n.ID))
	}
}

// Port of DevtestCommand.java: it runs run(player) of scripts/devtest.js.
func (c *cmdCall) devtest() {
	game := c.s.npcTalk().game()
	if game == nil {
		return
	}
	if err := game.scripts.Devtest(c.s.npcTalk().client); err != nil {
		c.s.log.Info("devtest.js run() threw an exception", "err", err)
	}
}
