package loadgen

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/movement"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/testclient"
)

const (
	stressClients  = 25
	stressRounds   = 30
	stressThinkMin = 10 * time.Millisecond
	stressThinkMax = 100 * time.Millisecond
	stressSettle   = 10 * time.Second // for what should happen soon, on a busy machine
	stressStartX   = 112
	stressY        = 197
)

// TestStressOneMap is the acceptance gate for changes to who owns a player's state: many
// clients on one map that move and chat at once, some while others still enter, with
// autosaves all along. Run it with -race.
//
// Each client's moves and chats must reach every other one in order, each once, from the
// moment that one is on the map. The server must log no warning, notice every logout, and
// leave no goroutine behind.
func TestStressOneMap(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping the stress test in -short mode")
	}
	assetsDir, err := FindAssetsDir()
	if err != nil {
		t.Skipf("skipping the stress test (assets unavailable): %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	dsn := database.DSNFromEnv()
	probeCtx, probeCancel := context.WithTimeout(ctx, 3*time.Second)
	probe, err := openRawMySQL(probeCtx, dsn)
	probeCancel()
	if err != nil {
		t.Skipf("skipping the stress test (MySQL unavailable): %v", err)
	}
	_ = probe.Close()

	before := runtime.NumGoroutine()
	problems := &problemLog{}
	stack, err := StartInProcessStack(ctx, StackConfig{
		DSN:       dsn,
		AssetsDir: assetsDir,
		Clients:   stressClients,
		Autosave:  50 * time.Millisecond,
		Logger:    slog.New(slog.NewTextHandler(problems, &slog.HandlerOptions{Level: slog.LevelWarn})),
	})
	if err != nil {
		t.Fatalf("StartInProcessStack: %v", err)
	}
	defer func() { _ = stack.Close() }() // removes the accounts also if the test fails early
	time.Sleep(100 * time.Millisecond)   // the servers start in goroutines of their own
	idle := serverGoroutines()

	metrics := NewMetrics()
	started := time.Now()
	clients := make([]*stressClient, stressClients)
	var entering sync.Mutex // see handoffMu in Run
	var entered int
	var wg sync.WaitGroup
	for i, cred := range stack.Credentials() {
		c := &stressClient{idx: i, cred: cred, metrics: metrics, heard: make(map[int32][]string)}
		clients[i] = c
		wg.Go(func() {
			cfg := Config{LoginAddr: stack.LoginAddr(), ChannelAddr: stack.ChannelAddr(), OpTimeout: DefaultOpTimeout}
			c.err = c.play(ctx, cfg, &entering, &entered)
		})
	}
	wg.Wait()
	defer func() {
		for _, c := range clients {
			_ = c.logout()
		}
	}()
	for _, c := range clients {
		if c.err != nil {
			t.Errorf("client %d (%s): %v", c.idx, c.cred.Username, c.err)
		}
	}
	if t.Failed() {
		t.Fatalf("not all clients got through; the server logged: %s", problems)
	}

	// Everyone stays until all has arrived, so nothing may be missing.
	deadline := time.Now().Add(stressSettle)
	for _, to := range clients {
		for _, from := range clients {
			var got []string
			want := from.sent(to == from)
			for {
				got = to.heardFrom(from.cred.CharID)
				if len(got) > 0 && got[len(got)-1] == want[len(want)-1] || time.Now().After(deadline) {
					break
				}
				time.Sleep(time.Millisecond)
			}
			// Who came later has not heard the beginning, but everything since.
			missed := len(want) - len(got)
			if len(got) == 0 || missed < 0 || missed > 0 && to.order <= from.order || !slices.Equal(got, want[missed:]) {
				t.Errorf("client %d (number %d to enter) heard from client %d (number %d):\n got %q\nwant the end of %q",
					to.idx, to.order, from.idx, from.order, got, want)
			}
		}
	}

	if n := stack.loggedIn(t, ctx); n != stressClients {
		t.Errorf("%d accounts are logged in before the logout, want %d", n, stressClients)
	}
	for _, c := range clients {
		wg.Go(func() {
			start := time.Now()
			c.err = c.logout()
			metrics.Record(OpLogout, time.Since(start), c.err)
			metrics.RecordBroadcasts(c.reader.movesRecv.Load(), c.reader.chatsRecv.Load())
		})
	}
	wg.Wait()
	for _, c := range clients {
		if c.err != nil {
			t.Errorf("client %d: logout: %v", c.idx, c.err)
		}
	}
	// The servers still run, so it is the logouts that must end the sessions.
	if !eventually(func() bool { return stack.loggedIn(t, ctx) == 0 }) {
		t.Errorf("%d accounts are still logged in after the logout", stack.loggedIn(t, ctx))
	}
	if !eventually(func() bool { return len(serverGoroutines()) <= len(idle) }) {
		t.Errorf("%d server goroutines after the logout, %d before the first login:\n%s",
			len(serverGoroutines()), len(idle), strings.Join(serverGoroutines(), "\n\n"))
	}
	summary := metrics.Snapshot(stack.LoginAddr(), stressClients, time.Since(started))
	if summary.TotalErrors > 0 {
		t.Errorf("%d operations failed", summary.TotalErrors)
	}

	if err := stack.Close(); err != nil {
		t.Errorf("stack.Close: %v", err)
	}
	if !eventually(func() bool { return runtime.NumGoroutine() <= before }) {
		t.Errorf("%d goroutines at the end, %d at the start:\n%s",
			runtime.NumGoroutine(), before, strings.Join(goroutines(), "\n\n"))
	}
	if got := problems.String(); got != "" {
		t.Errorf("the server logged:\n%s", got)
	}
	t.Log("\n" + FormatText(summary))
}

// stressClient is a player, and what it heard from each player, itself included.
type stressClient struct {
	idx     int
	cred    Credentials
	metrics *Metrics
	order   int // how many entered the map before it
	conn    *testclient.Client
	reader  *channelReader
	err     error

	mu    sync.Mutex
	heard map[int32][]string // moves and chats, by character id
}

// play enters the world, then moves and chats. It leaves the player there.
func (c *stressClient) play(ctx context.Context, cfg Config, entering *sync.Mutex, entered *int) error {
	rng := rand.New(rand.NewPCG(32, uint64(c.idx)))
	hwid := [4]byte{0x32, 0x20, 0, byte(c.idx)}
	start := time.Now()
	login, err := testclient.Dial(ctx, cfg.LoginAddr, testclient.WithTimeout(cfg.OpTimeout))
	if err != nil {
		return fmt.Errorf("dial login: %w", err)
	}
	defer func() { _ = login.Close() }()
	res, err := login.RunLoginFlow(ctx, c.cred.Username, c.cred.Password, testclient.LoginFlowOptions{HWID: hwid, HasHWID: true})
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	if res.Login == nil || !res.Login.OK {
		return fmt.Errorf("login refused: %+v", res.Login)
	}
	c.metrics.Record(OpLogin, time.Since(start), nil)

	// migrateToChannel lets one in at a time, but does not tell in which order.
	entering.Lock()
	host := fmt.Sprintf("00112233%04X_%X", c.idx, hwid)
	opts := []testclient.Option{testclient.WithTimeout(cfg.OpTimeout), testclient.WithObserver(c.observe)}
	c.conn, c.reader, err = migrateToChannel(ctx, login, c.cred.CharID, host, cfg, opts, c.metrics, new(sync.Mutex))
	c.order = *entered
	*entered++
	entering.Unlock()
	if err != nil {
		return fmt.Errorf("enter the world: %w", err)
	}

	var echoed time.Time
	for round := range stressRounds {
		if !sleepContext(ctx, jitter(rng, stressThinkMin, stressThinkMax)) {
			return ctx.Err()
		}
		start = time.Now()
		x := int16(stressStartX + round)
		err := c.conn.MoveFrom(ctx, x, stressY, x+1, stressY, 126, testclient.DefaultMoveStance)
		c.metrics.Record(OpMove, time.Since(start), err)
		if err != nil {
			return fmt.Errorf("move %d: %w", round, err)
		}

		// The server drops a chat within 200ms of the last. It took the last one before
		// it echoed it, so counting from the echo is safe however slow the machine is.
		think := jitter(rng, stressThinkMin, stressThinkMax)
		if !sleepContext(ctx, max(think, time.Until(echoed.Add(minChatInterval)))) {
			return ctx.Err()
		}
		start = time.Now()
		opCtx, cancel := context.WithTimeout(ctx, cfg.OpTimeout)
		if err = c.conn.Chat(opCtx, stressChat(round)); err == nil {
			err = c.reader.waitForChat(opCtx, stressChat(round))
		}
		cancel()
		echoed = time.Now()
		c.metrics.Record(OpChat, time.Since(start), err)
		if err != nil {
			return fmt.Errorf("chat %d: %w", round, err)
		}
	}
	return nil
}

func (c *stressClient) logout() error {
	if c.reader == nil {
		return nil
	}
	select {
	case err := <-c.reader.errCh:
		return errors.Join(fmt.Errorf("the connection ended before: %w", err), c.reader.stop(c.conn))
	default:
		return c.reader.stop(c.conn)
	}
}

func stressMove(x int32) string   { return fmt.Sprintf("to %d", x) }
func stressChat(round int) string { return fmt.Sprintf("chat %d", round) }

// sent is all that a client did, as it is heard. Its own moves do not come back to it.
func (c *stressClient) sent(bySelf bool) (events []string) {
	for round := range stressRounds {
		if !bySelf {
			events = append(events, stressMove(int32(stressStartX+round+1)))
		}
		events = append(events, stressChat(round))
	}
	return events
}

func (c *stressClient) heardFrom(id int32) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.heard[id])
}

