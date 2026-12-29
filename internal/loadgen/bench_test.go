package loadgen

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/movement"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/testclient"
)

// ---------------------------------------------------------------------------
// Shared in-process stack for all benchmarks
// ---------------------------------------------------------------------------

// benchStack creates a stack with 100 throwaway clients, skipping the
// benchmark if MySQL or assets are unavailable.
func benchStack(b *testing.B) *InProcessStack {
	b.Helper()

	assetsDir, err := FindAssetsDir()
	if err != nil {
		b.Skipf("skip (assets unavailable): %v", err)
	}

	dsn := database.DSNFromEnv()
	probeCtx, probeCancel := context.WithTimeout(context.Background(), 3*time.Second)
	probeDB, err := openRawMySQL(probeCtx, dsn)
	probeCancel()
	if err != nil {
		b.Skipf("skip (MySQL unavailable at %s): %v", dsn, err)
	}
	_ = probeDB.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	b.Cleanup(cancel)

	const numClients = 100
	stack, err := StartInProcessStack(ctx, StackConfig{
		DSN:       dsn,
		AssetsDir: assetsDir,
		Clients:   numClients,
	})
	if err != nil {
		b.Fatalf("StartInProcessStack: %v", err)
	}
	b.Cleanup(func() {
		if err := stack.Close(); err != nil {
			b.Errorf("stack.Close: %v", err)
		}
	})

	// Allow servers to finish booting.
	time.Sleep(200 * time.Millisecond)
	return stack
}

// ---------------------------------------------------------------------------
// BenchmarkLoginFlow: full login→charlist for one synthetic client.
//
// Measures the end-to-end login pipeline: TCP dial + handshake +
// LOGIN_PASSWORD + SERVERLIST + SERVERSTATUS + CHARLIST.
// Each iteration logs in, runs the login flow, and closes the connection.
// Credentials are cycled modulo the pool size to avoid state conflicts.
// ---------------------------------------------------------------------------

func BenchmarkLoginFlow(b *testing.B) {
	stack := benchStack(b)
	creds := stack.Credentials()
	ctx := context.Background()

	dialOpts := []testclient.Option{
		testclient.WithTimeout(10 * time.Second),
		testclient.WithAutoPong(true),
	}

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		cred := creds[i%len(creds)]

		c, err := testclient.Dial(ctx, stack.LoginAddr(), dialOpts...)
		if err != nil {
			b.Fatalf("dial: %v", err)
		}

		res, err := c.RunLoginFlow(ctx, cred.Username, cred.Password, testclient.LoginFlowOptions{
			World:   0,
			Channel: 0,
		})
		if err != nil {
			_ = c.Close()
			b.Fatalf("login flow: %v", err)
		}
		if res.Login == nil || !res.Login.OK {
			_ = c.Close()
			b.Fatalf("login refused: %+v", res.Login)
		}
		if res.CharList == nil || len(res.CharList.Characters) == 0 {
			_ = c.Close()
			b.Fatalf("empty charlist")
		}

		_ = c.Close()
	}
}

// ---------------------------------------------------------------------------
// BenchmarkMovePacket: send N move packets to one in-process channel session.
//
// One client logs in and enters the world once (setup cost), then sends
// b.N movement packets. The client stays on the map for the duration;
// no other clients are present.
// ---------------------------------------------------------------------------

