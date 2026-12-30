package channel

import (
	"context"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

// ---------------------------------------------------------------------------
// Periodic task management
//
// Port of net/server/Server.java initializeTimelyTasks and of the World.java
// schedule methods it calls.  Each method below matches one Java task or
// schedule entry.  startTimelyTasks is called once per channel from Serve.
// ---------------------------------------------------------------------------

// ---- Intervals, ported from the Java TimerManager registrations in
//      Server.initializeTimelyTasks ----

const (
	mtsSettlementInterval       = time.Minute      // MTSHandler::settle, every 1 minute
	hiredMerchantExpiryInterval = 10 * time.Second // runHiredMerchantSchedule, every UPDATE_INTERVAL (10s)
	dueyFredrickExpiryInterval  = time.Hour        // DueyFredrickTask, every 1 hour
	invitationExpiryInterval    = 30 * time.Second // InvitationTask, every 30 seconds
	rankingLoginInterval        = 5 * time.Minute  // RankingLoginTask, every 5 minutes
	rankingCommandInterval      = time.Hour        // RankingCommandTask, every RANKING_INTERVAL (1h)
	itemExpirationInterval      = time.Minute      // Character.expirationTask, every 60000ms
	serverMessageInterval       = 10 * time.Second // runDisabledServerMessagesSchedule, UPDATE_INTERVAL (10s)
)

// startTimelyTasks starts the periodic maintenance tasks for this channel.
// It is called once from Server.Serve.  Each task ends when ctx is done.
//
// Port of net/server/Server.java initializeTimelyTasks.
func (srv *Server) startTimelyTasks(ctx context.Context, ch *world.Channel) {
	go srv.mtsSettlementLoop(ctx)
	go srv.hiredMerchantExpiryLoop(ctx)
	go srv.dueyFredrickExpiryLoop(ctx)
	go srv.invitationExpiryLoop(ctx)
	go srv.rankingLoginLoop(ctx)
	go srv.rankingCommandLoop(ctx)
	go srv.itemExpirationLoop(ctx)
	go srv.serverMessageLoop(ctx, ch)
}

// =========================================================================
// 1. MTS Settlement
// =========================================================================

// mtsSettlementLoop settles expired MTS auctions, wanted requests and fixed-price
// listings every minute.  Port of MTSHandler.settle, called every minute.
func (srv *Server) mtsSettlementLoop(ctx context.Context) {
	t := srv.ticked(ctx, mtsSettlementInterval)
	for range t {
		hub := economyOf(srv)
		if err := hub.store.MTSSettle(ctx, srv.now().UnixMilli()); err != nil {
			srv.log.Error("MTS settlement failed", "err", err)
		}
	}
}

// =========================================================================
// 2. Hired Merchant Expiry
// =========================================================================

// hiredMerchantExpiryLoop closes merchants that have been open for 24 hours.
// Port of World.java runHiredMerchantSchedule.  Java counts 144 ticks of 10
// minutes each; we check every 10 seconds and expire based on openedAt.
func (srv *Server) hiredMerchantExpiryLoop(ctx context.Context) {
	t := srv.ticked(ctx, hiredMerchantExpiryInterval)
	for range t {
		srv.expireHiredMerchants(ctx)
	}
}

func (srv *Server) expireHiredMerchants(ctx context.Context) {
	hub := economyOf(srv)
	cutoff := srv.now().Add(-24 * time.Hour)

	hub.mu.Lock()
	type entry struct {
		owner int32
		objID int32
		hm    *hiredMerchant
	}
	var expired []entry
	for owner, hm := range hub.merchantByOwner {
		if hm.openedAt.Before(cutoff) {
			// Find the object ID for this merchant.
			for oid, m := range hub.hiredMerchants {
				if m == hm {
					expired = append(expired, entry{owner, oid, hm})
					break
				}
			}
		}
	}
	for _, e := range expired {
		delete(hub.merchantByOwner, e.owner)
		delete(hub.hiredMerchants, e.objID)
		for cid, hm := range hub.merchantByChar {
			if hm == e.hm {
				delete(hub.merchantByChar, cid)
			}
		}
		// Notify the owner's session if online.
		if e.hm.ownerMember != nil {
			e.hm.ownerMember.send(chat.ServerNotice(chat.NoticePinkText, "Your hired merchant has expired."))
		}
	}
	hub.mu.Unlock()

	for _, e := range expired {
		_ = hub.store.SetHasMerchant(ctx, e.owner, false)
	}
}

// =========================================================================
// 3. Duey & Fredrick Expiry
// =========================================================================

// dueyFredrickExpiryLoop removes expired Duey packages and expired Fredrick
// storage.  Port of DueyProcessor.runDueyExpireSchedule and
// FredrickProcessor.runFredrickSchedule.
func (srv *Server) dueyFredrickExpiryLoop(ctx context.Context) {
	t := srv.ticked(ctx, dueyFredrickExpiryInterval)
	for range t {
		srv.runDueyExpiry(ctx)
		srv.runFredrickExpiry(ctx)
	}
}

// runDueyExpiry deletes dueypackages older than 30 days.
// Port of DueyProcessor.runDueyExpireSchedule.
func (srv *Server) runDueyExpiry(ctx context.Context) {
	db, ok := srv.store.(*DB)
	if !ok || db == nil || db.sql == nil {
		return
	}
	cutoff := srv.now().AddDate(0, 0, -30) // 30 days ago
	_, err := db.sql.ExecContext(ctx, "DELETE FROM dueypackages WHERE `TimeStamp` < ?", cutoff)
	if err != nil {
		srv.log.Error("duey expiry failed", "err", err)
	}
}

// runFredrickExpiry deletes Fredrick storage older than 100 days.
// Port of FredrickProcessor.runFredrickSchedule.
func (srv *Server) runFredrickExpiry(ctx context.Context) {
	db, ok := srv.store.(*DB)
	if !ok || db == nil || db.sql == nil {
		return
	}
	cutoff := srv.now().AddDate(0, 0, -100) // 100 days ago

	rows, err := db.sql.QueryContext(ctx,
		"SELECT cid FROM fredstorage WHERE `timestamp` < ?", cutoff)
	if err != nil {
		srv.log.Error("fredrick expiry query failed", "err", err)
		return
	}
	defer func() { _ = rows.Close() }()

	var expired []int32
	for rows.Next() {
		var cid int32
		if err := rows.Scan(&cid); err != nil {
			srv.log.Error("fredrick expiry scan failed", "err", err)
			continue
		}
		expired = append(expired, cid)
	}
	_ = rows.Close()

	if len(expired) == 0 {
		return
	}

	// Delete merchant items (type=5) for expired Fredrick storage.
	_, err = db.sql.ExecContext(ctx,
		"DELETE FROM inventoryitems WHERE `type` = 5 AND `characterid` IN ("+placeholders(len(expired))+")",
		idsToAny(expired)...)
	if err != nil {
		srv.log.Error("fredrick expiry: delete items", "err", err)
	}

	// Zero MerchantMesos for expired entries.
	_, err = db.sql.ExecContext(ctx,
		"UPDATE characters SET MerchantMesos = 0 WHERE id IN ("+placeholders(len(expired))+")",
		idsToAny(expired)...)
	if err != nil {
		srv.log.Error("fredrick expiry: zero mesos", "err", err)
	}

	// Delete the fredstorage rows themselves.
	_, err = db.sql.ExecContext(ctx,
		"DELETE FROM fredstorage WHERE cid IN ("+placeholders(len(expired))+")",
		idsToAny(expired)...)
	if err != nil {
		srv.log.Error("fredrick expiry: delete fredstorage", "err", err)
	}
}

// =========================================================================
// 4. Invitation Expiry
// =========================================================================

// invitationExpiryLoop expires old trade invitations.
// Port of InviteCoordinator.runTimeoutSchedule.
// Party, guild and alliance invitations also expire in Java, but those
// systems are not yet fully ported in Go.
func (srv *Server) invitationExpiryLoop(ctx context.Context) {
	t := srv.ticked(ctx, invitationExpiryInterval)
	for range t {
		srv.expireTradeInvitations()
	}
}

// expireTradeInvitations removes trade invitations that have been pending too
// long (5 ticks at 30 seconds = 2.5 minutes).
// Port of InviteType.TRADE timeout in InviteCoordinator.
func (srv *Server) expireTradeInvitations() {
	hub := economyOf(srv)
	hub.mu.Lock()
	for cid, inv := range hub.pendingTradeInvite {
		inv.ticks++
		if inv.ticks > 5 {
			delete(hub.pendingTradeInvite, cid)
		}
	}
	hub.mu.Unlock()
}

// =========================================================================
// 5. Rankings (DB write)
// =========================================================================

// rankingLoginLoop updates the rank and jobRank columns in the database.
// Port of RankingLoginTask.
func (srv *Server) rankingLoginLoop(ctx context.Context) {
	t := srv.ticked(ctx, rankingLoginInterval)
	for range t {
		srv.updateDBRankings(ctx)
	}
}

// updateDBRankings writes overall and per-job rankings.
// Port of RankingLoginTask.run.
func (srv *Server) updateDBRankings(ctx context.Context) {
	db, ok := srv.store.(*DB)
	if !ok || db == nil || db.sql == nil {
		return
	}
	// Overall ranking.
	_ = srv.updateDBRanking(ctx, db, -1)
	// Per-job rankings for jobs 0 (beginner) through 5 (pirate).
	for job := 0; job <= 5; job++ {
		_ = srv.updateDBRanking(ctx, db, job)
	}
}

// updateDBRanking updates one ranking category. jobID -1 means overall ranking.
// Port of RankingLoginTask.updateRanking.
func (srv *Server) updateDBRanking(ctx context.Context, db *DB, jobID int) error {
	rankCol := "`rank`"
	moveCol := "rankMove"
	if jobID != -1 {
		rankCol = "jobRank"
		moveCol = "jobRankMove"
	}

	query := "SELECT c.id, c." + rankCol + ", c." + moveCol +
		" FROM characters c LEFT JOIN accounts a ON c.accountid = a.id" +
		" WHERE c.gm < 2"
	if jobID != -1 {
		query += " AND c.job DIV 100 = ?"
	}
	query += " ORDER BY c.level DESC, c.exp DESC, c.lastExpGainTime ASC, c.fame DESC, c.meso DESC"

	var args []any
	if jobID != -1 {
		args = append(args, jobID)
	}

	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		srv.log.Error("ranking query failed", "job", jobID, "err", err)
		return err
	}
	defer func() { _ = rows.Close() }()

	type row struct {
		id       int32
		oldRank  int32
		rankMove int32
	}
	var updates []row
	rank := int32(0)
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.oldRank, &r.rankMove); err != nil {
			srv.log.Error("ranking scan failed", "err", err)
			continue
		}
		rank++
		r.rankMove += r.oldRank - rank
		r.oldRank = rank
		updates = append(updates, r)
	}
	_ = rows.Close()

	stmt := "UPDATE characters SET " + rankCol + " = ?, " + moveCol + " = ? WHERE id = ?"
	for _, u := range updates {
		if _, err := db.sql.ExecContext(ctx, stmt, u.oldRank, u.rankMove, u.id); err != nil {
			srv.log.Error("ranking update failed", "err", err)
			// Continue with remaining updates.
		}
	}
	return nil
}

