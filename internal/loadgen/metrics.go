// Package loadgen implements a synthetic Voyage/MapleStory v83 load generator
// with per-operation latency histograms, text/JSON reporting, and an optional
// in-process Go login+channel server stack.
package loadgen

import (
	"math"
	"slices"
	"sync"
	"time"
)

// Op identifies a measured operation in the synthetic client lifecycle.
type Op string

const (
	OpLogin   Op = "login"
	OpMigrate Op = "migrate"
	OpMove    Op = "move"
	OpChat    Op = "chat"
	OpLogout  Op = "logout"
)

// AllOps lists operations in lifecycle order for deterministic reporting.
var AllOps = []Op{OpLogin, OpMigrate, OpMove, OpChat, OpLogout}

// OpSummary summarizes latency, throughput, and error rate for one operation.
type OpSummary struct {
	Op        Op      `json:"op"`
	Count     int     `json:"count"`
	Errors    int     `json:"errors"`
	ErrorRate float64 `json:"error_rate"`
	MinMs     float64 `json:"min_ms"`
	MeanMs    float64 `json:"mean_ms"`
	P50Ms     float64 `json:"p50_ms"`
	P95Ms     float64 `json:"p95_ms"`
	P99Ms     float64 `json:"p99_ms"`
	MaxMs     float64 `json:"max_ms"`
	OpsPerSec float64 `json:"ops_per_sec"`
}

// Summary is the aggregated report across all clients and operations in a run.
type Summary struct {
	Target            string           `json:"target"`
	StartedAt         time.Time        `json:"started_at"`
	DurationMs        float64          `json:"duration_ms"`
	Clients           int              `json:"clients"`
	ClientErrors      int              `json:"client_errors"`
	TotalOps          int              `json:"total_ops"`
	TotalErrors       int              `json:"total_errors"`
	ErrorRate         float64          `json:"error_rate"`
	ThroughputOpsPerS float64          `json:"throughput_ops_per_sec"`
	MovesReceived     int64            `json:"moves_received"`
	ChatsReceived     int64            `json:"chats_received"`
	Operations        []OpSummary      `json:"operations"`
	OperationsByName  map[Op]OpSummary `json:"-"`
}

// opBucket collects raw latency samples and error counts for one Op.
type opBucket struct {
	latencies []time.Duration
	errors    int
}

// Metrics is a concurrency-safe collector for per-operation latency histograms,
// error counts, and broadcast counters.
type Metrics struct {
	mu            sync.Mutex
	startedAt     time.Time
	buckets       map[Op]*opBucket
	clientErrors  int
	movesReceived int64
	chatsReceived int64
}

// NewMetrics creates a ready-to-use Metrics collector stamped at now.
func NewMetrics() *Metrics {
	m := &Metrics{
		startedAt: time.Now(),
		buckets:   make(map[Op]*opBucket, len(AllOps)),
	}
	for _, op := range AllOps {
		m.buckets[op] = &opBucket{}
	}
	return m
}

// Record records a single operation attempt with its elapsed duration and
// optional error. Latency is recorded for successful operations (and failed
// attempts still increment Count and Errors).
func (m *Metrics) Record(op Op, d time.Duration, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.buckets[op]
	if !ok {
		b = &opBucket{}
		m.buckets[op] = b
	}
	if err != nil {
		b.errors++
		return
	}
	if d < 0 {
		d = 0
	}
	b.latencies = append(b.latencies, d)
}

// RecordClientError increments the failed-client counter.
func (m *Metrics) RecordClientError() {
	m.mu.Lock()
	m.clientErrors++
	m.mu.Unlock()
}

// RecordBroadcasts adds received map broadcast counts from one client session.
func (m *Metrics) RecordBroadcasts(moves, chats int64) {
	m.mu.Lock()
	m.movesReceived += moves
	m.chatsReceived += chats
	m.mu.Unlock()
}

// Snapshot computes a Summary using sorted-slice quantiles over all recorded
// samples up to elapsed.
func (m *Metrics) Snapshot(target string, clients int, elapsed time.Duration) Summary {
	m.mu.Lock()
	defer m.mu.Unlock()

	if elapsed <= 0 {
		elapsed = time.Since(m.startedAt)
	}
	secs := elapsed.Seconds()

	s := Summary{
		Target:           target,
		StartedAt:        m.startedAt,
		DurationMs:       durationMs(elapsed),
		Clients:          clients,
		ClientErrors:     m.clientErrors,
		MovesReceived:    m.movesReceived,
		ChatsReceived:    m.chatsReceived,
		Operations:       make([]OpSummary, 0, len(AllOps)),
		OperationsByName: make(map[Op]OpSummary, len(AllOps)),
	}

	for _, op := range AllOps {
		b := m.buckets[op]
		os := summarizeBucket(op, b, secs)
		s.Operations = append(s.Operations, os)
		s.OperationsByName[op] = os
		s.TotalOps += os.Count
		s.TotalErrors += os.Errors
	}
	if s.TotalOps > 0 {
		s.ErrorRate = float64(s.TotalErrors) / float64(s.TotalOps)
	}
	if secs > 0 {
		s.ThroughputOpsPerS = float64(s.TotalOps) / secs
	}
	return s
}

func summarizeBucket(op Op, b *opBucket, elapsedSecs float64) OpSummary {
	os := OpSummary{Op: op}
	if b == nil {
		return os
	}
	okCount := len(b.latencies)
	os.Count = okCount + b.errors
	os.Errors = b.errors
	if os.Count > 0 {
		os.ErrorRate = float64(os.Errors) / float64(os.Count)
	}
	if elapsedSecs > 0 {
		os.OpsPerSec = float64(os.Count) / elapsedSecs
	}
	if okCount == 0 {
		return os
	}

	sorted := make([]time.Duration, okCount)
	copy(sorted, b.latencies)
	slices.Sort(sorted)

	var sum int64
	for _, d := range sorted {
		sum += int64(d)
	}
	os.MinMs = durationMs(sorted[0])
	os.MaxMs = durationMs(sorted[okCount-1])
	os.MeanMs = durationMs(time.Duration(sum / int64(okCount)))
	os.P50Ms = durationMs(quantile(sorted, 0.50))
	os.P95Ms = durationMs(quantile(sorted, 0.95))
	os.P99Ms = durationMs(quantile(sorted, 0.99))
	return os
}

// quantile computes the p-th quantile (0 <= p <= 1) over a non-empty sorted
// slice using linear interpolation between adjacent ranks.
func quantile(sorted []time.Duration, p float64) time.Duration {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n == 1 || p <= 0 {
		return sorted[0]
	}
	if p >= 1 {
		return sorted[n-1]
	}
	pos := p * float64(n-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return sorted[lo]
	}
	frac := pos - float64(lo)
	return time.Duration(float64(sorted[lo]) + frac*float64(sorted[hi]-sorted[lo]))
}

func durationMs(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}
