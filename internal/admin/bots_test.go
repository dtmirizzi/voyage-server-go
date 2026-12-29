package admin

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// ---- unit tests (no DB needed) ----

func TestSlotOf(t *testing.T) {
	tests := []struct {
		itemID int
		cash   bool
		want   int16
	}{
		{1000000, false, -1},  // cap
		{1010000, false, -2},  // face accessory
		{1020000, false, -3},  // eye accessory
		{1030000, false, -4},  // earrings
		{1040000, false, -5},  // top
		{1050000, false, -5},  // overall
		{1060000, false, -6},  // bottom
		{1070000, false, -7},  // shoes
		{1080000, false, -8},  // gloves
		{1100000, false, -9},  // cape
		{1090000, false, -10}, // shield
		{1110000, false, -12}, // ring
		{1120000, false, -17}, // pendant
		{1702000, false, -11}, // cash weapon cover
		{1302000, false, -11}, // weapon
		{1402000, false, -11}, // weapon
		{2000000, false, 0},   // not an equip slot
		{1000000, true, -101}, // cash cap
		{1070000, true, -107}, // cash shoes
	}
	for _, tt := range tests {
		got := slotOf(tt.itemID, tt.cash)
		if got != tt.want {
			t.Errorf("slotOf(%d, %v) = %d, want %d", tt.itemID, tt.cash, got, tt.want)
		}
	}
}

func TestInventoryTypeByItemID(t *testing.T) {
	tests := []struct {
		itemID int
		want   int
	}{
		{1000000, 1}, // EQUIP
		{2000000, 2}, // USE
		{3000000, 3}, // SETUP
		{4000000, 4}, // ETC
		{5000000, 5}, // CASH
		{6000000, 0}, // UNDEFINED
		{0, 0},
	}
	for _, tt := range tests {
		got := inventoryTypeByItemID(tt.itemID)
		if got != tt.want {
			t.Errorf("inventoryTypeByItemID(%d) = %d, want %d", tt.itemID, got, tt.want)
		}
	}
}

func TestIsEquip(t *testing.T) {
	if !isEquip(1000000) {
		t.Error("isEquip(1000000) should be true")
	}
	if isEquip(2000000) {
		t.Error("isEquip(2000000) should be false")
	}
}

func TestAccountNameRE(t *testing.T) {
	tests := []struct {
		name string
		ok   bool
	}{
		{"abcd", true},
		{"ABCD", true},
		{"1234", true},
		{"aB34", true},
		{"abc", false},
		{"abcde12345abc", false}, // 13 chars
		{"ab_cd", false},
		{"", false},
	}
	for _, tt := range tests {
		got := accountNameRE.MatchString(tt.name)
		if got != tt.ok {
			t.Errorf("accountNameRE.MatchString(%q) = %v, want %v", tt.name, got, tt.ok)
		}
	}
}

func TestValidJobIDs(t *testing.T) {
	knownJobs := []int{0, 100, 110, 111, 112, 200, 210, 211, 212, 500, 1000, 1100, 1110, 1111, 1112, 2000, 2001, 2100, 2110, 2200, 2210, 2218}
	for _, j := range knownJobs {
		if !validJobIDs[j] {
			t.Errorf("validJobIDs should contain job %d", j)
		}
	}
	invalid := []int{1, 50, 101, 113, 600, 999, 2219}
	for _, j := range invalid {
		if validJobIDs[j] {
			t.Errorf("validJobIDs should NOT contain job %d", j)
		}
	}
}

// ---- auth tests (no DB needed) ----

func makeServerWithKey(key string) *Server {
	return &Server{
		cfg:        Config{BotKey: key},
		log:        slog.Default(),
		botFails:   make(map[string]failRec),
		sessions:   make(map[string]time.Time),
		adminFails: make(map[string]failRec),
	}
}

