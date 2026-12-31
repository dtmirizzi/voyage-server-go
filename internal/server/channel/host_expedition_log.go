package channel

// How often a character may go on an expedition in a day. Port of
// server/expeditions/ExpeditionBossLog.java and net/server/task/BossLogTask.java. Java's
// bosses of a week are none, so bosslog_weekly stays empty.

import (
	"context"
	"database/sql"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/script"
)

// bossEntries are the attempts of BossLogEntry, by the name of the expedition's type.
var bossEntries = map[string]int{"ZAKUM": 2, "HORNTAIL": 2, "PINKBEAN": 1, "SCARGA": 1, "PAPULATUS": 2, "SHOWA": 1}

// bossesByVisit count 24 hours from the first visit, and the reset task leaves them be.
var bossesByVisit = map[string]bool{"PAPULATUS": true, "SHOWA": true}

// attemptBoss reports whether the character has an attempt left at the boss of that type,
// and with log set takes one. Without USE_ENABLE_DAILY_EXPEDITIONS all may.
func (srv *Server) attemptBoss(character int32, kind string, log bool) bool {
	entries, limited := bossEntries[kind]
	if !limited || !srv.cfg.game().UseDailyExpeditions {
		return true
	}
	db := srv.sqlDB()
	if db == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), askWait)
	defer cancel()
	used := 0
	err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bosslog_daily WHERE characterid = ? AND bosstype LIKE ?", character, kind).Scan(&used)
	if err != nil {
		srv.log.Error("could not count the attempts", "character", character, "err", err)
		return true // Java's count of -1 lets the player go
	}
	if used >= entries {
		return false
	}
	if log {
		if _, err := db.ExecContext(ctx, "INSERT INTO bosslog_daily (characterid, bosstype) VALUES (?,?)", character, kind); err != nil {
			srv.log.Error("could not note the attempt", "character", character, "err", err)
		}
	}
	return true
}

// bossLogCut is the time up to which attempts are forgotten. Java sets Calendar.HOUR to 0,
// which in the afternoon is noon.
func bossLogCut(now time.Time) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d, now.Hour()/12*12, 0, 0, now.Nanosecond(), now.Location())
}

func resetBossLog(ctx context.Context, db *sql.DB, now time.Time) error {
	for kind := range bossEntries {
		if bossesByVisit[kind] {
			continue
		}
		if _, err := db.ExecContext(ctx, "DELETE FROM bosslog_daily WHERE attempttime <= FROM_UNIXTIME(?) AND bosstype LIKE ?",
			bossLogCut(now).Unix(), kind); err != nil {
			return err
		}
	}
	return nil
}

func (srv *Server) resetBossLogs(ctx context.Context) {
	if db := srv.sqlDB(); db != nil {
		if err := resetBossLog(ctx, db, srv.now()); err != nil {
			srv.log.Error("could not reset the boss log", "err", err)
		}
	}
}

// bossLog is what scripts reach server.expeditions.ExpeditionBossLog with: it is of no
// player, the class is asked about a character by id.
type bossLog struct{ srv *Server }

var _ script.BossLogHost = bossLog{}

// AttemptBossByName is ExpeditionBossLog.java attemptBoss(cid, bossName), whose limits
// always hold. The visits start again 24 hours after the first of them.
func (b bossLog) AttemptBossByName(character int32, boss string) bool {
	srv := b.srv
	entries, known := bossEntries[boss]
	db := srv.sqlDB()
	if !known || db == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), askWait)
	defer cancel()
	if _, err := db.ExecContext(ctx, `DELETE FROM bosslog_daily WHERE characterid = ? AND bosstype = ? AND
		(SELECT first FROM (SELECT MIN(attempttime) AS first FROM bosslog_daily WHERE characterid = ? AND bosstype = ?) f)
		<= NOW() - INTERVAL 1 DAY`, character, boss, character, boss); err != nil {
		srv.log.Error("could not clear the day's attempts", "character", character, "err", err)
	}
	if int(b.BossAttempts(character, boss)) >= entries {
		return false
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO bosslog_daily (characterid, bosstype) VALUES (?,?)", character, boss); err != nil {
		srv.log.Error("could not note the attempt", "character", character, "err", err)
	}
	return true
}

// BossAttempts is ExpeditionBossLog.java countAttempts; -1 if the count fails, as there.
func (b bossLog) BossAttempts(character int32, boss string) int32 {
	db := b.srv.sqlDB()
	if _, known := bossEntries[boss]; !known || db == nil {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), askWait)
	defer cancel()
	n := int32(-1)
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM bosslog_daily WHERE characterid = ? AND bosstype = ?", character, boss).Scan(&n); err != nil {
		b.srv.log.Error("could not count the attempts", "character", character, "err", err)
	}
	return n
}
