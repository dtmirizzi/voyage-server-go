package admin

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"math"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// serveStatic answers non-/api/ requests with the admin page's assets.
// Port of AdminServer.handle for non-/api/ paths.
func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}

	// Must match ^[a-z]+\.(html|js|css)$
	matched, err := regexp.MatchString(`^[a-z]+\.(html|js|css)$`, name)
	if err != nil || !matched {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("Not here."))
		return
	}

	data, err := staticFS.ReadFile("static/" + name)
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("Not here."))
		return
	}

	// Determine content type
	var contentType string
	switch {
	case strings.HasSuffix(name, ".html"):
		contentType = "text/html; charset=utf-8"
	case strings.HasSuffix(name, ".js"):
		contentType = "text/javascript; charset=utf-8"
	case strings.HasSuffix(name, ".css"):
		contentType = "text/css; charset=utf-8"
	default:
		contentType = mime.TypeByExtension(filepath.Ext(name))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
	}

	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// handleAdminAPI answers the admin page's /api/* routes (AdminServer.java).
func (s *Server) handleAdminAPI(w http.ResponseWriter, r *http.Request, route string) {
	// GET /session: always accessible, before header/sign-in checks
	if route == "/session" && r.Method == "GET" {
		writeJSON(w, http.StatusOK, map[string]any{
			"in":       s.signedIn(r),
			"password": s.cfg.Password != "",
		})
		return
	}

	// Non-GET requests must carry X-Voyage-Admin: 1
	if r.Method != "GET" && r.Header.Get("X-Voyage-Admin") != "1" {
		writeErr(w, http.StatusForbidden, "not from the admin page")
		return
	}

	// POST /login
	if route == "/login" && r.Method == "POST" {
		s.handleLogin(w, r)
		return
	}

	// POST /logout
	if route == "/logout" && r.Method == "POST" {
		s.handleLogout(w, r)
		return
	}

	// All other routes require sign-in
	if !s.signedIn(r) {
		writeErr(w, http.StatusUnauthorized, "Sign in.")
		return
	}

	// Route dispatch
	method := r.Method
	switch method + " " + route {
	case "GET /status":
		s.handleStatus(w, r)
	case "GET /players":
		s.handleGetPlayers(w, r)
	case "POST /players/kick":
		s.handleKick(w, r)
	case "POST /players/ban":
		s.handleBan(w, r)
	case "POST /players/unban":
		s.handleUnban(w, r)
	case "POST /players/gm":
		s.handleGM(w, r)
	case "POST /accounts":
		s.handleNewAccount(w, r)
	case "GET /settings":
		s.handleGetSettings(w, r)
	case "PUT /settings":
		s.handlePutSettings(w, r)
	case "GET /log":
		s.handleGetLog(w, r)
	case "POST /notice":
		s.handleNotice(w, r)
	case "POST /control":
		s.handleControl(w, r)
	default:
		writeErr(w, http.StatusNotFound, "No such thing.")
	}
}

// ---- session management ----

const sessionMS int64 = 12 * 60 * 60 * 1000 // 12 hours
const lockMS int64 = 60_000                 // 1 minute
const loginTries = 5

func (s *Server) signedIn(r *http.Request) bool {
	id := s.readCookie(r)
	if id == "" {
		return false
	}
	s.mu.Lock()
	until, ok := s.sessions[id]
	s.mu.Unlock()
	if !ok || time.Now().UnixMilli() > until.UnixMilli() {
		return false
	}
	return true
}

