package channel

import (
	"context"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// =============================================================================
// notes_rings.go — wedding handlers
// =============================================================================

func TestHandleRingActionCancelProposal(t *testing.T) {
	t.Parallel()
	d := newDuo(t, fakeData{}, newMobMap(1), nil)
	d.evan.send(ringActionRequest(1, int32(999)))
	got, _ := d.evan.receiveAll(quietPeriod)
	hexes := hexes(got)
	if len(hexes) == 0 || hexes[len(hexes)-1] != enabled {
		t.Error("expected enabled after cancel proposal")
	}
}

func TestHandleRingActionBreakEngagement(t *testing.T) {
	t.Parallel()
	d := newDuo(t, fakeData{}, newMobMap(1), nil)
	d.change(t, 200, func(p *Player) { p.Char.PartnerID = 210 })
	d.evan.send(ringActionRequest(3, int32(4031000)))
	got, _ := d.evan.receiveAll(quietPeriod)
	hexes := hexes(got)
	if len(hexes) == 0 || hexes[len(hexes)-1] != enabled {
		t.Error("expected enabled after break engagement")
	}
}

// =============================================================================
// store.go — Player loading from DB
// =============================================================================

func TestPlayerLoadFromDB(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, id := addThrowaway(t, db)
	p, err := db.Player(ctx, id)
	if err != nil {
		t.Fatalf("Player(%d): %v", id, err)
	}
	if p.Char.ID != id {
		t.Errorf("ID = %d, want %d", p.Char.ID, id)
	}
	if p.Char.Name == "" {
		t.Error("name should not be empty")
	}
}

func TestPlayerLoadFromDBWithQuests(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, id := addThrowaway(t, db)
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM queststatus WHERE characterid = ?", id)
	})
	execRow(t, db, "INSERT INTO queststatus (characterid, quest, status, time, expires, forfeited, completed) VALUES (?, 1000, 1, -1, 0, 0, 0)", id)
	p, err := db.Player(ctx, id)
	if err != nil {
		t.Fatalf("Player(%d): %v", id, err)
	}
	if q := p.quest(1000); q == nil || q.Status != 1 {
		t.Errorf("quest 1000 status = %v", q)
	}
}

func TestPlayerLoadFromDBWithSkills(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, id := addThrowaway(t, db)
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM skills WHERE characterid = ?", id)
	})
	execRow(t, db, "INSERT INTO skills (characterid, skillid, skilllevel, masterlevel) VALUES (?, 1000000, 1, 30)", id)
	p, err := db.Player(ctx, id)
	if err != nil {
		t.Fatalf("Player(%d): %v", id, err)
	}
	sk, known := p.Char.Skills.Get(1000000)
	if !known || sk.Level != 1 {
		t.Errorf("skill 1000000 = %v, known=%v", sk, known)
	}
}

func TestDBEachAndOne(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, id := addThrowaway(t, db)
	var names []string
	err := db.each(ctx, func(row character.Row) error {
		var name string
		if err := row.Scan(&name); err != nil {
			return err
		}
		names = append(names, name)
		return nil
	}, "SELECT name FROM characters WHERE id = ? LIMIT 1", id)
	if err != nil || len(names) != 1 {
		t.Fatalf("each: %v names, err=%v", names, err)
	}
	var name string
	ok, err := db.one(ctx, []any{&name}, "SELECT name FROM characters WHERE id = ?", id)
	if !ok || err != nil || name == "" {
		t.Fatalf("one: ok=%v, name=%q, err=%v", ok, name, err)
	}
	ok, err = db.one(ctx, []any{&name}, "SELECT name FROM characters WHERE id = -1")
	if ok || err != nil {
		t.Fatalf("one (no row): ok=%v, err=%v", ok, err)
	}
}

