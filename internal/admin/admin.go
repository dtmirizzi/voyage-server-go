package admin

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Package admin is the Go port of net/server/admin/ (AdminServer.java and
// BotApi.java): the admin page's HTTP API and the bot service's routes.

// Config configures the admin HTTP server.  Port of the settings read in
// AdminServer.java (ADMIN_HOST, ADMIN_PORT, ADMIN_PASSWORD, BOT_API_KEY).
type Config struct {
	Host       string // ADMIN_HOST, empty = 0.0.0.0
	Port       int    // ADMIN_PORT
	Password   string // ADMIN_PASSWORD (also the in-game admin account's password)
	BotKey     string // BOT_API_KEY (empty = bot routes are off, as in Java)
	ConfigPath string // config.yaml path for /api/settings
	AssetsDir  string // assets folder path reported by /api/status
}

// DefaultConfig returns the defaults the Java admin uses for ports and bind host.
func DefaultConfig() Config {
	return Config{Host: "0.0.0.0", Port: 8585}
}

// ConfigFromEnv applies the env overrides AdminServer.setting() checks.
func ConfigFromEnv(base Config) Config {
	if v := os.Getenv("ADMIN_HOST"); v != "" {
		base.Host = v
	}
	if v := os.Getenv("ADMIN_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			base.Port = n
		}
	}
	if v := os.Getenv("ADMIN_PASSWORD"); v != "" {
		base.Password = v
	}
	if v := os.Getenv("BOT_API_KEY"); v != "" {
		base.BotKey = v
	}
	return base
}

// Runtime is what the admin page needs from the live game servers (online
// players, kicks, notices, etc.).  Without one (no game channel runs in this
// process, or it is not up yet) lists come from the database alone, and routes
// that have to reach the game say that they cannot.
type Runtime interface {
	// OnlineCharacters returns info on the characters currently in game.
	OnlineCharacters() []LiveCharacter
	// StatusInfo returns extra live fields for /api/status (world player counts).
	StatusInfo() StatusInfo
	// Kick disconnects a named character (must be online). Returns false if not online.
	Kick(name string, reason string) bool
	// Notice broadcasts a notice to every online player.
	Notice(text string) int // returns how many received it
	// IsOnline reports whether a named character is in the game.
	IsOnline(name string) bool
	// SetGMLevel gives a character in the game a GM level at once, and tells it.
	// online is false if there is none of the name, which is no error. A character
	// that was leaving has been saved when it returns, so a row written after it
	// stays.
	SetGMLevel(name string, level int) (online bool, err error)
	// Shutdown ends the server process after answering. Used by /api/control.
	Shutdown(restart bool)
}

// LiveCharacter describes an online player for the admin page.
type LiveCharacter struct {
	ID      int32
	Name    string
	Level   int32
	Job     int32
	MapID   int32
	MapName string
	World   int
	Channel int
	GM      int32
	// Busy marks a character whose session did not answer in time: Level, Job and
	// MapName are unknown, and the database's are shown.
	Busy bool
}

// StatusInfo is the live part of GET /api/status.
type StatusInfo struct {
	Online bool
	Since  time.Time
	Worlds []WorldStatus
	Memory map[string]int64 // "used", "max"
	// Accounts holds the account of every character in the game, to count bots.
	Accounts []int32
}

// WorldStatus is one world entry of /api/status.
type WorldStatus struct {
	ID       int             `json:"id"`
	Name     string          `json:"name"`
	Players  int             `json:"players"`
	Channels []ChannelStatus `json:"channels"`
}

// ChannelStatus is one channel entry of /api/status.
type ChannelStatus struct {
	ID      int `json:"id"`
	Players int `json:"players"`
}

// Server is the admin HTTP server.  Port of net/server/admin/AdminServer.java.
type Server struct {
	cfg     Config
	db      *sql.DB
	tokens  *Tokens
	rt      atomic.Pointer[Runtime]
	stop    func(restart bool) // ends the process; see SetStop
	places  func(mapID int32) string
	log     *slog.Logger
	started time.Time

	mu         sync.Mutex
	sessions   map[string]time.Time
	adminFails map[string]failRec
	botFails   map[string]failRec
	logs       []logLine
}

type failRec struct {
	count int
	first time.Time
}

// New builds an admin server.  tokens may be nil (one is created); db may be nil
// (DB-backed routes then return 500s while non-DB routes still answer).
func New(cfg Config, db *sql.DB, tokens *Tokens, rt Runtime, log *slog.Logger) *Server {
	if tokens == nil {
		tokens = NewTokens()
	}
	if log == nil {
		log = slog.Default()
	}
	if cfg.Host == "" {
		cfg.Host = "0.0.0.0"
	}
	s := &Server{
		cfg: cfg, db: db, tokens: tokens, log: log, started: time.Now(),
		sessions: map[string]time.Time{}, adminFails: map[string]failRec{}, botFails: map[string]failRec{},
	}
	if rt != nil {
		s.SetRuntime(rt)
	}
	return s
}