func (s *Server) readCookie(r *http.Request) string {
	c, err := r.Cookie("voyage_server_admin")
	if err != nil {
		return ""
	}
	return c.Value
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)

	// Rate limiting: 5 tries / 60s
	if !s.failAllowed(s.adminFails, ip, loginTries, time.Duration(lockMS)*time.Millisecond) {
		writeErr(w, http.StatusTooManyRequests, "Too many tries. Wait a minute.")
		return
	}

	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	given, _ := body["password"].(string)

	// Constant-time digest compare (SHA-256)
	givenDigest := sha256.Sum256([]byte(given))
	wantDigest := sha256.Sum256([]byte(s.cfg.Password))
	if !equalDigest(givenDigest, wantDigest) {
		s.failNote(s.adminFails, ip, time.Duration(lockMS)*time.Millisecond)
		s.log.Warn("Admin page: a wrong password from", "ip", ip)
		writeErr(w, http.StatusUnauthorized, "Wrong password.")
		return
	}

	// Success: clear failures
	s.failClear(s.adminFails, ip)

	// Mint session id
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		s.log.Error("Admin page: failed to generate session id", "error", err)
		writeErr(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	id := hex.EncodeToString(raw[:])

	s.mu.Lock()
	// Clean expired sessions
	for sid, until := range s.sessions {
		if until.Before(time.Now()) {
			delete(s.sessions, sid)
		}
	}
	s.sessions[id] = time.Now().Add(time.Duration(sessionMS) * time.Millisecond)
	s.mu.Unlock()

	// Set cookie
	cookie := fmt.Sprintf("voyage_server_admin=%s; HttpOnly; SameSite=Strict; Path=/; Max-Age=%d", id, sessionMS/1000)
	w.Header().Add("Set-Cookie", cookie)

	s.log.Info("Admin page: signed in from", "ip", ip)
	writeJSON(w, http.StatusOK, map[string]any{"in": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	id := s.readCookie(r)
	if id != "" {
		s.mu.Lock()
		delete(s.sessions, id)
		s.mu.Unlock()
	}
	w.Header().Add("Set-Cookie", "voyage_server_admin=; HttpOnly; SameSite=Strict; Path=/; Max-Age=0")
	writeJSON(w, http.StatusOK, map[string]any{"in": false})
}

// ---- route handlers ----

// noChannel answers what needs the game when this process has none to reach.
const noChannel = "No game channel is running in this process, so this cannot reach the game."

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	since := s.started
	online := false
	players, bots := 0, 0
	worlds := []map[string]any{}
	var memory map[string]int64

	if rt := s.runtime(); rt != nil {
		si := rt.StatusInfo()
		online = si.Online
		if !si.Since.IsZero() {
			since = si.Since
		}
		for _, w := range si.Worlds {
			channels := make([]map[string]any, 0, len(w.Channels))
			for _, ch := range w.Channels {
				channels = append(channels, map[string]any{
					"id":      ch.ID,
					"players": ch.Players,
				})
			}
			worlds = append(worlds, map[string]any{
				"id":       w.ID,
				"name":     worldName(w.ID),
				"players":  w.Players,
				"channels": channels,
			})
			players += w.Players
		}
		bots = s.countBots(si.Accounts)
		memory = si.Memory
	}
	if memory == nil {
		memory = map[string]int64{"used": 0, "max": 0}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"online": online, "since": since.UnixMilli(), "players": players, "bots": bots,
		"worlds": worlds, "memory": memory, "assets": s.cfg.AssetsDir, "customs": "",
	})
}

// countBots returns how many of the accounts in the game are bots'.
// Port of BotApi.online.
func (s *Server) countBots(accounts []int32) int {
	if s.db == nil || len(accounts) == 0 {
		return 0
	}
	rows, err := s.db.Query("SELECT id FROM accounts WHERE bot = 1")
	if err != nil {
		s.log.Error("Admin page: could not read the bot accounts", "error", err)
		return 0
	}
	defer func() { _ = rows.Close() }()
	bots := map[int32]bool{}
	for rows.Next() {
		var id int32
		if err := rows.Scan(&id); err == nil {
			bots[id] = true
		}
	}
	n := 0
	for _, id := range accounts {
		if bots[id] {
			n++
		}
	}
	return n
}