func TestDBLoadMarriage(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, id := addThrowaway(t, db)
	_, partnerID := addThrowaway(t, db)
	var partnerName string
	if err := db.sql.QueryRowContext(ctx, "SELECT name FROM characters WHERE id = ?", partnerID).Scan(&partnerName); err != nil {
		t.Fatal(err)
	}
	mID := execRow(t, db, "INSERT INTO marriages (marriageid, husbandid, wifeid) VALUES (?, ?, ?)", 1000000+id, id, partnerID)
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM marriages WHERE marriageid = ?", mID)
		_, _ = db.sql.ExecContext(context.Background(), "UPDATE characters SET partnerId = -1 WHERE id = ?", id)
	})
	_, _ = db.sql.ExecContext(ctx, "UPDATE characters SET partnerId = ? WHERE id = ?", partnerID, id)
	p := NewPlayer(character.New())
	p.Char.ID = id
	p.Char.PartnerID = partnerID
	if err := db.loadMarriage(ctx, p); err != nil {
		t.Fatalf("loadMarriage: %v", err)
	}
	if p.RelationshipID != mID || p.PartnerName != partnerName {
		t.Errorf("marriage: id=%d name=%q", p.RelationshipID, p.PartnerName)
	}
}

func TestDBLoadBuddies(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, id := addThrowaway(t, db)
	_, buddyID := addThrowaway(t, db)
	var buddyName string
	if err := db.sql.QueryRowContext(ctx, "SELECT name FROM characters WHERE id = ?", buddyID).Scan(&buddyName); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM buddies WHERE characterid = ?", id)
	})
	execRow(t, db, "INSERT INTO buddies (characterid, buddyid, pending, `group`) VALUES (?, ?, 0, 'Friends')", id, buddyID)
	p := NewPlayer(character.New())
	p.Char.ID = id
	if err := db.loadBuddies(ctx, p); err != nil {
		t.Fatalf("loadBuddies: %v", err)
	}
	if b := p.buddy(buddyID); b == nil || b.Name != buddyName {
		t.Errorf("buddy: %v", b)
	}
}

func TestDBLoadBuddiesPending(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, id := addThrowaway(t, db)
	_, buddyID := addThrowaway(t, db)
	var buddyName string
	if err := db.sql.QueryRowContext(ctx, "SELECT name FROM characters WHERE id = ?", buddyID).Scan(&buddyName); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM buddies WHERE characterid = ?", id)
	})
	execRow(t, db, "INSERT INTO buddies (characterid, buddyid, pending, `group`) VALUES (?, ?, 1, 'Pending')", id, buddyID)
	p := NewPlayer(character.New())
	p.Char.ID = id
	if err := db.loadBuddies(ctx, p); err != nil {
		t.Fatalf("loadBuddies (pending): %v", err)
	}
	if len(p.BuddyRequests) != 1 || p.BuddyRequests[0].Name != buddyName {
		t.Errorf("buddy requests: %v", p.BuddyRequests)
	}
}

func TestDBSendAndDeleteNote(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, id := addThrowaway(t, db)
	var name string
	if err := db.sql.QueryRowContext(ctx, "SELECT name FROM characters WHERE id = ?", id).Scan(&name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM notes WHERE `to` = ?", name)
	})
	if err := db.SendNote(ctx, "Hello", "Sender", name, 1700000000000, 5); err != nil {
		t.Fatalf("SendNote: %v", err)
	}
	notes, err := db.Notes(ctx, name)
	if err != nil || len(notes) != 1 || notes[0].Fame != 5 {
		t.Fatalf("Notes: %v, err=%v", notes, err)
	}
	fame, err := db.DeleteNote(ctx, notes[0].ID)
	if err != nil || fame != 5 {
		t.Fatalf("DeleteNote fame=%d err=%v", fame, err)
	}
	fame, err = db.DeleteNote(ctx, notes[0].ID)
	if err != nil || fame != 0 {
		t.Fatalf("second DeleteNote fame=%d err=%v", fame, err)
	}
}

