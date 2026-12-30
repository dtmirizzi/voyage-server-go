package channel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

const (
	// saveTimeout bounds one save. It must leave time within workTimeout to log the
	// account out afterwards.
	saveTimeout = 10 * time.Second

	// defaultAutosave is the time between autosaves. Port of the schedule of
	// CharacterAutosaverTask in net/server/world/World.java.
	defaultAutosave = time.Hour
)

// AutosaveFromEnv returns the time between autosaves: VOYAGE_AUTOSAVE_INTERVAL, such as
// "50ms" or "10m", or an hour. 0 turns them off.
func AutosaveFromEnv() (time.Duration, error) {
	v := os.Getenv("VOYAGE_AUTOSAVE_INTERVAL")
	if v == "" {
		return defaultAutosave, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("channel: bad VOYAGE_AUTOSAVE_INTERVAL %q", v)
	}
	return d, nil
}

// characterUpdate is a statement that saves a character. It holds copies, so the
// owner may go on changing the character while it runs.
type characterUpdate struct {
	id    int32
	query string
	args  []any

	progress *progress // nil if only the row is saved
	family   []familyRep
}

// saveLast stores the row of a player that is leaving. Its owner calls it, after which
// nothing is saved. An autosave that is being written is waited for: it is older.
//
// The items, skills, quests, areas and settings are saved with the row if any changed, see
// SaveProgress.
//
// Port of client/Character.java saveCharToDB, the characters part.
func (srv *Server) saveLast(ctx context.Context, p *Player) error {
	u, err := newCharacterUpdate(p)
	if err != nil {
		return err
	}
	if p.member != nil { // without one, nobody else could save it
		p.member.saving.Lock()
		defer p.member.saving.Unlock()
	}
	return srv.write(ctx, u)
}

// saveNow stores the row of a player in the world, as its owner says it is. It does nothing
// if the player leaves, as that saves it: a save after that one could undo what a new login
// changed. Java has the lock of saveCharToDB and its loggedIn check for that.
func (srv *Server) saveNow(ctx context.Context, m *member) error {
	m.saving.Lock()
	defer m.saving.Unlock()
	type result struct {
		update characterUpdate
		err    error
	}
	asking, cancel := context.WithTimeout(ctx, workTimeout) // the owner may be at the database
	defer cancel()
	r, err := ask(asking, m.session, func(p *Player) result {
		u, err := newCharacterUpdate(p)
		return result{u, err}
	})
	if errors.Is(err, errLeaving) {
		return nil
	}
	if err = errors.Join(err, r.err); err != nil {
		return err
	}
	return srv.write(ctx, r.update)
}

func (srv *Server) write(ctx context.Context, u characterUpdate) error {
	ctx, cancel := context.WithTimeout(ctx, saveTimeout)
	defer cancel()
	u.family = srv.familySave(u.id)
	var err error
	if u.progress != nil {
		err = srv.store.SaveProgress(ctx, u)
	} else {
		err = srv.store.SaveCharacter(ctx, u)
	}
	if err != nil {
		srv.familySaveUndone(u.family)
	}
	return err
}

// newCharacterUpdate makes the statement for a player as it is now, with every column Java
// updates. The owner calls it. It refuses a player that was not loaded and put on a map: its
// row would be lost.
func newCharacterUpdate(p *Player) (characterUpdate, error) {
	if p.Char == nil || p.Char.ID <= 0 || p.Map == nil || p.session == nil {
		return characterUpdate{}, errors.New("channel: refusing to save a player that is not fully loaded")
	}
	c := *p.Char // only MapID and SpawnPoint of the copy change
	c.MapID, c.SpawnPoint = p.Map.SavePoint(p.Position, c.HP < 1)
	query, args := character.UpdateCharacterSQL(&c)
	u := characterUpdate{id: c.ID, query: query, args: args}
	if p.unsaved || len(p.diseases) > 0 { // the time left of a disease changes
		u.progress = copyProgress(p)
	}
	return u, nil
}

