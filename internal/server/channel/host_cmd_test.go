package channel

import (
	"cmp"
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Every name that CommandsExecutor.java registers does something, but those that this
// server cannot do: it adds and removes no channels or worlds, and sells no coupons that
// could be switched.
func TestEveryCommandIsThere(t *testing.T) {
	t.Parallel()
	ts := startServer(t, newFakeStore(), mobMaps{}, fakeData{}, nil)
	var missing []string
	total := 0
	for _, list := range gmCommands {
		for _, name := range list.Names {
			total++
			if _, ok := ts.commands.Lookup(name); !ok {
				missing = append(missing, name)
			}
		}
	}
	slices.Sort(missing)
	want := []string{"addchannel", "addworld", "removechannel", "removeworld", "togglecoupon"}
	if total != 179 || !slices.Equal(missing, want) {
		t.Errorf("of %d names are missing %v, want %v", total, missing, want)
	}
}

// commandStore is a store that keeps what the commands write.
type commandStore struct {
	*fakeStore
	mu     sync.Mutex
	life   []plife
	banned []string
	points int32
}

func (s *commandStore) MapLife(_ context.Context, _, mapID int32) ([]plife, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if mapID != 1 {
		return nil, nil
	}
	return slices.Clone(s.life), nil
}

func (s *commandStore) AddMapLife(_ context.Context, _, _ int32, l plife) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.life = append(s.life, l)
	return nil
}

func (s *commandStore) RemoveMapLife(_ context.Context, _, _ int32, kind string, id int32, _ packet.Point) ([]plife, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var gone []plife
	s.life = slices.DeleteFunc(s.life, func(l plife) bool {
		if l.Type != kind || id != -1 && l.Life != id {
			return false
		}
		gone = append(gone, l)
		return true
	})
	return gone, nil
}

func (s *commandStore) Ban(_ context.Context, name, reason string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.banned = append(s.banned, name+": "+reason)
	return name == "gone", nil
}

func (s *commandStore) BanAccount(_ context.Context, _ int32, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.banned = append(s.banned, reason)
	return nil
}

func (s *commandStore) Unban(context.Context, string) error { return nil }

func (s *commandStore) AccountName(context.Context, int32) (string, error) { return "evanlogin", nil }

func (s *commandStore) RewardPoints(context.Context, int32) (int32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.points, nil
}

func (s *commandStore) SetRewardPoints(_ context.Context, _, points int32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.points = points
	return nil
}

func (s *commandStore) VotePoints(context.Context, int32) (int32, error) { return 3, nil }

func (s *commandStore) SetVotePoints(context.Context, int32, int32) error { return nil }

// commandGame is a server with a game master, Admin, and a player, Evan, on map 1.
type commandGame struct {
	*testServer
	t        *testing.T
	store    *commandStore
	later    atomic.Int64 // how far the clock is ahead
	gm, evan *testClient
}

