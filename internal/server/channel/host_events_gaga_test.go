package channel

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
)

type gagaFake struct {
	*fakeStore
	n atomic.Int32
}

func (g *gagaFake) RescuedGaga(context.Context, int32) (int32, error) { return g.n.Load(), nil }

func (g *gagaFake) AddRescuedGaga(context.Context, int32) error {
	g.n.Add(1)
	return nil
}

func TestRescueGagaRecordLive(t *testing.T) {
	t.Parallel()
	dir := writeScripts(t, map[string]string{"npc/1101008.js": `function start() {
		var events = cm.getPlayer().getEvents(), gaga = events.get("rescueGaga");
		var before = gaga.getCompleted(); gaga.complete();
		cm.sendOk(before + " " + events.get("rescueGaga").getCompleted() + " " + events.get("nothing"));
	}`})
	ts := npcServer(t, dir, &gagaFake{fakeStore: newFakeStore()}, nil)
	c, _ := ts.enter(t, 20, 200)
	c.send(click(oidOf(guide)))
	if got := received(c); !strings.Contains(got, mapleString("0 1 null")) {
		t.Errorf("%s", got)
	}
}

func TestRescueGagaStore(t *testing.T) {
	db := openTestDB(t)
	const nobody = 2_000_000_001
	ctx := t.Context()
	remove := func() {
		if _, err := db.sql.ExecContext(context.Background(), "DELETE FROM eventstats WHERE characterid = ?", nobody); err != nil {
			t.Error(err)
		}
	}
	remove()
	t.Cleanup(remove)
	for want := range int32(3) {
		got, err := db.RescuedGaga(ctx, nobody)
		if err != nil || got != want {
			t.Fatalf("rescued %d times, %v: want %d", got, err, want)
		}
		if err := db.AddRescuedGaga(ctx, nobody); err != nil {
			t.Fatal(err)
		}
	}
}
