package loadgen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/database"
)

func TestMetricsQuantilesAndSummary(t *testing.T) {
	m := NewMetrics()

	// Record 1..100 ms for OpMove in reverse order to verify sorting.
	for i := 100; i >= 1; i-- {
		m.Record(OpMove, time.Duration(i)*time.Millisecond, nil)
	}
	m.Record(OpChat, 10*time.Millisecond, nil)
	m.Record(OpChat, 30*time.Millisecond, nil)
	m.Record(OpChat, 0, errors.New("boom"))
	m.RecordClientError()
	m.RecordBroadcasts(42, 7)

	// Verify concurrent recording under -race.
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := range 25 {
				m.Record(OpLogin, time.Duration(id*10+j+1)*time.Millisecond, nil)
			}
		}(g)
	}
	wg.Wait()

	s := m.Snapshot("127.0.0.1:8484", 10, 2*time.Second)
	if s.Clients != 10 || s.ClientErrors != 1 {
		t.Fatalf("clients=%d clientErrors=%d, want 10 / 1", s.Clients, s.ClientErrors)
	}
	if s.MovesReceived != 42 || s.ChatsReceived != 7 {
		t.Fatalf("broadcasts=(%d,%d), want (42,7)", s.MovesReceived, s.ChatsReceived)
	}

	mv := s.OperationsByName[OpMove]
	if mv.Count != 100 || mv.Errors != 0 {
		t.Fatalf("move count=%d errors=%d", mv.Count, mv.Errors)
	}
	if mv.MinMs != 1 || mv.MaxMs != 100 {
		t.Fatalf("move min/max = %.2f/%.2f, want 1/100", mv.MinMs, mv.MaxMs)
	}
	if math.Abs(mv.P50Ms-50.5) > 0.01 {
		t.Fatalf("move p50 = %.2f, want 50.5", mv.P50Ms)
	}
	if math.Abs(mv.P95Ms-95.05) > 0.01 {
		t.Fatalf("move p95 = %.2f, want 95.05", mv.P95Ms)
	}
	if math.Abs(mv.P99Ms-99.01) > 0.01 {
		t.Fatalf("move p99 = %.2f, want 99.01", mv.P99Ms)
	}
	if math.Abs(mv.OpsPerSec-50.0) > 0.01 {
		t.Fatalf("move ops/s = %.2f, want 50.0", mv.OpsPerSec)
	}

	ch := s.OperationsByName[OpChat]
	if ch.Count != 3 || ch.Errors != 1 || math.Abs(ch.ErrorRate-1.0/3.0) > 0.001 {
		t.Fatalf("chat summary = %+v", ch)
	}
	if ch.P50Ms != 20 {
		t.Fatalf("chat p50 = %.2f, want 20", ch.P50Ms)
	}
	if lg := s.OperationsByName[OpLogin]; lg.Count != 100 {
		t.Fatalf("login count = %d, want 100", lg.Count)
	}
	if s.TotalOps != 203 || s.TotalErrors != 1 {
		t.Fatalf("totals = (%d, %d), want (203, 1)", s.TotalOps, s.TotalErrors)
	}
}

func TestReportTextAndJSON(t *testing.T) {
	m := NewMetrics()
	m.Record(OpLogin, 12*time.Millisecond, nil)
	m.Record(OpMigrate, 25*time.Millisecond, nil)
	m.Record(OpMove, 2*time.Millisecond, nil)
	m.Record(OpChat, 5*time.Millisecond, nil)
	m.Record(OpLogout, 1*time.Millisecond, nil)
	s := m.Snapshot("127.0.0.1:8484", 1, time.Second)

	var buf bytes.Buffer
	if err := WriteText(&buf, s); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	txt := buf.String()
	for _, want := range []string{"Voyage Load Generator Report", "login", "migrate", "move", "chat", "logout", "P50(ms)", "P95(ms)", "P99(ms)"} {
		if !strings.Contains(txt, want) {
			t.Errorf("text report missing %q:\n%s", want, txt)
		}
	}

	jsonPath := filepath.Join(t.TempDir(), "nested", "report.json")
	if err := WriteJSON(jsonPath, s); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatalf("read JSON report: %v", err)
	}
	var decoded Summary
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal JSON report: %v", err)
	}
	if decoded.TotalOps != 5 || decoded.TotalErrors != 0 || len(decoded.Operations) != len(AllOps) {
		t.Fatalf("decoded JSON summary = %+v", decoded)
	}
}