// SaveCharacter runs a save. It fails if there is no such character.
func (d *DB) SaveCharacter(ctx context.Context, u characterUpdate) error {
	if len(u.family) == 0 {
		return saveRow(ctx, d.sql, u)
	}
	return inTx(ctx, d.sql, func(tx *sql.Tx) error {
		if err := saveRow(ctx, tx, u); err != nil {
			return err
		}
		return writeFamilyRep(ctx, tx, u.family)
	})
}

// execer is a database or a transaction.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func saveRow(ctx context.Context, db execer, u characterUpdate) error {
	res, err := db.ExecContext(ctx, u.query, u.args...)
	if err != nil {
		return fmt.Errorf("channel: save character %d: %w", u.id, err)
	}
	n, err := res.RowsAffected() // counts unchanged rows as well, see OpenDB
	if err != nil {
		return fmt.Errorf("channel: save character %d: %w", u.id, err)
	}
	if n < 1 {
		return fmt.Errorf("channel: save character %d: not in the database", u.id)
	}
	return nil
}

// autosave saves the players of a channel at every interval until ctx is done.
// Port of net/server/task/CharacterAutosaverTask.java, which does it per world.
func (srv *Server) autosave(ctx context.Context, ch *world.Channel) {
	if srv.cfg.Autosave <= 0 {
		return
	}
	ticker := time.NewTicker(srv.cfg.Autosave)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		srv.mu.Lock()
		var players []*member
		for _, p := range srv.players {
			if p.world == ch.WorldID() && p.channel == ch.ID() {
				players = append(players, p)
			}
		}
		srv.mu.Unlock()
		for _, p := range players {
			if ctx.Err() != nil {
				return // everyone is leaving, which saves them
			}
			// a save that has begun is finished
			if err := srv.saveNow(context.WithoutCancel(ctx), p); err != nil {
				srv.log.Error("autosave failed", "character", p.id, "err", err)
			}
		}
	}
}

// The maps whose characters come back at the first spawn point.
// Port of constants/id/MapId.java CRIMSONWOOD_VALLEY_1 and 2.
const (
	crimsonwoodValley1 = 610020000
	crimsonwoodValley2 = 610020001
)

// Port of the map and spawnpoint columns of client/Character.java saveCharToDB. The spawn
// point is one of this map even if the character comes back on another, as in Java.
func (g gameMap) SavePoint(at packet.Point, dead bool) (mapID, spawnPoint int32) {
	mapID = int32(g.m.ID)
	if g.m.ForcedReturnMap != gamemap.MapIDNone {
		mapID = int32(g.m.ForcedReturnMap)
	} else if dead {
		mapID = int32(g.m.ReturnMap)
	}
	if g.m.ID == crimsonwoodValley1 || g.m.ID == crimsonwoodValley2 {
		return mapID, 0
	}
	return mapID, closestSpawnPoint(g.m.Portals, data.Point{X: int(at.X), Y: int(at.Y)})
}

// closestSpawnPoint returns the id of the closest portal to come back at, or 0. Of equally
// close ones it is the lowest id. Port of server/maps/MapleMap.java
// findClosestPlayerSpawnpoint.
func closestSpawnPoint(portals []*gamemap.Portal, at data.Point) int32 {
	closest, shortest := 0, math.Inf(1)
	for _, p := range portals {
		if p.Type != gamemap.PortalTypeSpawn && p.Type != gamemap.PortalTypeTeleport || p.TargetMap != gamemap.MapIDNone {
			continue
		}
		dx, dy := float64(p.Pos.X-at.X), float64(p.Pos.Y-at.Y)
		if d := dx*dx + dy*dy; d < shortest || d == shortest && p.ID < closest {
			closest, shortest = p.ID, d
		}
	}
	return int32(closest)
}
