package testclient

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
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/movement"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/server/channel"
	"github.com/dtmirizzi/voyage-go/internal/server/login"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

func TestChannelCodecHelpers(t *testing.T) {
	// CharSelect + CharSelectWithPIC
	sel := BuildCharSelectPayload(42, "", "")
	r := packet.NewReader(sel)
	if got := r.ReadInt(); got != 42 {
		t.Fatalf("charID = %d, want 42", got)
	}
	if got := r.ReadLengthPrefixedString(); got != DefaultMACs {
		t.Fatalf("macs = %q, want %q", got, DefaultMACs)
	}
	if got := r.ReadLengthPrefixedString(); got != DefaultHost {
		t.Fatalf("host = %q, want %q", got, DefaultHost)
	}

	selPic := BuildCharSelectWithPICPayload("123456", 99, "AA-BB", "AABBCCDDEEFF_01020304")
	rp := packet.NewReader(selPic)
	if got := rp.ReadLengthPrefixedString(); got != "123456" {
		t.Fatalf("pic = %q, want 123456", got)
	}
	if got := rp.ReadInt(); got != 99 {
		t.Fatalf("charID = %d, want 99", got)
	}

	// ServerIP parse
	w := packet.NewWriter()
	w.WriteShort(0)
	w.WriteBytes([]byte{127, 0, 0, 1})
	w.WriteShort(7575)
	w.WriteInt(42)
	w.WriteZeroBytes(5)
	sip, err := ParseServerIP(w.Bytes())
	if err != nil {
		t.Fatalf("ParseServerIP: %v", err)
	}
	if sip.ErrorCode != 0 || sip.Addr() != "127.0.0.1:7575" || sip.CharID != 42 {
		t.Fatalf("ServerIP = %+v", sip)
	}

	// MovePlayer build + Send_MOVE_PLAYER parse
	cmds := []movement.Command{
		movement.AbsoluteMove{
			Type:     movement.Normal,
			Pos:      packet.Point{X: 1473, Y: 260},
			Foothold: 126,
			Stance:   2,
			Duration: 120,
		},
	}
	moveReq, err := BuildMovePlayerPayload(112, 197, cmds)
	if err != nil {
		t.Fatalf("BuildMovePlayerPayload: %v", err)
	}
	mr := packet.NewReader(moveReq)
	mr.Skip(5)
	if sx, sy := mr.ReadShort(), mr.ReadShort(); sx != 112 || sy != 197 {
		t.Fatalf("start = (%d, %d), want (112, 197)", sx, sy)
	}
	rawPath := mr.Bytes()

	mw := packet.NewWriter()
	mw.WriteInt(42)
	mw.WriteShort(112)
	mw.WriteShort(197)
	mw.WriteBytes(rawPath)
	mb, err := ParseMovePlayer(mw.Bytes())
	if err != nil {
		t.Fatalf("ParseMovePlayer: %v", err)
	}
	if mb.CharID != 42 || mb.StartX != 112 || mb.StartY != 197 || len(mb.Commands) != 1 {
		t.Fatalf("MoveBroadcast = %+v", mb)
	}
	abs, ok := mb.Commands[0].(movement.AbsoluteMove)
	if !ok || abs.Pos.X != 1473 || abs.Pos.Y != 260 || abs.Foothold != 126 || abs.Stance != 2 {
		t.Fatalf("AbsoluteMove = %+v", mb.Commands[0])
	}

	// GeneralChat build + Send_CHATTEXT parse
	chatReq := BuildGeneralChatPayload("hi map", 0)
	cr := packet.NewReader(chatReq)
	if cr.ReadLengthPrefixedString() != "hi map" || cr.ReadUnsignedByte() != 0 {
		t.Fatal("GeneralChat payload mismatch")
	}
	cw := packet.NewWriter()
	cw.WriteInt(42)
	cw.WriteBool(false)
	cw.WriteMapleString("hi map")
	cw.WriteByteInt(0)
	msg, err := ParseChatText(cw.Bytes())
	if err != nil {
		t.Fatalf("ParseChatText: %v", err)
	}
	if msg.CharID != 42 || msg.WhiteBG || msg.Text != "hi map" || msg.Show != 0 {
		t.Fatalf("ChatMessage = %+v", msg)
	}

	// E2E capture write + ReadCapture compatibility
	rec := NewRecorder()
	capPath := filepath.Join(t.TempDir(), "go_e2e.json")
	snap := rec.SnapshotE2E("unit_e2e", "127.0.0.1:8484", "127.0.0.1:7575", "alice",
		Hello{Version: 83, Patch: "1", Locale: 8},
		Hello{Version: 83, Patch: "1", Locale: 8})
	if err := WriteE2ECapture(capPath, snap); err != nil {
		t.Fatalf("WriteE2ECapture: %v", err)
	}
	got, err := ReadCapture(capPath)
	if err != nil {
		t.Fatalf("ReadCapture: %v", err)
	}
	if got.Scenario != "unit_e2e" || got.Account != "alice" {
		t.Fatalf("ReadCapture = %+v", got)
	}
}

