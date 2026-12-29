package loadgen

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/testclient"
)

const (
	// DefaultMoves is the default number of movement packets per client.
	DefaultMoves = 20
	// DefaultChats is the default number of general chat packets per client.
	DefaultChats = 5
	// DefaultThinkMin and DefaultThinkMax bound jittered think-time between actions.
	DefaultThinkMin = 50 * time.Millisecond
	DefaultThinkMax = 500 * time.Millisecond
	// DefaultOpTimeout bounds individual protocol round-trips.
	DefaultOpTimeout = 10 * time.Second

	// minChatInterval exceeds the server's 200ms chat spam cooldown
	// (GeneralChatHandler.java: getLastSpam(7) + 200 > now).
	minChatInterval = 220 * time.Millisecond
)

// Config controls a synthetic load generation run.
type Config struct {
	Clients     int           // Number of concurrent synthetic clients
	Ramp        time.Duration // Stagger window for starting clients (0 = immediate burst)
	LoginAddr   string        // Login server "host:port"
	ChannelAddr string        // Optional channel "host:port" override (defaults to SERVER_IP from login)
	ClientKey   string        // Optional VOYAGEKEY preamble
	World       uint8         // 0-based world index
	Channel     uint8         // 0-based channel index
	Moves       int           // Move packets per client (default 20; <0 for 0)
	Chats       int           // Chat packets per client (default 5; <0 for 0)
	ThinkMin    time.Duration // Minimum jittered think-time (default 50ms when both min/max are 0)
	ThinkMax    time.Duration // Maximum jittered think-time (default 500ms when both min/max are 0)
	OpTimeout   time.Duration // Timeout per protocol operation (default 10s)
	Credentials []Credentials // Per-client credentials (len >= Clients)
	Seed        uint64        // Optional PRNG seed for reproducible jitter
}

// ClientError captures a terminal error from one synthetic client goroutine.
type ClientError struct {
	ClientIndex int
	Username    string
	Stage       Op
	Err         error
}

func (e ClientError) Error() string {
	return fmt.Sprintf("client %d (%s) stage %s: %v", e.ClientIndex, e.Username, e.Stage, e.Err)
}

// Result holds the completed Summary and any per-client errors from Run.
type Result struct {
	Summary Summary
	Errors  []ClientError
}

func (c *Config) normalize() error {
	if c.Clients <= 0 {
		return errors.New("loadgen: Clients must be > 0")
	}
	if c.LoginAddr == "" {
		return errors.New("loadgen: LoginAddr is required")
	}
	if len(c.Credentials) < c.Clients {
		return fmt.Errorf("loadgen: need at least %d credentials, got %d", c.Clients, len(c.Credentials))
	}
	if c.Moves == 0 {
		c.Moves = DefaultMoves
	} else if c.Moves < 0 {
		c.Moves = 0
	}
	if c.Chats == 0 {
		c.Chats = DefaultChats
	} else if c.Chats < 0 {
		c.Chats = 0
	}
	if c.ThinkMin == 0 && c.ThinkMax == 0 {
		c.ThinkMin = DefaultThinkMin
		c.ThinkMax = DefaultThinkMax
	}
	if c.ThinkMax < c.ThinkMin {
		c.ThinkMax = c.ThinkMin
	}
	if c.OpTimeout <= 0 {
		c.OpTimeout = DefaultOpTimeout
	}
	return nil
}