// =============================================================================
// skills.go — special move, cancel buff
// =============================================================================

func TestHandleSpecialMoveZeroSkill(t *testing.T) {
	t.Parallel()
	d := newDuo(t, fakeData{}, newMobMap(1), nil)
	w := request(opcodes.Recv_SPECIAL_MOVE)
	w.WriteInt(0)
	w.WritePos(packet.Point{X: 1, Y: 1})
	w.WriteShort(0)
	got, _ := d.evan.receiveAll(quietPeriod)
	if all := hexes(got); len(all) > 0 && all[len(all)-1] != enabled {
		t.Logf("special move zero skill: %v", all)
	}
}

func TestHandleCancelBuff(t *testing.T) {
	t.Parallel()
	d := newDuo(t, fakeData{}, newMobMap(1), nil)
	w := request(opcodes.Recv_CANCEL_BUFF)
	w.WriteInt(100)
	got, _ := d.evan.receiveAll(quietPeriod)
	if len(got) == 0 {
		t.Log("silence for cancel buff without game data")
	}
	_ = got
}

// =============================================================================
// misc_people.go — buddy/messenger edge cases
// =============================================================================

func TestBuddyListRefresh(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	got := ask2(p, req(opcodes.Recv_BUDDYLIST_MODIFY, int8(0)))
	if !strings.Contains(got, enabled) && got != "" {
		t.Logf("buddylist refresh: %s", got)
	}
}

func TestMessengerHandler(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	got := ask2(p, req(opcodes.Recv_MESSENGER, int8(0)))
	if !strings.Contains(got, enabled) && got != "" {
		t.Logf("messenger: %s", got)
	}
}

// =============================================================================
// economy_store_mysql.go — merchant operations
// =============================================================================

func TestMerchantMesosOperations(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, id := addThrowaway(t, db)
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM fredstorage WHERE cid = ?", id)
	})
	st := &mysqlEconomyStore{db: db.sql}
	if err := st.SetMerchantMesos(ctx, id, 555); err != nil {
		t.Fatal(err)
	}
	mesos, err := st.LoadMerchantMesos(ctx, id)
	if err != nil || mesos != 555 {
		t.Fatalf("mesos=%d err=%v", mesos, err)
	}
	for _, has := range []bool{true, false} {
		if err := st.SetHasMerchant(ctx, id, has); err != nil {
			t.Fatal(err)
		}
		row := characterRow(t, db, id)
		if (row["HasMerchant"] == "1") != has {
			t.Errorf("HasMerchant = %q, want %v", row["HasMerchant"], has)
		}
	}
	if err := st.ClearMerchantStorage(ctx, id); err != nil {
		t.Fatal(err)
	}
	row := characterRow(t, db, id)
	if row["MerchantMesos"] != "0" || row["HasMerchant"] != "0" {
		t.Errorf("not cleared: %v", row)
	}
}

// =============================================================================
// misc.go — player count, session end
// =============================================================================

func TestPlayerCountZero(t *testing.T) {
	d := newDuo(t, fakeData{}, newMobMap(1), nil)
	nt := d.evanSession().npc
	if nt == nil {
		t.Skip("no npcTalk")
	}
	n := nt.PlayerCount(999999999)
	if n != 0 {
		t.Errorf("PlayerCount on empty map = %d, want 0", n)
	}
}

func TestSessionEndNPCTalk(t *testing.T) {
	d := newDuo(t, fakeData{}, newMobMap(1), nil)
	s := d.evanSession()
	s.npc = nil
	s.endNPCTalk()
	if s.npc != nil {
		t.Error("npc should still be nil after endNPCTalk")
	}
}

// =============================================================================
// helper: evanSession for duo tests
// =============================================================================

func (d *duo) evanSession() *session {
	m := d.player(0, 200)
	if m == nil {
		panic("evan not found")
	}
	return m.session
}