// observe notes the moves and chats that arrive. The reader's goroutine calls it for
// those, and others do for what is sent.
func (c *stressClient) observe(e testclient.PacketEvent) {
	if e.Direction != testclient.DirServerToClient {
		return
	}
	var from int32
	var what string
	switch opcodes.SendOpcode(e.Opcode) {
	case opcodes.Send_MOVE_PLAYER:
		m, err := testclient.ParseMovePlayer(e.Payload)
		if err != nil {
			what = fmt.Sprintf("bad move %x: %v", e.Payload, err)
			break
		}
		from = m.CharID
		at := movement.Apply(movement.Position{}, m.Commands)
		what = stressMove(at.X)
	case opcodes.Send_CHATTEXT:
		m, err := testclient.ParseChatText(e.Payload)
		if err != nil {
			what = fmt.Sprintf("bad chat %x: %v", e.Payload, err)
			break
		}
		from, what = m.CharID, m.Text
	default:
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.heard[from] = append(c.heard[from], what)
}

// loggedIn counts the test's accounts that are not logged out.
func (s *InProcessStack) loggedIn(t *testing.T, ctx context.Context) (n int) {
	t.Helper()
	for _, c := range s.creds {
		var state int
		if err := s.rawDB.QueryRowContext(ctx, "SELECT loggedin FROM accounts WHERE id = ?", c.AccountID).Scan(&state); err != nil {
			t.Fatalf("login state of %s: %v", c.Username, err)
		}
		if database.LoginState(state) != database.NotLoggedIn {
			n++
		}
	}
	return n
}

func eventually(ok func() bool) bool {
	for end := time.Now().Add(stressSettle); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

// goroutines returns the stack of every goroutine.
func goroutines() []string {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			return strings.Split(strings.TrimSpace(string(buf[:n])), "\n\n")
		}
		buf = make([]byte, 2*len(buf))
	}
}

// serverGoroutines returns the stacks of those that run or were started by a server.
func serverGoroutines() []string {
	return slices.DeleteFunc(goroutines(), func(s string) bool { return !strings.Contains(s, "voyage-go/server/") })
}

// problemLog keeps what a server logs.
type problemLog struct {
	mu sync.Mutex
	b  strings.Builder
}

var _ io.Writer = (*problemLog)(nil)

func (l *problemLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *problemLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
