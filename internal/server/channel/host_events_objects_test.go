package channel

import (
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// eventWorld is a server with the real event scripts and maps, whose timers of the server
// are rung by hand, and on which character 200 stands on a map and reads nothing.
func eventWorld(t *testing.T, mapID int32) (*testServer, *channelEvents, *logged, *alarms) {
	t.Helper()
	assets, scripts := tutorquestData(t)
	logs, later := new(logged), &alarms{}
	loaded, err := OpenAssets(assets, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	game, err := WithNPCs(loaded, assets, scripts, logs.logger())
	if err != nil {
		t.Fatal(err)
	}
	ts := startServer(t, storeOn(mapID, nil), realMaps(t), game, func(srv *Server) {
		srv.log, srv.after = logs.logger(), later.after
	})
	ce := ts.started(t)
	c, _ := ts.enter(t, 20, 200)
	c.send(request(opcodes.Recv_PLAYER_MAP_TRANSFER))
	go func() { _, _ = io.Copy(io.Discard, c.conn) }()
	return ts, ce, logs, later
}

// instanceField runs do on the field of an event's map, with the server locked.
func (ts *testServer) instanceField(t *testing.T, mapID int32, do func(*field)) {
	t.Helper()
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for key, f := range ts.fields {
		if key.mapID == mapID && key.instance != 0 {
			do(f)
			return
		}
	}
	t.Fatalf("no event has map %d", mapID)
}

func (f *field) mobOf(id int32) *mob {
	for _, m := range f.mobs {
		if m.id == id {
			return m
		}
	}
	return nil
}

// strike has character 200 hit a monster of the event's map.
func (ts *testServer) strike(t *testing.T, mapID, mobID, damage int32) {
	t.Helper()
	ts.change(t, 200, func(p *Player) {
		var rewards []reward
		ts.instanceField(t, mapID, func(f *field) {
			m := f.mobOf(mobID)
			if m == nil {
				t.Errorf("no monster %d", mobID)
				return
			}
			rewards = ts.hurtMob(f, m, p, damage, 0)
		})
		for _, r := range rewards {
			r.give() // the event hears of a kill this way
		}
	})
}

// Balrog, as BalrogBattle.js and server/life/BalrogFight.java have him fought.
func TestBalrogFightLive(t *testing.T) {
	const (
		arena                 = 105100300
		whole, body           = 8830003, 8830000
		rightClaw, sealedClaw = 8830002, 8830006
		leftClaw              = 8830001
		blow                  = 60000
	)
	ts, ce, logs, later := eventWorld(t, 105100100)
	em := ce.events.Manager("BalrogBattle")
	if !em.Start(script.EventStart{Lobby: -1, Player: ce.PlayerByID(200), Difficulty: 1}) {
		t.Fatalf("did not start:\n%s", logs.String())
	}
	waitFor(t, func() bool { return ts.mapOf(t, 200) == arena })
	in := ce.PlayerByID(200).Player.(script.EventHost).EventInstance()

	var bodyHP, wholeHP int32
	ts.instanceField(t, arena, func(f *field) {
		w, b := f.mobOf(whole), f.mobOf(body)
		if w == nil || b == nil || f.mobOf(rightClaw) == nil || f.mobOf(sealedClaw) == nil {
			t.Fatalf("%d monsters", len(f.mobs))
		}
		if !w.hpHeld || !w.barHidden || !w.disabled || w.hasBossBar() || !b.hpHeld || !b.noDrops {
			t.Errorf("asleep: whole %+v, body %+v", w.mobExtra, b.mobExtra)
		}
		bodyHP, wholeHP = b.hp, w.hp
	})
	ts.strike(t, arena, body, blow)
	ts.instanceField(t, arena, func(f *field) {
		if b := f.mobOf(body); b.hp != bodyHP || b.fight.heldDamage != blow {
			t.Errorf("held: body %d of %d, %d damage", b.hp, bodyHP, b.fight.heldDamage)
		}
	})

	in.Schedule("releaseLeftClaw", 0)
	waitFor(t, func() (freed bool) {
		ts.instanceField(t, arena, func(f *field) { freed = f.mobOf(sealedClaw) == nil })
		return freed
	})
	waitFor(t, func() (freed bool) {
		ts.instanceField(t, arena, func(f *field) { freed = f.mobOf(leftClaw) != nil && f.mobOf(leftClaw).fight != nil })
		return freed
	})
	ts.strike(t, arena, rightClaw, 100)
	ts.instanceField(t, arena, func(f *field) {
		if w := f.mobOf(whole); w.hp != wholeHP-100 || w.barHidden {
			t.Errorf("awake: whole %d of %d, hidden %v", w.hp, wholeHP, w.barHidden)
		}
	})

	// He hides, and an altar lights; then it is broken, or burns out and he recovers.
	for _, end := range []int8{altarBroken, altarExpired} {
		wait := balrogNextHiding
		if end == altarBroken {
			wait = balrogFirstHiding
		}
		if n := later.ring(wait); n != 1 {
			t.Fatalf("%d hidings:\n%s", n, logs.String())
		}
		var altar *reactor
		var hurt int32
		ts.instanceField(t, arena, func(f *field) {
			w, b := f.mobOf(whole), f.mobOf(body)
			altar, hurt = b.fight.altar, b.hp
			if !b.disabled || !b.hpHeld || !w.invincible || altar == nil || altar.state != altarLit {
				t.Fatalf("hiding: body %+v, whole %+v, altar %+v", b.mobExtra, w.mobExtra, altar)
			}
		})
		later.ring(balrogAltarWatch) // still burning
		ts.instanceField(t, arena, func(*field) { altar.state = end })
		later.ring(balrogAltarWatch)
		ts.instanceField(t, arena, func(f *field) {
			b := f.mobOf(body)
			if b.disabled || b.hpHeld || !f.mobOf(whole).disabled || b.fight.hiding {
				t.Errorf("back: body %+v", b.mobExtra)
			}
			if recovered := b.hp > hurt || hurt == b.info.HP; recovered != (end == altarExpired) && hurt != b.info.HP {
				t.Errorf("altar %d: body went from %d to %d", end, hurt, b.hp)
			}
		})
		ts.strike(t, arena, body, 1000)
	}

	for _, part := range []int32{body, leftClaw, rightClaw} /* the body last would make him slower */ {
		ts.strike(t, arena, part, 1<<30)
	}
	waitFor(t, func() (gone bool) {
		ts.instanceField(t, arena, func(f *field) { gone = f.mobOf(whole) == nil })
		if !gone {
			time.Sleep(100 * time.Millisecond)
		}
		return gone
	})
	in.Dispose()
	if text := logs.String(); text != "" {
		t.Log(text)
	}
}

// What the event scripts do with a map's monsters, reactors and drops.
func TestScriptMapObjectsLive(t *testing.T) {
	t.Parallel()
	g := newScriptedMaps(t, `{"0": {"event": {"0": {"type": 0, "state": 1}}},
		"1": {"event": {"0": {"type": 0, "state": 2}}}}`, map[string]string{"npc/9000000.js": steps(
		// 0: monsters
		`var Point = Java.type('java.awt.Point');
		map.killAllMonsters();
		var quiet = cm.getMonsterLifeFactory(100100); quiet.disableDrops(); map.spawnMonsterOnGroundBelow(quiet, new Point(40, 50));
		map.spawnMonsterWithEffect(cm.getMonsterLifeFactory(100100), 15, new Point(60, 50));
		var one = map.getMonsters().get(0); see(one.getHp() > 0); one.heal(5, 0); see(map.countMonsters());
		see(map.countAlivePlayers());`,
		// 1: reactors and what moves
		`var box = map.getReactorByName("box"); box.setState(1); see(map.getReactorByName("box").getState());
		box.setEventState(0); box.setState(0);
		var List = Java.type('java.util.ArrayList'), all = new List(); all.add(box); map.shuffleReactors(all);
		see(all.size()); map.moveEnvironment("gate", 1); map.toggleEnvironment("gate"); map.toggleEnvironment("gate");`,
		// 2: drops
		`var Item = Java.type('client.inventory.Item'), item = new Item(4000000, 0, 1); item.setQuantity(3);
		see(item.getQuantity()); var me = cm.getPlayer();
		map.spawnItemDrop(me, me, item, me.getPosition(), true, false);
		map.dropLootOf(100100, me, me.getPosition());`,
		// 3: what the world hears
		`map.broadcastBalrogVictory("Evan"); map.broadcastHorntailVictory(); map.broadcastZakumVictory();
		map.broadcastPinkBeanVictory(1); cm.getPlayer().startMapEffect("Mine", 5120000);
		see(cm.getPlayer().getJobType()); see(Java.from([1, 2]).length);`,
	)})

	said := func(what, want string) string {
		t.Helper()
		got := received(g.evan)
		if !strings.Contains(got, sayNext(keeperNPC, want)) {
			t.Fatalf("%s: want %q in%s", what, want, got)
		}
		return got
	}
	next := func(what, want string) string {
		t.Helper()
		g.evan.send(answerNPC(0, 1))
		return said(what, want)
	}
	g.evan.send(click(firstObjectID))
	said("monsters", "true 2 2")
	g.fieldOf(t, 1, func(f *field) {
		if len(f.mobs) != 2 || !f.mobs[0].noDrops || f.mobs[1].noDrops {
			t.Errorf("%d monsters", len(f.mobs))
		}
	})
	got := next("reactors", "1 1")
	gate := func(kind int32) string {
		return le16(int(opcodes.Send_FIELD_OBSTACLE_ONOFF)) + mapleString("gate") + le32(kind)
	}
	if !strings.Contains(got, gate(1)) || !strings.Contains(got, gate(2)) {
		t.Errorf("the gate:%s", got)
	}
	next("drops", "3")
	g.fieldOf(t, 1, func(f *field) {
		if !slices.ContainsFunc(f.drops, func(d *drop) bool { return d.id == 4000000 && d.item.Quantity == 3 && d.kind == dropFree }) {
			t.Errorf("%d drops", len(f.drops))
		}
	})
	g.spouse.receiveAll(quietPeriod)
	next("news", "2 2")
	if other := received(g.spouse); !strings.Contains(other, mapleString("[Victory] Evan's party has successfully defeated the Balrog! Praise to them, they finished with 2 players alive.")) ||
		strings.Contains(other, mapleString("Mine")) {
		t.Errorf("for the world:%s", other)
	}
}

// The guild quest's register and a wedding's instance.
func TestGuildQueueLive(t *testing.T) {
	t.Parallel()
	g := newScriptedMaps(t, `{}`, map[string]string{
		"npc/9000000.js": steps(
			`var em = cm.getEventManager("Quest"), p = cm.getPlayer();
			see(em.registerGuild(p)); see(em.registerGuild(p)); see(em.getGuildQuestCount(7));
			see(em.getGuildQuestCount(8)); see(em.getGuildQuestPlace(7)); see(em.canEnterGuildQuest(p));`,
			`var em = cm.getEventManager("Quest");
			see(em.registerGuild(cm.getPlayer())); see(em.getGuildQuestPlace(8));
			see(em.cancelGuild(7)); see(em.cancelGuild(8)); see(em.getGuildQuestPlace(8));
			em.endGuildTurn(); see(em.getGuildQuestPlace(7));`,
			`var em = cm.getEventManager("Wedding"); em.startInstance(cm.getPlayer());
			see(cm.getPlayer().getEventInstance().getName());`,
		),
		"event/Quest.js": `function init() {}
			function setup(level, lobby) { return em.newInstance("Quest" + lobby); }
			function afterSetup(eim) {}
			function playerEntry(eim, player) {}
			function cancelSchedule() {}`,
		"event/Wedding.js": `function init() {}
			function setup(level, lobby) { var eim = em.newMarriage("Wedding" + lobby); eim.initializeGiftItems(); return eim; }
			function afterSetup(eim) {}
			function playerEntry(eim, player) {}
			function cancelSchedule() {}`,
	})
	hub := g.social()
	join := func(guild int32) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hub.guilds[guild] = &socialGuild{id: guild, members: []*guildMember{{id: 200}}}
		hub.guildByChar[200] = guild
	}

	join(7)
	g.evan.send(click(firstObjectID))
	got := received(g.evan)
	// Registering calls the guild in at once: place 1 on channel 1.
	notice := le16(int(opcodes.Send_GUILD_OPERATION)) + "4c" + "00" + le32(1)
	for _, want := range []string{notice, sayNext(keeperNPC, "true false -1 1 0 1")} {
		if !strings.Contains(got, want) {
			t.Errorf("register: want %s in %s", want, got)
		}
	}
	join(8)
	g.evan.send(answerNPC(0, 1))
	got = received(g.evan)
	// The second waits, and leaves the line; the first cannot, as it is its turn.
	for _, want := range []string{le16(int(opcodes.Send_GUILD_OPERATION)) + "4c" + "00" + le32(2),
		sayNext(keeperNPC, "true 1 false true -1 -1")} {
		if !strings.Contains(got, want) {
			t.Errorf("waiting: want %s in %s", want, got)
		}
	}
	g.evan.send(answerNPC(0, 1))
	got = received(g.evan)
	if !strings.Contains(got, sayNext(keeperNPC, "Wedding0")) && !strings.Contains(got, sayNext(keeperNPC, "Wedding1")) {
		t.Errorf("no wedding:%s", got)
	}
}

func TestPartyQuestData(t *testing.T) {
	assets, scripts := tutorquestData(t)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	loaded, err := OpenAssets(assets, quiet)
	if err != nil {
		t.Fatal(err)
	}
	game, err := WithNPCs(loaded, assets, scripts, quiet)
	if err != nil {
		t.Fatal(err)
	}
	// the party quest of Kerning City
	ranks := game.book.PartyQuestRanks(1200)
	if len(ranks) < 2 || ranks[0].Name == "" || len(ranks[0].Conditions) == 0 {
		t.Errorf("ranks of 1200: %+v", ranks)
	}
	if npc := game.book.StartNPC(1200); npc <= 0 {
		t.Errorf("who starts 1200: %d", npc)
	}
	if game.book.PartyQuestRanks(1) != nil || game.book.StartNPC(32000) != -1 {
		t.Error("there is no such quest")
	}
}

// Horntail, as server/maps/MapleMap.java spawnHorntailOnGroundBelow has him.
func TestHorntailLive(t *testing.T) {
	const lair, blow = 240060200, 1000
	ts, ce, logs, later := eventWorld(t, 100000000)
	em := ce.events.Manager("HorntailBattle")
	if !em.Start(script.EventStart{Lobby: -1, Player: ce.PlayerByID(200), Difficulty: 1}) {
		t.Fatalf("did not start:\n%s", logs.String())
	}
	in := ce.PlayerByID(200).Player.(script.EventHost).EventInstance()
	in.Map(lair).(script.MonsterTender).SpawnHorntail(script.Point{X: 71, Y: 260})

	var wholeHP int32
	ts.instanceField(t, lair, func(f *field) {
		whole, intro := f.mobOf(horntail), f.mobOf(summonHorntail)
		if whole == nil || intro == nil || f.mobOf(horntailHeadA) == nil || f.mobOf(horntailTail) == nil {
			t.Fatalf("%d monsters", len(f.mobs))
		}
		if whole.parent != intro || !whole.restores || f.mobOf(horntailTail).whole != whole {
			t.Errorf("not tied together: %+v", whole.mobExtra)
		}
		wholeHP = whole.hp
	})
	if n := later.ring(time.Second); n != 1 {
		t.Fatalf("%d intros to end", n)
	}
	ts.strike(t, lair, horntail, blow) // its own HP comes back
	ts.strike(t, lair, horntailTail, blow)
	ts.instanceField(t, lair, func(f *field) {
		if f.mobOf(summonHorntail) != nil {
			t.Error("the intro is still there")
		}
		if got := f.mobOf(horntail).hp; got != wholeHP-blow {
			t.Errorf("the whole has %d of %d", got, wholeHP)
		}
	})
	for id := int32(horntailHeadA); id <= horntailTail; id++ {
		ts.strike(t, lair, id, 1<<30)
	}
	waitFor(t, func() (dead bool) {
		ts.instanceField(t, lair, func(f *field) { dead = len(f.mobs) == 0 })
		return dead
	})
	in.Dispose()
}
