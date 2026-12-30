package channel

// What the Java server does to the database before it lets anyone in. Port of
// net/server/Server.java setAllLoggedOut, setAllMerchantsInactive, cleanNxcodeCoupons,
// applyAllNameChanges and applyAllWorldTransfers, and of client/Character.java
// doNameChange, checkWorldTransferEligibility and doWorldTransfer. The new year cards
// that wait are reminded of by remindNewYearCards.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	couponKept     = 14 * 24 * time.Hour
	newYearRemind  = time.Hour
	newYearArrived = 0xC
)

// StartupOptions says which of the startup tasks run.
type StartupOptions struct {
	ClearOutdatedCoupon bool // USE_CLEAR_OUTDATED_COUPONS
	WorldTransfers      bool // ALLOW_CASHSHOP_WORLD_TRANSFER
}

// RunStartupTasks brings the database up to date. It must run before a player can get in.
func (d *DB) RunStartupTasks(ctx context.Context, o StartupOptions, log *slog.Logger) error {
	if _, err := d.sql.ExecContext(ctx, "UPDATE accounts SET loggedin = 0"); err != nil {
		return fmt.Errorf("startup: log accounts out: %w", err)
	}
	if _, err := d.sql.ExecContext(ctx, "UPDATE characters SET HasMerchant = 0"); err != nil {
		return fmt.Errorf("startup: mark merchants closed: %w", err)
	}
	if o.ClearOutdatedCoupon {
		if err := d.cleanCoupons(ctx, time.Now().Add(-couponKept)); err != nil {
			return fmt.Errorf("startup: old coupons: %w", err)
		}
	}
	if err := d.applyNameChanges(ctx, log); err != nil {
		return fmt.Errorf("startup: name changes: %w", err)
	}
	if err := d.applyWorldTransfers(ctx, o.WorldTransfers, log); err != nil {
		return fmt.Errorf("startup: world transfers: %w", err)
	}
	return nil
}

func (d *DB) cleanCoupons(ctx context.Context, before time.Time) error {
	return inTx(ctx, d.sql, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			"DELETE FROM nxcode_items WHERE codeid IN (SELECT id FROM nxcode WHERE expiration <= ?)", before.UnixMilli()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM nxcode WHERE expiration <= ?", before.UnixMilli())
		return err
	})
}

type pendingChange struct {
	id, character int32
	old, new      string
	from, to      int
}

func (d *DB) pending(ctx context.Context, query string, scan func(*sql.Rows, *pendingChange) error) (all []pendingChange, err error) {
	rows, err := d.sql.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var c pendingChange
		if err := scan(rows, &c); err != nil {
			return nil, err
		}
		all = append(all, c)
	}
	return all, rows.Err()
}

// renamed are the columns that hold a character's name, which doNameChange rewrites.
var renamed = []string{
	"UPDATE rings SET partnername = ? WHERE partnername = ?",
	"UPDATE gifts SET `from` = ? WHERE `from` = ?",
	"UPDATE dueypackages SET SenderName = ? WHERE SenderName = ?",
	"UPDATE inventoryitems SET owner = ? WHERE owner = ?",
	"UPDATE mts_items SET owner = ? WHERE owner = ?",
	"UPDATE newyear SET sendername = ? WHERE sendername = ?",
	"UPDATE newyear SET receivername = ? WHERE receivername = ?",
	"UPDATE notes SET `to` = ? WHERE `to` = ?",
	"UPDATE notes SET `from` = ? WHERE `from` = ?",
	"UPDATE nxcode SET retriever = ? WHERE retriever = ?",
}

// applyNameChanges makes the name changes that wait, each in its own transaction: one
// that fails is left waiting.
func (d *DB) applyNameChanges(ctx context.Context, log *slog.Logger) error {
	changes, err := d.pending(ctx, "SELECT id, characterid, `old`, `new` FROM namechanges WHERE completionTime IS NULL",
		func(r *sql.Rows, c *pendingChange) error { return r.Scan(&c.id, &c.character, &c.old, &c.new) })
	if err != nil {
		return err
	}
	for _, c := range changes {
		err := inTx(ctx, d.sql, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "UPDATE characters SET name = ? WHERE id = ?", c.new, c.character); err != nil {
				return err
			}
			for _, query := range renamed {
				if _, err := tx.ExecContext(ctx, query, c.new, c.old); err != nil {
					return err
				}
			}
			_, err := tx.ExecContext(ctx, "UPDATE namechanges SET completionTime = CURRENT_TIMESTAMP WHERE id = ?", c.id)
			return err
		})
		if err != nil {
			log.Error("could not apply a name change", "character", c.character, "err", err)
			continue
		}
		log.Info("name change applied", "from", c.old, "to", c.new)
	}
	return nil
}

