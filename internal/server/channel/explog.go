package channel

// The log of exp gains of USE_EXP_GAIN_LOG, written in batches. Port of
// server/ExpLogger.java and of the end of gainExpInternal in client/Character.java.

import (
	"context"
	"sync"
	"time"
)

// expLogEvery is EXP_LOGGER_THREAD_SLEEP_DURATION_SECONDS.
const expLogEvery = time.Minute

// expLogRecord is a row of characterexplogs.
type expLogRecord struct {
	worldRate, coupon int32
	gained            int64
	current           int32
	at                time.Time
	character         int32
}

type expLogStore interface {
	SaveExpLog(ctx context.Context, records []expLogRecord) error
}

var _ expLogStore = (*DB)(nil)

// SaveExpLog adds the records to characterexplogs.
func (d *DB) SaveExpLog(ctx context.Context, records []expLogRecord) error {
	for _, r := range records {
		if _, err := d.sql.ExecContext(ctx,
			"INSERT INTO characterexplogs (world_exp_rate, exp_coupon, gained_exp, current_exp, exp_gain_time, charid) VALUES (?, ?, ?, ?, ?, ?)",
			r.worldRate, r.coupon, r.gained, r.current, r.at, r.character); err != nil {
			return err
		}
	}
	return nil
}

// expLog holds what is not written yet.
type expLog struct {
	mu      sync.Mutex
	records []expLogRecord
}

// logExp notes a finished exp gain.
func (s *session) logExp(gained int64) {
	exp, _ := s.couponRates()
	c := s.player.Char
	record := expLogRecord{int32(s.ch.World().Rates().Exp), exp, gained, c.Exp, s.srv.now().UTC(), c.ID}
	log := &s.srv.expLog
	log.mu.Lock()
	defer log.mu.Unlock()
	log.records = append(log.records, record)
}

// flushExpLog writes what was noted since the last time.
func (srv *Server) flushExpLog(ctx context.Context) {
	srv.expLog.mu.Lock()
	records := srv.expLog.records
	srv.expLog.records = nil
	srv.expLog.mu.Unlock()
	store, ok := srv.store.(expLogStore)
	if !ok || len(records) == 0 {
		return
	}
	if err := store.SaveExpLog(ctx, records); err != nil {
		srv.log.Error("could not write the exp log", "err", err)
	}
}