// Run spawns cfg.Clients synthetic client goroutines staggered across cfg.Ramp.
// Each client executes: login -> migrate -> move x Moves -> chat x Chats -> logout.
func Run(ctx context.Context, cfg Config) (*Result, error) {
	if err := cfg.normalize(); err != nil {
		return nil, err
	}

	metrics := NewMetrics()
	runStart := time.Now()

	// Both Java (HostHwidCache) and Go (channel.Handoff) store one pending HWID
	// per client IP. Serializing only the brief SelectChar -> DialChannel -> SET_FIELD
	// handoff prevents loopback clients on 127.0.0.1 from overwriting each other's
	// handoff slot while keeping login, movement, chat, and logout fully concurrent.
	var handoffMu sync.Mutex

	var (
		wg     sync.WaitGroup
		errMu  sync.Mutex
		clErrs []ClientError
	)

	recordErr := func(ce ClientError) {
		metrics.RecordClientError()
		errMu.Lock()
		clErrs = append(clErrs, ce)
		errMu.Unlock()
	}

	seedBase := cfg.Seed
	if seedBase == 0 {
		seedBase = uint64(runStart.UnixNano())
	}

	for i := range cfg.Clients {
		var delay time.Duration
		if cfg.Ramp > 0 && cfg.Clients > 1 {
			delay = time.Duration(int64(cfg.Ramp) * int64(i) / int64(cfg.Clients-1))
		}
		cred := cfg.Credentials[i]
		rng := rand.New(rand.NewPCG(seedBase+uint64(i)*0x9e3779b97f4a7c15, uint64(i+1)))

		wg.Add(1)
		go func(idx int, cred Credentials, startDelay time.Duration, rng *rand.Rand) {
			defer wg.Done()
			if startDelay > 0 {
				if !sleepContext(ctx, startDelay) {
					recordErr(ClientError{ClientIndex: idx, Username: cred.Username, Stage: OpLogin, Err: ctx.Err()})
					return
				}
			}
			if ce := runClient(ctx, idx, cred, cfg, metrics, &handoffMu, rng); ce != nil {
				recordErr(*ce)
			}
		}(i, cred, delay, rng)
	}

	wg.Wait()
	elapsed := time.Since(runStart)
	summary := metrics.Snapshot(cfg.LoginAddr, cfg.Clients, elapsed)
	return &Result{
		Summary: summary,
		Errors:  clErrs,
	}, nil
}