// =========================================================================
// 6. Rankings (in-memory refresh)
// =========================================================================

// rankingCommandLoop refreshes the in-memory player ranking list.
// Port of RankingCommandTask / Server.updateWorldPlayerRanking.
// At present the Go server does not expose a ranking list to the login server;
// this loop is a no-op until an in-memory ranking list is added.
func (srv *Server) rankingCommandLoop(ctx context.Context) {
	t := srv.ticked(ctx, rankingCommandInterval)
	for range t {
		// Ranking data is maintained by rankingLoginLoop in the database.
		// The login server reads rank/jobRank from the characters table,
		// so an in-memory ranking list is not yet needed.
	}
}

// =========================================================================
// 7. Item / Pet / Skill Expiration
// =========================================================================

// itemExpirationLoop ticks per-character item, pet and skill expiration every
// minute.  Port of Character.expirationTask (registered every 60000ms).
func (srv *Server) itemExpirationLoop(ctx context.Context) {
	t := srv.ticked(ctx, itemExpirationInterval)
	for range t {
		srv.expireItems()
	}
}

// expireItems sends an expire-check to every online player's session.
// Each session handles its own items via post(), matching Java's per-character
// scheduled task.
func (srv *Server) expireItems() {
	srv.mu.Lock()
	// Copy players since we can't hold mu while posting.
	players := make([]*member, len(srv.players))
	copy(players, srv.players)
	srv.mu.Unlock()

	now := srv.now()
	for _, m := range players {
		m.session.post(func(p *Player) {
			srv.expirePlayerItems(p, now)
		})
	}
}

