package gamemap

import (
	"fmt"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/data"
)

// MapPath maps a numeric map ID to its path inside the Map data provider
// (e.g. 0 -> "Map/Map0/000000000.img", 100000000 -> "Map/Map1/100000000.img").
// Ported from server/maps/MapFactory.java:getMapName.
func MapPath(mapID int) string {
	area := mapID / 100000000
	return fmt.Sprintf("Map/Map%d/%09d.img", area, mapID)
}

// MapStringPath maps a numeric map ID to its lookup path inside String/Map.img
// (e.g. 0 -> "maple/0", 100000000 -> "victoria/100000000").
// Ported from server/maps/MapFactory.java:getMapStringName.
func MapStringPath(mapID int) string {
	var section string
	switch {
	case mapID < 100000000:
		section = "maple"
	case mapID < 200000000: // MapId.ORBIS
		section = "victoria"
	case mapID < 300000000: // MapId.ELLIN_FOREST
		section = "ossyria"
	case mapID < 400000000:
		section = "elin"
	case mapID >= 540000000 && mapID < 560000000: // MapId.SINGAPORE
		section = "singapore"
	case mapID >= 600000000 && mapID < 620000000: // MapId.NEW_LEAF_CITY
		section = "MasteriaGL"
	case mapID >= 677000000 && mapID < 677100000:
		section = "Episode1GL"
	case mapID >= 670000000 && mapID < 682000000:
		if (mapID >= 674030000 && mapID < 674040000) || (mapID >= 680100000 && mapID < 680200000) {
			section = "etc"
		} else {
			section = "weddingGL"
		}
	case mapID >= 682000000 && mapID < 683000000:
		section = "HalloweenGL"
	case mapID >= 683000000 && mapID < 684000000:
		section = "event"
	case mapID >= 800000000 && mapID < 900000000: // MapId.MUSHROOM_SHRINE
		if mapID >= 889100000 && mapID < 889200000 {
			section = "etc"
		} else {
			section = "jp"
		}
	default:
		section = "etc"
	}
	return section + "/" + strconv.Itoa(mapID)
}

// Registry lazily loads and caches Maps from the Map and String data providers.
// Cached maps live in a TTL-free plain map guarded by a sync.RWMutex.
//
// All methods are safe for concurrent use.
//
// Ported from server/maps/MapFactory.java and server/maps/MapManager.java.
type Registry struct {
	mapProvider    *data.Provider
	stringProvider *data.Provider

	stringOnce sync.Once
	stringRoot *data.Node

	mu     sync.RWMutex
	loadMu sync.Mutex
	maps   map[int]*Map
}

// NewRegistry creates a Registry backed by the given Map and String providers.
// stringProvider may be nil, in which case map Name/StreetName fields stay empty.
func NewRegistry(mapProvider, stringProvider *data.Provider) *Registry {
	return &Registry{
		mapProvider:    mapProvider,
		stringProvider: stringProvider,
		maps:           make(map[int]*Map),
	}
}

// NewRegistryFromAssets opens Map and String providers under assetsRoot
// (e.g. "~/voyage-monorepo/voyage-assets") without eagerly parsing any files.
func NewRegistryFromAssets(assetsRoot string, opts ...data.Option) (*Registry, error) {
	mapProvider, err := data.NewProvider(filepath.Join(assetsRoot, "Map"), opts...)
	if err != nil {
		return nil, fmt.Errorf("gamemap: open Map provider: %w", err)
	}
	stringProvider, err := data.NewProvider(filepath.Join(assetsRoot, "String"), opts...)
	if err != nil {
		return nil, fmt.Errorf("gamemap: open String provider: %w", err)
	}
	return NewRegistry(mapProvider, stringProvider), nil
}

func (r *Registry) mapStringNode(mapID int) *data.Node {
	if r.stringProvider == nil {
		return nil
	}
	r.stringOnce.Do(func() {
		if root, err := r.stringProvider.GetData("Map.img"); err == nil {
			r.stringRoot = root
		}
	})
	if r.stringRoot == nil {
		return nil
	}
	return r.stringRoot.ChildByPath(MapStringPath(mapID))
}

// Get returns the cached Map for mapID, loading and caching it on first access.
// Ported from server/maps/MapManager.java:getMap.
func (r *Registry) Get(mapID int) (*Map, error) {
	r.mu.RLock()
	m, ok := r.maps[mapID]
	r.mu.RUnlock()
	if ok {
		return m, nil
	}

	r.loadMu.Lock()
	defer r.loadMu.Unlock()

	// Double-check after acquiring loadMu in case another goroutine loaded it.
	r.mu.RLock()
	m, ok = r.maps[mapID]
	r.mu.RUnlock()
	if ok {
		return m, nil
	}

	m, err := r.loadMap(mapID)
	if err != nil {
		return nil, err
	}

	r.mu.Lock()
	r.maps[mapID] = m
	r.mu.Unlock()
	return m, nil
}

// Reset evicts mapID from the cache and reloads it from the data provider.
// Ported from server/maps/MapManager.java:resetMap.
func (r *Registry) Reset(mapID int) (*Map, error) {
	r.loadMu.Lock()
	defer r.loadMu.Unlock()

	r.mu.Lock()
	delete(r.maps, mapID)
	r.mu.Unlock()

	m, err := r.loadMap(mapID)
	if err != nil {
		return nil, err
	}

	r.mu.Lock()
	r.maps[mapID] = m
	r.mu.Unlock()
	return m, nil
}

// Exists reports whether the game data has this map now.
// Ported from server/maps/MapFactory.java:mapExists.
func (r *Registry) Exists(mapID int) bool {
	return r.mapProvider != nil && r.mapProvider.Has(MapPath(mapID))
}

// IsLoaded reports whether mapID is currently in the cache.
// Ported from server/maps/MapManager.java:isMapLoaded.
func (r *Registry) IsLoaded(mapID int) bool {
	r.mu.RLock()
	_, ok := r.maps[mapID]
	r.mu.RUnlock()
	return ok
}

// LoadedCount returns the number of maps currently cached.
func (r *Registry) LoadedCount() int {
	r.mu.RLock()
	n := len(r.maps)
	r.mu.RUnlock()
	return n
}

func (r *Registry) loadMap(mapID int) (*Map, error) {
	if r.mapProvider == nil {
		return nil, fmt.Errorf("gamemap: nil map provider")
	}
	mapPath := MapPath(mapID)
	mapNode, err := r.mapProvider.GetData(mapPath)
	if err != nil {
		return nil, fmt.Errorf("gamemap: load map %d (%s): %w", mapID, mapPath, err)
	}
	infoNode := mapNode.Child("info")
	bodyNode := mapNode
	linkID := 0
	if linkStr := data.GetStringPathDefault("link", infoNode, ""); linkStr != "" {
		parsed, err := strconv.Atoi(linkStr)
		if err != nil {
			return nil, fmt.Errorf("gamemap: map %d invalid link %q: %w", mapID, linkStr, err)
		}
		linkID = parsed
		linkedNode, err := r.mapProvider.GetData(MapPath(linkID))
		if err != nil {
			return nil, fmt.Errorf("gamemap: load linked map %d for %d: %w", linkID, mapID, err)
		}
		bodyNode = linkedNode
	}

	strNode := r.mapStringNode(mapID)
	return buildMap(mapID, linkID, infoNode, bodyNode, strNode), nil
}
