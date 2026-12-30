package channel

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The guild's board, on a database. The guild's number is one that no guild has.
func TestGuildBoardRows(t *testing.T) {
	db := openTestDB(t)
	const guild = 2_000_000_000
	clean := func() {
		ctx := context.Background()
		_, _ = db.sql.ExecContext(ctx, "DELETE r FROM bbs_replies r JOIN bbs_threads t USING(threadid) WHERE t.guildid = ?", guild)
		_, _ = db.sql.ExecContext(ctx, "DELETE FROM bbs_threads WHERE guildid = ?", guild)
	}
	clean()
	t.Cleanup(clean)
	d := newDuo(t, fakeData{}, newMobMap(1), func(p *Player) {
		p.Char.GuildID, p.Char.GuildRank = guild, 5
		if p.Char.ID == 200 {
			p.Char.GuildRank = 1
		}
	})
	misc2Of(d.Server).db = db.sql
	bbs := func(c *testClient, parts ...any) []string { return sends(c, req(opcodes.Recv_BBS_OPERATION, parts...)) }
	// a thread: mode 0, whether it changes one, its number if so, notice, title, text, icon
	write := func(c *testClient, notice int8, title, text string, icon int32) []string {
		return bbs(c, int8(0), int8(0), notice, title, text, icon)
	}
	edit := func(c *testClient, id int32, title string) []string {
		return bbs(c, int8(0), int8(1), id, int8(0), title, "changed", int32(1))
	}
	threads := func() (all []string) {
		rows, err := db.sql.QueryContext(t.Context(), "SELECT CONCAT(localthreadid, ':', name, ':', replycount) FROM bbs_threads WHERE guildid = ? ORDER BY localthreadid", guild)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			all = append(all, s)
		}
		return all
	}
	board := wire(packet.NewOpcodeWriter(opcodes.Send_GUILD_BBS_PACKET))
	if got := bbs(d.spouse, int8(2), int32(0)); !slices.Equal(got, []string{board + "06" + "00" + "00000000" + "00000000"}) {
		t.Errorf("an empty board: %v", got)
	}
	// icons above 3 are cash items that the writer must have
	write(d.spouse, 0, "nope", "x", 4)
	write(d.spouse, 0, "nope", "x", 0x64)
	write(d.spouse, 1, "rules", "be kind", 0)
	got := write(d.spouse, 0, strings.Repeat("t", 30), "hello", 2)
	if len(got) != 1 || !strings.HasPrefix(got[0], board+"0701000000") {
		t.Errorf("the new thread is shown: %v", got)
	}
	long := "1:" + strings.Repeat("t", 25) + ":0"
	if all := threads(); !slices.Equal(all, []string{"0:rules:0", long}) {
		t.Fatalf("threads %v", all)
	}
	if got := bbs(d.spouse, int8(2), int32(0)); len(got) != 1 || !strings.HasPrefix(got[0], board+"0601") {
		t.Errorf("a board with a notice: %v", got)
	}

	// a plain member changes and deletes only what is their own
	write(d.evan, 0, "mine", "evan's", 0)
	edit(d.spouse, 2, "taken over")
	edit(d.spouse, 1, "edited")
	edit(d.evan, 1, "by the boss")
	bbs(d.spouse, int8(1), int32(2))
	if all := threads(); !slices.Equal(all, []string{"0:rules:0", "1:by the boss:0", "2:mine:0"}) {
		t.Errorf("threads %v", all)
	}

	bbs(d.spouse, int8(4), int32(2), "a reply")
	bbs(d.spouse, int8(4), int32(99), "to nothing")
	var reply int32
	if err := db.sql.QueryRowContext(t.Context(), "SELECT r.replyid FROM bbs_replies r JOIN bbs_threads t USING(threadid) WHERE t.guildid = ?", guild).Scan(&reply); err != nil {
		t.Fatal(err)
	}
	if got := bbs(d.evan, int8(3), int32(2)); len(got) != 1 || !strings.Contains(got[0], mapleString("a reply")) {
		t.Errorf("the thread: %v", got)
	}
	bbs(d.evan, int8(5), int32(0), reply+1_000_000)
	bbs(d.evan, int8(5), int32(0), reply)
	if all := threads(); all[2] != "2:mine:0" {
		t.Errorf("after deleting the reply: %v", all)
	}
	bbs(d.evan, int8(1), int32(2))
	bbs(d.evan, int8(1), int32(99))
	if all := threads(); len(all) != 2 {
		t.Errorf("after deleting: %v", all)
	}
}

// dropFrom sets the things of an entry down in a row that is centered on the place given.
func TestReactorDropFrom(t *testing.T) {
	t.Parallel()
	g := newReactorGame(t, `{"0": {"event": {"0": {"type": 0, "state": 0}}}}`, 0, "")
	g.change(t, 200, func(p *Player) {
		f, r := p.session.reactorHere(g.oid)
		(&reactorScript{p.session, f, r}).DropFrom(script.ReactorDropFrom{X: 50, Y: 90, Entries: []script.DropEntry{
			{ItemID: 0, Quantity: 25, Chance: 1000000}, {ItemID: 2000000, Quantity: 3, Chance: 1000000},
			{ItemID: 1002001, Quantity: 1, Chance: 1000000}, {ItemID: 2000001, Quantity: 1, Chance: 0},
		}})
	})
	g.fieldOf(t, 1, func(f *field) {
		if len(f.drops) != 3 {
			t.Fatalf("%d drops", len(f.drops))
		}
		var at []int
		var meso int32
		var potions, hats int
		for _, d := range f.drops {
			at = append(at, int(d.at.X))
			if d.item == nil {
				meso = d.id
			} else if d.item.ItemID == 2000000 {
				potions = int(d.item.Quantity)
			} else if d.item.Equip != nil && d.item.ItemID == 1002001 {
				hats++
			}
			if d.owner != 200 || d.dropper != g.oid {
				t.Errorf("drop %+v", d)
			}
		}
		slices.Sort(at)
		if !slices.Equal(at, []int{14, 39, 64}) || meso != 25 || potions != 3 || hats != 1 {
			t.Errorf("at %v: %d mesos, %d potions, %d hats", at, meso, potions, hats)
		}
	})
}