// expirePlayerItems removes expired items and skills from a player.
// Port of Character.expirationTask inner runnable.
func (srv *Server) expirePlayerItems(p *Player, now time.Time) {
	c := p.Char
	nowMs := now.UnixMilli()

	// Expire skills: remove those whose expiration has passed.
	for _, skillID := range c.Skills.IDs() {
		sk, ok := c.Skills.Get(skillID)
		if ok && sk.Expiration > 0 && sk.Expiration < nowMs {
			c.Skills.Change(skillID, character.Skill{Level: -1, Expiration: -1})
			p.unsaved = true
		}
	}

	// Expire items: remove those whose expiration has passed.
	for _, inv := range c.Inventories() {
		var toRemove []*character.Item
		for _, it := range inv.Items() {
			if it.Expiration <= 0 || time.UnixMilli(it.Expiration).After(now) {
				continue
			}
			// Locked items become permanent.
			if it.Flag&character.FlagLock != 0 {
				it.Flag &^= character.FlagLock
				it.SetExpiration(-1)
				p.unsaved = true
				continue
			}
			if !character.IsPet(it.ItemID) {
				toRemove = append(toRemove, it)
			} else if it.Expiration > 0 {
				// Non-expirable pets become permanent; expirable ones are removed.
				toRemove = append(toRemove, it)
			}
		}
		for _, it := range toRemove {
			_ = inv.RemoveItem(it.Position, it.Quantity, false)
			p.unsaved = true
		}
	}
}

