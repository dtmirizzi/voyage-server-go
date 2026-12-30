package channel

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// henesys is where a character goes whose map does not exist.
// Port of constants/id/MapId.java HENESYS.
const henesys = 100000000

// Maps finds the maps of a channel. Port of server/maps/MapManager.java getMap.
type Maps interface {
	// Map returns a map, or nil if there is none with that id.
	Map(id int32) (MapHandle, error)
}

// MapHandle is what entering the world needs of a map. Who is on it is not the map's
// business: Server keeps that.
type MapHandle interface {
	ID() int32
	// Portal returns where a portal is, and whether it exists.
	Portal(id int32) (packet.Point, bool)
	// GroundBelow returns the point just above the foothold under p.
	GroundBelow(p packet.Point) packet.Point
	// SavePoint returns the map and the spawn point where a character that leaves the
	// game at a point comes back.
	SavePoint(at packet.Point, dead bool) (mapID, spawnPoint int32)
}

// GameMaps is the Maps of the game data. The maps are shared by all channels, as nothing
// on them changes yet.
type GameMaps struct{ Registry *gamemap.Registry }

// Map loads a map, or returns it from the registry.
func (g GameMaps) Map(id int32) (MapHandle, error) {
	m, err := g.Registry.Get(int(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("channel: map %d: %w", id, err)
	}
	return gameMap{m}, nil
}

type gameMap struct{ m *gamemap.Map }

func (g gameMap) ID() int32 { return int32(g.m.ID) }

func (g gameMap) Portal(id int32) (packet.Point, bool) {
	p := g.m.PortalByID(int(id))
	if p == nil {
		return packet.Point{}, false
	}
	return packet.Point{X: int32(p.Pos.X), Y: int32(p.Pos.Y)}, true
}

// Port of server/maps/MapleMap.java getGroundBelow. Java fails where there is no ground;
// here the point stays as it is.
func (g gameMap) GroundBelow(p packet.Point) packet.Point {
	below, ok := g.m.CalcPointBelow(data.Point{X: int(p.X), Y: int(p.Y) - 14})
	if !ok {
		return p
	}
	return packet.Point{X: int32(below.X), Y: int32(below.Y) - 1}
}

// Groups is what entering the world needs of families, guilds and parties, which are
// still to come. A method returns nil when the player is in none.
type Groups interface {
	// FamilyInfo returns the FAMILY_INFO_RESULT of a player's family.
	FamilyInfo(p *Player) *packet.Writer
	// GuildInfo returns the packets about a player's guild and its alliance.
	GuildInfo(p *Player) []*packet.Writer
	// PartyOnline tells a player's party that it came online, or left.
	PartyOnline(p *Player, online bool)
}

type noGroups struct{}

func (noGroups) FamilyInfo(*Player) *packet.Writer  { return nil }
func (noGroups) GuildInfo(*Player) []*packet.Writer { return nil }
func (noGroups) PartyOnline(*Player, bool)          {}

// GameData is what entering the world needs of the game's data files.
// It must be safe for concurrent use.
type GameData interface {
	Equip(itemID int32) EquipInfo
	Quest(id int16) QuestInfo
	SkillExists(id int32) bool
	// SkillEffect returns what a level of a skill does, and whether there is such a level.
	SkillEffect(id, level int32) (SkillEffect, bool)
	// SkillLevels returns how many levels a skill has.
	SkillLevels(id int32) int32
	Mob(id int32) (MobInfo, bool)
}

// EquipInfo is the info node of a piece of equipment, all zero if it is unknown.
type EquipInfo struct {
	Cash                                              bool
	ReqLevel, ReqStr, ReqDex, ReqInt, ReqLuk, ReqFame int32
}

// SkillEffect is what attacks need of a skill's level.
// Port of those fields of server/StatEffect.java.
type SkillEffect struct {
	HPCon, MPCon               int32
	ItemCon, ItemConNo         int32
	MoneyCon                   int32
	MobCount                   int32
	BulletCount, BulletConsume int32
	Damage                     int32 // percent
	FixDamage                  int32 // -1 for none
	Cooldown                   int32 // seconds
	Mastery, X, Y              int32
	HP                         int32 // it heals
	WAtk, MAtk                 int32 // of what it summons
}

// QuestInfo is what the client's quest list depends on.
type QuestInfo struct {
	InfoNumber int16 // the quest that holds its progress while it is started, 0 for none
	TimeLimit  int32 // seconds, 0 for none
}

// onceMap computes a value per key once.
type onceMap[K comparable, V any] struct {
	mu sync.Mutex
	m  map[K]V
}

// reset forgets the values, so that they are computed again.
func (o *onceMap[K, V]) reset() {
	o.mu.Lock()
	defer o.mu.Unlock()
	clear(o.m)
}

// forget forgets one value.
func (o *onceMap[K, V]) forget(k K) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.m, k)
}

func (o *onceMap[K, V]) get(k K, compute func() (V, error)) (V, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if v, ok := o.m[k]; ok {
		return v, nil
	}
	v, err := compute()
	if err != nil {
		return v, err
	}
	if o.m == nil {
		o.m = make(map[K]V)
	}
	o.m[k] = v
	return v, nil
}