// SetRuntime connects the live game servers, which come up after the admin page
// does. It is safe while the page is served.
func (s *Server) SetRuntime(rt Runtime) { s.rt.Store(&rt) }

// runtime returns the live game servers, or nil.
func (s *Server) runtime() Runtime {
	if p := s.rt.Load(); p != nil {
		return *p
	}
	return nil
}

// SetPlaceNames gives the Players tab the names of the maps of offline
// characters; without it they have none. Call it before serving.
func (s *Server) SetPlaceNames(name func(mapID int32) string) { s.places = name }

// SetStop gives /api/control a way to end a process that has no Runtime, such as
// one that runs only the login server. Call it before serving.
func (s *Server) SetStop(stop func(restart bool)) { s.stop = stop }

// Tokens exposes the token store (shared with the login server's bot check).
func (s *Server) Tokens() *Tokens { return s.tokens }

// Addr returns host:port for binding.
func (s *Server) Addr() string {
	return net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.Port))
}

// Start listens and serves until ctx is done.  Port of AdminServer.start().
func (s *Server) Start(ctx context.Context) error {
	if s.cfg.Port <= 0 {
		return errors.New("admin: ADMIN_PORT must be positive")
	}
	if s.cfg.Password == "" {
		s.log.Warn("the admin page is off: it has a port but no password", "port", s.cfg.Port)
		return nil
	}
	srv := &http.Server{
		Addr:              s.Addr(),
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	s.log.Info("admin page on http://" + srv.Addr + "/")
	select {
	case <-ctx.Done():
		_ = srv.Close()
		return nil
	case err := <-errCh:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}

// Handler returns the http.Handler for the admin server.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.route)
	return mux
}

// route mirrors AdminServer.handle: /api/* goes to the API, everything else is
// a static page asset from resources/admin (allowed names [a-z]+.(html|js|css)).
func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if len(p) >= 5 && p[:5] == "/api/" {
		s.routeAPI(w, r)
		return
	}
	s.serveStatic(w, r)
}

func (s *Server) routeAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	route := r.URL.Path[4:]
	// Bot service: its own key, no admin sign-in.  Port of AdminServer.api.
	if route == "/bots" || (len(route) >= 6 && route[:6] == "/bots/") {
		s.handleBots(w, r, route)
		return
	}
	s.handleAdminAPI(w, r, route)
}

// ---- shared helpers (AdminServer.java plumbing) ----

const bodyMax = 1 << 20 // BODY_MAX = 1 << 20

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

// readBody parses a JSON object body (max 1 MiB), like AdminServer.body.
func readBody(r *http.Request) (map[string]any, error) {
	if r.Body == nil {
		return map[string]any{}, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, bodyMax+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > bodyMax {
		return nil, wireError("That is too much to send.")
	}
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, wireError("That is not something to do.")
	}
	return m, nil
}

func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func digestHex(s string) [32]byte { return sha256.Sum256([]byte(s)) }

func equalDigest(a, b [32]byte) bool {
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

// failAllowed reports whether an IP may try again given `tries` failures within `lock`.
func (s *Server) failAllowed(m map[string]failRec, key string, tries int, lock time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := m[key]
	if !ok {
		return true
	}
	if time.Since(f.first) >= lock {
		delete(m, key)
		return true
	}
	return f.count < tries
}

func (s *Server) failNote(m map[string]failRec, key string, lock time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	f := m[key]
	if now.Sub(f.first) >= lock {
		f = failRec{first: now}
	}
	f.count++
	m[key] = f
}

func (s *Server) failClear(m map[string]failRec, key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(m, key)
}

// logLine is one entry of GET /api/log. Port of net/server/admin/AdminLog.java's
// map ("n", "t", "level", "text").
type logLine struct {
	N     uint64 `json:"n"`
	T     int64  `json:"t"`
	Level string `json:"level"`
	Text  string `json:"text"`
}

// appendLog adds a line to the ring, keeping at most 2000 like AdminLog.
func (s *Server) appendLog(level, text string) logLine {
	if len(text) > 4000 {
		text = text[:4000]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var next uint64
	if n := len(s.logs); n > 0 {
		next = s.logs[n-1].N + 1
	} else {
		next = 1
	}
	l := logLine{N: next, T: time.Now().UnixMilli(), Level: level, Text: text}
	s.logs = append(s.logs, l)
	if len(s.logs) > 2000 {
		s.logs = s.logs[len(s.logs)-2000:]
	}
	return l
}

// wireError carries a verbatim message for the API response (Java's exact text),
// without Go's error-string style constraints.
type wireError string

func (e wireError) Error() string { return string(e) }
