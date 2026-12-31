package channel

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The scheduled tasks that work on the database. With a store of another kind they do
// nothing.

const day = 24 * time.Hour

// ---- parcels

// parcelDays is how long Duey keeps a parcel.
const parcelDays = 30

// Port of client/processor/npc/DueyProcessor.java runDueyExpireSchedule.
func (srv *Server) expireParcels(ctx context.Context) {
	db := srv.sqlDB()
	if db == nil {
		return
	}
	old, err := pairs(ctx, db, "SELECT PackageId, ReceiverId FROM dueypackages WHERE `TimeStamp` < ?",
		srv.now().AddDate(0, 0, -parcelDays))
	if err != nil {
		srv.log.Error("could not find the old parcels", "err", err)
		return
	}
	hub := misc2Of(srv)
	for _, p := range old {
		if _, err := hub.removeParcel(ctx, p[1], p[0]); err != nil {
			srv.log.Error("could not remove an old parcel", "parcel", p[0], "err", err)
		}
	}
}

// pairs reads the rows of a query that has two numbers in each.
func pairs(ctx context.Context, db *sql.DB, query string, args ...any) ([][2]int32, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var all [][2]int32
	for rows.Next() {
		var p [2]int32
		if err := rows.Scan(&p[0], &p[1]); err != nil {
			return nil, err
		}
		all = append(all, p)
	}
	return all, rows.Err()
}

// ---- Fredrick

// fredrickReminders are the days after which Fredrick writes.
// Port of dailyReminders in client/processor/npc/FredrickProcessor.java.
var fredrickReminders = [...]int{2, 5, 10, 15, 30, 60, 90, math.MaxInt32}

// fredrickKeeps is the days after which he keeps nothing.
const fredrickKeeps = 100

// Port of FredrickProcessor.java fredrickReminderMessage.
func fredrickReminder(note int) string {
	if note < 4 {
		return fmt.Sprintf("Hi customer! I am Fredrick, the Union Chief of the Hired Merchant Union. A reminder that %d days have passed since you used our service. Please reclaim your stored goods at FM Entrance.", fredrickReminders[note])
	}
	return fmt.Sprintf("Hi customer! I am Fredrick, the Union Chief of the Hired Merchant Union. %d days have passed since you used our service. Consider claiming back the items before we move them away for refund.", fredrickReminders[note])
}

type fredrickLog struct {
	cid    int32
	notes  int
	since  time.Time
	name   sql.NullString
	logout sql.NullTime
}

func fredrickLogs(ctx context.Context, db *sql.DB) ([]fredrickLog, error) {
	rows, err := db.QueryContext(ctx, "SELECT f.cid, f.daynotes, f.`timestamp`, c.name, c.lastLogoutTime "+
		"FROM fredstorage f LEFT JOIN characters c ON c.id = f.cid")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var all []fredrickLog
	for rows.Next() {
		var l fredrickLog
		if err := rows.Scan(&l.cid, &l.notes, &l.since, &l.name, &l.logout); err != nil {
			return nil, err
		}
		all = append(all, l)
	}
	return all, rows.Err()
}

// expireFredrick drops what Fredrick has kept for too long, and reminds those who have not
// come for theirs. Java means to delete the old reminders of what it drops, but runs an
// empty batch, so they stay.
// Port of client/processor/npc/FredrickProcessor.java runFredrickSchedule.
func (srv *Server) expireFredrick(ctx context.Context) {
	db := srv.sqlDB()
	if db == nil {
		return
	}
	logs, err := fredrickLogs(ctx, db)
	if err != nil {
		srv.log.Error("could not read what Fredrick keeps", "err", err)
		return
	}
	now := srv.now()
	days := func(since time.Time) int { return int(now.Sub(since) / day) }
	for _, l := range logs {
		elapsed, note := days(l.since), min(len(fredrickReminders)-1, l.notes)
		switch {
		case elapsed > fredrickKeeps:
			srv.dropFredrick(ctx, db, l.cid)
		case elapsed >= fredrickReminders[note]:
			for elapsed >= fredrickReminders[note] {
				note++
			}
			// the character is gone, or so long away that only the last note is worth it
			if !l.logout.Valid || days(l.logout.Time) >= 7 && note < len(fredrickReminders)-1 {
				continue
			}
			if _, err := db.ExecContext(ctx, "UPDATE fredstorage SET daynotes = ? WHERE cid = ?", note, l.cid); err != nil {
				srv.log.Error("could not note a reminder", "character", l.cid, "err", err)
				continue
			}
			if err := srv.store.SendNote(ctx, fredrickReminder(note-1), "FREDRICK", l.name.String, now.UnixMilli(), 0); err != nil {
				srv.log.Error("could not send a reminder", "character", l.cid, "err", err)
			}
		}
	}
}