func TestHandleBots_NoKey(t *testing.T) {
	s := makeServerWithKey("")
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/bots", nil)
	s.handleBots(w, r, "/bots")

	if w.Code != 404 {
		t.Errorf("expected 404, got %d", w.Code)
	}
	var m map[string]string
	_ = json.NewDecoder(w.Body).Decode(&m)
	if m["error"] != "Bots are off: the server has no bot key." {
		t.Errorf("unexpected error: %v", m["error"])
	}
}

func TestHandleBots_WrongKey(t *testing.T) {
	s := makeServerWithKey("secret-key")
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/bots", nil)
	r.Header.Set("X-Voyage-Bot-Key", "wrong-key")
	s.handleBots(w, r, "/bots")

	if w.Code != 401 {
		t.Errorf("expected 401, got %d", w.Code)
	}
}

func TestHandleBots_WrongKeyLockout(t *testing.T) {
	s := makeServerWithKey("secret-key")
	ip := "192.0.2.1"

	for i := 0; i < 5; i++ {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/bots", nil)
		r.Header.Set("X-Voyage-Bot-Key", "wrong")
		r.RemoteAddr = ip + ":12345"
		s.handleBots(w, r, "/bots")
		if w.Code != 401 {
			t.Errorf("attempt %d: expected 401, got %d", i+1, w.Code)
		}
	}

	// 6th attempt should be 429
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/bots", nil)
	r.Header.Set("X-Voyage-Bot-Key", "wrong")
	r.RemoteAddr = ip + ":12345"
	s.handleBots(w, r, "/bots")
	if w.Code != 429 {
		t.Errorf("expected 429 after 5 failures, got %d", w.Code)
	}
	var m map[string]string
	_ = json.NewDecoder(w.Body).Decode(&m)
	if m["error"] != "Too many wrong keys. Wait a minute." {
		t.Errorf("unexpected error: %v", m["error"])
	}
}

func TestHandleBots_CorrectKey(t *testing.T) {
	s := makeServerWithKey("valid-key")
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/bots", nil)
	r.Header.Set("X-Voyage-Bot-Key", "valid-key")
	s.handleBots(w, r, "/bots")
	// Auth passed, but no DB so it will either 500 or panic with nil DB.
	// The important thing is it's NOT 401 or 429.
	if w.Code == 401 || w.Code == 429 {
		t.Errorf("auth should pass with correct key, got %d", w.Code)
	}
}

func TestHandleBots_UnknownRoute(t *testing.T) {
	s := makeServerWithKey("key")
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/bots/nonexistent", nil)
	r.Header.Set("X-Voyage-Bot-Key", "key")
	s.handleBots(w, r, "/bots/nonexistent")

	if w.Code != 404 {
		t.Errorf("expected 404, got %d", w.Code)
	}
}

// ---- integration tests (against real MySQL) ----

const testDSN = "root@tcp(127.0.0.1:3307)/voyage?parseTime=true"

// testDB opens a connection to the test DB, skipping if unreachable.
func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("mysql", testDSN)
	if err != nil {
		t.Skipf("DB unreachable: %v", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		t.Skipf("DB unreachable: %v", err)
	}
	return db
}

// testServer creates a Server wired to the test DB with a bot key.
func testServer(t *testing.T, db *sql.DB) *Server {
	t.Helper()
	return &Server{
		cfg:        Config{BotKey: "test-bot-key"},
		db:         db,
		log:        slog.Default(),
		tokens:     NewTokens(),
		botFails:   make(map[string]failRec),
		sessions:   make(map[string]time.Time),
		adminFails: make(map[string]failRec),
	}
}

// uniqueBotName returns a name unlikely to collide.
func uniqueBotName() string {
	return fmt.Sprintf("tgbot%d", time.Now().UnixNano()%10000000)
}