func newCommandGame(t *testing.T) *commandGame {
	t.Helper()
	store := &commandStore{fakeStore: storeOn(1, nil), points: 10}
	assets := t.TempDir()
	for _, name := range []string{"000000001", "000000002"} {
		path := filepath.Join(assets, "Map/Map/Map0", name+".img.json")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		const content = `{"info": {"returnMap": 1, "VRTop": -500, "VRBottom": 500, "VRLeft": -900, "VRRight": 900},
			"foothold": {"1": {"0": {"1": {"x1": -900, "y1": 100, "x2": 900, "y2": 100, "prev": 0, "next": 0}}}},
			"portal": {"0": {"pn": "sp", "pt": 0, "x": 0, "y": 90, "tm": 999999999, "tn": ""}}}`
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(assets, "String"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assets, "String/Map.img.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	registry, err := gamemap.NewRegistryFromAssets(assets)
	if err != nil {
		t.Fatal(err)
	}
	g := &commandGame{t: t, store: store}
	game := lastGame(t, nil)
	names := map[string]string{
		"Consume.img": `{"2000000": {"name": "Red Potion"}}`,
		"Etc.img":     `{"Etc": {"4000000": {"name": "Shell"}}}`,
		"Eqp.img":     `{"Eqp": {"Weapon": {"1302000": {"name": "Sword"}}}}`,
	}
	game.book.text = func(file string) *data.Node {
		n, err := data.Parse([]byte(cmp.Or(names[file], `{}`)), file)
		if err != nil {
			t.Error(err)
		}
		return n
	}
	ts := startServer(t, store, GameMaps{registry}, game, func(srv *Server) {
		srv.now = func() time.Time { return testNow.Add(time.Duration(g.later.Load())) }
	})
	g.testServer = ts
	g.gm, _ = ts.enter(t, 1, 1)
	g.evan, _ = ts.enter(t, 20, 200)
	g.gm.receiveAll(quietPeriod)
	g.evan.receiveAll(quietPeriod)
	return g
}

// ahead moves the server's clock on.
func (g *commandGame) ahead(d time.Duration) { g.later.Add(int64(d)) }

// say has the game master type text and returns what it gets for it.
func (g *commandGame) say(text string) string {
	g.gm.send(generalChatRequest(text, 0))
	return received(g.gm)
}

// stats returns what a player has, as its own goroutine says.
func (g *commandGame) stats(id int32) (c character.Character) {
	onPlayer(g.t, g.testServer, id, func(p *Player) {
		c.HP, c.MaxHP, c.MP, c.MaxMP = p.Char.HP, p.Char.MaxHP, p.Char.MP, p.Char.MaxMP
		c.Fame, c.Meso, c.Hair, c.Face, c.GMLevel = p.Char.Fame, p.Char.Meso, p.Char.Hair, p.Char.Face, p.Char.GMLevel
	})
	return c
}

// typed is how a text looks in a packet.
func typed(s string) string { return hex.EncodeToString([]byte(s)) }

func packetHex(w *packet.Writer) string { return hex.EncodeToString(w.Bytes()) }

func yellowText(s string) string { return packetHex(chat.YellowTip(s)) }

// The texts and the numbers are those of client/command/commands.
func TestCommandsOnPlayers(t *testing.T) {
	t.Parallel()
	g := newCommandGame(t)

	g.say("!hurt evan")
	if c := g.stats(200); c.HP != 1 {
		t.Errorf("hurt: HP %d", c.HP)
	}
	g.say("!hpmp evan 30")
	if c := g.stats(200); c.HP != 30 || c.MP != 30 {
		t.Errorf("hpmp: %d %d", c.HP, c.MP)
	}
	// The value is what the player has with what it wears, which gives it 100 HP and 60 MP.
	g.say("!maxhpmp evan 500")
	var maxHP, maxMP int32
	onPlayer(t, g.testServer, 200, func(p *Player) { maxHP, maxMP = p.localMaxPools() })
	if maxHP != 500 || maxMP != 500 {
		t.Errorf("maxhpmp: %d %d", maxHP, maxMP)
	}
	g.say("!healperson evan")
	if c := g.stats(200); c.HP != 500 || c.MP != 500 {
		t.Errorf("heal: %d %d", c.HP, c.MP)
	}
	has(t, "kill", g.say("!kill evan"), pinkText("Admin used !kill on Evan"))
	if c := g.stats(200); c.HP != 0 || c.MP != 0 {
		t.Errorf("kill: %d %d", c.HP, c.MP)
	}

	has(t, "fame", g.say("!fame evan 7"), pinkText("FAME given."))
	before := g.stats(200).Meso
	has(t, "mesos", g.say("!givems evan 1000"), pinkText("MESO given."))
	if c := g.stats(200); c.Fame != 7 || c.Meso != before+1000 {
		t.Errorf("fame %d, mesos %d", c.Fame, c.Meso)
	}
	g.say("!givems evan max")
	if c := g.stats(200); c.Meso != 2147483647 {
		t.Errorf("all the mesos: %d", c.Meso)
	}
	has(t, "nobody", g.say("!givems nobody 1"), pinkText("Player 'nobody' could not be found."))

	has(t, "rp", g.say("!giverp evan 5"), pinkText("RP given. Player evan now has 15 reward points."))
	has(t, "vp", g.say("!givevp evan 5"), pinkText("VP given."))
	has(t, "account", g.say("!getacc evan"), pinkText("Evan's account name is evanlogin."))

	has(t, "no hair", g.say("!hair 1"), yellowText("Hair id '1' does not exist."))
	has(t, "face syntax", g.say("!face"), yellowText("Syntax: !face [<playername>] <faceid>"))

	has(t, "level", g.say("!setgmlevel evan 3"), packetHex(chat.ServerNotice(chat.NoticeBlue, "Evan is now a level 3 GM.")))
	has(t, "told", received(g.evan), typed("You are now a level 3 GM. See @commands for a list of available commands."))
	if g.memberOf(t, 200).gmLevel.Load() != 3 {
		t.Error("the level is not listed")
	}

	has(t, "players", g.say("!mapplayers"), typed("Players on mapid 1: Admin: 50/50, Evan: 0/500"))
}

func TestCommandsWatching(t *testing.T) {
	t.Parallel()
	g := newCommandGame(t)
	has(t, "ignore", g.say("!ignore evan"), yellowText("Evan is now being ignored."), pinkText("Admin has started ignoring Evan."))
	has(t, "ignored", g.say("!ignored"), yellowText("Evan is being ignored."))
	has(t, "not", g.say("!ignore evan"), yellowText("Evan is no longer being ignored."))
	has(t, "monitor", g.say("!monitor evan"), yellowText("200 is now being monitored."), pinkText("Admin has started monitoring 200."))
	has(t, "monitors", g.say("!monitors"), yellowText("Evan is being monitored."))
	has(t, "white", g.say("!togglewhitechat"), pinkText("Your chat is now  white."))
	has(t, "mute", g.say("!mutemap"), pinkText("The map you are in has been muted."))
	has(t, "unmute", g.say("!mutemap"), pinkText("The map you are in has been un-muted."))
	has(t, "who", g.say("!inmap"), pinkText("Admin Evan "))
	has(t, "debug pos", g.say("!debug pos"), typed("Current map position: ("))
	has(t, "debug portal", g.say("!debug portal"), typed("Closest portal: 0 'sp' Type: 0 --> toMap: 999999999 scriptname: 'null' state: 0."))
	g.say("!openportal sp")
	has(t, "opened", g.say("!debug portal"), typed("state: 1."))
	has(t, "debug map", g.say("!debug map"), typed("Current map id 1, event: 'null'; Players: 2, Mobs: 0, "))
	has(t, "online", g.say("!online2"), typed("(Channel 1 Online: 2) : "), typed("Players online: #e#r2#k#n."))
	has(t, "addresses", g.say("!iplist"), typed("Admin - 127.0.0.1"), typed("Evan - 127.0.0.1"))
	has(t, "sessions", g.say("!showsessions"), typed("Current online clients:\r\n  1\r\n  20\r\n"))

	g.say("!set 3 4")
	g.say("!showpackets")
	g.cmds.mu.Lock()
	values := g.cmds.debugValues[:3]
	if values[0] != 3 || values[1] != 4 || values[2] != 0 || !g.cmds.showPackets.Load() {
		t.Errorf("debug values %v, packets %v", values, g.cmds.showPackets.Load())
	}
	g.cmds.mu.Unlock()
	has(t, "coupons", g.say("!supplyratecoupon no"), pinkText("Rate coupons are now disabled for purchase at the Cash Shop."))
	if !g.cmds.noRateCoupons.Load() || !isRateCoupon(5211000) || !isRateCoupon(5360000) || isRateCoupon(5220000) {
		t.Error("rate coupons")
	}
}

func TestCommandsOnTheWorld(t *testing.T) {
	t.Parallel()
	g := newCommandGame(t)
	// The case of the text is kept, though parameters are in lower case.
	has(t, "notice", g.say("!notice Hello There"), blueNotice("[Notice] Hello There"))
	has(t, "rip", g.say("!rip a b c"), blueNotice("[RIP]: b c"))
	has(t, "rate", g.say("!exprate 5"), blueNotice("[Rate] Exp Rate has been changed to 5x."))
	has(t, "least rate", g.say("!droprate 0"), blueNotice("[Rate] Drop Rate has been changed to 1x."))
	if r := g.ch.World().Rates(); r.Exp != 5 || r.Drop != 1 {
		t.Errorf("rates %+v", r)
	}
	g.say("!servermessage Big Day")
	if m := g.ch.ServerMessage(); m != "Big Day" {
		t.Errorf("server message %q", m)
	}

	has(t, "ban syntax", g.say("!ban evan"), yellowText("Syntax: !ban <IGN> <Reason> (Please be descriptive)"))
	has(t, "nobody", g.say("!ban nobody cheating"), "0601")
	has(t, "offline", g.say("!ban gone cheating"), blueNotice("[RIP]: gone has been banned."))
	has(t, "online", g.say("!ban evan botting a lot"), blueNotice("[RIP]: evan has been banned."))
	has(t, "told", received(g.evan), yellowText("You have been banned by #bAdmin #k."))
	g.store.mu.Lock()
	full := g.store.banned[len(g.store.banned)-1]
	g.store.mu.Unlock()
	if full != "Admin banned Evan for botting a lot (IP: 127.0.0.1) (MAC: [])" {
		t.Errorf("reason %q", full)
	}
	has(t, "unban", g.say("!unban evan"), pinkText("Unbanned evan"))
}

func (g *commandGame) field(do func(f *field)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	do(g.fields[fieldKey{0, 1, 1, 0}])
}

func TestCommandsOnMonstersAndPlacedLife(t *testing.T) {
	t.Parallel()
	g := newCommandGame(t)
	count := func() (mobs, points int) {
		g.field(func(f *field) { mobs, points = len(f.mobs), len(f.points) })
		return
	}
	g.say("!spawn 100100 3")
	if mobs, _ := count(); mobs != 3 {
		t.Fatalf("%d monsters", mobs)
	}
	has(t, "kill all", g.say("!killall"), pinkText("Killed 3 monsters."))
	g.say("!cake 77")
	g.field(func(f *field) {
		if len(f.mobs) != 1 || f.mobs[0].id != 9400606 || f.mobs[0].hp != 77 {
			t.Errorf("cake %+v", f.mobs)
		}
	})
	g.say("!killall")
	g.say("!zakum")
	g.field(func(f *field) {
		if len(f.mobs) != 9 || f.mobs[0].id != 8800000 || !f.mobs[0].fake || f.mobs[8].id != 8800010 {
			t.Errorf("zakum of %d", len(f.mobs))
		}
	})

	has(t, "placed", g.say("!pmob 100100 30"), yellowText("Pmob created."))
	g.store.mu.Lock()
	stored := slices.Clone(g.store.life)
	g.store.mu.Unlock()
	if len(stored) != 1 || stored[0].Type != "m" || stored[0].Life != 100100 || stored[0].MobTime != 30 ||
		stored[0].FH != 1 || stored[0].RX0 != stored[0].X+50 || stored[0].RX1 != stored[0].X-50 || stored[0].Y != 99 {
		t.Fatalf("stored %+v", stored)
	}
	if _, points := count(); points != 1 {
		t.Errorf("%d spawn points", points)
	}
	// A map that is made anew has the placed life again.
	has(t, "reload", g.say("!reloadmap"), "7d00")
	has(t, "moved", received(g.evan), hex.EncodeToString([]byte("You have been relocated due to map reloading.")))
	waitFor(t, func() bool { mobs, points := count(); return mobs == 1 && points == 1 })
	has(t, "removed", g.say("!pmobremove 100100"), yellowText("Cleared 1 pmob placements."))
	if _, points := count(); points != 0 {
		t.Errorf("%d spawn points left", points)
	}

	g.say("!seed")
	has(t, "elsewhere", g.say("!seed"), yellowText("This command can only be used in HPQ."))

	g.say("!warpmap 2")
	waitFor(t, func() bool { return g.mapOf(t, 1) == 2 && g.mapOf(t, 200) == 2 })
	has(t, "bad map", g.say("!warpmap 5"), yellowText("Map ID 5 is invalid."))
}

func TestCommandsThatEndSessions(t *testing.T) {
	t.Parallel()
	g := newCommandGame(t)
	stopped := make(chan struct{})
	g.SetShutdown(func() { close(stopped) })
	has(t, "dc", g.say("!dcall"), pinkText("All players successfully disconnected."))
	if _, closed := g.evan.receiveAll(quietPeriod); !closed {
		t.Error("Evan is still connected")
	}
	g.say("!shutdown now")
	<-stopped
	has(t, "syntax", g.say("!shutdown"), yellowText("Syntax: !shutdown [<time>|NOW]"))
}

func TestCommandsOnItemsAndStats(t *testing.T) {
	t.Parallel()
	g := newCommandGame(t)
	// What the game master holds of a slot of a bag, or nil.
	held := func(kind character.InventoryType, id int32) (it *character.Item) {
		onPlayer(t, g.testServer, 1, func(p *Player) {
			for _, have := range p.Char.Inventory(kind).ListByID(id) {
				it = have.Copy()
			}
		})
		return it
	}
	g.say("!item 2000000 5")
	if it := held(character.InventoryUse, 2000000); it == nil || it.Owner != "Admin" {
		t.Fatalf("item %+v", it)
	}
	g.say("!proitem 1302000 100 9")
	it := held(character.InventoryEquip, 1302000)
	if it == nil || it.Equip.Str != 100 || it.Equip.HP != 100 || it.Equip.Speed != 9 || it.Flag&character.FlagUntradeable == 0 {
		t.Fatalf("pro item %+v", it)
	}
	g.say("!seteqstat 7 3")
	if it = held(character.InventoryEquip, 1302000); it.Equip.Str != 7 || it.Equip.MAtk != 7 || it.Equip.Jump != 3 {
		t.Errorf("after !seteqstat %+v", it.Equip)
	}
	has(t, "no such item", g.say("!proitem 1 1"), yellowText("Item id '1' does not exist."))

	drops := func() (n int) {
		g.field(func(f *field) { n = len(f.drops) })
		return n
	}
	for _, vac := range []string{"!itemvac", "!forcevac"} {
		g.say("!drop 4000000 2")
		if drops() != 1 {
			t.Fatalf("%d drops", drops())
		}
		had := held(character.InventoryEtc, 4000000)
		g.ahead(time.Second) // a new drop is not to be taken at once
		g.say(vac)
		got := held(character.InventoryEtc, 4000000)
		if drops() != 0 || got == nil || had != nil && got.Quantity != had.Quantity+2 {
			t.Errorf("%s: %d drops, held %+v", vac, drops(), got)
		}
	}

	g.say("!level 30")
	g.say("!sp 12")
	g.say("!ap 44")
	onPlayer(t, g.testServer, 1, func(p *Player) {
		if p.Char.Level != 30 || p.Char.RemainingAP != 44 || p.Char.RemainingSP[0] != 12 {
			t.Errorf("level %d, AP %d, SP %v", p.Char.Level, p.Char.RemainingAP, p.Char.RemainingSP)
		}
	})
	g.say("!setstat 50")
	onPlayer(t, g.testServer, 1, func(p *Player) {
		if p.Char.Str != 50 || p.Char.Dex != 50 || p.Char.Int != 50 || p.Char.Luk != 50 {
			t.Errorf("stats %d %d %d %d", p.Char.Str, p.Char.Dex, p.Char.Int, p.Char.Luk)
		}
	})

	g.say("!jail evan 2")
	onPlayer(t, g.testServer, 200, func(p *Player) {
		if left := p.Char.JailExpiration - testNow.UnixMilli(); left < 2*60_000 {
			t.Errorf("jailed for %d ms", left)
		}
	})
}

// loginFake is what the login server keeps for the commands.
type loginFake struct {
	mu  sync.Mutex
	fly map[int32]bool
}

func (l *loginFake) Forget(string, int32) {}

func (l *loginFake) CanFly(account int32) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.fly[account]
}

func (l *loginFake) SetFly(account int32, on bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fly[account] = on
}

func TestCommandsOfFlyingNPCsAndScripts(t *testing.T) {
	t.Parallel()
	g := newCommandGame(t)
	login := &loginFake{fly: map[int32]bool{}}
	g.SetLoginServer(login)
	has(t, "fly", g.say("!fly on"), typed("Enabled Fly feature (F1). With fly active, you cannot attack. Re-login to take effect."))
	if !login.CanFly(1) {
		t.Error("the account may not fly")
	}
	has(t, "again", g.say("!fly on"), typed("you cannot attack."))
	has(t, "off", g.say("!fly off"), typed("Disabled Fly feature. You can now attack. Re-login to take effect."))

	// An NPC that is placed is stored and stays.
	npcs := func() (n int) {
		onPlayer(t, g.testServer, 1, func(p *Player) { n = len(g.npcsOn(p.field(), p.Map)) })
		return n
	}
	g.data.(*NPCs).names = func() *data.Node {
		n, err := data.Parse([]byte(`{"9010000": {"name": "Maple Administrator"}}`), "Npc.img")
		if err != nil {
			t.Error(err)
		}
		return n
	}
	has(t, "placed", g.say("!pnpc 9010000"), yellowText("Pnpc created."))
	if npcs() != 1 {
		t.Fatalf("%d NPCs", npcs())
	}
	has(t, "twice", g.say("!pnpc 9010000"), pinkText("This map already contains the specified NPC."))
	has(t, "gone", g.say("!pnpcremove 9010000"), yellowText("Cleared 1 pNPC placements."))
	if npcs() != 0 {
		t.Errorf("%d NPCs left", npcs())
	}

	has(t, "events", g.say("!reloadevents"), pinkText("Reloaded Events"))
	has(t, "drops", g.say("!reloaddrops"), pinkText("Reloaded Drops"))
	has(t, "portals", g.say("!reloadportals"), pinkText("Reloaded Portals"))
	has(t, "quests", g.say("!clearquestcache"), pinkText("Quest Cache Cleared."))
	has(t, "quest", g.say("!clearquest 1000"), pinkText("Quest Cache for quest 1000 cleared."))
	has(t, "expeditions", g.say("!expeds"), yellowText("No Expeditions in Channel 1"))
	has(t, "music", g.say("!music"), typed("Syntax: #r!music <song>#k"))
	has(t, "night", g.say("!night"), yellowText("Done."))
	has(t, "timer", g.say("!timer evan soon"), yellowText("Syntax: !timer <playername> <seconds>|remove"))
	g.say("!timermap 30")
	has(t, "clock", received(g.evan), packetHex(clockShown(30)))
}