func TestConfigValidation(t *testing.T) {
	if _, err := Run(context.Background(), Config{}); err == nil {
		t.Fatal("expected error for empty config")
	}
	if _, err := Run(context.Background(), Config{Clients: 2, LoginAddr: "127.0.0.1:8484"}); err == nil {
		t.Fatal("expected error for missing credentials")
	}
}

// TestLoadgenTenClientsInProcess boots the full in-process Go login+channel
// stack, runs 10 concurrent synthetic clients (login -> migrate -> move x20 ->
// chat x5 -> logout), asserts zero errors, and prints the formatted report.
func TestLoadgenTenClientsInProcess(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 10-client loadgen test in -short mode")
	}

	assetsDir, err := FindAssetsDir()
	if err != nil {
		t.Skipf("skipping in-process loadgen test (assets unavailable): %v", err)
	}

	dsn := database.DSNFromEnv()
	probeCtx, probeCancel := context.WithTimeout(context.Background(), 3*time.Second)
	probeDB, err := openRawMySQL(probeCtx, dsn)
	probeCancel()
	if err != nil {
		t.Skipf("skipping in-process loadgen test (MySQL unavailable at %s): %v", dsn, err)
	}
	_ = probeDB.Close()

	const numClients = 10
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	stack, err := StartInProcessStack(ctx, StackConfig{
		DSN:       dsn,
		AssetsDir: assetsDir,
		Clients:   numClients,
	})
	if err != nil {
		t.Fatalf("StartInProcessStack: %v", err)
	}
	defer func() {
		if err := stack.Close(); err != nil {
			t.Errorf("stack.Close: %v", err)
		}
	}()

	res, err := Run(ctx, Config{
		Clients:     numClients,
		Ramp:        500 * time.Millisecond,
		LoginAddr:   stack.LoginAddr(),
		ChannelAddr: stack.ChannelAddr(),
		Moves:       DefaultMoves,
		Chats:       DefaultChats,
		ThinkMin:    50 * time.Millisecond,
		ThinkMax:    150 * time.Millisecond,
		OpTimeout:   10 * time.Second,
		Credentials: stack.Credentials(),
		Seed:        42,
	})
	if err != nil {
		t.Fatalf("loadgen.Run: %v", err)
	}

	t.Log("\n" + FormatText(res.Summary))

	if len(res.Errors) > 0 {
		for _, ce := range res.Errors {
			t.Errorf("client error: %s", ce.Error())
		}
		t.Fatalf("expected 0 client errors, got %d", len(res.Errors))
	}
	if res.Summary.TotalErrors != 0 || res.Summary.ClientErrors != 0 {
		t.Fatalf("expected 0 errors, got total=%d client=%d", res.Summary.TotalErrors, res.Summary.ClientErrors)
	}

	wantCounts := map[Op]int{
		OpLogin:   numClients,
		OpMigrate: numClients,
		OpMove:    numClients * DefaultMoves,
		OpChat:    numClients * DefaultChats,
		OpLogout:  numClients,
	}
	for op, want := range wantCounts {
		got := res.Summary.OperationsByName[op].Count
		if got != want {
			t.Errorf("op %s count = %d, want %d", op, got, want)
		}
	}
	if res.Summary.MovesReceived == 0 {
		t.Errorf("expected map move broadcasts between concurrent clients, got 0")
	}
	if res.Summary.ChatsReceived < int64(numClients*DefaultChats) {
		t.Errorf("expected >= %d chat broadcasts, got %d", numClients*DefaultChats, res.Summary.ChatsReceived)
	}

	// Verify JSON export works on the live run summary.
	jsonPath := filepath.Join(t.TempDir(), "loadgen-10.json")
	if err := WriteJSON(jsonPath, res.Summary); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
}