func (srv *Server) dropFredrick(ctx context.Context, db *sql.DB, cid int32) {
	// The items and mesos, as Fredrick's own retrieval drops them.
	if err := economyOf(srv).store.ClearMerchantStorage(ctx, cid); err != nil {
		srv.log.Error("could not drop what Fredrick kept", "character", cid, "err", err)
		return
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, m := range srv.players {
		if m.id == cid {
			m.session.post(func(p *Player) { p.Char.MerchantMesos = 0 })
		}
	}
}

// ---- rankings

// rankColumns returns the task that writes the ranks of characters, which remembers when it
// last did. Port of net/server/task/RankingLoginTask.java.
func (srv *Server) rankColumns() func(context.Context) {
	last := srv.now()
	return func(ctx context.Context) {
		db := srv.sqlDB()
		if db == nil {
			return
		}
		if err := updateRankColumns(ctx, db, last); err != nil {
			srv.log.Error("could not rank the characters", "err", err)
			return
		}
		last = srv.now()
	}
}

// updateRankColumns ranks every world, as a whole and by job. USE_REFRESH_RANK_MOVE is on in
// config.yaml, so the moves are those since the last run.
func updateRankColumns(ctx context.Context, db *sql.DB, last time.Time) error {
	for _, reset := range []string{"UPDATE characters SET jobRankMove = 0", "UPDATE characters SET rankMove = 0"} {
		if _, err := db.ExecContext(ctx, reset); err != nil {
			return err
		}
	}
	// by world, with -1 for the ranking of all jobs
	ranked, err := pairs(ctx, db, "SELECT DISTINCT world, -1 FROM characters "+
		"UNION SELECT DISTINCT world, job DIV 100 FROM characters")
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range ranked {
		if err := updateRanking(ctx, tx, r[0], r[1], last); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Port of RankingLoginTask.java updateRanking. job is -1 for all.
func updateRanking(ctx context.Context, tx *sql.Tx, world, job int32, last time.Time) error {
	columns, set := "c.`rank`, c.rankMove", "`rank` = ?, rankMove = ?"
	where, args := "", []any{world}
	if job != -1 {
		columns, set = "c.jobRank, c.jobRankMove", "jobRank = ?, jobRankMove = ?"
		where, args = "AND c.job DIV 100 = ? ", append(args, job)
	}
	rows, err := tx.QueryContext(ctx, "SELECT c.id, "+columns+", a.lastlogin, a.loggedin FROM characters AS c "+
		"LEFT JOIN accounts AS a ON c.accountid = a.id WHERE c.gm < 2 AND c.world = ? "+where+
		"ORDER BY c.level DESC, c.exp DESC, c.lastExpGainTime ASC, c.fame DESC, c.meso DESC", args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	type ranked struct{ id, rank, move int32 }
	var all []ranked
	for rows.Next() {
		var id, old, move int32
		var login sql.NullTime
		var loggedIn sql.NullInt32
		if err := rows.Scan(&id, &old, &move, &login, &loggedIn); err != nil {
			return err
		}
		rank := int32(len(all) + 1)
		// a move is carried on only by a character that has not played since the last run,
		// or is playing now; an account made on the admin page has never logged in
		if login.Valid && !login.Time.Before(last) && loggedIn.Int32 <= 0 {
			move = 0
		}
		all = append(all, ranked{id, rank, move + old - rank})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_ = rows.Close()
	for _, r := range all {
		if _, err := tx.ExecContext(ctx, "UPDATE characters SET "+set+" WHERE id = ?", r.rank, r.move, r.id); err != nil {
			return err
		}
	}
	return nil
}

// rankingList is the best of each world, for @ranks.
type rankingList struct {
	mu     sync.Mutex
	worlds map[int][]ranking
}

type ranking struct {
	name  string
	level int32
}

// Port of net/server/Server.java updateWorldPlayerRanking and loadPlayerRankingFromDB.
func (srv *Server) loadRankingList(ctx context.Context) {
	db := srv.sqlDB()
	if db == nil {
		return
	}
	// one list of everybody, or one for each world
	whole, order := srv.cfg.game().UseWholeServerRanking, "c.world, "
	if whole {
		order = ""
	}
	rows, err := db.QueryContext(ctx, "SELECT c.name, c.level, c.world FROM characters c "+
		"LEFT JOIN accounts a ON a.id = c.accountid WHERE c.gm < 2 AND a.banned = '0' AND c.world >= 0 "+
		"ORDER BY "+order+"c.level DESC, c.exp DESC, c.lastExpGainTime ASC LIMIT 50")
	if err != nil {
		srv.log.Error("could not load the rankings", "err", err)
		return
	}
	defer func() { _ = rows.Close() }()
	worlds := make(map[int][]ranking)
	for rows.Next() {
		var r ranking
		var world int
		if err := rows.Scan(&r.name, &r.level, &world); err != nil {
			srv.log.Error("could not load the rankings", "err", err)
			return
		}
		if whole {
			world = 0
		}
		worlds[world] = append(worlds[world], r)
	}
	if err := rows.Err(); err != nil || len(worlds) == 0 {
		return
	}
	srv.ranking.mu.Lock()
	defer srv.ranking.mu.Unlock()
	srv.ranking.worlds = worlds
}

// The NPC that shows the rankings. Port of constants/id/NpcId.java.
const npcMapleAdministrator = 9010000

// playerRanks is the port of net/server/guild/GuildPackets.java showPlayerRanks.
func (srv *Server) playerRanks(world int) *packet.Writer {
	if srv.cfg.game().UseWholeServerRanking {
		world = 0 // Port of net/server/Server.java getWorldPlayerRanking
	}
	srv.ranking.mu.Lock()
	defer srv.ranking.mu.Unlock()
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x49)
	w.WriteInt(npcMapleAdministrator)
	w.WriteInt(int32(len(srv.ranking.worlds[world])))
	for _, r := range srv.ranking.worlds[world] {
		w.WriteMapleString(r.name)
		w.WriteInt(r.level)
		for range 4 {
			w.WriteInt(0)
		}
	}
	return w
}

// ---- families

// Port of net/server/task/FamilyDailyResetTask.java, and of client/Family.java
// resetDailyReps.
func (srv *Server) resetFamiliesDaily(ctx context.Context) {
	if db := srv.sqlDB(); db != nil {
		if err := resetFamilyUse(ctx, db, srv.now()); err != nil {
			srv.log.Error("could not reset the families' day", "err", err)
		}
	}
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for _, e := range hub.familyByChar {
		if e.todayRep != 0 || e.repsToSenior != 0 {
			e.repChanged = true
		}
		e.todayRep, e.repsToSenior = 0, 0
		clear(e.used[:])
	}
}

// Port of FamilyDailyResetTask.java resetEntitlementUsage.
func resetFamilyUse(ctx context.Context, db *sql.DB, now time.Time) error {
	// a minute on, to be sure of the new day when run at midnight
	today := now.UTC().Add(time.Minute).Truncate(day).UnixMilli()
	if _, err := db.ExecContext(ctx, "UPDATE family_character SET todaysrep = 0, reptosenior = 0 WHERE lastresettime <= ?", today); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, "DELETE FROM family_entitlement WHERE `timestamp` <= ?", today)
	return err
}

// ---- new year cards

// newYearArrived is the NotiArrived of tools/PacketCreator.java onNewYearCardRes.
func newYearArrived(id int32, sender string) *packet.Writer {
	w := newYearResult(newYearWaiting)
	w.WriteInt(id)
	w.WriteMapleString(sender)
	return w
}

// remindNewYearCards reminds those who are here of the cards they have not accepted.
// Port of client/newyear/NewYearCardRecord.java startPendingNewYearCardRequests and
// startNewYearCardTask.
func (srv *Server) remindNewYearCards(ctx context.Context) {
	db := srv.sqlDB()
	if db == nil {
		return
	}
	rows, err := db.QueryContext(ctx, "SELECT id, sendername, receiverid FROM newyear WHERE timereceived = 0 AND senderdiscard = 0")
	if err != nil {
		srv.log.Error("could not read the new year cards", "err", err)
		return
	}
	defer func() { _ = rows.Close() }()
	online := make(map[int32]*member)
	for _, m := range srv.everyone() {
		online[m.id] = m
	}
	for rows.Next() {
		var id, receiver int32
		var sender string
		if err := rows.Scan(&id, &sender, &receiver); err != nil {
			srv.log.Error("could not read a new year card", "err", err)
			return
		}
		if m := online[receiver]; m != nil {
			m.send(newYearArrived(id, sender))
		}
	}
	if err := rows.Err(); err != nil {
		srv.log.Error("could not read the new year cards", "err", err)
	}
}
