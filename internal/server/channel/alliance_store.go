package channel

import (
	"context"
	"database/sql"
	"slices"
)

// allianceRecords is a store that keeps alliances in their tables.
type allianceRecords interface {
	// AllianceNameTaken is the query of net/server/guild/Alliance.java canBeUsedAllianceName.
	AllianceNameTaken(ctx context.Context, name string) (bool, error)
	// CreateAlliance is createAllianceOnDb: it returns the new alliance's id.
	CreateAlliance(ctx context.Context, name string, guilds []int32) (int32, error)
	// SaveAlliance is saveToDB.
	SaveAlliance(ctx context.Context, a allianceRecord) error
	// DeleteAlliance is the statements of disbandAlliance.
	DeleteAlliance(ctx context.Context, id int32) error
}

// allianceRecord is what saveToDB writes.
type allianceRecord struct {
	ID, Capacity int32
	Notice       string
	RankTitles   [5]string
	Guilds       []int32
}

// AllianceNameTaken implements allianceRecords.
func (d *DB) AllianceNameTaken(ctx context.Context, name string) (bool, error) {
	var n int
	err := d.sql.QueryRowContext(ctx, "SELECT COUNT(*) FROM alliance WHERE name = ?", name).Scan(&n)
	return n > 0, err
}

// CreateAlliance implements allianceRecords.
func (d *DB) CreateAlliance(ctx context.Context, name string, guilds []int32) (id int32, err error) {
	err = inTx(ctx, d.sql, func(tx *sql.Tx) error {
		made, err := tx.ExecContext(ctx, "INSERT INTO `alliance` (`name`) VALUES (?)", name)
		if err != nil {
			return err
		}
		last, err := made.LastInsertId()
		if err != nil {
			return err
		}
		id = int32(last)
		return addAllianceGuilds(ctx, tx, id, guilds)
	})
	return id, err
}

func addAllianceGuilds(ctx context.Context, tx *sql.Tx, id int32, guilds []int32) error {
	for _, guild := range guilds {
		if _, err := tx.ExecContext(ctx, "INSERT INTO `allianceguilds` (`allianceid`, `guildid`) VALUES (?, ?)", id, guild); err != nil {
			return err
		}
	}
	return nil
}

// SaveAlliance implements allianceRecords.
func (d *DB) SaveAlliance(ctx context.Context, a allianceRecord) error {
	return inTx(ctx, d.sql, func(tx *sql.Tx) error {
		t := a.RankTitles
		if _, err := tx.ExecContext(ctx,
			"UPDATE `alliance` SET capacity = ?, notice = ?, rank1 = ?, rank2 = ?, rank3 = ?, rank4 = ?, rank5 = ? WHERE id = ?",
			a.Capacity, a.Notice, t[0], t[1], t[2], t[3], t[4], a.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM `allianceguilds` WHERE allianceid = ?", a.ID); err != nil {
			return err
		}
		return addAllianceGuilds(ctx, tx, a.ID, a.Guilds)
	})
}

// DeleteAlliance implements allianceRecords.
func (d *DB) DeleteAlliance(ctx context.Context, id int32) error {
	return inTx(ctx, d.sql, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM `alliance` WHERE id = ?", id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM `allianceguilds` WHERE allianceid = ?", id)
		return err
	})
}

// allianceStore returns where alliances are kept, or nil if the store keeps none.
func (srv *Server) allianceStore() allianceRecords {
	if db, ok := srv.store.(*DB); ok {
		if db == nil || db.sql == nil {
			return nil
		}
		return db
	}
	records, _ := srv.store.(allianceRecords)
	return records
}

// saveAlliance writes an alliance as it is now, if it still is.
func (srv *Server) saveAlliance(id int32) {
	records := srv.allianceStore()
	if records == nil {
		return
	}
	hub := srv.social()
	hub.mu.Lock()
	a := hub.alliances[id]
	if a == nil {
		hub.mu.Unlock()
		return
	}
	record := allianceRecord{ID: a.id, Capacity: a.capacity, Notice: a.notice,
		RankTitles: a.rankTitles, Guilds: slices.Clone(a.guilds)}
	hub.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := records.SaveAlliance(ctx, record); err != nil {
		srv.log.Error("could not save an alliance", "alliance", id, "err", err)
	}
}

// deleteAlliance takes an alliance out of its tables.
func (srv *Server) deleteAlliance(id int32) {
	records := srv.allianceStore()
	if records == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := records.DeleteAlliance(ctx, id); err != nil {
		srv.log.Error("could not delete an alliance", "alliance", id, "err", err)
	}
}