// =========================================================================
// 8. Server Message (Boss Bar) Disable/Re-enable
// =========================================================================

// serverMessageLoop un-disables server messages for players whose boss bar
// has been shown long enough (4 ticks at 10 seconds = ~35 seconds).
// Port of World.runDisabledServerMessagesSchedule.
func (srv *Server) serverMessageLoop(ctx context.Context, ch *world.Channel) {
	t := srv.ticked(ctx, serverMessageInterval)
	for range t {
		srv.runDisabledServerMessages(ch)
	}
}

// disabledServerMessages maps character IDs to a tick count (0-4).
// Guarded by disabledMsgsMu.  Port of World.disabledServerMessages.
var (
	disabledServerMessages = make(map[int32]int)
	disabledMsgsMu         sync.Mutex
)

//nolint:unused // Called when boss HP bar handling is ported (WP7).
func (srv *Server) registerDisabledServerMessage(cid int32) bool {
	disabledMsgsMu.Lock()
	defer disabledMsgsMu.Unlock()
	_, existed := disabledServerMessages[cid]
	disabledServerMessages[cid] = 0
	return existed
}

//nolint:unused // Called when boss HP bar handling is ported (WP7).
func (srv *Server) unregisterDisabledServerMessage(cid int32) {
	disabledMsgsMu.Lock()
	delete(disabledServerMessages, cid)
	disabledMsgsMu.Unlock()
}

// runDisabledServerMessages re-enables server messages for characters whose
// boss bar timeout has elapsed, and sends them the current server message.
// Port of World.runDisabledServerMessagesSchedule.
func (srv *Server) runDisabledServerMessages(ch *world.Channel) {
	disabledMsgsMu.Lock()
	var reinstated []int32
	for cid, count := range disabledServerMessages {
		if count >= 4 { // ~35 seconds at 10-second ticks
			reinstated = append(reinstated, cid)
		} else {
			disabledServerMessages[cid] = count + 1
		}
	}
	for _, cid := range reinstated {
		delete(disabledServerMessages, cid)
	}
	disabledMsgsMu.Unlock()

	msg := ch.ServerMessage()
	for _, cid := range reinstated {
		srv.mu.Lock()
		m := srv.player(ch.WorldID(), cid)
		srv.mu.Unlock()
		if m != nil {
			m.session.post(func(p *Player) {
				w := packet.NewOpcodeWriter(opcodes.Send_SERVERMESSAGE)
				_ = w.WriteByte(byte(chat.NoticePinkText))
				w.WriteMapleString(msg)
				p.session.send(w)
			})
		}
	}
}

// =========================================================================
// Helpers
// =========================================================================

// ticked returns a channel that delivers at every interval until ctx is done.
func (srv *Server) ticked(ctx context.Context, interval time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				ch <- now
			}
		}
	}()
	return ch
}

// placeholders returns n "?" separated by commas, for SQL IN clauses.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, 0, n*2-1)
	for i := 0; i < n; i++ {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, '?')
	}
	return string(b)
}

// idsToAny converts []int32 to []any for sql.ExecContext.
func idsToAny(ids []int32) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}
