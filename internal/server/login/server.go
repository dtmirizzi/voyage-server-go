package login

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/database"
)

// Store is what the login flow needs of the database. *database.DB implements it.
type Store interface {
	AccountByName(ctx context.Context, name string) (*database.Account, error)
	CreateAccount(ctx context.Context, name, passwordHash string) (int32, error)
	SetPasswordByName(ctx context.Context, name, passwordHash string) error
	AccountLoginState(ctx context.Context, id int32) (database.LoginState, sql.NullTime, error)
	SetLoginState(ctx context.Context, id int32, state database.LoginState, at time.Time) error
	ClearLoginState(ctx context.Context, id int32) error
	SetPIN(ctx context.Context, id int32, pin string) error
	SetPIC(ctx context.Context, id int32, pic string) error
	SetGender(ctx context.Context, id int32, gender int8) error
	SetHWID(ctx context.Context, id int32, hwid string) error
	SetMACs(ctx context.Context, id int32, macs string) error
	AcceptTOS(ctx context.Context, id int32) (already bool, err error)
	TempBan(ctx context.Context, id int32) (time.Time, error)
	BanReason(ctx context.Context, id int32) (int8, error)
	IPBanned(ctx context.Context, ip string) (bool, error)
	HWIDBanned(ctx context.Context, hwid string) (bool, error)
	MACBanned(ctx context.Context, macs []string) (bool, error)
	CharacterWorlds(ctx context.Context, accountID int32) (map[int32]int8, error)
	CharacterSlots(ctx context.Context, accountID int32) (int8, error)
	Characters(ctx context.Context, accountID int32, world int) ([]database.Character, error)
	CharacterDeletionChecks(ctx context.Context, characterID int32) (database.DeletionChecks, error)
	DeleteCharacter(ctx context.Context, characterID int32) error
	CharNameInUse(ctx context.Context, name string) (bool, error)
	CreateCharacter(ctx context.Context, c *character.Character, items []database.StartingItem) (int32, error)
}

// timing holds the connection's timeouts, which tests shorten.
type timing struct {
	keyWait   time.Duration // ClientKeyHandler.java WAIT_SECONDS
	idle      time.Duration // ServerChannelInitializer.java IDLE_TIME_SECONDS
	pongWait  time.Duration // Client.java checkIfIdle
	loginIdle time.Duration // Server.java registerLoginState
	idleCheck time.Duration // Server.java disconnectIdlesOnLoginTask
	// Client.java canRequestCharlist
	viewAllWait time.Duration
}

// Server is the login server.
//
// Unlike Java's startup it does not reset every account's loggedin (Server.java
// setAllLoggedOut): it may be running beside a Java server on the same database, whose
// players that would log out.
//
// Port of net/netty/LoginServer.java and LoginServerInitializer.java.
type Server struct {
	cfg    Config
	store  Store
	log    *slog.Logger
	timing timing

	bcryptCost int // for new hashes; tests lower it

	online onlineClients
	bypass loginBypass
}

// New returns a server that is not listening yet.
func New(cfg Config, store Store, log *slog.Logger) (*Server, error) {
	if len(cfg.Worlds) > len(worldNames) {
		return nil, fmt.Errorf("login: %d worlds, but only %d have names", len(cfg.Worlds), len(worldNames))
	}
	return &Server{
		cfg:        cfg,
		store:      store,
		log:        log,
		bcryptCost: javaBcryptCost,
		timing: timing{
			keyWait:   5 * time.Second,
			idle:      30 * time.Second,
			pongWait:  15 * time.Second,
			loginIdle: 10 * time.Minute,
			idleCheck: 5 * time.Minute,

			viewAllWait: 877 * time.Millisecond,
		},
	}, nil
}

// ListenAndServe listens on the configured port until ctx is done.
// Port of net/netty/LoginServer.java start.
func (srv *Server) ListenAndServe(ctx context.Context) error {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", ":"+strconv.Itoa(srv.cfg.Port))
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	return srv.Serve(ctx, ln)
}

// Serve accepts connections on ln until ctx is done. Then it closes ln and every
// connection, and returns once their accounts are logged out.
// Port of net/netty/LoginServer.java start and stop.
func (srv *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv.log.Info("login server listening", "addr", ln.Addr().String())
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	var sessions sync.WaitGroup
	defer sessions.Wait()
	for {
		conn, err := ln.Accept()
		if ctx.Err() != nil {
			if err == nil {
				_ = conn.Close()
			}
			return nil
		}
		if errors.Is(err, net.ErrClosed) {
			return fmt.Errorf("login: %w", err)
		}
		if err != nil { // such as too many open files: it may pass
			srv.log.Warn("accept failed", "err", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		sessions.Go(func() { newSession(srv, conn).run(ctx) })
	}
}