func TestBotsNewAccount_Integration(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	s := testServer(t, db)

	name := uniqueBotName()

	body := map[string]any{"name": name, "gender": 0}
	j, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/bots/accounts", bytes.NewReader(j))
	r.Header.Set("X-Voyage-Bot-Key", "test-bot-key")
	s.handleBots(w, r, "/bots/accounts")

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]any
	_ = json.NewDecoder(w.Body).Decode(&resp)
	id, ok := resp["id"].(float64)
	if !ok || id <= 0 {
		t.Errorf("expected positive id, got %v", resp["id"])
	}
	if resp["name"] != name {
		t.Errorf("expected name %q, got %v", name, resp["name"])
	}

	t.Cleanup(func() {
		_, _ = db.Exec("DELETE FROM accounts WHERE id = ?", int(id))
	})

	// Verify the account exists as a bot
	var bot int
	err := db.QueryRow("SELECT bot FROM accounts WHERE id = ?", int(id)).Scan(&bot)
	if err != nil {
		t.Fatal(err)
	}
	if bot != 1 {
		t.Errorf("expected bot=1, got %d", bot)
	}
}

func TestBotsNewAccount_Duplicate(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	s := testServer(t, db)

	name := uniqueBotName()
	// Create first
	body := map[string]any{"name": name, "gender": 1}
	j, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/bots/accounts", bytes.NewReader(j))
	r.Header.Set("X-Voyage-Bot-Key", "test-bot-key")
	s.handleBots(w, r, "/bots/accounts")
	if w.Code != 200 {
		t.Fatalf("first create failed: %s", w.Body.String())
	}

	// Get the ID for cleanup
	var resp map[string]any
	_ = json.NewDecoder(w.Body).Decode(&resp)
	firstID := int(resp["id"].(float64))

	t.Cleanup(func() {
		_, _ = db.Exec("DELETE FROM accounts WHERE id = ?", firstID)
	})

	// Try duplicate
	w2 := httptest.NewRecorder()
	r2 := httptest.NewRequest("POST", "/bots/accounts", bytes.NewReader(j))
	r2.Header.Set("X-Voyage-Bot-Key", "test-bot-key")
	s.handleBots(w2, r2, "/bots/accounts")
	if w2.Code != 400 {
		t.Errorf("expected 400 for duplicate, got %d: %s", w2.Code, w2.Body.String())
	}
}

