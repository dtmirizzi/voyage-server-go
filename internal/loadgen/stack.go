package loadgen

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/server/channel"
	"github.com/dtmirizzi/voyage-go/internal/server/login"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

// DefaultMapID is Henesys (100000000), used for synthetic throwaway characters.
const DefaultMapID int32 = 100000000

// Credentials identifies one synthetic client account and character.
type Credentials struct {
	Username  string
	Password  string
	AccountID int32
	CharID    int32 // Optional: if 0, the first character in CHARLIST is chosen.
}

// StackConfig configures an in-process Go login + channel server stack.
type StackConfig struct {
	DSN       string // Defaults to database.DSNFromEnv()
	AssetsDir string // Defaults to FindAssetsDir()
	Clients   int    // Number of throwaway accounts/characters to seed
	MapID     int32  // Starting map ID (defaults to DefaultMapID = Henesys)
	Autosave  time.Duration
	Logger    *slog.Logger
}

// InProcessStack runs an in-process Go login server and channel server wired
// together via channel.Handoff against MySQL with throwaway accounts/characters.
type InProcessStack struct {
	loginAddr   string
	channelAddr string
	creds       []Credentials

	cancel    context.CancelFunc
	wg        sync.WaitGroup
	loginLn   net.Listener
	channelLn net.Listener
	loginDB   *database.DB
	channelDB *channel.DB
	rawDB     *sql.DB
	closeOnce sync.Once
	closeErr  error
}

// LoginAddr returns the ephemeral login server address ("127.0.0.1:<port>").
func (s *InProcessStack) LoginAddr() string { return s.loginAddr }

// ChannelAddr returns the ephemeral channel server address ("127.0.0.1:<port>").
func (s *InProcessStack) ChannelAddr() string { return s.channelAddr }

// Credentials returns a copy of the seeded throwaway client credentials.
func (s *InProcessStack) Credentials() []Credentials {
	out := make([]Credentials, len(s.creds))
	copy(out, s.creds)
	return out
}

// FindAssetsDir locates the extracted Voyage assets directory via ASSETS_PATH
// or ~/voyage-monorepo/voyage-assets.
func FindAssetsDir() (string, error) {
	if env := os.Getenv("ASSETS_PATH"); env != "" {
		if info, err := os.Stat(env); err == nil && info.IsDir() {
			return env, nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "voyage-monorepo", "voyage-assets")
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("loadgen: assets directory not found at %s (set ASSETS_PATH)", dir)
	}
	return dir, nil
}