// --- In-process login -> channel handoff wiring (mirrors cmd/voyaged/handoff.go) ---

type e2eLoginClientKey struct{}

type e2eLoginClient struct {
	remoteIP string
	hwid     string
}

type e2eHandoffStore struct {
	login.Store
	handoff *channel.Handoff
}

func (s e2eHandoffStore) SetHWID(ctx context.Context, id int32, hwid string) error {
	if c, ok := ctx.Value(e2eLoginClientKey{}).(*e2eLoginClient); ok {
		c.hwid = hwid
	}
	return s.Store.SetHWID(ctx, id, hwid)
}

func (s e2eHandoffStore) SetLoginState(ctx context.Context, id int32, state database.LoginState, at time.Time) error {
	if c, ok := ctx.Value(e2eLoginClientKey{}).(*e2eLoginClient); ok && state == database.ServerTransition && c.hwid != "" {
		s.handoff.Put(c.remoteIP, c.hwid)
	}
	return s.Store.SetLoginState(ctx, id, state, at)
}

func serveLoginInProcess(ctx context.Context, ln net.Listener, cfg login.Config, store login.Store, handoff *channel.Handoff, log *slog.Logger) error {
	srv, err := login.New(cfg, e2eHandoffStore{Store: store, handoff: handoff}, log)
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
		client := &e2eLoginClient{remoteIP: channel.RemoteIP(conn.RemoteAddr())}
		clients.Go(func() {
			_ = srv.Serve(context.WithValue(ctx, e2eLoginClientKey{}, client), newOnceListener(conn))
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

// --- Throwaway DB helpers ---

type throwawayPlayer struct {
	accountID int32
	charID    int32
	name      string
	password  string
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
	pool.SetMaxOpenConns(4)
	pool.SetMaxIdleConns(2)
	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return nil, err
	}
	return pool, nil
}

func createThrowawayPlayer(ctx context.Context, rawDB *sql.DB, mapID int32) (throwawayPlayer, func(), error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return throwawayPlayer{}, nil, err
	}
	name := "e2e" + hex.EncodeToString(b[:])
	password := "e2epass123"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		return throwawayPlayer{}, nil, err
	}

	res, err := rawDB.ExecContext(ctx,
		"INSERT INTO accounts (name, password, gender, tos, loggedin, birthday, tempban) VALUES (?, ?, 0, 1, 0, '2005-05-11', '2005-05-11 00:00:00')",
		name, string(hash))
	if err != nil {
		return throwawayPlayer{}, nil, fmt.Errorf("insert throwaway account: %w", err)
	}
	accID64, err := res.LastInsertId()
	if err != nil || accID64 <= 0 {
		return throwawayPlayer{}, nil, fmt.Errorf("throwaway account id: %d, %w", accID64, err)
	}
	accID := int32(accID64)

	c := character.NewDefault(accID)
	c.Name = name
	c.MapID = mapID
	c.SpawnPoint = 0
	query, args := character.InsertCharacterSQL(c)
	res, err = rawDB.ExecContext(ctx, query, args...)
	if err != nil {
		_, _ = rawDB.ExecContext(context.Background(), "DELETE FROM accounts WHERE id = ? AND name = ?", accID, name)
		return throwawayPlayer{}, nil, fmt.Errorf("insert throwaway character: %w", err)
	}
	charID64, err := res.LastInsertId()
	if err != nil || charID64 <= 0 {
		_, _ = rawDB.ExecContext(context.Background(), "DELETE FROM accounts WHERE id = ? AND name = ?", accID, name)
		return throwawayPlayer{}, nil, fmt.Errorf("throwaway character id: %d, %w", charID64, err)
	}
	charID := int32(charID64)

	cleanup := func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = rawDB.ExecContext(cleanCtx, "DELETE FROM skills WHERE characterid = ?", charID)
		_, _ = rawDB.ExecContext(cleanCtx, "DELETE FROM characters WHERE id = ? AND name = ?", charID, name)
		_, _ = rawDB.ExecContext(cleanCtx, "DELETE FROM accounts WHERE id = ? AND name = ?", accID, name)
	}

	return throwawayPlayer{
		accountID: accID,
		charID:    charID,
		name:      name,
		password:  password,
	}, cleanup, nil
}