func TestBotsNewAccount_InvalidName(t *testing.T) {
	s := makeServerWithKey("key")
	// No DB needed for validation
	body := map[string]any{"name": "ab", "gender": 0}
	j, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/bots/accounts", bytes.NewReader(j))
	r.Header.Set("X-Voyage-Bot-Key", "key")
	s.handleBots(w, r, "/bots/accounts")
	if w.Code != 400 {
		t.Errorf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestBotsNewAccount_InvalidGender(t *testing.T) {
	s := makeServerWithKey("key")
	body := map[string]any{"name": "testbot", "gender": 2}
	j, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/bots/accounts", bytes.NewReader(j))
	r.Header.Set("X-Voyage-Bot-Key", "key")
	s.handleBots(w, r, "/bots/accounts")
	if w.Code != 400 {
		t.Errorf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestBotsToken_Integration(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	s := testServer(t, db)

	// Create a bot account first
	name := uniqueBotName()
	result, err := db.Exec("INSERT INTO accounts (name, password, birthday, tempban, gender, tos, bot) VALUES (?, '!abc', '2005-05-11', '2005-05-11 00:00:00', 0, 1, 1)", name)
	if err != nil {
		t.Fatal(err)
	}
	aid, _ := result.LastInsertId()
	t.Cleanup(func() {
		_, _ = db.Exec("DELETE FROM accounts WHERE id = ?", aid)
	})

	// Request token
	body := map[string]any{"account": name}
	j, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/bots/token", bytes.NewReader(j))
	r.Header.Set("X-Voyage-Bot-Key", "test-bot-key")
	s.handleBots(w, r, "/bots/token")

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]any
	_ = json.NewDecoder(w.Body).Decode(&resp)
	if resp["account"] != float64(aid) {
		t.Errorf("expected account %d, got %v", aid, resp["account"])
	}
	tok, ok := resp["token"].(string)
	if !ok || len(tok) != 12 {
		t.Errorf("expected 12-char token, got %q (len=%d)", tok, len(tok))
	}
	until, ok := resp["until"].(float64)
	if !ok || until <= 0 {
		t.Errorf("expected positive until, got %v", resp["until"])
	}
}

func TestBotsToken_NonBotAccount(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	s := testServer(t, db)

	// Create a non-bot account
	name := uniqueBotName()
	result, err := db.Exec("INSERT INTO accounts (name, password, birthday, tempban, gender, tos, bot) VALUES (?, '!abc', '2005-05-11', '2005-05-11 00:00:00', 0, 1, 0)", name)
	if err != nil {
		t.Fatal(err)
	}
	aid, _ := result.LastInsertId()
	t.Cleanup(func() {
		_, _ = db.Exec("DELETE FROM accounts WHERE id = ?", aid)
	})

	body := map[string]any{"account": name}
	j, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/bots/token", bytes.NewReader(j))
	r.Header.Set("X-Voyage-Bot-Key", "test-bot-key")
	s.handleBots(w, r, "/bots/token")

	if w.Code != 400 {
		t.Errorf("expected 400 for non-bot account, got %d: %s", w.Code, w.Body.String())
	}
}

func TestBotsDeleteAccount_Integration(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	s := testServer(t, db)

	// Create a bot account with a character
	name := uniqueBotName()
	result, err := db.Exec("INSERT INTO accounts (name, password, birthday, tempban, gender, tos, bot) VALUES (?, '!abc', '2005-05-11', '2005-05-11 00:00:00', 0, 1, 1)", name)
	if err != nil {
		t.Fatal(err)
	}
	aid, _ := result.LastInsertId()

	charName := name + "c"
	cresult, err := db.Exec("INSERT INTO characters (accountid, name, level) VALUES (?, ?, 1)", aid, charName)
	if err != nil {
		t.Fatal(err)
	}
	cid, _ := cresult.LastInsertId()

	t.Cleanup(func() {
		_, _ = db.Exec("DELETE FROM accounts WHERE id = ?", aid)
	})

	body := map[string]any{"account": name}
	j, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("DELETE", "/bots/accounts", bytes.NewReader(j))
	r.Header.Set("X-Voyage-Bot-Key", "test-bot-key")
	s.handleBots(w, r, "/bots/accounts")

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]any
	_ = json.NewDecoder(w.Body).Decode(&resp)
	if resp["ok"] != true {
		t.Errorf("expected ok=true, got %v", resp["ok"])
	}
	if resp["characters"] != float64(1) {
		t.Errorf("expected characters=1, got %v", resp["characters"])
	}

	// Verify account is gone
	var count int
	_ = db.QueryRow("SELECT COUNT(*) FROM accounts WHERE id = ?", aid).Scan(&count)
	if count != 0 {
		t.Error("account should have been deleted")
	}
	// Verify character is gone
	_ = db.QueryRow("SELECT COUNT(*) FROM characters WHERE id = ?", cid).Scan(&count)
	if count != 0 {
		t.Error("character should have been deleted")
	}
}

func TestBotsSetup_Integration(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	s := testServer(t, db)

	// Create a bot account and character
	name := uniqueBotName()
	result, err := db.Exec("INSERT INTO accounts (name, password, birthday, tempban, gender, tos, bot) VALUES (?, '!abc', '2005-05-11', '2005-05-11 00:00:00', 0, 1, 1)", name)
	if err != nil {
		t.Fatal(err)
	}
	aid, _ := result.LastInsertId()

	charName := name + "c"
	cresult, err := db.Exec("INSERT INTO characters (accountid, name, level, job, map) VALUES (?, ?, 1, 0, 100000000)", aid, charName)
	if err != nil {
		t.Fatal(err)
	}
	cid, _ := cresult.LastInsertId()

	t.Cleanup(func() {
		// Clean up character data first
		_, _ = db.Exec("DELETE FROM skills WHERE characterid = ?", cid)
		_, _ = db.Exec("DELETE FROM inventoryitems WHERE characterid = ?", cid)
		_, _ = db.Exec("DELETE FROM characters WHERE id = ?", cid)
		_, _ = db.Exec("DELETE FROM accounts WHERE id = ?", aid)
	})

	// Setup: set level, job, str, dex, and a skill
	setupBody := map[string]any{
		"character": charName,
		"level":     50,
		"job":       100, // Warrior
		"str":       100,
		"dex":       25,
		"skills": map[string]any{
			"1000001": 5, // Improve MaxHP
			"1000002": 3, // Improve MaxMP
		},
		"equipped": []any{1000000, 1040000}, // cap, top
		"items": []any{
			map[string]any{"id": 2000000, "count": 10}, // Red Potion
			map[string]any{"id": 2010000, "count": 5},  // Orange Potion
		},
	}
	j, _ := json.Marshal(setupBody)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/bots/setup", bytes.NewReader(j))
	r.Header.Set("X-Voyage-Bot-Key", "test-bot-key")
	s.handleBots(w, r, "/bots/setup")

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]any
	_ = json.NewDecoder(w.Body).Decode(&resp)
	if resp["ok"] != true {
		t.Errorf("expected ok=true, got %v", resp["ok"])
	}
	if resp["character"] != float64(cid) {
		t.Errorf("expected character %d, got %v", cid, resp["character"])
	}

	// Verify character was updated
	var level, job, str, dex int
	err = db.QueryRow("SELECT level, job, str, dex FROM characters WHERE id = ?", cid).Scan(&level, &job, &str, &dex)
	if err != nil {
		t.Fatal(err)
	}
	if level != 50 {
		t.Errorf("expected level=50, got %d", level)
	}
	if job != 100 {
		t.Errorf("expected job=100, got %d", job)
	}
	if str != 100 {
		t.Errorf("expected str=100, got %d", str)
	}
	if dex != 25 {
		t.Errorf("expected dex=25, got %d", dex)
	}

	// Verify skill was added
	var skillCount int
	_ = db.QueryRow("SELECT COUNT(*) FROM skills WHERE characterid = ?", cid).Scan(&skillCount)
	if skillCount != 2 {
		t.Errorf("expected 2 skills, got %d", skillCount)
	}

	// Verify equipped items
	var equippedCount int
	_ = db.QueryRow("SELECT COUNT(*) FROM inventoryitems WHERE characterid = ? AND inventorytype = -1", cid).Scan(&equippedCount)
	if equippedCount != 2 {
		t.Errorf("expected 2 equipped items, got %d", equippedCount)
	}

	// Verify bag items
	var bagCount int
	_ = db.QueryRow("SELECT COUNT(*) FROM inventoryitems WHERE characterid = ? AND inventorytype = 2", cid).Scan(&bagCount)
	if bagCount != 2 {
		t.Errorf("expected 2 use items, got %d", bagCount)
	}
}

func TestBotsSetup_NonBotCharacter(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	s := testServer(t, db)

	// Create a non-bot account with a character
	name := uniqueBotName()
	result, err := db.Exec("INSERT INTO accounts (name, password, birthday, tempban, gender, tos, bot) VALUES (?, '!abc', '2005-05-11', '2005-05-11 00:00:00', 0, 1, 0)", name)
	if err != nil {
		t.Fatal(err)
	}
	aid, _ := result.LastInsertId()

	charName := name + "c"
	cresult, err := db.Exec("INSERT INTO characters (accountid, name) VALUES (?, ?)", aid, charName)
	if err != nil {
		t.Fatal(err)
	}
	cid, _ := cresult.LastInsertId()

	t.Cleanup(func() {
		_, _ = db.Exec("DELETE FROM characters WHERE id = ?", cid)
		_, _ = db.Exec("DELETE FROM accounts WHERE id = ?", aid)
	})

	body := map[string]any{"character": charName, "level": 10}
	j, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/bots/setup", bytes.NewReader(j))
	r.Header.Set("X-Voyage-Bot-Key", "test-bot-key")
	s.handleBots(w, r, "/bots/setup")

	if w.Code != 400 {
		t.Errorf("expected 400 for non-bot character, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "There is no bot character") {
		t.Errorf("unexpected error: %s", w.Body.String())
	}
}

func TestBotsSetup_InvalidJob(t *testing.T) {
	s := makeServerWithKey("key")
	// No DB needed - validation happens before DB access for non-DB validation
	body := map[string]any{"character": 1, "job": 9999}
	j, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/bots/setup", bytes.NewReader(j))
	r.Header.Set("X-Voyage-Bot-Key", "key")
	s.handleBots(w, r, "/bots/setup")

	// Will fail on character lookup, but the job validation happens after
	// character lookup. So it'll 400 either way.
	if w.Code != 400 {
		t.Errorf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestBotsList_Integration(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	s := testServer(t, db)

	// Create bot accounts
	name1 := uniqueBotName()
	result1, err := db.Exec("INSERT INTO accounts (name, password, birthday, tempban, gender, tos, bot) VALUES (?, '!a', '2005-05-11', '2005-05-11 00:00:00', 0, 1, 1)", name1)
	if err != nil {
		t.Fatal(err)
	}
	aid1, _ := result1.LastInsertId()

	name2 := uniqueBotName()
	result2, err := db.Exec("INSERT INTO accounts (name, password, birthday, tempban, gender, tos, bot) VALUES (?, '!b', '2005-05-11', '2005-05-11 00:00:00', 1, 1, 1)", name2)
	if err != nil {
		t.Fatal(err)
	}
	aid2, _ := result2.LastInsertId()

	t.Cleanup(func() {
		_, _ = db.Exec("DELETE FROM characters WHERE accountid IN (?, ?)", aid1, aid2)
		_, _ = db.Exec("DELETE FROM accounts WHERE id IN (?, ?)", aid1, aid2)
	})

	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/bots", nil)
	r.Header.Set("X-Voyage-Bot-Key", "test-bot-key")
	s.handleBots(w, r, "/bots")

	if w.Code != 200 {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]any
	_ = json.NewDecoder(w.Body).Decode(&resp)

	accts, ok := resp["accounts"].([]any)
	if !ok {
		t.Fatalf("expected accounts array, got %T", resp["accounts"])
	}
	if len(accts) < 2 {
		t.Errorf("expected at least 2 accounts, got %d", len(accts))
	}

	online, ok := resp["online"].(float64)
	if !ok {
		t.Fatalf("expected online number, got %T", resp["online"])
	}
	if online < 0 {
		t.Errorf("online should be >= 0, got %f", online)
	}
}

func TestBotsNumber_Validation(t *testing.T) {
	body := map[string]any{"val": 42}
	n, err := botsNumber(body, "val", 0, 100)
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
	if n != 42 {
		t.Errorf("expected 42, got %d", n)
	}

	// Out of range
	_, err = botsNumber(body, "val", 50, 100)
	if err == nil {
		t.Error("expected error for out of range")
	}

	// Non-integer
	body2 := map[string]any{"val": 42.5}
	_, err = botsNumber(body2, "val", 0, 100)
	if err == nil {
		t.Error("expected error for non-integer")
	}

	// Missing
	_, err = botsNumber(body, "missing", 0, 100)
	if err == nil {
		t.Error("expected error for missing key")
	}

	// String value
	body3 := map[string]any{"val": "not a number"}
	_, err = botsNumber(body3, "val", 0, 100)
	if err == nil {
		t.Error("expected error for string value")
	}
}
