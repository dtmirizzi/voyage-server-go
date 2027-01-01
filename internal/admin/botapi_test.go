package admin

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

// botCaller calls the bot routes with the server's key.
func botCaller(t *testing.T, s *Server) func(method, path string, body any) (int, map[string]any) {
	return func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		text, ok := body.(string)
		if !ok {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			text = string(b)
		}
		req := httptest.NewRequest(method, path, strings.NewReader(text))
		req.Header.Set("X-Voyage-Bot-Key", s.cfg.BotKey)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s: not JSON: %q", method, path, w.Body)
		}
		return w.Code, out
	}
}

func TestBotRoutesWithoutADatabase(t *testing.T) {
	call := botCaller(t, New(Config{BotKey: "k"}, nil, nil, nil, nil))
	for _, c := range []struct {
		method, path, body string
		code               int
		msg                string
	}{
		{"POST", "/api/bots/setup", `[`, 400, "That is not something to do."},
		{"POST", "/api/bots/setup", `{}`, 500, "Something went wrong on the server: No database."},
		{"GET", "/api/bots", ``, 500, "Something went wrong on the server: No database."},
		{"POST", "/api/bots/accounts", `{"name":"abcd","gender":0}`, 500, "Something went wrong on the server: No database."},
		{"PUT", "/api/bots", ``, 404, "No such thing."},
	} {
		if code, out := call(c.method, c.path, c.body); code != c.code || out["error"] != c.msg {
			t.Errorf("%s %s: %d %v", c.method, c.path, code, out)
		}
	}
	// A route that cannot answer does not take the server down.
	code, out := call("POST", "/api/bots/token", `{"account":1}`)
	if code != 500 || !strings.HasPrefix(out["error"].(string), "Something went wrong on the server: ") {
		t.Errorf("token without a database: %d %v", code, out)
	}
}