func runClient(
	ctx context.Context,
	idx int,
	cred Credentials,
	cfg Config,
	metrics *Metrics,
	handoffMu *sync.Mutex,
	rng *rand.Rand,
) *ClientError {
	dialOpts := []testclient.Option{
		testclient.WithTimeout(cfg.OpTimeout),
		testclient.WithAutoPong(true),
	}
	if cfg.ClientKey != "" {
		dialOpts = append(dialOpts, testclient.WithClientKey(cfg.ClientKey))
	}

	// 1. Login: dial login server -> LOGIN_PASSWORD -> SERVERLIST -> CHARLIST.
	loginStart := time.Now()
	loginCtx, loginCancel := context.WithTimeout(ctx, cfg.OpTimeout)
	loginClient, err := testclient.Dial(loginCtx, cfg.LoginAddr, dialOpts...)
	if err != nil {
		loginCancel()
		metrics.Record(OpLogin, time.Since(loginStart), err)
		return &ClientError{ClientIndex: idx, Username: cred.Username, Stage: OpLogin, Err: err}
	}
	defer func() { _ = loginClient.Close() }()

	hwid := [4]byte{0x10, 0x20, byte(idx >> 8), byte(idx)}
	loginRes, err := loginClient.RunLoginFlow(loginCtx, cred.Username, cred.Password, testclient.LoginFlowOptions{
		HWID:    hwid,
		HasHWID: true,
		World:   cfg.World,
		Channel: cfg.Channel,
	})
	loginCancel()
	if err != nil {
		metrics.Record(OpLogin, time.Since(loginStart), err)
		return &ClientError{ClientIndex: idx, Username: cred.Username, Stage: OpLogin, Err: err}
	}
	if loginRes.Login == nil || !loginRes.Login.OK {
		err = fmt.Errorf("login refused: %+v", loginRes.Login)
		metrics.Record(OpLogin, time.Since(loginStart), err)
		return &ClientError{ClientIndex: idx, Username: cred.Username, Stage: OpLogin, Err: err}
	}
	if loginRes.CharList == nil || len(loginRes.CharList.Characters) == 0 {
		err = errors.New("charlist returned 0 characters")
		metrics.Record(OpLogin, time.Since(loginStart), err)
		return &ClientError{ClientIndex: idx, Username: cred.Username, Stage: OpLogin, Err: err}
	}
	charID := cred.CharID
	if charID == 0 {
		charID = loginRes.CharList.Characters[0].Stats.ID
	}
	metrics.Record(OpLogin, time.Since(loginStart), nil)

	// 2. Migrate: SelectChar -> close login -> DialChannel -> wait for SET_FIELD.
	host := fmt.Sprintf("00112233%04X_%02X%02X%02X%02X", idx&0xFFFF, hwid[0], hwid[1], hwid[2], hwid[3])
	chClient, reader, migrateErr := migrateToChannel(ctx, loginClient, charID, host, cfg, dialOpts, metrics, handoffMu)
	if migrateErr != nil {
		return &ClientError{ClientIndex: idx, Username: cred.Username, Stage: OpMigrate, Err: migrateErr}
	}
	defer func() {
		_ = reader.stop(chClient)
		metrics.RecordBroadcasts(reader.movesRecv.Load(), reader.chatsRecv.Load())
	}()

	// 3. Move x cfg.Moves with jittered think-time.
	curX, curY := int16(112), int16(197)
	for step := range cfg.Moves {
		if step > 0 {
			if !sleepContext(ctx, jitter(rng, cfg.ThinkMin, cfg.ThinkMax)) {
				err := ctx.Err()
				metrics.Record(OpMove, 0, err)
				return &ClientError{ClientIndex: idx, Username: cred.Username, Stage: OpMove, Err: err}
			}
		}
		nextX := int16(112 + ((step+1)%20)*20)
		stance := int8(2)
		if nextX < curX {
			stance = 3
		}
		moveStart := time.Now()
		opCtx, opCancel := context.WithTimeout(ctx, cfg.OpTimeout)
		err := chClient.MoveFrom(opCtx, curX, curY, nextX, curY, 126, stance)
		opCancel()
		metrics.Record(OpMove, time.Since(moveStart), err)
		if err != nil {
			return &ClientError{ClientIndex: idx, Username: cred.Username, Stage: OpMove, Err: err}
		}
		curX = nextX
	}

	// 4. Chat x cfg.Chats with jittered think-time (respecting 200ms server spam cooldown).
	var lastChatAt time.Time
	for step := range cfg.Chats {
		wait := jitter(rng, cfg.ThinkMin, cfg.ThinkMax)
		if !lastChatAt.IsZero() {
			if rem := minChatInterval - time.Since(lastChatAt); rem > wait {
				wait = rem
			}
		}
		if wait > 0 {
			if !sleepContext(ctx, wait) {
				err := ctx.Err()
				metrics.Record(OpChat, 0, err)
				return &ClientError{ClientIndex: idx, Username: cred.Username, Stage: OpChat, Err: err}
			}
		}

		msg := fmt.Sprintf("lg c%d m%d", idx, step)
		chatStart := time.Now()
		lastChatAt = chatStart
		opCtx, opCancel := context.WithTimeout(ctx, cfg.OpTimeout)
		err := chClient.Chat(opCtx, msg)
		if err == nil {
			err = reader.waitForChat(opCtx, msg)
		}
		opCancel()
		metrics.Record(OpChat, time.Since(chatStart), err)
		if err != nil {
			return &ClientError{ClientIndex: idx, Username: cred.Username, Stage: OpChat, Err: err}
		}
	}

	// 5. Logout: clean close of the channel connection.
	logoutStart := time.Now()
	err = reader.stop(chClient)
	metrics.Record(OpLogout, time.Since(logoutStart), err)
	if err != nil {
		return &ClientError{ClientIndex: idx, Username: cred.Username, Stage: OpLogout, Err: err}
	}
	return nil
}

func migrateToChannel(
	ctx context.Context,
	loginClient *testclient.Client,
	charID int32,
	host string,
	cfg Config,
	dialOpts []testclient.Option,
	metrics *Metrics,
	handoffMu *sync.Mutex,
) (*testclient.Client, *channelReader, error) {
	handoffMu.Lock()
	defer handoffMu.Unlock()

	migrateStart := time.Now()
	opCtx, opCancel := context.WithTimeout(ctx, cfg.OpTimeout)
	defer opCancel()

	serverIP, err := loginClient.SelectChar(opCtx, charID, testclient.DefaultMACs, host)
	if err != nil {
		metrics.Record(OpMigrate, time.Since(migrateStart), err)
		return nil, nil, fmt.Errorf("select char %d: %w", charID, err)
	}
	if serverIP.ErrorCode != 0 {
		err = fmt.Errorf("select char returned error code %d", serverIP.ErrorCode)
		metrics.Record(OpMigrate, time.Since(migrateStart), err)
		return nil, nil, err
	}
	_ = loginClient.Close()

	chAddr := cfg.ChannelAddr
	if chAddr == "" {
		chAddr = serverIP.Addr()
	}

	chClient, err := testclient.DialChannel(opCtx, chAddr, charID, dialOpts...)
	if err != nil {
		metrics.Record(OpMigrate, time.Since(migrateStart), err)
		return nil, nil, err
	}

	reader := startChannelReader(ctx, chClient, charID)
	if err := reader.waitEntered(opCtx); err != nil {
		_ = reader.stop(chClient)
		metrics.Record(OpMigrate, time.Since(migrateStart), err)
		return nil, nil, err
	}

	metrics.Record(OpMigrate, time.Since(migrateStart), nil)
	return chClient, reader, nil
}

