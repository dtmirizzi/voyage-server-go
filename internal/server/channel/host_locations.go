package channel

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The places that a player remembers, to go back to them.

var (
	_ script.Traveler = (*npcTalk)(nil)
	_ script.Traveler = remoteTalk{}
)

// The places that can be remembered, in the order of server/maps/SavedLocationType.java.
var savedLocationTypes = []string{
	"FREE_MARKET", "WORLDTOUR", "FLORINA", "INTRO", "SUNDAY_MARKET", "MIRROR", "EVENT", "BOSSPQ",
	"HAPPYVILLE", "MONSTER_CARNIVAL", "DEVELOPER",
}

// savedLocation is a remembered place. Port of server/maps/SavedLocation.java.
type savedLocation struct{ mapID, portal int32 }

// locationType fails as SavedLocationType.valueOf does for a name that there is not.
func locationType(kind string) string {
	if !slices.Contains(savedLocationTypes, kind) {
		panic("IllegalArgumentException: no saved location " + kind)
	}
	return kind
}

// here is the place the player is at: the map and the closest portal of it.
// Port of server/maps/MapleMap.java findClosestPortal.
func (p *Player) here() savedLocation {
	at := savedLocation{mapID: p.Map.ID()}
	m := mapData(p.Map)
	if m == nil {
		return at
	}
	shortest := math.Inf(1)
	for _, portal := range m.Portals {
		dx, dy := float64(portal.Pos.X-int(p.Position.X)), float64(portal.Pos.Y-int(p.Position.Y))
		if d := dx*dx + dy*dy; d < shortest {
			shortest, at.portal = d, int32(portal.ID)
		}
	}
	return at
}

func (p *Player) remember(kind string, at savedLocation) {
	if p.savedLocations == nil {
		p.savedLocations = map[string]savedLocation{}
	}
	p.savedLocations[kind] = at
	p.unsaved = true
}

// rememberOnWarp fills every place that is empty with this one.
// Port of client/Character.java saveLocationOnWarp.
func (p *Player) rememberOnWarp() {
	at := p.here()
	for _, kind := range savedLocationTypes {
		if _, ok := p.savedLocations[kind]; !ok {
			p.remember(kind, at)
		}
	}
}

// peek is client/Character.java peekSavedLocation: the map, or -1.
func (p *Player) peek(kind string) int32 {
	if at, ok := p.savedLocations[locationType(kind)]; ok {
		return at.mapID
	}
	return -1
}

// takeLocation is client/Character.java getSavedLocation: it forgets what it returns.
func (p *Player) takeLocation(kind string) int32 {
	mapID := p.peek(kind)
	if mapID != -1 {
		delete(p.savedLocations, kind)
		p.unsaved = true
	}
	return mapID
}

// SaveLocation is the port of client/Character.java saveLocation.
func (t *npcTalk) SaveLocation(kind string) {
	t.changing()
	t.p.remember(locationType(kind), t.p.here())
}

// SavedLocation is the port of client/Character.java getSavedLocation, which also
// forgets it.
func (t *npcTalk) SavedLocation(kind string) int32 {
	t.changing()
	return t.p.takeLocation(kind)
}

// PeekSavedLocation is the port of client/Character.java peekSavedLocation.
func (t *npcTalk) PeekSavedLocation(kind string) int32 { return t.p.peek(kind) }

func (r remoteTalk) PeekSavedLocation(kind string) (mapID int32) {
	r.ask(func(t *npcTalk) { mapID = t.PeekSavedLocation(kind) })
	return mapID
}

// saveLocations is the saved locations part of client/Character.java saveCharToDB.
func (c *progress) saveLocations(ctx context.Context, tx execer, id int32) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM savedlocations WHERE characterid = ?", id); err != nil {
		return fmt.Errorf("saved locations: %w", err)
	}
	for _, kind := range slices.Sorted(maps.Keys(c.locations)) {
		at := c.locations[kind]
		if _, err := tx.ExecContext(ctx, "INSERT INTO savedlocations (characterid, `locationtype`, `map`, `portal`) VALUES (?, ?, ?, ?)",
			id, kind, at.mapID, at.portal); err != nil {
			return fmt.Errorf("saved location %s: %w", kind, err)
		}
	}
	return nil
}

// loadLocations is the saved locations part of client/Character.java loadCharFromDB.
func (d *DB) loadLocations(ctx context.Context, p *Player) error {
	return d.each(ctx, func(row character.Row) error {
		var kind string
		var at savedLocation
		if err := row.Scan(&kind, &at.mapID, &at.portal); err != nil {
			return err
		}
		if !slices.Contains(savedLocationTypes, kind) {
			return fmt.Errorf("no saved location %q", kind)
		}
		if p.savedLocations == nil {
			p.savedLocations = map[string]savedLocation{}
		}
		p.savedLocations[kind] = at
		return nil
	}, "SELECT `locationtype`, `map`, `portal` FROM savedlocations WHERE characterid = ?", p.Char.ID)
}