func TestBotSetupChecksEveryField(t *testing.T) {
	db, tag := adminDB(t)
	aid := account(t, db, tag, 1)
	name := tag + "B"
	cid := character(t, db, aid, name)
	call := botCaller(t, New(Config{BotKey: "k"}, db, nil, nil, nil))

	whole := func(key string, least, most int) string {
		return fmt.Sprintf("%s is a whole number from %d to %d.", key, least, most)
	}
	many := make([]string, 25)
	for i := range many {
		many[i] = `{"id":2000000}`
	}
	cases := map[string]string{
		`"level":0`:                          whole("level", 1, 200),
		`"level":1.5`:                        whole("level", 1, 200),
		`"level":"9"`:                        whole("level", 1, 200),
		`"job":99999`:                        "There is no job 99999.",
		`"job":101`:                          "There is no job 101.",
		`"str":3`:                            whole("str", 4, 32767),
		`"luk":40000`:                        whole("luk", 4, 32767),
		`"maxHp":49`:                         whole("maxHp", 50, 30000),
		`"maxMp":4`:                          whole("maxMp", 5, 30000),
		`"ap":-1`:                            whole("ap", 0, 32767),
		`"sp":-1`:                            whole("sp", 0, 32767),
		`"meso":-1`:                          whole("meso", 0, 2147483647),
		`"map":-1`:                           whole("map", 0, 999999999),
		`"face":10000`:                       whole("face", 20000, 29999),
		`"hair":50000`:                       whole("hair", 30000, 49999),
		`"skin":14`:                          whole("skin", 0, 13),
		`"skills":[1]`:                       "skills is {skill id: level}.",
		`"skills":{"power":1}`:               "A skill is its id: power",
		`"skills":{"1001004":"1"}`:           "Skill 1001004 goes from 0 to 30.",
		`"skills":{"1001004":31}`:            "Skill 1001004 goes from 0 to 30.",
		`"equipped":1002000`:                 "equipped is a list of item ids.",
		`"equipped":["cap"]`:                 "equipped is a list of item ids.",
		`"equipped":[2000000]`:               "There is no equip 2000000.",
		`"equipped":[1900000]`:               "Item 1900000 is not worn in a slot this can fill.",
		`"equipped":[1000000,1000001]`:       "Two items for one slot (1000001).",
		`"equipped":[1050000,1060000]`:       "An overall is worn instead of a bottom, not with one.",
		`"items":{}`:                         "items is a list of {id, count}.",
		`"items":[1]`:                        "items is a list of {id, count}.",
		`"items":[{"count":1}]`:              "items is a list of {id, count}.",
		`"items":[{"id":5000000}]`:           "There is no item 5000000 this can give.",
		`"items":[{"id":2000000,"count":0}]`: "Item 2000000: a count from 1 to 30000.",
		`"items":[{"id":1302000,"count":2}]`: "Item 1302000: a count from 1 to 1.",
		`"items":[` + strings.Join(many, ",") + `]`: "More than 24 items for one tab.",
	}
	for field, want := range cases {
		code, out := call("POST", "/api/bots/setup", fmt.Sprintf(`{"character":%d,%s}`, cid, field))
		if code != 400 || out["error"] != want {
			t.Errorf("%s: %d %v, want %q", field, code, out, want)
		}
	}
	for body, want := range map[string]string{
		`{}`:                            "Which character?",
		`{"character":true}`:            "Which character?",
		`{"character":" "}`:             "Which character?",
		`{"character":"` + tag + `No"}`: "There is no bot character " + tag + "No.",
	} {
		if code, out := call("POST", "/api/bots/setup", body); code != 400 || out["error"] != want {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	exec(t, db, "UPDATE accounts SET loggedin=2 WHERE id=?", aid)
	if code, out := call("POST", "/api/bots/setup", map[string]any{"character": name}); code != 400 || out["error"] != "That bot is logged in: log it out first." {
		t.Errorf("logged in: %d %v", code, out)
	}
}

// items reads what a character has, as "tab:position:item:count".
func items(t *testing.T, s *Server, cid int) string {
	t.Helper()
	rows, err := s.db.Query("SELECT CONCAT_WS(':', inventorytype, position, itemid, quantity) FROM inventoryitems WHERE characterid=? ORDER BY inventorytype, position", cid)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return strings.Join(out, " ")
}

func TestBotSetupWritesTheCharacter(t *testing.T) {
	db, tag := adminDB(t)
	aid := account(t, db, tag, 1)
	cid := character(t, db, aid, tag+"B")
	s := New(Config{BotKey: "k"}, db, nil, nil, nil)
	call := botCaller(t, s)
	setup := func(body string) {
		t.Helper()
		code, out := call("POST", "/api/bots/setup", fmt.Sprintf(`{"character":%q,%s}`, tag+"B", body))
		if code != 200 || out["character"] != float64(cid) {
			t.Fatalf("setup %s: %d %v", body, code, out)
		}
	}
	exec(t, db, "INSERT INTO inventoryitems (type, characterid, itemid, inventorytype, position, quantity, owner, petid, flag, expiration, giftFrom) VALUES (1, ?, 5000000, 5, 1, 1, '', -1, 0, -1, '')", cid)

	setup(`"int":40,"luk":41,"maxHp":500,"maxMp":300,"ap":7,"sp":9,"meso":1234,"map":100000000,"face":20001,"hair":30003,"skin":2,"equipped":[1302000],"items":[{"id":1302000},{"id":4000000,"count":3}]`)
	var row string
	if err := db.QueryRow("SELECT CONCAT_WS(' ', `int`, luk, maxhp, hp, maxmp, mp, ap, sp, meso, map, spawnpoint, face, hair, skincolor) FROM characters WHERE id=?", cid).Scan(&row); err != nil {
		t.Fatal(err)
	}
	if want := "40 41 500 500 300 300 7 9,0,0,0,0,0,0,0,0,0 1234 100000000 0 20001 30003 2"; row != want {
		t.Errorf("row %q, want %q", row, want)
	}
	if got, want := items(t, s, cid), "-1:-11:1302000:1 1:1:1302000:1 4:1:4000000:3 5:1:5000000:1"; got != want {
		t.Errorf("items %q, want %q", got, want)
	}

	// "items" replaces the tabs and leaves what is worn; "equipped" the other way round.
	setup(`"items":[{"id":2000000,"count":5}]`)
	if got, want := items(t, s, cid), "-1:-11:1302000:1 2:1:2000000:5 5:1:5000000:1"; got != want {
		t.Errorf("after items only: %q, want %q", got, want)
	}
	setup(`"equipped":[1002000]`)
	if got, want := items(t, s, cid), "-1:-1:1002000:1 2:1:2000000:5 5:1:5000000:1"; got != want {
		t.Errorf("after equipped only: %q, want %q", got, want)
	}
	var equips int
	if err := db.QueryRow("SELECT COUNT(*) FROM inventoryequipment e JOIN inventoryitems i USING (inventoryitemid) WHERE i.characterid=?", cid).Scan(&equips); err != nil || equips != 1 {
		t.Errorf("%d equip rows (%v)", equips, err)
	}
	setup(`"skills":{}`)
}

func TestBotListShowsWhatTheGameKnows(t *testing.T) {
	db, tag := adminDB(t)
	aid := account(t, db, tag, 1)
	other := account(t, db, tag+"h", 0)
	cid := character(t, db, aid, tag+"B")
	human := character(t, db, other, tag+"H")
	empty := account(t, db, tag+"e", 1)
	game := &liveGame{online: []LiveCharacter{{ID: int32(human), Name: tag + "H"}}}
	call := botCaller(t, New(Config{BotKey: "k"}, db, nil, game, nil))

	find := func() (map[string]any, float64) {
		t.Helper()
		code, out := call("GET", "/api/bots", "")
		if code != 200 {
			t.Fatal(code, out)
		}
		got := map[int]map[string]any{}
		for _, a := range out["accounts"].([]any) {
			m := a.(map[string]any)
			got[int(m["id"].(float64))] = m
		}
		if got[other] != nil || len(got[empty]["characters"].([]any)) != 0 {
			t.Errorf("accounts: %v", got)
		}
		return got[aid]["characters"].([]any)[0].(map[string]any), out["online"].(float64)
	}
	// A person in the game is not a bot in the game.
	ch, online := find()
	if online != 0 || ch["online"] != false || ch["level"] != 1.0 {
		t.Errorf("offline: %v, %v online", ch, online)
	}
	game.online = append(game.online, LiveCharacter{ID: int32(cid), Name: tag + "B", Level: 33, Job: 100, MapID: 5, Channel: 2})
	ch, online = find()
	if online != 1 || ch["online"] != true || ch["level"] != 33.0 || ch["job"] != 100.0 || ch["map"] != 5.0 || ch["channel"] != 2.0 {
		t.Errorf("online: %v, %v online", ch, online)
	}
}

func TestBotAccountRefusals(t *testing.T) {
	db, tag := adminDB(t)
	aid := account(t, db, tag, 1)
	cid := character(t, db, aid, tag+"B")
	game := &liveGame{online: []LiveCharacter{{ID: int32(cid)}}}
	s := New(Config{BotKey: "k"}, db, nil, game, nil)
	call := botCaller(t, s)
	refuse := func(method, path, body, want string) {
		t.Helper()
		if code, out := call(method, path, body); code != 400 || out["error"] != want {
			t.Errorf("%s %s %s: %d %v, want %q", method, path, body, code, out, want)
		}
	}
	for _, path := range []struct{ method, path string }{{"POST", "/api/bots/token"}, {"DELETE", "/api/bots/accounts"}} {
		refuse(path.method, path.path, `{}`, "Which account?")
		refuse(path.method, path.path, `{"account":false}`, "Which account?")
		refuse(path.method, path.path, `{"account":""}`, "Which account?")
		refuse(path.method, path.path, `{"account":"`+tag+`No"}`, "There is no bot account "+tag+"No.")
	}
	del := fmt.Sprintf(`{"account":%d}`, aid)
	refuse("DELETE", "/api/bots/accounts", del, "A character of that bot is in the game: log it out first.")
	exec(t, db, "UPDATE accounts SET loggedin=2 WHERE id=?", aid)
	refuse("DELETE", "/api/bots/accounts", del, "That bot is logged in: log it out first.")

	// Without a game to ask, the account's own state says whether it is in one.
	s.rt.Store(nil)
	if !s.botsInGame(cid) || s.botsInGame(-1) {
		t.Error("logged in state not read from the account")
	}
	code, out := call("POST", "/api/bots/token", del)
	if code != 200 || !s.Tokens().Use(int32(aid), out["token"].(string)) {
		t.Errorf("token by id: %d %v", code, out)
	}
}
