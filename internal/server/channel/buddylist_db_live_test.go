package channel

import (
	"context"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// BuddylistModifyHandler.java mode 1, of someone who is not on: a full list and one that
// has the asker already are read from the database.
func TestBuddyAbsent(t *testing.T) {
	db := openTestDB(t)
	account, id := addThrowaway(t, db)
	_, other := addThrowaway(t, db)
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(),
			"DELETE FROM buddies WHERE characterid IN (?, ?) OR buddyid IN (?, ?)", id, other, id, other)
	})
	name := characterRow(t, db, other)["name"]
	ts := startServer(t, db, testMaps, fakeData{}, nil)
	c, _ := ts.enter(t, account, id)
	c.receiveAll(quietPeriod)
	add := func(who string) []string { return sends(c, req(opcodes.Recv_BUDDYLIST_MODIFY, int8(1), who, "g")) }
	capacity := func(n int) {
		t.Helper()
		if _, err := db.sql.ExecContext(t.Context(), "UPDATE characters SET buddyCapacity = ? WHERE id = ?", n, other); err != nil {
			t.Fatal(err)
		}
	}
	rows := func() (n int) {
		t.Helper()
		err := db.sql.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM buddies WHERE characterid = ? AND pending = 1", other).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	if got := add("zznobody"); len(got) != 1 || got[0] != popupText(`A character called "zznobody" does not exist`) {
		t.Errorf("unknown: %v", got)
	}
	capacity(0)
	if got := add(name); len(got) != 1 || got[0] != popupText(`"`+name+`"'s Buddylist is full`) || rows() != 0 {
		t.Errorf("full: %v", got)
	}
	capacity(20)
	add(name)
	listed := read(t, ts, id, func(p *Player) bool { return p.buddy(other) != nil && p.buddy(other).Channel == -1 })
	if !listed || rows() != 1 {
		t.Fatalf("listed %v, %d requests stored", listed, rows())
	}
	// their list has the asker already: no second request, and its being full does not matter
	sends(c, req(opcodes.Recv_BUDDYLIST_MODIFY, int8(3), other))
	capacity(0)
	add(name)
	if rows() != 1 || !read(t, ts, id, func(p *Player) bool { return p.buddy(other) != nil }) {
		t.Errorf("asked again: %d requests", rows())
	}
}