// StartInProcessStack boots an in-process Go login + channel stack on ephemeral
// loopback ports and seeds cfg.Clients throwaway accounts/characters in MySQL.
// Call Close to shut down both servers cleanly and delete all throwaway rows.
func StartInProcessStack(ctx context.Context, cfg StackConfig) (*InProcessStack, error) {
	if cfg.Clients <= 0 {
		cfg.Clients = 1
	}
	if cfg.MapID == 0 {
		cfg.MapID = DefaultMapID
	}
	dsn := cfg.DSN
	if dsn == "" {
		dsn = database.DSNFromEnv()
	}
	assetsDir := cfg.AssetsDir
	if assetsDir == "" {
		var err error
		assetsDir, err = FindAssetsDir()
		if err != nil {
			return nil, err
		}
	}
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	rawDB, err := openRawMySQL(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("loadgen: open MySQL: %w", err)
	}

	s := &InProcessStack{rawDB: rawDB}
	cleanupOnErr := func() {
		_ = s.Close()
	}

	creds, err := seedThrowawayPlayers(ctx, rawDB, cfg.Clients, cfg.MapID)
	if err != nil {
		cleanupOnErr()
		return nil, err
	}
	s.creds = creds

	s.loginDB, err = database.Open(ctx, dsn)
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("loadgen: open login DB: %w", err)
	}
	s.channelDB, err = channel.OpenDB(ctx, dsn)
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("loadgen: open channel DB: %w", err)
	}

	maps, err := gamemap.NewRegistryFromAssets(assetsDir)
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("loadgen: open map registry: %w", err)
	}
	assets, err := channel.OpenAssets(assetsDir, log)
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("loadgen: open channel assets: %w", err)
	}

	s.loginLn, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("loadgen: listen login: %w", err)
	}
	s.channelLn, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("loadgen: listen channel: %w", err)
	}
	s.loginAddr = s.loginLn.Addr().String()
	s.channelAddr = s.channelLn.Addr().String()

	handoff := new(channel.Handoff)
	srvCtx, srvCancel := context.WithCancel(context.Background())
	s.cancel = srvCancel

	loginCfg := login.DefaultConfig()
	loginCfg.AuthenticatedClient = false

	chCfg := channel.DefaultConfig()
	chCfg.AuthenticatedClient = false
	chCfg.Autosave = cfg.Autosave
	chModel := world.FromConfig(config.Default())[0].Channel(1)
	chSrv := channel.New(chCfg, s.channelDB, channel.GameMaps{Registry: maps}, assets, handoff, log)

	s.wg.Add(2)
	go func() {
		defer s.wg.Done()
		_ = serveLoginWithHandoff(srvCtx, s.loginLn, loginCfg, s.loginDB, handoff, log)
	}()
	go func() {
		defer s.wg.Done()
		_ = chSrv.Serve(srvCtx, chModel, s.channelLn)
	}()

	return s, nil
}