func BenchmarkMovePacket(b *testing.B) {
	stack := benchStack(b)
	cred := stack.Credentials()[0]
	ctx := context.Background()

	// ---- Setup: login + migrate ----
	dialOpts := []testclient.Option{
		testclient.WithTimeout(10 * time.Second),
		testclient.WithAutoPong(true),
	}

	login, err := testclient.Dial(ctx, stack.LoginAddr(), dialOpts...)
	if err != nil {
		b.Fatalf("dial login: %v", err)
	}
	defer func() { _ = login.Close() }()

	res, err := login.RunLoginFlow(ctx, cred.Username, cred.Password, testclient.LoginFlowOptions{
		World:   0,
		Channel: 0,
	})
	if err != nil {
		b.Fatalf("login: %v", err)
	}
	if res.Login == nil || !res.Login.OK {
		b.Fatalf("login refused")
	}
	charID := cred.CharID
	if charID == 0 {
		charID = res.CharList.Characters[0].Stats.ID
	}

	_, err = login.SelectChar(ctx, charID, testclient.DefaultMACs, testclient.DefaultHost)
	if err != nil {
		b.Fatalf("select char: %v", err)
	}
	_ = login.Close()

	chClient, err := testclient.DialChannel(ctx, stack.ChannelAddr(), charID, dialOpts...)
	if err != nil {
		b.Fatalf("dial channel: %v", err)
	}
	defer func() { _ = chClient.Close() }()

	// Drain enter-world packets.
	_, _ = chClient.ReceiveEnterWorld(ctx, 200*time.Millisecond)

	// ---- Benchmark: send moves ----
	curX := int16(112)
	const curY int16 = 197

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		nextX := int16(112 + ((i+1)%20)*20)
		stance := int8(2)
		if nextX < curX {
			stance = 3
		}

		cmds := []movement.Command{
			movement.AbsoluteMove{
				Type:     movement.Normal,
				Pos:      packet.Point{X: int32(nextX), Y: int32(curY)},
				Foothold: 126,
				Stance:   stance,
				Duration: testclient.DefaultMoveDuration,
			},
		}
		payload, err := testclient.BuildMovePlayerPayload(curX, curY, cmds)
		if err != nil {
			b.Fatalf("build move payload: %v", err)
		}
		if err := chClient.SendContext(ctx, opcodes.Recv_MOVE_PLAYER, payload); err != nil {
			b.Fatalf("send move: %v", err)
		}
		curX = nextX
	}
}

// ---------------------------------------------------------------------------
// BenchmarkConcurrentPlayers: run the generator with k=8, 32, 100 clients.
//
// Each sub-benchmark starts k clients that each perform the full lifecycle
// (login→migrate→move×20→chat×5→logout) and reports aggregate ops/sec.
// Think-times are minimized to maximize server throughput.
// ---------------------------------------------------------------------------

func BenchmarkConcurrentPlayers(b *testing.B) {
	stack := benchStack(b)
	creds := stack.Credentials()
	ctx := context.Background()

	for _, k := range []int{8, 32, 100} {
		b.Run(fmt.Sprintf("clients=%d", k), func(b *testing.B) {
			if k > len(creds) {
				b.Fatalf("need %d credentials, have %d", k, len(creds))
			}

			// Each "iteration" runs the full concurrent load. Since b.N is
			// auto-determined and will be 1 for expensive benchmarks, we
			// just run once and report metrics.
			for i := 0; i < b.N; i++ {
				cfg := Config{
					Clients:     k,
					Ramp:        200 * time.Millisecond,
					LoginAddr:   stack.LoginAddr(),
					ChannelAddr: stack.ChannelAddr(),
					Moves:       20,
					Chats:       5,
					ThinkMin:    10 * time.Millisecond,
					ThinkMax:    50 * time.Millisecond,
					OpTimeout:   10 * time.Second,
					Credentials: creds[:k],
					Seed:        42,
				}

				res, err := Run(ctx, cfg)
				if err != nil {
					b.Fatalf("Run: %v", err)
				}

				// Report per-operation latencies as custom metrics.
				for _, op := range AllOps {
					os := res.Summary.OperationsByName[op]
					b.ReportMetric(os.OpsPerSec, fmt.Sprintf("%s/ops", op))
					b.ReportMetric(os.P50Ms, fmt.Sprintf("%s/p50_ms", op))
					b.ReportMetric(os.P95Ms, fmt.Sprintf("%s/p95_ms", op))
				}

				// Report aggregate throughput and error rate.
				b.ReportMetric(res.Summary.ThroughputOpsPerS, "ops/s")
				b.ReportMetric(res.Summary.ErrorRate*100, "err_pct")
				b.ReportMetric(float64(res.Summary.MovesReceived), "moves_recv")
				b.ReportMetric(float64(res.Summary.ChatsReceived), "chats_recv")

				// Report per-iteration duration.
				b.ReportMetric(res.Summary.DurationMs, "duration_ms")

				// Fail on any client errors.
				if len(res.Errors) > 0 {
					for _, ce := range res.Errors {
						b.Errorf("client error: %s", ce.Error())
					}
					b.FailNow()
				}
			}
		})
	}
}