func findAssetsDir() (string, error) {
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
		return "", fmt.Errorf("assets directory not found at %s", dir)
	}
	return dir, nil
}

// TestEndToEndGoSession drives the entire Go server stack in-process:
// login server (ephemeral port) + channel server (ephemeral port) wired to local
// MySQL with throwaway account/character rows:
//
//	login -> serverlist -> charlist -> select char -> channel migrate ->
//	enter-world -> move -> broadcast check -> chat -> broadcast check ->
//	clean disconnect -> DB persistence check -> capture -> goroutine leak check.
func TestEndToEndGoSession(t *testing.T) {
	assetsDir, err := findAssetsDir()
	if err != nil {
		t.Skipf("skipping e2e test (assets unavailable): %v", err)
	}

	dsn := database.DSNFromEnv()
	probeCtx, probeCancel := context.WithTimeout(context.Background(), 3*time.Second)
	probeDB, err := openRawMySQL(probeCtx, dsn)
	probeCancel()
	if err != nil {
		t.Skipf("skipping e2e test (MySQL unavailable at %s): %v", dsn, err)
	}
	_ = probeDB.Close()

	// Warm up Go's runtime cleanup goroutine once before recording the baseline
	// (chathandler.go uses runtime.AddCleanup).
	sentinel := new(int)
	runtime.AddCleanup(sentinel, func(int) {}, 0)
	runtime.KeepAlive(sentinel)
	runtime.GC()
	time.Sleep(20 * time.Millisecond)

	baselineGoroutines := runtime.NumGoroutine()

	runEndToEndSession(t, dsn, assetsDir)

	// Goleak-style check without external dependencies: retry briefly while
	// background connection/pool goroutines settle.
	deadline := time.Now().Add(3 * time.Second)
	for {
		runtime.GC()
		if cur := runtime.NumGoroutine(); cur <= baselineGoroutines {
			break
		}
		if time.Now().After(deadline) {
			cur := runtime.NumGoroutine()
			buf := make([]byte, 64*1024)
			n := runtime.Stack(buf, true)
			t.Fatalf("goroutine leak detected: before=%d after=%d\n%s", baselineGoroutines, cur, string(buf[:n]))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func runEndToEndSession(t *testing.T, dsn, assetsDir string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Raw DB strictly for throwaway row lifecycle and post-disconnect DB assertions.
	rawDB, err := openRawMySQL(ctx, dsn)
	if err != nil {
		t.Fatalf("open raw MySQL: %v", err)
	}
	defer func() { _ = rawDB.Close() }()

	// Henesys (100000000) has multiple spawn points:
	//   portal 0 at (112, 197), portal 1 at (1473, 260).
	// Moving to (1473, 260) causes disconnect save to persist spawnpoint = 1.
	const henesysMapID int32 = 100000000
	alice, cleanAlice, err := createThrowawayPlayer(ctx, rawDB, henesysMapID)
	if err != nil {
		t.Fatalf("create throwaway alice: %v", err)
	}
	defer cleanAlice()

	bob, cleanBob, err := createThrowawayPlayer(ctx, rawDB, henesysMapID)
	if err != nil {
		t.Fatalf("create throwaway bob: %v", err)
	}
	defer cleanBob()

	// Capture initial lastLogoutTime to verify disconnect updates it.
	var initialLogout sql.NullTime
	if err := rawDB.QueryRowContext(ctx, "SELECT lastLogoutTime FROM characters WHERE id = ?", alice.charID).Scan(&initialLogout); err != nil {
		t.Fatalf("query initial lastLogoutTime: %v", err)
	}

	// Open server DB pools, map registry, and channel assets.
	loginDB, err := database.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open login DB: %v", err)
	}
	defer func() { _ = loginDB.Close() }()

	channelDB, err := channel.OpenDB(ctx, dsn)
	if err != nil {
		t.Fatalf("open channel DB: %v", err)
	}
	defer func() { _ = channelDB.Close() }()

	maps, err := gamemap.NewRegistryFromAssets(assetsDir)
	if err != nil {
		t.Fatalf("open map registry: %v", err)
	}
	silentLog := slog.New(slog.NewTextHandler(io.Discard, nil))
	assets, err := channel.OpenAssets(assetsDir, silentLog)
	if err != nil {
		t.Fatalf("open channel assets: %v", err)
	}

	// Ephemeral TCP listeners for both login and channel servers.
	loginLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen login: %v", err)
	}
	channelLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = loginLn.Close()
		t.Fatalf("listen channel: %v", err)
	}
	loginAddr := loginLn.Addr().String()
	channelAddr := channelLn.Addr().String()

	handoff := new(channel.Handoff)
	srvCtx, srvCancel := context.WithCancel(ctx)
	var srvWG sync.WaitGroup
	defer func() {
		srvCancel()
		srvWG.Wait()
	}()

	// Start in-process login server.
	loginCfg := login.DefaultConfig()
	loginCfg.AuthenticatedClient = false
	srvWG.Add(1)
	go func() {
		defer srvWG.Done()
		if err := serveLoginInProcess(srvCtx, loginLn, loginCfg, loginDB, handoff, silentLog); err != nil && srvCtx.Err() == nil {
			t.Errorf("login server error: %v", err)
		}
	}()

	// Start in-process channel server (Autosave disabled so persistence is proven by disconnect hook).
	chCfg := channel.DefaultConfig()
	chCfg.AuthenticatedClient = false
	chCfg.Autosave = 0
	chModel := world.FromConfig(config.Default())[0].Channel(1)
	chSrv := channel.New(chCfg, channelDB, channel.GameMaps{Registry: maps}, assets, handoff, silentLog)
	srvWG.Add(1)
	go func() {
		defer srvWG.Done()
		if err := chSrv.Serve(srvCtx, chModel, channelLn); err != nil && srvCtx.Err() == nil {
			t.Errorf("channel server error: %v", err)
		}
	}()

	// 1. Connect observer (bob) into Henesys first so we can verify map-wide
	//    Send_MOVE_PLAYER and Send_CHATTEXT broadcasts across two live sessions.
	bobLogin, err := Dial(ctx, loginAddr, WithTimeout(5*time.Second))
	if err != nil {
		t.Fatalf("bob dial login: %v", err)
	}
	if _, err := bobLogin.RunLoginFlow(ctx, bob.name, bob.password, LoginFlowOptions{World: 0, Channel: 0}); err != nil {
		_ = bobLogin.Close()
		t.Fatalf("bob login flow: %v", err)
	}
	if _, err := bobLogin.SelectChar(ctx, bob.charID, DefaultMACs, "001122334455_AABBCCDD"); err != nil {
		_ = bobLogin.Close()
		t.Fatalf("bob select char: %v", err)
	}
	_ = bobLogin.Close()

	bobChan, err := DialChannel(ctx, channelAddr, bob.charID, WithTimeout(5*time.Second))
	if err != nil {
		t.Fatalf("bob dial channel: %v", err)
	}
	defer func() { _ = bobChan.Close() }()
	bobEnter, err := bobChan.ReceiveEnterWorld(ctx, 200*time.Millisecond)
	if err != nil {
		t.Fatalf("bob enter world: %v", err)
	}
	if !hasOpcode(bobEnter, opcodes.Send_SET_FIELD) {
		t.Fatalf("bob enter world missing Send_SET_FIELD (got %d packets)", len(bobEnter))
	}

	// 2. Primary player (alice): full recorded session login -> channel -> move -> chat.
	rec := NewRecorder()
	aliceLogin, err := Dial(ctx, loginAddr, WithTimeout(5*time.Second), WithObserver(rec.Observer()))
	if err != nil {
		t.Fatalf("alice dial login: %v", err)
	}
	loginHello := aliceLogin.Hello()
	if loginHello.Version != 83 || loginHello.Patch != "1" || loginHello.Locale != 8 {
		_ = aliceLogin.Close()
		t.Fatalf("unexpected login hello: %+v", loginHello)
	}

	loginRes, err := aliceLogin.RunLoginFlow(ctx, alice.name, alice.password, LoginFlowOptions{
		World:   0,
		Channel: 0,
	})
	if err != nil {
		_ = aliceLogin.Close()
		t.Fatalf("alice login flow: %v", err)
	}
	if loginRes.Login == nil || !loginRes.Login.OK {
		_ = aliceLogin.Close()
		t.Fatalf("alice login not OK: %+v", loginRes.Login)
	}
	if loginRes.CharList == nil || len(loginRes.CharList.Characters) != 1 {
		_ = aliceLogin.Close()
		t.Fatalf("alice charlist = %+v, want 1 character", loginRes.CharList)
	}
	if got := loginRes.CharList.Characters[0].Stats; got.ID != alice.charID || got.MapID != henesysMapID || got.SpawnPoint != 0 {
		_ = aliceLogin.Close()
		t.Fatalf("alice char stats = %+v", got)
	}

	serverIP, err := aliceLogin.SelectChar(ctx, alice.charID, DefaultMACs, DefaultHost)
	if err != nil {
		_ = aliceLogin.Close()
		t.Fatalf("alice select char: %v", err)
	}
	if serverIP.ErrorCode != 0 || serverIP.CharID != alice.charID || serverIP.IP.String() != "127.0.0.1" || serverIP.Port != 7575 {
		_ = aliceLogin.Close()
		t.Fatalf("unexpected ServerIP: %+v", serverIP)
	}
	if err := aliceLogin.Close(); err != nil {
		t.Fatalf("close alice login conn: %v", err)
	}

	// 3. Connect alice to the ephemeral channel port and migrate.
	aliceChan, err := DialChannel(ctx, channelAddr, alice.charID, WithTimeout(5*time.Second), WithObserver(rec.Observer()))
	if err != nil {
		t.Fatalf("alice dial channel: %v", err)
	}
	defer func() { _ = aliceChan.Close() }()
	channelHello := aliceChan.Hello()
	if channelHello.Version != 83 || channelHello.Patch != "1" || channelHello.Locale != 8 {
		t.Fatalf("unexpected channel hello: %+v", channelHello)
	}

	enterPkts, err := aliceChan.ReceiveEnterWorld(ctx, 200*time.Millisecond)
	if err != nil {
		t.Fatalf("alice receive enter world: %v", err)
	}
	for _, wantOp := range []opcodes.SendOpcode{
		opcodes.Send_SERVERMESSAGE,
		opcodes.Send_SET_FIELD,
		opcodes.Send_KEYMAP,
		opcodes.Send_QUICKSLOT_INIT,
		opcodes.Send_MACRO_SYS_DATA_INIT,
		opcodes.Send_AUTO_HP_POT,
		opcodes.Send_AUTO_MP_POT,
		opcodes.Send_BUDDYLIST,
		opcodes.Send_SET_GENDER,
		opcodes.Send_UPDATE_SKILLS,
		opcodes.Send_SPAWN_PLAYER, // bob is already in Henesys
	} {
		if !hasOpcode(enterPkts, wantOp) {
			t.Fatalf("enter-world sequence missing %s", wantOp)
		}
	}

	// Bob should have received SPAWN_PLAYER for alice.
	if _, err := bobChan.RecvUntil(ctx, opcodes.Send_SPAWN_PLAYER); err != nil {
		t.Fatalf("bob did not receive Send_SPAWN_PLAYER for alice: %v", err)
	}

	// 4. Send movement: move alice from portal 0 (112, 197) to portal 1 (1473, 260).
	const (
		startX, startY int16 = 112, 197
		destX, destY   int16 = 1473, 260
		destFH         int16 = 126
		destStance     int8  = 2
	)
	if err := aliceChan.MoveFrom(ctx, startX, startY, destX, destY, destFH, destStance); err != nil {
		t.Fatalf("alice MoveFrom: %v", err)
	}
	moveBody, err := bobChan.RecvUntil(ctx, opcodes.Send_MOVE_PLAYER)
	if err != nil {
		t.Fatalf("bob did not receive Send_MOVE_PLAYER: %v", err)
	}
	moveBC, err := ParseMovePlayer(moveBody)
	if err != nil {
		t.Fatalf("ParseMovePlayer: %v", err)
	}
	if moveBC.CharID != alice.charID || moveBC.StartX != startX || moveBC.StartY != startY || len(moveBC.Commands) != 1 {
		t.Fatalf("unexpected move broadcast: %+v", moveBC)
	}
	absMove, ok := moveBC.Commands[0].(movement.AbsoluteMove)
	if !ok || absMove.Pos.X != int32(destX) || absMove.Pos.Y != int32(destY) || absMove.Stance != destStance {
		t.Fatalf("unexpected move command: %+v", moveBC.Commands[0])
	}

	// 5. Send general chat: both alice (echo) and bob (map broadcast) must receive Send_CHATTEXT.
	const chatLine = "hello from go e2e"
	if err := aliceChan.Chat(ctx, chatLine); err != nil {
		t.Fatalf("alice Chat: %v", err)
	}
	aliceChatBody, err := aliceChan.RecvUntil(ctx, opcodes.Send_CHATTEXT)
	if err != nil {
		t.Fatalf("alice did not receive own Send_CHATTEXT: %v", err)
	}
	aliceMsg, err := ParseChatText(aliceChatBody)
	if err != nil {
		t.Fatalf("ParseChatText (alice): %v", err)
	}
	if aliceMsg.CharID != alice.charID || aliceMsg.Text != chatLine || aliceMsg.Show != 0 || aliceMsg.WhiteBG {
		t.Fatalf("unexpected alice chat echo: %+v", aliceMsg)
	}

	bobChatBody, err := bobChan.RecvUntil(ctx, opcodes.Send_CHATTEXT)
	if err != nil {
		t.Fatalf("bob did not receive Send_CHATTEXT: %v", err)
	}
	bobMsg, err := ParseChatText(bobChatBody)
	if err != nil {
		t.Fatalf("ParseChatText (bob): %v", err)
	}
	if bobMsg.CharID != alice.charID || bobMsg.Text != chatLine || bobMsg.Show != 0 {
		t.Fatalf("unexpected bob chat broadcast: %+v", bobMsg)
	}

	// 6. Clean disconnect.
	if err := aliceChan.Close(); err != nil {
		t.Fatalf("close alice channel conn: %v", err)
	}
	if err := bobChan.Close(); err != nil {
		t.Fatalf("close bob channel conn: %v", err)
	}

	// 7. Wait for leaveWorld to save alice and log her account out, then verify DB row.
	waitDeadline := time.Now().Add(5 * time.Second)
	for {
		var loggedIn int
		if err := rawDB.QueryRowContext(ctx, "SELECT loggedin FROM accounts WHERE id = ?", alice.accountID).Scan(&loggedIn); err != nil {
			t.Fatalf("query alice loggedin: %v", err)
		}
		if loggedIn == int(database.NotLoggedIn) {
			break
		}
		if time.Now().After(waitDeadline) {
			t.Fatalf("alice account still loggedin=%d after disconnect", loggedIn)
		}
		time.Sleep(25 * time.Millisecond)
	}

	var (
		savedMap        int32
		savedSpawnPoint int32
		savedLogout     sql.NullTime
	)
	if err := rawDB.QueryRowContext(ctx,
		"SELECT map, spawnpoint, lastLogoutTime FROM characters WHERE id = ?", alice.charID,
	).Scan(&savedMap, &savedSpawnPoint, &savedLogout); err != nil {
		t.Fatalf("query saved character row: %v", err)
	}
	if savedMap != henesysMapID {
		t.Fatalf("saved map = %d, want %d", savedMap, henesysMapID)
	}
	if savedSpawnPoint != 1 {
		t.Fatalf("saved spawnpoint = %d, want 1 (closest to moved pos (%d,%d))", savedSpawnPoint, destX, destY)
	}
	if !savedLogout.Valid || (initialLogout.Valid && savedLogout.Time.Equal(initialLogout.Time)) {
		t.Fatalf("lastLogoutTime was not updated (initial=%v saved=%v)", initialLogout, savedLogout)
	}

	// 8. Persist E2E session capture to testclient/captures/go_e2e.json when requested
	//    or missing, and always validate round-trip JSON decoding.
	capSnap := rec.SnapshotE2E("go_e2e", loginAddr, channelAddr, alice.name, loginHello, channelHello)
	if len(capSnap.Exchanges) < 15 {
		t.Fatalf("expected full e2e capture with >=15 exchanges, got %d", len(capSnap.Exchanges))
	}
	// Verify password redaction in capture.
	for _, ex := range capSnap.Exchanges {
		if ex.Direction == DirClientToServer && opcodes.RecvOpcode(ex.Opcode) == opcodes.Recv_LOGIN_PASSWORD {
			if !ex.Redacted || strings.Contains(ex.PayloadHex, hex.EncodeToString([]byte(alice.password))) {
				t.Fatalf("LOGIN_PASSWORD exchange not properly redacted: %+v", ex)
			}
		}
	}

	captureFile := filepath.Join("captures", "go_e2e.json")
	if os.Getenv("VOYAGE_WRITE_CAPTURE") == "1" {
		if err := WriteE2ECapture(captureFile, capSnap); err != nil {
			t.Fatalf("WriteE2ECapture(%s): %v", captureFile, err)
		}
	} else {
		if _, err := os.Stat(captureFile); errors.Is(err, os.ErrNotExist) {
			if err := WriteE2ECapture(captureFile, capSnap); err != nil {
				t.Fatalf("WriteE2ECapture(%s): %v", captureFile, err)
			}
		} else {
			tmpCap := filepath.Join(t.TempDir(), "go_e2e.json")
			if err := WriteE2ECapture(tmpCap, capSnap); err != nil {
				t.Fatalf("WriteE2ECapture(tmp): %v", err)
			}
		}
	}
	if _, err := ReadCapture(captureFile); err != nil {
		t.Fatalf("ReadCapture(%s): %v", captureFile, err)
	}

	// Shut down servers before returning so defer cleanups + goroutine check run cleanly.
	srvCancel()
	srvWG.Wait()
	_ = loginLn.Close()
	_ = channelLn.Close()
}

func hasOpcode(pkts []ReceivedPacket, op opcodes.SendOpcode) bool {
	return slices.ContainsFunc(pkts, func(p ReceivedPacket) bool { return p.Opcode == op })
}
