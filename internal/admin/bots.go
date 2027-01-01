package admin

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Port of BotApi.java: routes under /api/bots.

const botLockDuration = 60 * time.Second
const botTries = 5

// validJobIDs is the set of all job IDs from the Java Job enum.
var validJobIDs = func() map[int]bool {
	ids := []int{
		0,
		100, 110, 111, 112,
		120, 121, 122,
		130, 131, 132,
		200, 210, 211, 212,
		220, 221, 222,
		230, 231, 232,
		300, 310, 311, 312,
		320, 321, 322,
		400, 410, 411, 412,
		420, 421, 422,
		500, 510, 511, 512,
		520, 521, 522,
		800,
		900, 910,
		1000,
		1100, 1110, 1111, 1112,
		1200, 1210, 1211, 1212,
		1300, 1310, 1311, 1312,
		1400, 1410, 1411, 1412,
		1500, 1510, 1511, 1512,
		2000, 2001,
		2100, 2110, 2111, 2112,
		2200, 2210, 2211, 2212, 2213, 2214, 2215, 2216, 2217, 2218,
	}
	m := make(map[int]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}()

// inventoryTypeByItemID returns the numeric inventory type for a given item ID.
// Port of ItemConstants.getInventoryType: itemId/1000000 → 1=EQUIP, 2=USE, 3=SETUP, 4=ETC, 5=CASH.
func inventoryTypeByItemID(itemID int) int {
	t := itemID / 1000000
	if t >= 1 && t <= 5 {
		return t
	}
	return 0
}

func isEquip(itemID int) bool {
	return inventoryTypeByItemID(itemID) == 1
}

// slotOf returns the equip slot for an item ID, following BotApi.java.
// 0 means "not something this route puts on".
func slotOf(itemID int, cash bool) int16 {
	kind := itemID / 10000
	var slot int16
	switch {
	case kind == 100:
		slot = -1
	case kind == 101:
		slot = -2
	case kind == 102:
		slot = -3
	case kind == 103:
		slot = -4
	case kind == 104 || kind == 105:
		slot = -5
	case kind == 106:
		slot = -6
	case kind == 107:
		slot = -7
	case kind == 108:
		slot = -8
	case kind == 110:
		slot = -9
	case kind == 109:
		slot = -10
	case kind == 111:
		slot = -12
	case kind == 112:
		slot = -17
	case kind == 170:
		slot = -11
	case kind >= 130 && kind < 170:
		slot = -11
	default:
		return 0
	}
	if cash {
		return slot - 100
	}
	return slot
}

var accountNameRE = regexp.MustCompile(`^[A-Za-z0-9]{4,12}$`)

// ---- dispatch ----

func (s *Server) handleBots(w http.ResponseWriter, r *http.Request, route string) {
	defer func() {
		if r := recover(); r != nil {
			writeErr(w, 500, fmt.Sprint("Something went wrong on the server: ", r))
		}
	}()
	if s.cfg.BotKey == "" {
		writeErr(w, 404, "Bots are off: the server has no bot key.")
		return
	}

	ip := clientIP(r)
	if !s.failAllowed(s.botFails, ip, botTries, botLockDuration) {
		writeErr(w, 429, "Too many wrong keys. Wait a minute.")
		return
	}

	given := strings.TrimSpace(r.Header.Get("X-Voyage-Bot-Key"))
	if !equalDigest(digestHex(given), digestHex(s.cfg.BotKey)) {
		s.failNote(s.botFails, ip, botLockDuration)
		s.log.Warn("Bot API: a wrong bot key from", "ip", ip)
		writeErr(w, 401, "Wrong bot key.")
		return
	}
	s.failClear(s.botFails, ip)

	method := r.Method
	key := method + " " + route

	var body map[string]any
	if method == "POST" || method == "DELETE" {
		var err error
		body, err = readBody(r)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
	}

	var resp any
	var err error
	switch key {
	case "GET /bots":
		resp, err = s.botsList()
	case "POST /bots/accounts":
		resp, err = s.botsNewAccount(body)
	case "POST /bots/token":
		resp, err = s.botsToken(body)
	case "DELETE /bots/accounts":
		resp, err = s.botsDeleteAccount(body)
	case "POST /bots/setup":
		resp, err = s.botsSetup(body)
	default:
		writeErr(w, 404, "No such thing.")
		return
	}

	if err != nil {
		if _, ok := err.(*botsError); ok {
			writeErr(w, 400, err.Error())
		} else {
			s.log.Error("Bot API: "+method+" "+route, "err", err)
			writeErr(w, 500, "Something went wrong on the server: "+err.Error())
		}
		return
	}
	writeJSON(w, 200, resp)
}

type botsError struct{ msg string }

func (e *botsError) Error() string { return e.msg }

func botsErr(msg string) error { return &botsError{msg: msg} }

// ---- helpers ----

// botsNumber extracts a whole-number value from body[key], with range check.
// Port of BotApi.number().
func botsNumber(body map[string]any, key string, least, most int) (int, error) {
	v, ok := body[key]
	if !ok {
		return 0, fmt.Errorf("missing field: %s", key)
	}
	var n float64
	switch x := v.(type) {
	case float64:
		n = x
	case int:
		n = float64(x)
	case int64:
		n = float64(x)
	case int32:
		n = float64(x)
	default:
		return 0, botsErr(key + " is a whole number from " + fmt.Sprint(least) + " to " + fmt.Sprint(most) + ".")
	}
	iv := int(n)
	if float64(iv) != n || iv < least || iv > most {
		return 0, botsErr(key + " is a whole number from " + fmt.Sprint(least) + " to " + fmt.Sprint(most) + ".")
	}
	return iv, nil
}

// botAccount returns (accountID, loggedIn, error). Port of BotApi.botAccount.
func (s *Server) botAccount(which any) (int, int, error) {
	var aid, bot, loggedIn int
	var err error
	switch v := which.(type) {
	case float64:
		err = s.db.QueryRow("SELECT id, bot, loggedin FROM accounts WHERE id = ?", int(v)).Scan(&aid, &bot, &loggedIn)
	case string:
		if strings.TrimSpace(v) == "" {
			return 0, 0, botsErr("Which account?")
		}
		err = s.db.QueryRow("SELECT id, bot, loggedin FROM accounts WHERE name = ?", strings.TrimSpace(v)).Scan(&aid, &bot, &loggedIn)
	default:
		return 0, 0, botsErr("Which account?")
	}
	if err == sql.ErrNoRows {
		return 0, 0, botsErr(fmt.Sprintf("There is no bot account %v.", which))
	}
	if err != nil {
		return 0, 0, err
	}
	if bot != 1 {
		return 0, 0, botsErr(fmt.Sprintf("There is no bot account %v.", which))
	}
	return aid, loggedIn, nil
}

// botsInGame checks if a character is currently in-game.
func (s *Server) botsInGame(cid int) bool {
	if rt := s.runtime(); rt != nil {
		for _, c := range rt.OnlineCharacters() {
			if c.ID == int32(cid) {
				return true
			}
		}
		return false
	}
	var loggedIn int
	err := s.db.QueryRow("SELECT a.loggedin FROM accounts a JOIN characters c ON c.accountid = a.id WHERE c.id = ?", cid).Scan(&loggedIn)
	if err != nil {
		return false
	}
	return loggedIn > 0
}

// ---- routes ----

func (s *Server) botsList() (any, error) {
	if s.db == nil {
		return nil, wireError("No database.")
	}
	type charJSON struct {
		ID      int    `json:"id"`
		Name    string `json:"name"`
		Level   int    `json:"level"`
		Job     int    `json:"job"`
		Map     int    `json:"map"`
		World   int    `json:"world"`
		Gender  int    `json:"gender"`
		Online  bool   `json:"online"`
		Channel int    `json:"channel"`
	}
	type accJSON struct {
		ID         int        `json:"id"`
		Name       string     `json:"name"`
		Gender     int        `json:"gender"`
		LoggedIn   bool       `json:"loggedIn"`
		Characters []charJSON `json:"characters"`
	}

	live := make(map[int]LiveCharacter) // by character id
	if rt := s.runtime(); rt != nil {
		for _, lc := range rt.OnlineCharacters() {
			live[int(lc.ID)] = lc
		}
	}
	onlineCount := 0 // bot characters in the game

	rows, err := s.db.Query(`SELECT a.id, a.name, a.gender, a.loggedin,
		c.id, c.name, c.level, c.job, c.map, c.world, c.gender
		FROM accounts a LEFT JOIN characters c ON c.accountid = a.id
		WHERE a.bot = 1 ORDER BY a.id, c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	accMap := make(map[int]*accJSON)
	var accOrder []int

	for rows.Next() {
		var aid, gender, loggedIn int
		var aname string
		var cid sql.NullInt64
		var cname sql.NullString
		var clevel, cjob, cmap, cworld, cgender sql.NullInt64

		if err := rows.Scan(&aid, &aname, &gender, &loggedIn, &cid, &cname, &clevel, &cjob, &cmap, &cworld, &cgender); err != nil {
			return nil, err
		}

		acc, ok := accMap[aid]
		if !ok {
			acc = &accJSON{
				ID:         aid,
				Name:       aname,
				Gender:     gender,
				LoggedIn:   loggedIn > 0,
				Characters: []charJSON{},
			}
			accMap[aid] = acc
			accOrder = append(accOrder, aid)
		}

		if !cid.Valid {
			continue
		}
		cidv := int(cid.Int64)
		ch := charJSON{
			ID:     cidv,
			Name:   cname.String,
			Level:  int(clevel.Int64),
			Job:    int(cjob.Int64),
			Map:    int(cmap.Int64),
			World:  int(cworld.Int64),
			Gender: int(cgender.Int64),
		}
		if lc, ok := live[cidv]; ok {
			// the game may know more than what is saved yet
			ch.Name, ch.Level, ch.Job, ch.Map = lc.Name, int(lc.Level), int(lc.Job), int(lc.MapID)
			ch.Online = true
			ch.Channel = lc.Channel
			onlineCount++
		} else if loggedIn > 0 && s.runtime() == nil {
			ch.Online = true
		}
		acc.Characters = append(acc.Characters, ch)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	accounts := make([]*accJSON, 0, len(accOrder))
	for _, aid := range accOrder {
		accounts = append(accounts, accMap[aid])
	}

	return map[string]any{
		"accounts": accounts,
		"online":   onlineCount,
	}, nil
}

func (s *Server) botsNewAccount(body map[string]any) (any, error) {
	name, _ := body["name"].(string)
	name = strings.TrimSpace(name)

	if !accountNameRE.MatchString(name) {
		return nil, botsErr("An account name is 4 to 12 letters and digits.")
	}

	gender, err := botsNumber(body, "gender", 0, 1)
	if err != nil {
		return nil, botsErr("Which gender, 0 or 1?")
	}
	if s.db == nil {
		return nil, wireError("No database.")
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	password := "!" + hex.EncodeToString(raw)

	result, err := s.db.Exec(
		"INSERT INTO accounts (name, password, birthday, tempban, gender, tos, bot) VALUES (?, ?, '2005-05-11', '2005-05-11 00:00:00', ?, 1, 1)",
		name, password, gender)
	if err != nil {
		if strings.Contains(err.Error(), "Duplicate") || strings.Contains(err.Error(), "UNIQUE") {
			return nil, botsErr("There is already an account called " + name + ".")
		}
		return nil, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return nil, err
	}

	s.log.Info("Bot API: made the bot account", "name", name, "id", id)
	return map[string]any{"id": int(id), "name": name}, nil
}

func (s *Server) botsToken(body map[string]any) (any, error) {
	which, ok := body["account"]
	if !ok {
		return nil, botsErr("Which account?")
	}
	aid, _, err := s.botAccount(which)
	if err != nil {
		return nil, err
	}

	tok, until := s.tokens.Mint(int32(aid))
	return map[string]any{
		"account": aid,
		"token":   tok,
		"until":   until,
	}, nil
}

func (s *Server) botsDeleteAccount(body map[string]any) (any, error) {
	which, ok := body["account"]
	if !ok {
		return nil, botsErr("Which account?")
	}
	aid, loggedIn, err := s.botAccount(which)
	if err != nil {
		return nil, err
	}
	if loggedIn > 0 {
		return nil, botsErr("That bot is logged in: log it out first.")
	}

	rows, err := s.db.Query("SELECT id, world FROM characters WHERE accountid = ?", aid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type charRec struct{ id, world int }
	var chars []charRec
	for rows.Next() {
		var c charRec
		if err := rows.Scan(&c.id, &c.world); err != nil {
			return nil, err
		}
		chars = append(chars, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for _, c := range chars {
		if s.botsInGame(c.id) {
			return nil, botsErr("A character of that bot is in the game: log it out first.")
		}
	}

	for _, c := range chars {
		if err := s.deleteCharacterData(c.id, aid); err != nil {
			return nil, fmt.Errorf("the character %d could not be removed: %w", c.id, err)
		}
	}

	_, err = s.db.Exec("DELETE FROM accounts WHERE id = ? AND bot = 1", aid)
	if err != nil {
		return nil, err
	}

	s.log.Info("Bot API: removed the bot account", "id", aid, "characters", len(chars))
	return map[string]any{"ok": true, "characters": len(chars)}, nil
}

// deleteCharacterData cleans up all DB rows for a character.
// Port of Character.deleteCharFromDB cleanup queries.
func (s *Server) deleteCharacterData(cid, aid int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	cleanupQueries := []string{
		"DELETE FROM buddies WHERE characterid = ?",
		"DELETE FROM bbs_threads WHERE postercid = ?",
		"DELETE FROM wishlists WHERE charid = ?",
		"DELETE FROM cooldowns WHERE charid = ?",
		"DELETE FROM playerdiseases WHERE charid = ?",
		"DELETE FROM area_info WHERE charid = ?",
		"DELETE FROM monsterbook WHERE charid = ?",
		"DELETE FROM family_character WHERE cid = ?",
		"DELETE FROM famelog WHERE characterid_to = ?",
		"DELETE FROM keymap WHERE characterid = ?",
		"DELETE FROM skillmacros WHERE characterid = ?",
		"DELETE FROM skills WHERE characterid = ?",
		"DELETE FROM eventstats WHERE characterid = ?",
		"DELETE FROM savedlocations WHERE characterid = ?",
		"DELETE FROM trocklocations WHERE characterid = ?",
		"DELETE FROM medalmaps WHERE characterid = ?",
		"DELETE FROM questprogress WHERE characterid = ?",
		"DELETE FROM queststatus WHERE characterid = ?",
	}
	for _, q := range cleanupQueries {
		_, _ = tx.Exec(q, cid)
	}

	// Handle inventory items with equipment and pets
	invRows, err := tx.Query("SELECT inventoryitemid, petid FROM inventoryitems WHERE characterid = ?", cid)
	if err == nil {
		var invIDs []int
		var petIDs []int
		for invRows.Next() {
			var iid int
			var petID sql.NullInt64
			if err := invRows.Scan(&iid, &petID); err != nil {
				continue
			}
			invIDs = append(invIDs, iid)
			if petID.Valid && petID.Int64 > -1 {
				petIDs = append(petIDs, int(petID.Int64))
			}
		}
		invRows.Close()

		for _, iid := range invIDs {
			_, _ = tx.Exec("DELETE FROM inventoryequipment WHERE inventoryitemid = ?", iid)
		}
		for _, pid := range petIDs {
			_, _ = tx.Exec("DELETE FROM pets WHERE petid = ?", pid)
		}
	}

	_, _ = tx.Exec("DELETE FROM inventoryitems WHERE characterid = ?", cid)

	result, err := tx.Exec("DELETE FROM characters WHERE id = ? AND accountid = ?", cid, aid)
	if err != nil {
		return err
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return fmt.Errorf("character %d not found or not owned by account %d", cid, aid)
	}

	return tx.Commit()
}

// ---- setup ----

type wornRec struct {
	id       int
	position int16
}

type bagRec struct {
	id       int
	count    int
	position int16
	invType  int
}

func (s *Server) botsSetup(body map[string]any) (any, error) {
	if rawJob, ok := body["job"]; ok {
		j, err := botsNumber(body, "job", 0, 2218)
		_ = rawJob
		if err != nil || !validJobIDs[j] {
			return nil, botsErr(fmt.Sprintf("There is no job %v.", rawJob))
		}
	}
	if s.db == nil {
		return nil, wireError("No database.")
	}
	which, ok := body["character"]
	if !ok {
		return nil, botsErr("Which character?")
	}

	var cid, aid, bot, loggedIn int
	var err error
	switch v := which.(type) {
	case float64:
		err = s.db.QueryRow(`SELECT c.id, c.accountid, a.bot, a.loggedin
			FROM characters c JOIN accounts a ON a.id = c.accountid WHERE c.id = ?`, int(v)).Scan(&cid, &aid, &bot, &loggedIn)
	case string:
		if strings.TrimSpace(v) == "" {
			return nil, botsErr("Which character?")
		}
		err = s.db.QueryRow(`SELECT c.id, c.accountid, a.bot, a.loggedin
			FROM characters c JOIN accounts a ON a.id = c.accountid WHERE c.name = ?`, strings.TrimSpace(v)).Scan(&cid, &aid, &bot, &loggedIn)
	default:
		return nil, botsErr("Which character?")
	}
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	if err != nil || bot != 1 {
		return nil, botsErr(fmt.Sprintf("There is no bot character %v.", which))
	}
	if loggedIn > 0 || s.botsInGame(cid) {
		return nil, botsErr("That bot is logged in: log it out first.")
	}

	// ---- Collect character column updates ----
	var sets []string
	var values []any

	if _, ok := body["level"]; ok {
		level, err := botsNumber(body, "level", 1, 200)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "level = ?")
		values = append(values, level)
		sets = append(sets, "exp = ?")
		values = append(values, 0)
	}

	if _, ok := body["job"]; ok {
		job, err := botsNumber(body, "job", 0, 2218)
		if err != nil {
			return nil, err
		}
		if !validJobIDs[job] {
			return nil, botsErr(fmt.Sprintf("There is no job %d.", job))
		}
		sets = append(sets, "job = ?")
		values = append(values, job)
	}

	for _, stat := range [][2]string{{"str", "str"}, {"dex", "dex"}, {"int", "`int`"}, {"luk", "luk"}} {
		if _, ok := body[stat[0]]; ok {
			v, err := botsNumber(body, stat[0], 4, 32767)
			if err != nil {
				return nil, err
			}
			sets = append(sets, stat[1]+" = ?")
			values = append(values, v)
		}
	}

	if _, ok := body["maxHp"]; ok {
		hp, err := botsNumber(body, "maxHp", 50, 30000)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "maxhp = ?")
		values = append(values, hp)
		sets = append(sets, "hp = ?")
		values = append(values, hp)
	}

	if _, ok := body["maxMp"]; ok {
		mp, err := botsNumber(body, "maxMp", 5, 30000)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "maxmp = ?")
		values = append(values, mp)
		sets = append(sets, "mp = ?")
		values = append(values, mp)
	}

	if _, ok := body["ap"]; ok {
		ap, err := botsNumber(body, "ap", 0, 32767)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "ap = ?")
		values = append(values, ap)
	}

	if _, ok := body["sp"]; ok {
		sp, err := botsNumber(body, "sp", 0, 32767)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "sp = ?")
		values = append(values, fmt.Sprintf("%d,0,0,0,0,0,0,0,0,0", sp))
	}

	if _, ok := body["meso"]; ok {
		meso, err := botsNumber(body, "meso", 0, 2147483647)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "meso = ?")
		values = append(values, meso)
	}

	if _, ok := body["map"]; ok {
		mapID, err := botsNumber(body, "map", 0, 999999999)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "map = ?")
		values = append(values, mapID)
		sets = append(sets, "spawnpoint = ?")
		values = append(values, 0)
	}

	if _, ok := body["face"]; ok {
		face, err := botsNumber(body, "face", 20000, 29999)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "face = ?")
		values = append(values, face)
	}

	if _, ok := body["hair"]; ok {
		hair, err := botsNumber(body, "hair", 30000, 49999)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "hair = ?")
		values = append(values, hair)
	}

	if _, ok := body["skin"]; ok {
		skin, err := botsNumber(body, "skin", 0, 13)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "skincolor = ?")
		values = append(values, skin)
	}

	// ---- Skills ----
	type skillRec struct {
		id       int
		level    int
		maxLevel int
	}
	var skills []skillRec

	if v, ok := body["skills"]; ok {
		sm, ok := v.(map[string]any)
		if !ok {
			return nil, botsErr("skills is {skill id: level}.")
		}
		for sk, sv := range sm {
			skillID, err := strconv.Atoi(sk)
			if err != nil {
				return nil, botsErr("A skill is its id: " + sk)
			}

			lvF, ok := sv.(float64)
			if !ok {
				return nil, botsErr(fmt.Sprintf("Skill %d goes from 0 to 30.", skillID))
			}
			lv := int(lvF)
			if lv < 0 || lv > 30 {
				return nil, botsErr(fmt.Sprintf("Skill %d goes from 0 to 30.", skillID))
			}
			skills = append(skills, skillRec{id: skillID, level: lv, maxLevel: lv})
		}
	} else if _, ok := body["skills"]; ok {
		return nil, botsErr("skills is {skill id: level}.")
	}

	// ---- Equipped items ----
	var worn []wornRec

	if v, ok := body["equipped"]; ok {
		list, ok := v.([]any)
		if !ok {
			return nil, botsErr("equipped is a list of item ids.")
		}
		taken := make(map[int16]bool)
		for _, o := range list {
			n, ok := o.(float64)
			if !ok {
				return nil, botsErr("equipped is a list of item ids.")
			}
			id := int(n)
			if !isEquip(id) {
				return nil, botsErr(fmt.Sprintf("There is no equip %d.", id))
			}
			slot := slotOf(id, false)
			if slot == 0 {
				return nil, botsErr(fmt.Sprintf("Item %d is not worn in a slot this can fill.", id))
			}
			if taken[slot] {
				return nil, botsErr(fmt.Sprintf("Two items for one slot (%d).", id))
			}
			taken[slot] = true
			worn = append(worn, wornRec{id: id, position: slot})
		}
		if taken[-6] {
			for _, w := range worn {
				if w.id/10000 == 105 && w.position == -5 {
					return nil, botsErr("An overall is worn instead of a bottom, not with one.")
				}
			}
		}
	} else if _, ok := body["equipped"]; ok {
		return nil, botsErr("equipped is a list of item ids.")
	}

	// ---- Bag items ----
	var bag []bagRec

	if v, ok := body["items"]; ok {
		list, ok := v.([]any)
		if !ok {
			return nil, botsErr("items is a list of {id, count}.")
		}
		nextSlot := make(map[int]int16)
		for _, o := range list {
			m, ok := o.(map[string]any)
			if !ok {
				return nil, botsErr("items is a list of {id, count}.")
			}
			idF, ok := m["id"].(float64)
			if !ok {
				return nil, botsErr("items is a list of {id, count}.")
			}
			id := int(idF)
			invType := inventoryTypeByItemID(id)
			if invType == 0 || invType == 5 {
				return nil, botsErr(fmt.Sprintf("There is no item %d this can give.", id))
			}

			count := 1
			if cf, ok := m["count"].(float64); ok {
				count = int(cf)
			}
			maxCount := 30000
			if invType == 1 {
				maxCount = 1
			}
			if count < 1 || count > maxCount {
				return nil, botsErr(fmt.Sprintf("Item %d: a count from 1 to %d.", id, maxCount))
			}

			nextSlot[invType]++
			slot := nextSlot[invType]
			if slot > 24 {
				return nil, botsErr("More than 24 items for one tab.")
			}
			bag = append(bag, bagRec{id: id, count: count, position: slot, invType: invType})
		}
	} else if _, ok := body["items"]; ok {
		return nil, botsErr("items is a list of {id, count}.")
	}

	// ---- Execute transaction ----
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// Update character columns
	if len(sets) > 0 {
		query := "UPDATE characters SET " + strings.Join(sets, ", ") + " WHERE id = ?"
		values = append(values, cid)
		if _, err := tx.Exec(query, values...); err != nil {
			return nil, err
		}
	}

	// Update skills
	if body["skills"] != nil {
		if _, err := tx.Exec("DELETE FROM skills WHERE characterid = ?", cid); err != nil {
			return nil, err
		}
		if len(skills) > 0 {
			stmt, err := tx.Prepare("INSERT INTO skills (characterid, skillid, skilllevel, masterlevel, expiration) VALUES (?, ?, ?, ?, -1)")
			if err != nil {
				return nil, err
			}
			defer stmt.Close()
			for _, sk := range skills {
				if _, err := stmt.Exec(cid, sk.id, sk.level, sk.maxLevel); err != nil {
					return nil, err
				}
			}
		}
	}

	// Update inventory (worn + bag, preserving cash items)
	if body["equipped"] != nil || body["items"] != nil {
		if err := s.botsSaveInventory(tx, cid, body["equipped"] != nil, body["items"] != nil, worn, bag); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	s.log.Info("Bot API: set up bot character", "cid", cid)
	return map[string]any{"ok": true, "character": cid}, nil
}

// botsSaveInventory replaces what is worn (newWorn) and the Equip, Use, Set-up
// and Etc. tabs (newBag); what was not given stays. Port of BotApi.setup.
func (s *Server) botsSaveInventory(tx *sql.Tx, cid int, newWorn, newBag bool, worn []wornRec, bag []bagRec) error {
	// type 1 is INVENTORY; inventorytype -1 is EQUIPPED, 5 is CASH.
	_, err := tx.Exec(`DELETE inventoryitems, inventoryequipment FROM inventoryitems
		LEFT JOIN inventoryequipment ON inventoryitems.inventoryitemid = inventoryequipment.inventoryitemid
		WHERE inventoryitems.type = 1 AND inventoryitems.characterid = ?
		AND ((? AND inventoryitems.inventorytype = -1) OR (? AND inventoryitems.inventorytype NOT IN (-1, 5)))`,
		cid, newWorn, newBag)
	if err != nil {
		return err
	}

	// Insert worn items (EQUIPPED type = -1)
	for _, w := range worn {
		result, err := tx.Exec(
			`INSERT INTO inventoryitems (type, characterid, itemid, inventorytype, position, quantity, owner, petid, flag, expiration, giftFrom)
			VALUES (1, ?, ?, -1, ?, 1, '', -1, 0, -1, '')`,
			cid, w.id, int(w.position))
		if err != nil {
			return err
		}
		invID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		if err := botsInsertEquip(tx, int(invID)); err != nil {
			return err
		}
	}

	// Insert bag items
	for _, b := range bag {
		result, err := tx.Exec(
			`INSERT INTO inventoryitems (type, characterid, itemid, inventorytype, position, quantity, owner, petid, flag, expiration, giftFrom)
			VALUES (1, ?, ?, ?, ?, ?, '', -1, 0, -1, '')`,
			cid, b.id, b.invType, int(b.position), b.count)
		if err != nil {
			return err
		}
		invID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		if b.invType == 1 {
			if err := botsInsertEquip(tx, int(invID)); err != nil {
				return err
			}
		}
	}

	return nil
}

// botsInsertEquip inserts an inventoryequipment row with default stats.
func botsInsertEquip(tx *sql.Tx, invID int) error {
	q := "INSERT INTO inventoryequipment (inventoryitemid, upgradeslots, level, str, dex, `int`, luk, hp, mp, watk, matk, wdef, mdef, acc, avoid, hands, speed, jump, locked, vicious, itemlevel, itemexp, ringid) VALUES (?, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, -1)"
	_, err := tx.Exec(q, invID)
	return err
}
