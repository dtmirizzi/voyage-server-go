package channel

import (
	"context"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// coverage_misc_test.go — coverage for misc2.go and transfers.go.

// ---- transfers.go ----

// transferStore wraps fakeStore to control transfer-history responses.
type transferStore struct {
	*fakeStore
	namePending, nameRecent   bool
	worldPending, worldRecent bool
}

// TestNotesDB tests Notes on the DB.
func TestNotesDB(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	name := "TestNoteUser"
	_, err := db.sql.ExecContext(ctx,
		"INSERT INTO notes (`to`, `from`, message, timestamp, fame, deleted) VALUES (?, 'Sender', 'Hello', 1700000000000, 1, 0)", name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.sql.ExecContext(context.Background(), "DELETE FROM notes WHERE `to` = ?", name)
	})
	notes, err := db.Notes(ctx, name)
	if err != nil || len(notes) != 1 || notes[0].From != "Sender" || notes[0].Message != "Hello" || notes[0].Fame != 1 {
		t.Errorf("notes: %+v, %v", notes, err)
	}
	notes, err = db.Notes(ctx, "Nobody")
	if err != nil || len(notes) != 0 {
		t.Errorf("no notes: %+v, %v", notes, err)
	}
}

// TestSetLastLogoutDB tests SetLastLogout on the DB.
func TestSetLastLogoutDB(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	_, charID := addThrowaway(t, db)
	now := time.Now().Truncate(time.Second)
	if err := db.SetLastLogout(ctx, charID, now); err != nil {
		t.Fatal(err)
	}
	var loggedOut time.Time
	ok, err := db.one(ctx, []any{&loggedOut}, "SELECT lastLogoutTime FROM characters WHERE id = ?", charID)
	if err != nil || !ok {
		t.Fatalf("read back: %v, %v", ok, err)
	}
	if !loggedOut.Equal(now) {
		t.Errorf("lastLogoutTime = %v, want %v", loggedOut, now)
	}
}

// TestLoadExclusionsEmpty tests loadExclusions with no exclusions.
func TestLoadExclusionsEmpty(t *testing.T) {
	db := openTestDB(t)
	p := NewPlayer(character.New())
	p.Char.ID = -1
	if err := db.loadExclusions(t.Context(), p); err != nil {
		t.Errorf("empty exclusions: %v", err)
	}
}

// TestLoadQuestsEmpty tests loadQuests with no quests.
func TestLoadQuestsEmpty(t *testing.T) {
	db := openTestDB(t)
	p := NewPlayer(character.New())
	p.Char.ID = -1
	if err := db.loadQuests(t.Context(), p); err != nil {
		t.Errorf("empty quests: %v", err)
	}
}

// TestLoadRestEmpty tests loadRest with no data.
func TestLoadRestEmpty(t *testing.T) {
	db := openTestDB(t)
	p := NewPlayer(character.New())
	p.Char.ID, p.Char.AccountID = -1, -1
	if err := db.loadRest(t.Context(), p); err != nil {
		t.Errorf("empty rest: %v", err)
	}
}

// ---------------------------------------------------------------------------
// store.go coverage — pure functions and interface compliance
// ---------------------------------------------------------------------------

func TestLongToBytes(t *testing.T) {
	tests := []struct {
		n    int64
		want [8]byte
	}{
		{0, [8]byte{0, 0, 0, 0, 0, 0, 0, 0}},
		{1, [8]byte{0, 0, 0, 0, 0, 0, 0, 1}},
		{256, [8]byte{0, 0, 0, 0, 0, 0, 1, 0}},
		{-1, [8]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}},
		{0x123456789abcdef, [8]byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}},
	}
	for _, tc := range tests {
		got := longToBytes(tc.n)
		if got != tc.want {
			t.Errorf("longToBytes(0x%x) = %x, want %x", tc.n, got, tc.want)
		}
	}
}