func (s *Server) handleGetPlayers(w http.ResponseWriter, r *http.Request) {
	result, err := s.players(r)
	if err != nil {
		s.log.Error("Admin page: players query failed", "error", err)
		writeErr(w, http.StatusInternalServerError, "Could not load players.")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleKick(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name, err := nameIn(body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	rt := s.runtime()
	if rt == nil {
		writeErr(w, http.StatusServiceUnavailable, noChannel)
		return
	}

	if !rt.Kick(name, "You have been kicked from the server.") {
		writeErr(w, http.StatusBadRequest, name+" is not in the game.")
		return
	}

	s.log.Warn("Admin page: kicked", "name", name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

const mostMinutes int64 = 10 * 366 * 24 * 60 // ten years in minutes
const timedBanReason = 7                     // TIMED_BAN_REASON

func (s *Server) handleBan(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name, err := nameIn(body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	given, _ := body["reason"].(string)
	given = strings.TrimSpace(given)
	if len(given) > 100 || strings.Contains(given, "\n") {
		writeErr(w, http.StatusBadRequest, "A reason is one line of up to 100 characters.")
		return
	}

	// A missing or null "minutes" is a ban for good; anything else must be a
	// whole number of minutes in range.
	minutes := int64(0)
	if asked := body["minutes"]; asked != nil {
		v, ok := asked.(float64)
		if !ok || v != math.Trunc(v) || v < 0 || v > float64(mostMinutes) {
			writeErr(w, http.StatusBadRequest, "A ban lasts from a minute to ten years, in whole minutes (or 0 for good).")
			return
		}
		minutes = int64(v)
	}

	length := "permanently"
	if minutes > 0 {
		length = "for " + span(minutes)
	}
	reason := "Banned from the admin page " + length
	if given != "" {
		reason += ": " + given
	}

	if s.db == nil {
		writeErr(w, http.StatusInternalServerError, "No database.")
		return
	}
	aid := s.characterAccountID(name)
	if aid <= 0 {
		writeErr(w, http.StatusBadRequest, "There is no character called "+name+".")
		return
	}
	rt := s.runtime()
	if minutes <= 0 && rt != nil && rt.IsOnline(name) {
		s.banMacs(aid)
	}
	if minutes > 0 {
		_, err = s.db.Exec(
			"UPDATE accounts SET banreason = ?, tempban = ?, greason = ? WHERE id = ?",
			reason, time.Now().Add(time.Duration(minutes)*time.Minute), timedBanReason, aid,
		)
	} else {
		_, err = s.db.Exec("UPDATE accounts SET banned = 1, banreason = ? WHERE id = ?", reason, aid)
	}
	if err != nil {
		s.log.Error("Admin page: ban update failed", "error", err)
		writeErr(w, http.StatusInternalServerError, "Could not ban.")
		return
	}
	// A player in the game is told for how long and why, and is disconnected,
	// after a timed ban as after one for good.
	if rt != nil {
		told := "You have been banned " + length + "."
		if given != "" {
			told += "\r\nReason: " + given
		}
		_ = rt.Kick(name, told)
	}

	s.log.Warn("Admin page: banned", "name", name, "reason", reason)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// banMacs bans the machines of an account, but for those that macfilters excuses.
// A ban for good of a character in the game does it.
// Port of client/Client.java loadMacsIfNescessary and banMacs. An address that is
// banned already is passed over; Java gives up on the rest of the list there.
func (s *Server) banMacs(aid int32) {
	var macs sql.NullString
	if err := s.db.QueryRow("SELECT macs FROM accounts WHERE id = ?", aid).Scan(&macs); err != nil {
		s.log.Error("Admin page: could not read the machine ids", "error", err)
		return
	}
	rows, err := s.db.Query("SELECT filter FROM macfilters")
	if err != nil {
		s.log.Error("Admin page: could not read the machine id filters", "error", err)
		return
	}
	defer func() { _ = rows.Close() }()
	var filters []*regexp.Regexp
	for rows.Next() {
		var filter string
		if err := rows.Scan(&filter); err != nil {
			s.log.Error("Admin page: could not read a machine id filter", "error", err)
			return
		}
		re, err := regexp.Compile("^(?:" + filter + ")$") // String.matches takes all of it
		if err != nil {
			s.log.Error("Admin page: bad machine id filter", "filter", filter, "error", err)
			return
		}
		filters = append(filters, re)
	}
	if err := rows.Err(); err != nil {
		s.log.Error("Admin page: could not read the machine id filters", "error", err)
		return
	}
	for _, mac := range strings.Split(macs.String, ", ") {
		if mac == "" || slices.ContainsFunc(filters, func(re *regexp.Regexp) bool { return re.MatchString(mac) }) {
			continue
		}
		if _, err := s.db.Exec("INSERT IGNORE INTO macbans (mac, aid) VALUES (?, ?)", mac, strconv.Itoa(int(aid))); err != nil {
			s.log.Error("Admin page: could not ban a machine id", "error", err)
		}
	}
}

func (s *Server) handleUnban(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name, err := nameIn(body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	if s.db == nil {
		writeErr(w, http.StatusInternalServerError, "No database.")
		return
	}

	aid := s.characterAccountID(name)
	if aid <= 0 {
		writeErr(w, http.StatusBadRequest, "There is no character called "+name+".")
		return
	}

	_, err = s.db.Exec(
		"UPDATE accounts SET banned = IF(banned = 1, -1, banned), tempban = ? WHERE id = ?",
		"2005-05-11 00:00:00", aid,
	)
	if err != nil {
		s.log.Error("Admin page: unban failed", "error", err)
		writeErr(w, http.StatusInternalServerError, "Could not unban.")
		return
	}

	// Delete IP and MAC bans for this account
	_, _ = s.db.Exec("DELETE FROM ipbans WHERE aid = ?", fmt.Sprintf("%d", aid))
	_, _ = s.db.Exec("DELETE FROM macbans WHERE aid = ?", fmt.Sprintf("%d", aid))

	s.log.Warn("Admin page: unbanned", "name", name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGM(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	name, err := nameIn(body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	asked := body["level"]
	level, ok := asked.(float64)
	if !ok || level != float64(int(level)) || int(level) < 0 || int(level) > 6 {
		writeErr(w, http.StatusBadRequest, "A GM level is 0 (a player) to 6.")
		return
	}
	gmLevel := int(level)

	if s.db == nil {
		writeErr(w, http.StatusInternalServerError, "No database.")
		return
	}

	// The character in the game comes first: it saves its level with the rest of
	// itself, so a row written before would be overwritten by a save.
	if rt := s.runtime(); rt != nil {
		if _, err := rt.SetGMLevel(name, gmLevel); err != nil {
			s.log.Error("Admin page: set GM level in the game failed", "name", name, "error", err)
			writeErr(w, http.StatusServiceUnavailable, name+" did not answer: the level was not set. Try again.")
			return
		}
	}

	res, err := s.db.Exec("UPDATE characters SET gm = ? WHERE name = ?", gmLevel, name)
	if err != nil {
		s.log.Error("Admin page: set GM level failed", "error", err)
		writeErr(w, http.StatusInternalServerError, "Could not set GM level.")
		return
	}
	// MySQL counts changed rows, not matched ones: a character that already has
	// this level is not a missing character.
	rows, _ := res.RowsAffected()
	if rows == 0 && s.characterAccountID(name) <= 0 {
		writeErr(w, http.StatusBadRequest, "There is no character called "+name+".")
		return
	}

	s.log.Warn("Admin page: set GM level", "name", name, "level", gmLevel)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleNewAccount(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	name, _ := body["name"].(string)
	name = strings.TrimSpace(name)
	password, _ := body["password"].(string)

	// Validate
	matchName, _ := regexp.MatchString(`^[A-Za-z0-9]{4,12}$`, name)
	if !matchName {
		writeErr(w, http.StatusBadRequest, "An account name is 4 to 12 letters and digits.")
		return
	}
	matchPass, _ := regexp.MatchString(`^[\x21-\x7E]{4,12}$`, password)
	if !matchPass {
		writeErr(w, http.StatusBadRequest, "A password is 4 to 12 letters, digits or symbols, with no spaces.")
		return
	}

	g, ok := body["gender"].(float64)
	if !ok || (g != 0 && g != 1) {
		writeErr(w, http.StatusBadRequest, "Which gender?")
		return
	}
	gender := int(g)

	if s.db == nil {
		writeErr(w, http.StatusInternalServerError, "No database.")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		s.log.Error("Admin page: bcrypt failed", "error", err)
		writeErr(w, http.StatusInternalServerError, "Could not create account.")
		return
	}

	_, err = s.db.Exec(
		"INSERT INTO accounts (name, password, birthday, tempban, gender, tos) VALUES (?, ?, ?, ?, ?, 1)",
		name, string(hash), "2005-05-11", "2005-05-11 00:00:00", gender,
	)
	if err != nil {
		if strings.Contains(err.Error(), "Duplicate") || strings.Contains(err.Error(), "UNIQUE") {
			writeErr(w, http.StatusBadRequest, "There is already an account called "+name+".")
			return
		}
		s.log.Error("Admin page: create account failed", "error", err)
		writeErr(w, http.StatusInternalServerError, "Could not create account.")
		return
	}

	s.log.Warn("Admin page: made the account", "name", name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- settings ----

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	path := s.settingsPath()
	settings, err := readSettings(path)
	if err != nil {
		s.log.Error("Admin page: read settings failed", "error", err)
		writeErr(w, http.StatusInternalServerError, "Could not read settings.")
		return
	}
	abs, _ := filepath.Abs(path)
	writeJSON(w, http.StatusOK, map[string]any{
		"file":     abs,
		"settings": settings,
	})
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	path := s.settingsPath()
	n, err := writeSettings(path, body)
	if err != nil {
		if bad, ok := err.(*settingsBad); ok {
			writeErr(w, http.StatusBadRequest, bad.Error())
			return
		}
		s.log.Error("Admin page: write settings failed", "error", err)
		writeErr(w, http.StatusInternalServerError, "Could not write settings.")
		return
	}

	if n > 0 {
		s.log.Warn("Admin page: settings changed", "lines", n)
	}

	settings, err := readSettings(path)
	if err != nil {
		s.log.Error("Admin page: re-read settings after write failed", "error", err)
		writeErr(w, http.StatusInternalServerError, "Could not read settings after write.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"changed":  n,
		"settings": settings,
	})
}

func (s *Server) settingsPath() string {
	p := s.cfg.ConfigPath
	if p == "" {
		p = "config.yaml"
	}
	return p
}

// ---- log ----

func (s *Server) handleGetLog(w http.ResponseWriter, r *http.Request) {
	after := queryNumber(query(r, "after"))
	s.mu.Lock()
	lines := make([]logLine, 0, len(s.logs))
	for _, l := range s.logs {
		if l.N > uint64(after) {
			lines = append(lines, l)
		}
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, lines) // the page takes a bare list, as AdminServer.java sends
}

// ---- notice ----

func (s *Server) handleNotice(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	text, _ := body["text"].(string)
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 200 || strings.Contains(text, "\n") {
		writeErr(w, http.StatusBadRequest, "A notice is one line of up to 200 characters.")
		return
	}

	rt := s.runtime()
	if rt == nil {
		writeErr(w, http.StatusServiceUnavailable, noChannel)
		return
	}
	rt.Notice(text)
	s.log.Info("Admin page: notice sent", "text", text)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- control ----

func (s *Server) handleControl(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	action, _ := body["action"].(string)

	var restart bool
	switch action {
	case "restart":
		restart = true
	case "shutdown":
		restart = false
	default:
		writeErr(w, http.StatusBadRequest, "Restart or shutdown.")
		return
	}

	stop := s.stop
	if rt := s.runtime(); rt != nil {
		stop = rt.Shutdown
	}
	if stop == nil {
		writeErr(w, http.StatusServiceUnavailable, noChannel)
		return
	}
	s.log.Warn("Admin page: control", "action", action)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})

	// Answer first, then shut down after a tiny delay
	go func() {
		time.Sleep(100 * time.Millisecond)
		stop(restart)
	}()
}

// ---- helpers ----

func (s *Server) characterAccountID(name string) int32 {
	if s.db == nil {
		return 0
	}
	var id int32
	err := s.db.QueryRow("SELECT accountid FROM characters WHERE name = ?", name).Scan(&id)
	if err != nil {
		return 0
	}
	return id
}

// ---- YAML settings reader/writer (line-preserving) ----

type settingsBad struct{ msg string }

func (e *settingsBad) Error() string { return e.msg }

var secretPattern = regexp.MustCompile(`(?i)(^|_)(PASS|PASSWORD|SECRET|TOKEN|API_KEY)(_|$)`)

var worldFields = map[string]string{
	"flag":                 "int",
	"channels":             "int",
	"exp_rate":             "int",
	"meso_rate":            "int",
	"drop_rate":            "int",
	"boss_drop_rate":       "int",
	"quest_rate":           "int",
	"fishing_rate":         "int",
	"travel_rate":          "int",
	"server_message":       "text",
	"event_message":        "text",
	"why_am_i_recommended": "text",
}

type settingEntry struct {
	lead    string // leading whitespace and "- "
	key     string
	gap     string // whitespace after ":"
	raw     string // the value part before comment
	pad     string // whitespace padding between raw value and comment
	comment string // "# ..." including the #
}

var entryPattern = regexp.MustCompile(`^(\s*(?:- )?)([A-Za-z_0-9]+):(\s*)(.*)$`)

var (
	worldHeadPattern     = regexp.MustCompile(`^\s*#\s*Properties for (.+?)\s+\d+\s*$`)
	worldsSectionPattern = regexp.MustCompile(`^worlds:\s*$`)
	serverSectionPattern = regexp.MustCompile(`^server:\s*$`)
	commentLinePattern   = regexp.MustCompile(`^\s*#\s*`)
	notePattern          = regexp.MustCompile(`^#\s*`)
	doubleEscapePattern  = regexp.MustCompile(`\\(["\\])`)
	// A plain scalar may not start with an indicator, hold ": " or " #", or be a YAML word.
	yamlIndicatorPattern = regexp.MustCompile("^[-?:,\\[\\]{}#&*!|>'\"%@`]")
	yamlSeparatorPattern = regexp.MustCompile(`: |\s#`)
	yamlWordPattern      = regexp.MustCompile(`(?i)^(null|~|yes|no|on|off)$`)
)

func parseEntry(line string) *settingEntry {
	m := entryPattern.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	rest := m[4]
	comment := ""
	// Find comment: # preceded by space, outside quotes
	inQuote := false
	quoteChar := byte(0)
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if inQuote {
			if c == quoteChar {
				inQuote = false
			}
			continue
		}
		if c == '"' || c == '\'' {
			if i == 0 {
				inQuote = true
				quoteChar = c
			}
			continue
		}
		if c == '#' && (i == 0 || rest[i-1] == ' ' || rest[i-1] == '\t') {
			comment = rest[i:]
			rest = rest[:i]
			break
		}
	}
	raw := strings.TrimRight(rest, " \t")
	pad := rest[len(raw):]
	return &settingEntry{
		lead:    m[1],
		key:     m[2],
		gap:     m[3],
		raw:     raw,
		pad:     pad,
		comment: comment,
	}
}

func kindOf(raw string) string {
	if raw == "true" || raw == "false" {
		return "bool"
	}
	if matched, _ := regexp.MatchString(`^-?\d+$`, raw); matched {
		return "int"
	}
	if matched, _ := regexp.MatchString(`^-?\d*\.\d+$`, raw); matched {
		return "number"
	}
	return "text"
}

func quoteOf(raw string) byte {
	if len(raw) >= 2 && (raw[0] == '"' || raw[0] == '\'') && raw[len(raw)-1] == raw[0] {
		return raw[0]
	}
	return 0
}

func unquote(raw string) string {
	q := quoteOf(raw)
	if q == 0 {
		return raw
	}
	inner := raw[1 : len(raw)-1]
	if q == '"' {
		return doubleEscapePattern.ReplaceAllString(inner, "$1")
	}
	return strings.ReplaceAll(inner, "''", "'")
}

func readSettings(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(data), "\n")

	worlds := make([]map[string]any, 0)
	groups := make([]map[string]any, 0)

	section, worldName := "", ""
	var currentWorld, currentGroup, blockOption map[string]any
	blockDepth := -1

	for i, line := range lines {
		if worldsSectionPattern.MatchString(line) {
			section = "worlds"
			continue
		}
		if serverSectionPattern.MatchString(line) {
			section = "server"
			continue
		}
		if line != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") && !strings.HasPrefix(line, "#") {
			section = ""
			continue
		}
		trimmed := strings.TrimSpace(line)
		if section == "" || trimmed == "" {
			continue
		}

		if section == "worlds" {
			if head := worldHeadPattern.FindStringSubmatch(line); head != nil {
				worldName = head[1]
				continue
			}
			e := parseEntry(line)
			if e == nil || strings.HasPrefix(trimmed, "#") {
				continue
			}
			if strings.Contains(e.lead, "-") {
				name := worldName
				if name == "" {
					name = "World " + strconv.Itoa(len(worlds))
				}
				currentWorld = map[string]any{"index": len(worlds), "name": name, "fields": make(map[string]any), "last": i}
				worlds = append(worlds, currentWorld)
			}
			if currentWorld == nil {
				continue
			}
			fields := currentWorld["fields"].(map[string]any)
			fields[e.key] = map[string]any{
				"value": unquote(e.raw),
				"kind":  kindOf(e.raw),
				"line":  i,
				"note":  notePattern.ReplaceAllString(e.comment, ""),
			}
			currentWorld["last"] = i
			continue
		}

		// A comment heads a new group, or adds a note to a group with no options yet.
		if strings.HasPrefix(trimmed, "#") {
			note := commentLinePattern.ReplaceAllString(line, "")
			if currentGroup == nil || len(currentGroup["options"].([]map[string]any)) > 0 {
				currentGroup = map[string]any{"title": note, "notes": []string{}, "options": []map[string]any{}}
				groups = append(groups, currentGroup)
			} else {
				currentGroup["notes"] = append(currentGroup["notes"].([]string), note)
			}
			blockOption = nil
			continue
		}

		e := parseEntry(line)
		depth := len(line) - len(strings.TrimLeft(line, " \t"))
		if blockOption != nil && depth > blockDepth {
			was := blockOption["value"].(string)
			if was != "" {
				was += "\n"
			}
			blockOption["value"] = was + trimmed
			continue
		}
		blockOption = nil
		if e == nil {
			continue
		}
		if currentGroup == nil {
			currentGroup = map[string]any{"title": "Settings", "notes": []string{}, "options": []map[string]any{}}
			groups = append(groups, currentGroup)
		}
		secret := secretPattern.MatchString(e.key)
		opt := map[string]any{
			"key":    e.key,
			"kind":   "block",
			"value":  "",
			"secret": secret,
			"note":   notePattern.ReplaceAllString(e.comment, ""),
			"line":   i,
		}
		if e.raw != "" {
			opt["kind"] = kindOf(e.raw)
		}
		if secret {
			opt["set"] = unquote(e.raw) != ""
		} else {
			opt["value"] = unquote(e.raw)
		}
		currentGroup["options"] = append(currentGroup["options"].([]map[string]any), opt)
		if e.raw == "" {
			blockOption, blockDepth = opt, depth
		}
	}

	// Remove empty groups
	cleanGroups := make([]map[string]any, 0, len(groups))
	for _, g := range groups {
		if len(g["options"].([]map[string]any)) > 0 {
			cleanGroups = append(cleanGroups, g)
		}
	}

	return map[string]any{
		"worlds": worlds,
		"groups": cleanGroups,
	}, nil
}

func writeSettings(path string, changes map[string]any) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	text := string(data)
	lines := strings.Split(text, "\n")

	// Read current state
	now, err := readSettings(path)
	if err != nil {
		return 0, err
	}

	changed := 0

	// Build option key -> line index map
	options := make(map[string]map[string]any)
	for _, g := range now["groups"].([]map[string]any) {
		for _, o := range g["options"].([]map[string]any) {
			options[o["key"].(string)] = o
		}
	}

	// Process server changes
	if server, ok := changes["server"].(map[string]any); ok {
		for key, val := range server {
			o, ok := options[key]
			if !ok {
				return 0, &settingsBad{msg: "There is no setting called " + key + "."}
			}
			if o["kind"] == "block" {
				return 0, &settingsBad{msg: key + " is a list: change it in the file itself."}
			}
			e := parseEntry(lines[o["line"].(int)])
			if e == nil {
				continue
			}
			next, err := writtenValue(o["kind"].(string), e.raw, val, key)
			if err != nil {
				return 0, err
			}
			if next == e.raw {
				continue
			}
			head := e.lead + e.key + ":"
			if e.gap == "" {
				head += " "
			} else {
				head += e.gap
			}
			room := len(e.raw + e.pad)
			if e.comment == "" {
				lines[o["line"].(int)] = head + next
			} else {
				if len(next) < room {
					next = fmt.Sprintf("%-*s", room, next)
				} else {
					next = next + " "
				}
				lines[o["line"].(int)] = head + next + e.comment
			}
			changed++
		}
	}

	// Process world changes
	if worldsList, ok := changes["worlds"].([]any); ok {
		nowWorlds := now["worlds"].([]map[string]any)
		// Process in reverse order to preserve line numbers
		type worldChange struct {
			index  int
			fields map[string]any
		}
		var wcs []worldChange
		for _, w := range worldsList {
			if wm, ok := w.(map[string]any); ok {
				idx := -1
				if n, ok := wm["index"].(float64); ok {
					idx = int(n)
				}
				fm := make(map[string]any)
				if f, ok := wm["fields"].(map[string]any); ok {
					fm = f
				}
				wcs = append(wcs, worldChange{index: idx, fields: fm})
			}
		}
		// Sort by index descending
		for i := 0; i < len(wcs); i++ {
			for j := i + 1; j < len(wcs); j++ {
				if wcs[i].index < wcs[j].index {
					wcs[i], wcs[j] = wcs[j], wcs[i]
				}
			}
		}

		for _, wc := range wcs {
			if wc.index < 0 || wc.index >= len(nowWorlds) {
				return 0, &settingsBad{msg: "There is no world " + strconv.Itoa(wc.index) + "."}
			}
			world := nowWorlds[wc.index]
			fields := world["fields"].(map[string]any)
			add := make([]string, 0)

			for key, val := range wc.fields {
				kind, ok := worldFields[key]
				if !ok {
					return 0, &settingsBad{msg: "A world has no setting called " + key + "."}
				}
				label := world["name"].(string) + "'s " + key
				if had, ok := fields[key].(map[string]any); ok {
					e := parseEntry(lines[had["line"].(int)])
					if e == nil {
						continue
					}
					next, err := writtenValue(kind, e.raw, val, label)
					if err != nil {
						return 0, err
					}
					if next == e.raw {
						continue
					}
					head := e.lead + e.key + ":"
					if e.gap == "" {
						head += " "
					} else {
						head += e.gap
					}
					room := len(e.raw + e.pad)
					if e.comment == "" {
						lines[had["line"].(int)] = head + next
					} else {
						if len(next) < room {
							next = fmt.Sprintf("%-*s", room, next)
						} else {
							next = next + " "
						}
						lines[had["line"].(int)] = head + next + e.comment
					}
					changed++
				} else {
					next, err := writtenValue(kind, "", val, label)
					if err != nil {
						return 0, err
					}
					add = append(add, "    "+key+": "+next)
				}
			}

			if len(add) > 0 {
				lastLine := world["last"].(int) + 1
				newLines := make([]string, 0, len(lines)+len(add))
				newLines = append(newLines, lines[:lastLine]...)
				newLines = append(newLines, add...)
				newLines = append(newLines, lines[lastLine:]...)
				lines = newLines
				changed += len(add)
			}
		}
	}

	if changed > 0 {
		// Write backup
		backupPath := path + ".before-admin"
		if err := os.WriteFile(backupPath, []byte(text), 0644); err != nil {
			return 0, err
		}
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0644); err != nil {
			return 0, err
		}
	}

	return changed, nil
}

func writtenValue(kind, was string, value any, key string) (string, error) {
	switch kind {
	case "bool":
		b, ok := value.(bool)
		if !ok {
			return "", &settingsBad{msg: key + " is on or off."}
		}
		if b {
			return "true", nil
		}
		return "false", nil
	case "int":
		var n int64
		switch v := value.(type) {
		case float64:
			n = int64(v)
			if float64(n) != v || math.Abs(v) >= 1e15 {
				return "", &settingsBad{msg: key + " is a whole number."}
			}
		case int64:
			n = v
		case int:
			n = int64(v)
		default:
			return "", &settingsBad{msg: key + " is a whole number."}
		}
		return strconv.FormatInt(n, 10), nil
	case "number":
		var d float64
		switch v := value.(type) {
		case float64:
			d = v
		case int64:
			d = float64(v)
		case int:
			d = float64(v)
		default:
			return "", &settingsBad{msg: key + " is a number."}
		}
		// A whole number keeps its ".0", so the setting stays a number.
		out := strconv.FormatFloat(d, 'f', -1, 64)
		if !strings.Contains(out, ".") {
			out += ".0"
		}
		return out, nil
	default: // text
		text, ok := value.(string)
		if !ok || strings.Contains(text, "\n") || strings.Contains(text, "\r") {
			return "", &settingsBad{msg: key + " is one line of text."}
		}
		q := quoteOf(was)
		if q == '\'' {
			return "'" + strings.ReplaceAll(text, "'", "''") + "'", nil
		}
		plain := q == 0 && text != "" && text == strings.TrimSpace(text) &&
			!yamlIndicatorPattern.MatchString(text) && !yamlSeparatorPattern.MatchString(text) &&
			!strings.HasSuffix(text, ":") && kindOf(text) == "text" && !yamlWordPattern.MatchString(text)
		if plain {
			return text, nil
		}
		return `"` + strings.ReplaceAll(strings.ReplaceAll(text, `\`, `\\`), `"`, `\"`) + `"`, nil
	}
}