// channelReader continuously drains packets from a channel Client on a single
// goroutine, auto-responding to Send_PING and surfacing enter-world & own-chat
// confirmations without blocking other map traffic.
type channelReader struct {
	charID int32

	cancel    context.CancelFunc
	done      chan struct{}
	entered   chan struct{}
	enterOnce sync.Once
	ownChat   chan string
	errCh     chan error

	movesRecv atomic.Int64
	chatsRecv atomic.Int64

	stopOnce sync.Once
	stopErr  error
}

func startChannelReader(parent context.Context, c *testclient.Client, charID int32) *channelReader {
	rctx, cancel := context.WithCancel(parent)
	cr := &channelReader{
		charID:  charID,
		cancel:  cancel,
		done:    make(chan struct{}),
		entered: make(chan struct{}),
		ownChat: make(chan string, 64),
		errCh:   make(chan error, 1),
	}
	go cr.loop(rctx, c)
	return cr
}

func (cr *channelReader) loop(ctx context.Context, c *testclient.Client) {
	defer close(cr.done)
	for {
		op, body, err := c.RecvContext(ctx)
		if err != nil {
			select {
			case cr.errCh <- err:
			default:
			}
			return
		}
		switch op {
		case opcodes.Send_PING:
			_ = c.SendContext(ctx, opcodes.Recv_PONG, nil)
		case opcodes.Send_SET_FIELD:
			cr.enterOnce.Do(func() { close(cr.entered) })
		case opcodes.Send_SELECT_CHARACTER_BY_VAC:
			reason := int16(-1)
			if len(body) >= 2 {
				reason = packet.NewReader(body).ReadShort()
			}
			select {
			case cr.errCh <- fmt.Errorf("channel rejected migration (afterLoginError %d)", reason):
			default:
			}
			return
		case opcodes.Send_MOVE_PLAYER:
			cr.movesRecv.Add(1)
		case opcodes.Send_CHATTEXT:
			cr.chatsRecv.Add(1)
			if msg, err := testclient.ParseChatText(body); err == nil && msg.CharID == cr.charID {
				select {
				case cr.ownChat <- msg.Text:
				default:
				}
			}
		}
	}
}

func (cr *channelReader) waitEntered(ctx context.Context) error {
	select {
	case <-cr.entered:
		return nil
	case err := <-cr.errCh:
		return err
	case <-ctx.Done():
		return fmt.Errorf("waiting for SET_FIELD: %w", ctx.Err())
	}
}

func (cr *channelReader) waitForChat(ctx context.Context, want string) error {
	for {
		select {
		case got := <-cr.ownChat:
			if got == want {
				return nil
			}
		case err := <-cr.errCh:
			return fmt.Errorf("waiting for chat echo %q: %w", want, err)
		case <-ctx.Done():
			return fmt.Errorf("waiting for chat echo %q: %w", want, ctx.Err())
		}
	}
}

func (cr *channelReader) stop(c *testclient.Client) error {
	cr.stopOnce.Do(func() {
		cr.cancel()
		cr.stopErr = c.Close()
		<-cr.done
	})
	return cr.stopErr
}

func jitter(rng *rand.Rand, minD, maxD time.Duration) time.Duration {
	if maxD <= minD || maxD <= 0 {
		return max(minD, 0)
	}
	span := int64(maxD - minD)
	return minD + time.Duration(rng.Int64N(span+1))
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