func TestLongToBytesAllOnes(t *testing.T) {
	got := longToBytes(-1)
	for i, b := range got {
		if b != 0xff {
			t.Fatalf("longToBytes(-1)[%d] = 0x%02x, want 0xff", i, b)
		}
	}
}

func TestLongToBytesMax(t *testing.T) {
	got := longToBytes(0x7fffffffffffffff)
	if got[0] != 0x7f || got[7] != 0xff {
		t.Fatalf("longToBytes(max) = %x", got)
	}
}

func TestCharacterUpdateGetters(t *testing.T) {
	u := characterUpdate{id: 42, query: "UPDATE test", args: []any{1, "two", 3.0}}
	if id := u.CharacterID(); id != 42 {
		t.Fatalf("CharacterID() = %d, want %d", id, 42)
	}
	q, a := u.Statement()
	if q != "UPDATE test" {
		t.Fatalf("Statement() query = %q", q)
	}
	if len(a) != 3 || a[0] != 1 || a[1] != "two" || a[2] != 3.0 {
		t.Fatalf("Statement() args = %v", a)
	}
}

func TestCharacterUpdateNoArgs(t *testing.T) {
	u := characterUpdate{id: 5, query: "DELETE FROM test"}
	if u.CharacterID() != 5 {
		t.Fatalf("CharacterID = %d", u.CharacterID())
	}
	q, a := u.Statement()
	if q != "DELETE FROM test" || a != nil {
		t.Fatalf("Statement = (%q, %v)", q, a)
	}
}

func TestCharacterUpdateZeroValue(t *testing.T) {
	var u characterUpdate
	if id := u.CharacterID(); id != 0 {
		t.Fatalf("zero CharacterID = %d", id)
	}
	q, a := u.Statement()
	if q != "" || a != nil {
		t.Fatalf("zero Statement = (%q, %v)", q, a)
	}
}

func TestNoteStruct(t *testing.T) {
	n := Note{
		ID:      123,
		From:    "Sender",
		Message: "Hello",
		SentAt:  1700000000000,
		Fame:    5,
	}
	if n.ID != 123 || n.From != "Sender" || n.Message != "Hello" || n.SentAt != 1700000000000 || n.Fame != 5 {
		t.Fatalf("Note struct mismatch: %+v", n)
	}
}

func TestStoreInterface(t *testing.T) {
	var _ Store = (*fakeStore)(nil)
	store := newFakeStore()
	ctx := context.Background()

	state, since, err := store.AccountLoginState(ctx, 1)
	if err != nil {
		t.Fatalf("AccountLoginState: %v", err)
	}
	if state != 0 || since.Valid {
		t.Fatalf("expected zero state, got %v / %+v", state, since)
	}

	if err := store.SetLoginState(ctx, 1, 1, testNow); err != nil {
		t.Fatalf("SetLoginState: %v", err)
	}
	if err := store.ClearLoginState(ctx, 1); err != nil {
		t.Fatalf("ClearLoginState: %v", err)
	}

	p, err := store.Player(ctx, 1)
	if err != nil {
		t.Fatalf("Player(1): %v", err)
	}
	if p == nil || p.Char.Name != "Admin" {
		t.Fatalf("Player(1) = %v", p)
	}
	_, err = store.Player(ctx, 999)
	if err == nil {
		t.Fatal("expected error for nonexistent player")
	}

	notes, err := store.Notes(ctx, "Evan")
	if err != nil {
		t.Fatalf("Notes: %v", err)
	}
	if len(notes) != 2 {
		t.Fatalf("Notes count = %d, want 2", len(notes))
	}
	notes2, err := store.Notes(ctx, "Unknown")
	if err != nil || len(notes2) != 0 {
		t.Fatalf("Notes(Unknown) = %v, %v", notes2, err)
	}

	arrived, quick, err := store.TakeParcelNotice(ctx, 200)
	if err != nil {
		t.Fatalf("TakeParcelNotice: %v", err)
	}
	if !arrived || !quick {
		t.Fatalf("TakeParcelNotice = (%v, %v), want (true, true)", arrived, quick)
	}
	arrived2, _, err := store.TakeParcelNotice(ctx, 200)
	if err != nil || arrived2 {
		t.Fatalf("TakeParcelNotice second = (%v, %v)", arrived2, err)
	}

	if err := store.SetLastLogout(ctx, 1, testNow); err != nil {
		t.Fatalf("SetLastLogout: %v", err)
	}

	u := characterUpdate{id: 1, query: "UPDATE", args: []any{1}}
	if err := store.SaveCharacter(ctx, u); err != nil {
		t.Fatalf("SaveCharacter: %v", err)
	}
	if err := store.SaveProgress(ctx, u); err != nil {
		t.Fatalf("SaveProgress: %v", err)
	}
}

