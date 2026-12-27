package channel

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/data"
	"github.com/dtmirizzi/voyage-go/gamemap"
	"github.com/dtmirizzi/voyage-go/net/packet"
	"github.com/dtmirizzi/voyage-go/world"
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

// saveState puts the saves of a player in order. Its lock is taken before Server.mu.
type saveState struct {
	mu   sync.Mutex
	left bool // the last save was made: a later one could undo what a new login changed
}

// characterUpdate is a statement that saves a character. It holds copies, so the
// character may change while it runs.
type characterUpdate struct {
	id    int32
	query string
	args  []any
}

// saveCharacter stores a player's row in the characters table, with every column Java
// updates. last is for a player that left: nothing is saved after that.
//
// The items, skills, quests, keys and so on that Java saves with it are not: nothing on a
// channel changes them yet, but for the Blessing of the Fairy, which every login sets.
//
// Port of client/Character.java saveCharToDB, the characters part.
func (srv *Server) saveCharacter(ctx context.Context, p *Player, last bool) error {
	p.save.mu.Lock()
	defer p.save.mu.Unlock()
	if p.save.left {
		return nil
	}
	p.save.left = last
	u, err := srv.characterUpdate(p)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, saveTimeout)
	defer cancel()
	return srv.store.SaveCharacter(ctx, u)
}

// characterUpdate makes the statement for a player as it is now. It refuses one that was
// not loaded and put on a map: its row would be lost.
func (srv *Server) characterUpdate(p *Player) (characterUpdate, error) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if p.Char == nil || p.Char.ID <= 0 || p.Map == nil || p.session == nil {
		return characterUpdate{}, errors.New("channel: refusing to save a player that is not fully loaded")
	}
	c := *p.Char // only MapID and SpawnPoint of the copy change
	c.MapID, c.SpawnPoint = p.Map.SavePoint(p.Position, c.HP < 1)
	query, args := character.UpdateCharacterSQL(&c)
	return characterUpdate{c.ID, query, args}, nil
}

// SaveCharacter runs a save. It fails if there is no such character.
func (d *DB) SaveCharacter(ctx context.Context, u characterUpdate) error {
	res, err := d.sql.ExecContext(ctx, u.query, u.args...)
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
		var players []*Player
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
			if err := srv.saveCharacter(context.WithoutCancel(ctx), p, false); err != nil {
				srv.log.Error("autosave failed", "character", p.Char.ID, "err", err)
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
