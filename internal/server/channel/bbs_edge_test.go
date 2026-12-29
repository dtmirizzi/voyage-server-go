package channel

import (
	"context"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// TestBBSDeleteReply tests the BBS delete reply operation (case 5).
func TestBBSDeleteReply(t *testing.T) {
	db := openTestDB(t)
	_, id := addThrowaway(t, db)
	guild := 2000000000 + id%1000000
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	misc2Of(p.Server).db = db.sql
	t.Cleanup(func() {
		ctx := context.Background()
		for _, q := range []string{
			"DELETE FROM bbs_replies WHERE threadid IN (SELECT threadid FROM bbs_threads WHERE guildid = ?)",
			"DELETE FROM bbs_threads WHERE guildid = ?",
		} {
			if _, err := db.sql.ExecContext(ctx, q, guild); err != nil {
				t.Error(err)
			}
		}
	})
	p.change(t, 200, func(p *Player) { p.Char.GuildID, p.Char.GuildRank = guild, 5 })
	ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(0), int8(0), int8(0), "title", "text", int32(1)))
	ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(4), int32(1), "reply text"))
	var replyID int32
	if err := db.sql.QueryRowContext(t.Context(),
		"SELECT r.replyid FROM bbs_replies r JOIN bbs_threads t USING(threadid) WHERE t.guildid = ?", guild).Scan(&replyID); err != nil {
		t.Fatal(err)
	}
	wantIn(t, "delete reply", ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(5), int32(1), replyID)),
		pkt(opcodes.Send_GUILD_BBS_PACKET, "07"))
}

// TestHandleBBSNilDB tests BBS when db is nil.
func TestHandleBBSNilDB(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	if got := ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(2), 0)); got != "" {
		t.Errorf("nil db BBS: expected silence, got %s", got)
	}
}

func TestCut(t *testing.T) {
	t.Parallel()
	if s := cut("hello", 10); s != "hello" {
		t.Errorf("short: %q", s)
	}
	if s := cut("hello world", 5); s != "hello" {
		t.Errorf("long: %q", s)
	}
}