func TestOpenDBInvalidDSN(t *testing.T) {
	ctx := context.Background()
	_, err := OpenDB(ctx, "invalid-dsn-without-at-sign")
	if err == nil {
		t.Fatal("expected error for invalid DSN")
	}
}

func TestNewFakeStoreMisc(t *testing.T) {
	fs := newFakeStore()
	_ = fs.misc
	u := characterUpdate{id: 100}
	if u.CharacterID() != 100 {
		t.Fatalf("CharacterID = %d", u.CharacterID())
	}
}

func TestStoreStateMethod(t *testing.T) {
	fs := newFakeStore()
	if s := fs.state(1); s != 0 {
		t.Fatalf("state(1) = %d", s)
	}
	_ = fs.SetLoginState(context.Background(), 1, 1, testNow)
	if s := fs.state(1); s != 1 {
		t.Fatalf("state(1) after set = %d", s)
	}
}

func TestStoreLoginHistory(t *testing.T) {
	fs := newFakeStore()
	ctx := context.Background()
	_ = fs.SetLoginState(ctx, 1, 1, testNow)
	_ = fs.SetLoginState(ctx, 1, 2, testNow.Add(time.Second))
	_ = fs.SetLoginState(ctx, 1, 3, testNow.Add(2*time.Second))

	if len(fs.history) != 3 {
		t.Fatalf("history length = %d, want 3", len(fs.history))
	}
	if fs.history[0] != 1 || fs.history[1] != 2 || fs.history[2] != 3 {
		t.Fatalf("history = %v", fs.history)
	}
}

func TestStoreSavingCallback(t *testing.T) {
	fs := newFakeStore()
	called := false
	fs.saving = func(u characterUpdate) {
		called = true
		if u.CharacterID() != 42 {
			t.Fatalf("unexpected character id %d", u.CharacterID())
		}
	}
	_ = fs.SaveCharacter(context.Background(), characterUpdate{id: 42, query: "UPDATE"})
	if !called {
		t.Fatal("saving callback was not called")
	}
}

func TestStorePlayerNotFound(t *testing.T) {
	store := newFakeStore()
	_, err := store.Player(context.Background(), 99999)
	if err == nil {
		t.Fatal("expected error for nonexistent player")
	}
}

func TestStoreAccountLoginStateWithTime(t *testing.T) {
	fs := newFakeStore()
	fs.since[1] = testNow
	fs.states[1] = 1
	state, since, err := fs.AccountLoginState(context.Background(), 1)
	if err != nil {
		t.Fatalf("AccountLoginState: %v", err)
	}
	if state != 1 || !since.Valid || since.Time != testNow {
		t.Fatalf("got state=%d, since=%+v", state, since)
	}
}

func TestStoreCheckingChannel(t *testing.T) {
	fs := newFakeStore()
	ch := make(chan struct{}, 1)
	fs.checking = ch
	done := make(chan struct{})
	go func() {
		_, _, _ = fs.AccountLoginState(context.Background(), 1)
		close(done)
	}()
	<-ch
	ch <- struct{}{}
	<-done
}