// Close shuts down the in-process servers, waits for all sessions to complete
// logout, removes all seeded throwaway DB rows, and closes DB pools.
func (s *InProcessStack) Close() error {
	s.closeOnce.Do(func() {
		var errs []error
		if s.cancel != nil {
			s.cancel()
			s.wg.Wait()
		}
		if s.loginLn != nil {
			_ = s.loginLn.Close()
		}
		if s.channelLn != nil {
			_ = s.channelLn.Close()
		}
		if s.rawDB != nil && len(s.creds) > 0 {
			cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			for _, c := range s.creds {
				if c.CharID > 0 {
					_, _ = s.rawDB.ExecContext(cleanCtx, "DELETE FROM skills WHERE characterid = ?", c.CharID)
					_, _ = s.rawDB.ExecContext(cleanCtx, "DELETE FROM characters WHERE id = ? AND name = ?", c.CharID, c.Username)
				}
				if c.AccountID > 0 {
					_, _ = s.rawDB.ExecContext(cleanCtx, "DELETE FROM accounts WHERE id = ? AND name = ?", c.AccountID, c.Username)
				}
			}
		}
		if s.channelDB != nil {
			if err := s.channelDB.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		if s.loginDB != nil {
			if err := s.loginDB.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		if s.rawDB != nil {
			if err := s.rawDB.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		s.closeErr = errors.Join(errs...)
	})
	return s.closeErr
}

func openRawMySQL(ctx context.Context, dsn string) (*sql.DB, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return nil, err
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	pool := sql.OpenDB(connector)
	pool.SetMaxOpenConns(8)
	pool.SetMaxIdleConns(4)
	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return nil, err
	}
	return pool, nil
}

func seedThrowawayPlayers(ctx context.Context, rawDB *sql.DB, count int, mapID int32) ([]Credentials, error) {
	var runTag [3]byte
	if _, err := rand.Read(runTag[:]); err != nil {
		return nil, err
	}
	prefix := "lg" + hex.EncodeToString(runTag[:])
	password := "loadgenpass1"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		return nil, fmt.Errorf("loadgen: hash throwaway password: %w", err)
	}

	creds := make([]Credentials, 0, count)
	for i := range count {
		// MapleStory character names are <= 12 chars: "lg" + 6 hex + 2-3 digits = 10-11 chars.
		name := fmt.Sprintf("%s%02d", prefix, i)
		res, err := rawDB.ExecContext(ctx,
			"INSERT INTO accounts (name, password, gender, tos, loggedin, birthday, tempban) VALUES (?, ?, 0, 1, 0, '2005-05-11', '2005-05-11 00:00:00')",
			name, string(hash))
		if err != nil {
			return creds, fmt.Errorf("loadgen: insert account %s: %w", name, err)
		}
		accID64, err := res.LastInsertId()
		if err != nil || accID64 <= 0 {
			return creds, fmt.Errorf("loadgen: account id for %s: %w", name, err)
		}
		accID := int32(accID64)

		c := character.NewDefault(accID)
		c.Name = name
		c.MapID = mapID
		c.SpawnPoint = 0
		query, args := character.InsertCharacterSQL(c)
		res, err = rawDB.ExecContext(ctx, query, args...)
		if err != nil {
			creds = append(creds, Credentials{Username: name, Password: password, AccountID: accID})
			return creds, fmt.Errorf("loadgen: insert character %s: %w", name, err)
		}
		charID64, err := res.LastInsertId()
		if err != nil || charID64 <= 0 {
			creds = append(creds, Credentials{Username: name, Password: password, AccountID: accID})
			return creds, fmt.Errorf("loadgen: character id for %s: %w", name, err)
		}
		creds = append(creds, Credentials{
			Username:  name,
			Password:  password,
			AccountID: accID,
			CharID:    int32(charID64),
		})
	}
	return creds, nil
}

// --- Login -> Channel handoff wiring (mirrors cmd/voyaged/handoff.go) ---

type loginClientKey struct{}

type loginClient struct {
	remoteIP string
	hwid     string
}

type handoffStore struct {
	login.Store
	handoff *channel.Handoff
}

func (s handoffStore) SetHWID(ctx context.Context, id int32, hwid string) error {
	if c, ok := ctx.Value(loginClientKey{}).(*loginClient); ok {
		c.hwid = hwid
	}
	return s.Store.SetHWID(ctx, id, hwid)
}

func (s handoffStore) SetLoginState(ctx context.Context, id int32, state database.LoginState, at time.Time) error {
	if c, ok := ctx.Value(loginClientKey{}).(*loginClient); ok && state == database.ServerTransition && c.hwid != "" {
		s.handoff.Put(c.remoteIP, c.hwid)
	}
	return s.Store.SetLoginState(ctx, id, state, at)
}

func serveLoginWithHandoff(ctx context.Context, ln net.Listener, cfg login.Config, store login.Store, handoff *channel.Handoff, log *slog.Logger) error {
	srv, err := login.New(cfg, handoffStore{Store: store, handoff: handoff}, log)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	var clients sync.WaitGroup
	defer clients.Wait()
	for {
		conn, err := ln.Accept()
		if ctx.Err() != nil {
			if err == nil {
				_ = conn.Close()
			}
			return nil
		}
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			continue
		}
		client := &loginClient{remoteIP: channel.RemoteIP(conn.RemoteAddr())}
		clients.Go(func() {
			_ = srv.Serve(context.WithValue(ctx, loginClientKey{}, client), newOnceListener(conn))
		})
	}
}

type onceListener struct {
	addr   net.Addr
	conns  chan net.Conn
	closed chan struct{}
	close  func()
}

func newOnceListener(conn net.Conn) *onceListener {
	l := &onceListener{
		addr:   conn.LocalAddr(),
		conns:  make(chan net.Conn, 1),
		closed: make(chan struct{}),
	}
	l.close = sync.OnceFunc(func() { close(l.closed) })
	l.conns <- &onceConn{Conn: conn, l: l}
	return l
}

func (l *onceListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *onceListener) Close() error {
	l.close()
	select {
	case c := <-l.conns:
		return c.Close()
	default:
		return nil
	}
}

func (l *onceListener) Addr() net.Addr { return l.addr }

type onceConn struct {
	net.Conn
	l *onceListener
}

func (c *onceConn) Close() error {
	c.l.close()
	return c.Conn.Close()
}
