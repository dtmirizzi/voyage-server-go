package channel

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// What the families keep in the database: family_character and family_entitlement.

const familyDBTimeout = 5 * time.Second

// familyWrite runs statements in one transaction. A failure is logged and no more, as in
// Java. Without a database there is nothing to write.
func (srv *Server) familyWrite(all ...statement) {
	db := srv.sqlDB()
	if db == nil || len(all) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), familyDBTimeout)
	defer cancel()
	if err := inTx(ctx, db, func(tx *sql.Tx) error { return inTurn(ctx, tx, all) }); err != nil {
		srv.log.Error("could not save a family", "err", err)
	}
}

// Port of AcceptFamilyHandler.java insertNewFamilyRecord.
func familyInsert(charID, familyID, seniorID int32) statement {
	return statement{"INSERT INTO family_character (cid, familyid, seniorid) VALUES (?, ?, ?)", []any{charID, familyID, seniorID}}
}

func characterFamily(charID, familyID int32) statement {
	return statement{"UPDATE characters SET familyid = ? WHERE id = ?", []any{familyID, charID}}
}

// Port of FamilyEntry.java updateDBChangeFamily.
func familyMove(charID, familyID, seniorID int32) []statement {
	return []statement{
		{"UPDATE family_character SET familyid = ?, seniorid = ?, reptosenior = 0 WHERE cid = ?", []any{familyID, seniorID, charID}},
		characterFamily(charID, familyID),
	}
}

// Port of Family.java setMessage with save; a nil message is Java's null.
func familyPrecepts(leaderID int32, message any) statement {
	return statement{"UPDATE family_character SET precepts = ? WHERE cid = ?", []any{message, leaderID}}
}

// familyRep is the reputation of one member, to be saved.
type familyRep struct {
	id                                     int32
	reputation, today, total, repsToSenior int32
}

// familySave takes what a save of a character writes of the families: its own reputation,
// and its senior's and that one's senior's while they are offline, each if it changed.
// Port of the family part of client/Character.java writeToDB.
func (srv *Server) familySave(charID int32) (rows []familyRep) {
	hub := srv.social()
	hub.mu.Lock()
	var entries []socialFamilyEntry // copies, to find who is online without the hub locked
	var world int
	for id := charID; len(entries) < 3; {
		e := hub.familyByChar[id]
		if e == nil {
			break
		}
		if f := hub.families[e.familyID]; f != nil {
			world = f.world
		}
		entries = append(entries, *e)
		id = e.seniorID
	}
	hub.mu.Unlock()

	var ids []int32
	for i, e := range entries {
		if i > 0 {
			if m, _ := srv.findOnlineByID(world, e.charID); m != nil {
				break
			}
		}
		ids = append(ids, e.charID)
	}

	hub.mu.Lock()
	defer hub.mu.Unlock()
	for _, id := range ids {
		if e := hub.familyByChar[id]; e != nil && e.repChanged {
			e.repChanged = false
			rows = append(rows, familyRep{id, e.reputation, e.todayRep, e.totalRep, e.repsToSenior})
		}
	}
	return rows
}

// familySaveUndone marks reputation that did not get written to be saved again.
func (srv *Server) familySaveUndone(rows []familyRep) {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for _, r := range rows {
		if e := hub.familyByChar[r.id]; e != nil {
			e.repChanged = true
		}
	}
}

// Port of FamilyEntry.java writeReputation.
func writeFamilyRep(ctx context.Context, db execer, rows []familyRep) error {
	for _, r := range rows {
		if _, err := db.ExecContext(ctx, "UPDATE family_character SET reputation = ?, todaysrep = ?, totalreputation = ?, reptosenior = ? WHERE cid = ?",
			r.reputation, r.today, r.total, r.repsToSenior, r.id); err != nil {
			return fmt.Errorf("family reputation of %d: %w", r.id, err)
		}
	}
	return nil
}

// loadFamilies reads all the families, once. Port of client/Family.java loadAllFamilies.
func (srv *Server) loadFamilies() {
	db := srv.sqlDB()
	if db == nil {
		return
	}
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if hub.familiesLoaded {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), workTimeout)
	defer cancel()
	if err := hub.loadFamilies(ctx, db); err != nil {
		srv.log.Error("could not load the families", "err", err)
		return
	}
	hub.familiesLoaded = true
}

func (h *socialHub) loadFamilies(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "SELECT f.cid, f.familyid, f.seniorid, f.reputation, f.todaysrep, f.totalreputation, "+
		"f.reptosenior, COALESCE(f.precepts, ''), c.world, c.name, c.level, c.job "+
		"FROM family_character f JOIN characters c ON c.id = f.cid ORDER BY f.cid")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var unmatched []*socialFamilyEntry
	var seniors []int32
	for rows.Next() {
		var cid, familyID, seniorID, rep, today, total, toSenior, level int32
		var world int
		var job int16
		var precepts, name string
		if err := rows.Scan(&cid, &familyID, &seniorID, &rep, &today, &total, &toSenior, &precepts, &world, &name, &level, &job); err != nil {
			return err
		}
		f := h.families[familyID]
		if f == nil {
			f = &socialFamily{id: familyID, world: world, entries: map[int32]*socialFamilyEntry{}}
			h.families[familyID] = f
		}
		e := newFamilyEntry(familyID, cid, name, level, job)
		h.addFamilyEntry(f, e)
		if seniorID <= 0 {
			f.setLeader(e)
			f.message = precepts
		}
		if senior := f.entries[seniorID]; senior != nil {
			h.setSenior(e, senior)
		} else if seniorID > 0 {
			unmatched, seniors = append(unmatched, e), append(seniors, seniorID)
		}
		e.reputation, e.todayRep, e.totalRep, e.repsToSenior = rep, today, total, toSenior
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i, e := range unmatched { // out of order
		if senior := h.families[e.familyID].entries[seniors[i]]; senior != nil {
			h.setSenior(e, senior)
		}
	}
	if err := h.loadEntitlements(ctx, db); err != nil {
		return err
	}
	for _, f := range h.families {
		h.doFullCount(f.entries[f.leaderID])
	}
	return nil
}

func (h *socialHub) loadEntitlements(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "SELECT charid, entitlementid FROM family_entitlement")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var charID int32
		var id int
		if err := rows.Scan(&charID, &id); err != nil {
			return err
		}
		if e := h.familyByChar[charID]; e != nil && id >= 0 && id < len(e.used) {
			e.used[id] = true
		}
	}
	return rows.Err()
}
