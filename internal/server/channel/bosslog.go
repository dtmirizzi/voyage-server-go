package channel

// The daily entry limits of expeditions, of USE_ENABLE_DAILY_EXPEDITIONS.
// Port of server/expeditions/ExpeditionBossLog.java and net/server/task/BossLogTask.java.
//
// Java also has weekly entries, but no boss is weekly, so bosslog_weekly is never used.

import (
	"context"
	"time"
)

// bossEntries is how often a day each BossLogEntry may be fought.
var bossEntries = map[string]int{"ZAKUM": 2, "HORNTAIL": 2, "PINKBEAN": 1, "SCARGA": 1, "PAPULATUS": 2}

type bossLogStore interface {
	BossEntries(ctx context.Context, character int32, boss string) (int, error)
	AddBossEntry(ctx context.Context, character int32, boss string) error
	ResetBossEntries(ctx context.Context, before time.Time, boss string) error
}

var _ bossLogStore = (*DB)(nil)

// BossEntries counts a character's entries to a boss.
func (d *DB) BossEntries(ctx context.Context, character int32, boss string) (n int, err error) {
	err = d.sql.QueryRowContext(ctx, "SELECT COUNT(*) FROM bosslog_daily WHERE characterid = ? AND bosstype LIKE ?",
		character, boss).Scan(&n)
	return n, err
}

// AddBossEntry adds one.
func (d *DB) AddBossEntry(ctx context.Context, character int32, boss string) error {
	_, err := d.sql.ExecContext(ctx, "INSERT INTO bosslog_daily (characterid, bosstype) VALUES (?,?)", character, boss)
	return err
}

// ResetBossEntries forgets those made until a time.
func (d *DB) ResetBossEntries(ctx context.Context, before time.Time, boss string) error {
	_, err := d.sql.ExecContext(ctx, "DELETE FROM bosslog_daily WHERE attempttime <= ? AND bosstype LIKE ?", before, boss)
	return err
}

// attemptBoss reports whether a character may still fight the boss of an expedition today,
// and with log counts that it does. Port of attemptBoss.
func (srv *Server) attemptBoss(character int32, kind string, log bool) bool {
	limit, limited := bossEntries[kind]
	if !srv.cfg.game().UseDailyExpeditions || !limited {
		return true
	}
	store, ok := srv.store.(bossLogStore)
	if !ok {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	n, err := store.BossEntries(ctx, character, kind)
	if err != nil { // as in Java, whose count of -1 is under every limit
		srv.log.Error("could not read the boss log", "character", character, "err", err)
		n = -1
	}
	if n >= limit {
		return false
	}
	if log {
		if err := store.AddBossEntry(ctx, character, kind); err != nil {
			srv.log.Error("could not write the boss log", "character", character, "err", err)
		}
	}
	return true
}

// resetBossLog forgets the entries of the days before. Java's time is Calendar.HOUR 0, which
// after noon is noon.
func (srv *Server) resetBossLog(ctx context.Context) {
	store, ok := srv.store.(bossLogStore)
	if !ok {
		return
	}
	now := srv.gameTime()
	from := time.Date(now.Year(), now.Month(), now.Day(), now.Hour()/12*12, 0, 0, 0, now.Location())
	for boss := range bossEntries {
		if err := store.ResetBossEntries(ctx, from, boss); err != nil {
			srv.log.Error("could not reset the boss log", "boss", boss, "err", err)
		}
	}
}
