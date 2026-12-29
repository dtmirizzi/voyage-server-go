package channel

import (
	"io"
	"log/slog"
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