// transferRefused is why a waiting world transfer is cancelled, "" if it may be made.
func (d *DB) transferRefused(ctx context.Context, allowed bool, c pendingChange) (string, error) {
	if !allowed {
		return "World transfers disabled.", nil
	}
	var account, level, guild, guildRank, partner, family int
	err := d.sql.QueryRowContext(ctx,
		"SELECT accountid, level, guildid, guildrank, partnerId, familyId FROM characters WHERE id = ?", c.character).
		Scan(&account, &level, &guild, &guildRank, &partner, &family)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "Character does not exist.", nil
	case err != nil:
		return "", err
	case level < 20:
		return "Character is under level 20.", nil
	case family != -1:
		return "Character is in family.", nil
	case partner != 0:
		return "Character is married.", nil
	case guild != 0 && guildRank < 2:
		return "Character is the leader of a guild.", nil
	}
	var banned bool
	err = d.sql.QueryRowContext(ctx, "SELECT tempban <> '2005-05-11 00:00:00' FROM accounts WHERE id = ?", account).Scan(&banned)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "Account does not exist.", nil
	case err != nil:
		return "", err
	case banned:
		return "Account has been banned.", nil
	}
	var there int
	err = d.sql.QueryRowContext(ctx, "SELECT COUNT(*) FROM characters WHERE accountid = ? AND world = ?", account, c.to).Scan(&there)
	if err != nil {
		return "", err
	}
	if there >= worldCharacterLimit {
		return "Too many characters on destination world.", nil
	}
	return "", nil
}

// applyWorldTransfers cancels the waiting transfers of characters that may no longer
// move, and makes the others.
func (d *DB) applyWorldTransfers(ctx context.Context, allowed bool, log *slog.Logger) error {
	transfers, err := d.pending(ctx, "SELECT id, characterid, `from`, `to` FROM worldtransfers WHERE completionTime IS NULL",
		func(r *sql.Rows, c *pendingChange) error { return r.Scan(&c.id, &c.character, &c.from, &c.to) })
	if err != nil {
		return err
	}
	var eligible []pendingChange
	for _, c := range transfers {
		reason, err := d.transferRefused(ctx, allowed, c)
		switch {
		case err != nil:
			log.Error("could not check a world transfer", "character", c.character, "err", err)
		case reason != "":
			log.Info("world transfer cancelled", "character", c.character, "reason", reason)
			if _, err := d.sql.ExecContext(ctx, "DELETE FROM worldtransfers WHERE id = ?", c.id); err != nil {
				log.Error("could not delete a world transfer", "character", c.character, "err", err)
			}
		default:
			eligible = append(eligible, c)
		}
	}
	for _, c := range eligible {
		err := inTx(ctx, d.sql, func(tx *sql.Tx) error {
			var meso int
			if err := tx.QueryRowContext(ctx, "SELECT meso FROM characters WHERE id = ?", c.character).Scan(&meso); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE characters SET world = ?, meso = ?, guildid = 0, guildrank = 5 WHERE id = ?",
				c.to, min(meso, 1000000), c.character); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM buddies WHERE characterid = ? OR buddyid = ?", c.character, c.character); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "UPDATE worldtransfers SET completionTime = CURRENT_TIMESTAMP WHERE id = ?", c.id)
			return err
		})
		if err != nil {
			log.Error("could not apply a world transfer", "character", c.character, "err", err)
			continue
		}
		log.Info("world transfer applied", "character", c.character, "from", c.from, "to", c.to)
	}
	return nil
}

// newYearStore lists the new year cards nobody has taken yet. *DB implements it.
type newYearStore interface {
	PendingNewYearCards(ctx context.Context) ([]NewYearCard, error)
}

var _ newYearStore = (*DB)(nil)

// PendingNewYearCards is the query of client/newyear/NewYearCardRecord.java
// startPendingNewYearCardRequests.
func (d *DB) PendingNewYearCards(ctx context.Context) (cards []NewYearCard, err error) {
	rows, err := d.sql.QueryContext(ctx,
		"SELECT id, senderid, sendername, receiverid FROM newyear WHERE timereceived = 0 AND senderdiscard = 0")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var c NewYearCard
		if err := rows.Scan(&c.ID, &c.SenderID, &c.SenderName, &c.ReceiverID); err != nil {
			return nil, err
		}
		cards = append(cards, c)
	}
	return cards, rows.Err()
}

// remindNewYearCards tells the players of a channel every hour of the cards that wait
// for them. Java keeps a task for each card; one for all of them says the same.
func (srv *Server) remindNewYearCards(ctx context.Context, at channelKey) {
	store, ok := srv.store.(newYearStore)
	if !ok {
		return
	}
	tick := time.NewTicker(newYearRemind)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			srv.remindOfCards(ctx, store, at)
		}
	}
}

func (srv *Server) remindOfCards(ctx context.Context, store newYearStore, at channelKey) {
	cards, err := store.PendingNewYearCards(ctx)
	if err != nil {
		srv.log.Error("could not load the new year cards", "err", err)
		return
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, c := range cards {
		if m := srv.player(at.world, c.ReceiverID); m != nil && m.channel == at.channel {
			m.send(newYearArrivedPacket(c))
		}
	}
}

// Port of the mode 0xC of tools/PacketCreator.java onNewYearCardRes.
func newYearArrivedPacket(c NewYearCard) *packet.Writer {
	w := newYearResult(newYearArrived)
	w.WriteInt(c.ID)
	w.WriteMapleString(c.SenderName)
	return w
}
