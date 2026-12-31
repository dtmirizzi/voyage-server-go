package gamemap

import (
	"math"
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/data"
)

// FieldLimit is a bitmask of map restrictions from map info/fieldLimit.
// Ported from server/maps/FieldLimit.java.
type FieldLimit uint32

const (
	FieldLimitJump           FieldLimit = 0x01
	FieldLimitMovementSkills FieldLimit = 0x02
	FieldLimitSummon         FieldLimit = 0x04
	FieldLimitDoor           FieldLimit = 0x08
	FieldLimitCannotMigrate  FieldLimit = 0x10
	FieldLimitCannotVIPRock  FieldLimit = 0x40
	FieldLimitCannotMinigame FieldLimit = 0x80
	FieldLimitCannotMounts   FieldLimit = 0x200
	FieldLimitCannotPotion   FieldLimit = 0x1000
	FieldLimitCannotJumpDown FieldLimit = 0x20000
	FieldLimitNoExpDecrease  FieldLimit = 0x80000
	FieldLimitDropLimit      FieldLimit = 0x400000
)

// Check reports whether every bit in flag is set in fl.
// Ported from server/maps/FieldLimit.java:check.
func (fl FieldLimit) Check(flag FieldLimit) bool {
	return (fl & flag) == flag
}

// Rect is an axis-aligned integer rectangle matching java.awt.Rectangle.
type Rect struct {
	X      int
	Y      int
	Width  int
	Height int
}

// Contains reports whether p lies inside r using half-open [X, X+Width) x [Y, Y+Height)
// semantics matching java.awt.Rectangle.contains(Point).
func (r Rect) Contains(p data.Point) bool {
	return p.X >= r.X && p.X < r.X+r.Width && p.Y >= r.Y && p.Y < r.Y+r.Height
}

// MiniMapInfo holds the optional "miniMap" section of a map .img JSON.
type MiniMapInfo struct {
	Width   int
	Height  int
	CenterX int
	CenterY int
	Mag     int
}

// Carnival is what a field of the Monster Carnival has to buy, and how much of it.
// Ported from the monsterCarnival part of server/maps/MapFactory.java:loadMapFromWz.
type Carnival struct {
	DeathCP     int // what a team member loses in dying
	TimeDefault int // how long a match lasts, in seconds
	TimeExpand  int // and how much longer after a draw
	MaxReactors int // the guardians a team may have
	Guardians   []GuardianSpot
	Spawns      []CarnivalSpawn // where called monsters come up
	Mobs        []CarnivalMob
	Skills      []int // the debuffs, by their number in Skill/MCSkill.img
	MaxMobs     int   // per team
	Shared      bool  // the teams are not on sides of their own (isBlueCPQMap)
}

// CarnivalSpawn is where a called monster comes up. Team is -1 for either.
// Port of server/partyquest/CarnivalSpawnPoint.java.
type CarnivalSpawn struct {
	Pos            data.Point
	Foothold, Team int
}

// Healer is what hangs over the guild quest's boss. Port of the "healer" of a map in
// server/maps/MapFactory.java.
type Healer struct{ Top, Bottom, Fall, Rise, HealMin, HealMax int }

// GuardianSpot is where a guardian can stand. Team is -1 for either.
// Port of server/partyquest/GuardianSpawnPoint.java.
type GuardianSpot struct {
	Pos  data.Point
	Team int
}

// CarnivalMob is a monster that a team can summon.
type CarnivalMob struct{ ID, Cost int }

// TimeMob holds optional time-of-day mob metadata from info/timeMob.
type TimeMob struct {
	ID      int
	Message string
}

// Map holds the static geometry, portals, life spawns, and metadata loaded
// from a Map/MapX/XXXXXXXXX.img.json asset plus String/Map.img.json names.
//
// Once constructed by Registry, Map is immutable and safe for concurrent reads.
//
// Ported from server/maps/MapleMap.java and server/maps/MapFactory.java.
type Map struct {
	ID               int
	Name             string
	StreetName       string
	MapDesc          string
	Link             int
	ReturnMap        int
	ForcedReturnMap  int
	BGM              string
	MapMark          string
	MobRate          float32
	Town             bool
	Swim             bool
	Fly              bool
	Cloud            bool
	HideMinimap      bool
	NoMapCmd         bool
	FieldLimit       FieldLimit
	FieldType        int
	Everlast         bool
	DecHP            int
	ProtectItem      int
	TimeLimit        int
	Recovery         float32
	MobInterval      int16
	MobCapacity      int
	OnFirstUserEnter string
	OnUserEnter      string
	TimeMob          *TimeMob
	Carnival         *Carnival // nil but for the fields of the Monster Carnival
	Healer           *Healer   // nil but where the guild quest's boss has one over him

	VRTop    int
	VRBottom int
	VRLeft   int
	VRRight  int
	Bounds   Rect
	MiniMap  *MiniMapInfo

	Footholds *FootholdTree
	Portals   []*Portal
	Life      []LifeSpawn
	MobSpawns []LifeSpawn
	NPCSpawns []LifeSpawn
	Reactors  []ReactorSpawn
	Areas     []Rect
	Seats     int
	HasClock  bool
	BackTypes map[int]int // of the background layers, by number
	HasBoat   bool

	DropMinX int
	DropMaxX int

	portalsByID   map[int]*Portal
	portalsByName map[string]*Portal
	spawnPoints   []*Portal
}

// HasFieldLimit reports whether flag is active in this map's FieldLimit bitmask.
func (m *Map) HasFieldLimit(flag FieldLimit) bool {
	return m.FieldLimit.Check(flag)
}

// PortalByID returns the portal with the given numeric ID, or nil.
// Ported from server/maps/MapleMap.java:getPortal(int).
func (m *Map) PortalByID(id int) *Portal {
	if m == nil {
		return nil
	}
	return m.portalsByID[id]
}

// PortalByName returns the portal with the given name ("pn"), or nil.
// Ported from server/maps/MapleMap.java:getPortal(String).
func (m *Map) PortalByName(name string) *Portal {
	if m == nil {
		return nil
	}
	return m.portalsByName[name]
}

// SpawnPoints returns a copy of all spawn-point portals on this map.
func (m *Map) SpawnPoints() []*Portal {
	if m == nil || len(m.spawnPoints) == 0 {
		return nil
	}
	out := make([]*Portal, len(m.spawnPoints))
	copy(out, m.spawnPoints)
	return out
}

// FindFootholdBelow returns the highest non-wall foothold at or below p, or nil.
// Ported from server/maps/FootholdTree.java:findBelow.
func (m *Map) FindFootholdBelow(p data.Point) *Foothold {
	if m == nil || m.Footholds == nil {
		return nil
	}
	return m.Footholds.FindBelow(p)
}

// CalcPointBelow projects p straight down onto the foothold beneath it.
// Ported from server/maps/MapleMap.java:calcPointBelow.
func (m *Map) CalcPointBelow(p data.Point) (data.Point, bool) {
	if m == nil || m.Footholds == nil {
		return data.Point{}, false
	}
	return m.Footholds.CalcPointBelow(p)
}

// bsearchDropPos bisects horizontally between initial.X and fallback.X to find
// a foothold beneath y = initial.Y - 85.
// Ported from server/maps/MapleMap.java:bsearchDropPos.
func (m *Map) bsearchDropPos(initial, fallback data.Point) data.Point {
	awayX := fallback.X
	homeX := initial.X
	y := initial.Y - 85

	var dropPos data.Point
	found := false
	for {
		distX := awayX - homeX
		searchX := homeX + distX/2
		if res, ok := m.CalcPointBelow(data.Point{X: searchX, Y: y}); ok {
			awayX = searchX
			dropPos = res
			found = true
		} else {
			homeX = searchX
		}
		if int(math.Abs(float64(homeX-awayX))) <= 5 {
			break
		}
	}
	if found {
		return dropPos
	}
	return fallback
}

// computeDropBounds initializes DropMinX and DropMaxX identically to
// server/maps/MapleMap.java:generateMapDropRangeCache.
func (m *Map) computeDropBounds() {
	lp := data.Point{X: m.Bounds.X, Y: m.Bounds.Y}
	rp := data.Point{X: m.Bounds.X + m.Bounds.Width, Y: m.Bounds.Y}
	fallback := data.Point{X: m.Bounds.X + m.Bounds.Width/2, Y: m.Bounds.Y}

	lp = m.bsearchDropPos(lp, fallback)
	rp = m.bsearchDropPos(rp, fallback)

	m.DropMinX = lp.X + 14
	m.DropMaxX = rp.X - 14
}

// CalcDropPos computes the landing position of a dropped item starting at
// initial, falling back to fallback if outside map bounds.
// Ported from server/maps/MapleMap.java:calcDropPos.
func (m *Map) CalcDropPos(initial, fallback data.Point) data.Point {
	pos := initial
	if pos.X < m.DropMinX {
		pos.X = m.DropMinX
	} else if pos.X > m.DropMaxX {
		pos.X = m.DropMaxX
	}

	ret, ok := m.CalcPointBelow(data.Point{X: pos.X, Y: pos.Y - 85})
	if !ok {
		ret = m.bsearchDropPos(pos, fallback)
	}
	if !m.Bounds.Contains(ret) {
		return fallback
	}
	return ret
}

// buildMap constructs a Map from its parsed infoNode (original map's "info")
// and bodyNode (the map's root, or the linked map's root when info/link is set).
// Ported from server/maps/MapFactory.java:loadMapFromWz.
func buildMap(mapID, linkID int, infoNode, bodyNode, stringNode *data.Node) *Map {
	idStr := strconv.Itoa(mapID)

	onFirst := data.GetStringPathDefault("onFirstUserEnter", infoNode, idStr)
	if onFirst == "" {
		onFirst = idStr
	}
	onEnter := data.GetStringPathDefault("onUserEnter", infoNode, idStr)
	if onEnter == "" {
		onEnter = idStr
	}

	m := &Map{
		ID:               mapID,
		Link:             linkID,
		ReturnMap:        data.GetIntPath("returnMap", infoNode),
		ForcedReturnMap:  data.GetIntPathDefault("forcedReturn", infoNode, MapIDNone),
		BGM:              data.GetStringPathDefault("bgm", infoNode, ""),
		MapMark:          data.GetStringPathDefault("mapMark", infoNode, ""),
		MobRate:          data.GetFloatPathDefault("mobRate", infoNode, 0),
		Town:             data.GetIntConvertPath("town", infoNode, 0) != 0,
		Swim:             data.GetIntConvertPath("swim", infoNode, 0) != 0,
		Fly:              data.GetIntConvertPath("fly", infoNode, 0) != 0,
		Cloud:            data.GetIntConvertPath("cloud", infoNode, 0) != 0,
		HideMinimap:      data.GetIntConvertPath("hideMinimap", infoNode, 0) != 0,
		NoMapCmd:         data.GetIntConvertPath("noMapCmd", infoNode, 0) != 0,
		FieldLimit:       FieldLimit(data.GetIntPathDefault("fieldLimit", infoNode, 0)),
		FieldType:        data.GetIntConvertPath("fieldType", infoNode, 0),
		Everlast:         data.GetIntConvertPath("everlast", infoNode, 0) != 0,
		DecHP:            data.GetIntConvertPath("decHP", infoNode, 0),
		ProtectItem:      data.GetIntConvertPath("protectItem", infoNode, 0),
		TimeLimit:        data.GetIntConvertPath("timeLimit", infoNode, -1),
		Recovery:         data.GetFloatPathDefault("recovery", infoNode, 1.0),
		MobInterval:      int16(data.GetIntPathDefault("createMobInterval", infoNode, 5000)),
		MobCapacity:      data.GetIntConvertPath("fixedMobCapacity", infoNode, 500),
		OnFirstUserEnter: onFirst,
		OnUserEnter:      onEnter,
		VRTop:            data.GetIntPath("VRTop", infoNode),
		VRBottom:         data.GetIntPath("VRBottom", infoNode),
		VRLeft:           data.GetIntPath("VRLeft", infoNode),
		VRRight:          data.GetIntPath("VRRight", infoNode),
		HasClock:         bodyNode.Child("clock") != nil,
		BackTypes:        backTypes(bodyNode),
		HasBoat:          bodyNode.Child("shipObj") != nil,
		portalsByID:      make(map[int]*Portal),
		portalsByName:    make(map[string]*Portal),
	}

	if stringNode != nil {
		m.Name = data.GetStringPathDefault("mapName", stringNode, "")
		m.StreetName = data.GetStringPathDefault("streetName", stringNode, "")
		m.MapDesc = data.GetStringPathDefault("mapDesc", stringNode, "")
	}

	if tm := infoNode.Child("timeMob"); tm != nil {
		m.TimeMob = &TimeMob{
			ID:      data.GetIntPath("id", tm),
			Message: data.GetStringPath("message", tm),
		}
	}

	if h := bodyNode.Child("healer"); h != nil {
		m.Healer = &Healer{
			Top: data.GetIntPath("yMin", h), Bottom: data.GetIntPath("yMax", h),
			Fall: data.GetIntPath("fall", h), Rise: data.GetIntPath("rise", h),
			HealMin: data.GetIntPath("healMin", h), HealMax: data.GetIntPath("healMax", h),
		}
	}

	if mc := bodyNode.Child("monsterCarnival"); mc != nil {
		m.Carnival = &Carnival{
			MaxMobs: data.GetIntConvertPath("mobGenMax", mc, 20),
			Shared:  isBlueCarnival(mapID),

			DeathCP:     data.GetIntConvertPath("deathCP", mc, 0),
			TimeDefault: data.GetIntConvertPath("timeDefault", mc, 0),
			TimeExpand:  data.GetIntConvertPath("timeExpand", mc, 0),
			MaxReactors: data.GetIntConvertPath("guardianGenMax", mc, 16),
		}
		if spots := mc.Child("mobGenPos"); spots != nil {
			for _, n := range spots.Children() {
				m.Carnival.Spawns = append(m.Carnival.Spawns, CarnivalSpawn{
					Pos:      data.Point{X: data.GetIntConvertPath("x", n, 0), Y: data.GetIntConvertPath("y", n, 0)},
					Foothold: data.GetIntConvertPath("fh", n, 0), Team: data.GetIntConvertPath("team", n, -1),
				})
			}
		}
		if spots := mc.Child("guardianGenPos"); spots != nil {
			for _, n := range spots.Children() {
				m.Carnival.Guardians = append(m.Carnival.Guardians, GuardianSpot{
					Pos:  data.Point{X: data.GetIntConvertPath("x", n, 0), Y: data.GetIntConvertPath("y", n, 0)},
					Team: data.GetIntConvertPath("team", n, -1),
				})
			}
		}
		if skills := mc.Child("skill"); skills != nil {
			for _, n := range skills.Children() {
				m.Carnival.Skills = append(m.Carnival.Skills, data.GetIntConvert(n, 0))
			}
		}
		if mobs := mc.Child("mob"); mobs != nil {
			for _, n := range mobs.Children() {
				m.Carnival.Mobs = append(m.Carnival.Mobs, CarnivalMob{ID: data.GetIntPath("id", n), Cost: data.GetIntPath("spendCP", n)})
			}
		}
	}

	// MiniMap and map bounding rectangle (MapFactory.java:165-186).
	if mm := bodyNode.Child("miniMap"); mm != nil {
		m.MiniMap = &MiniMapInfo{
			Width:   data.GetIntPath("width", mm),
			Height:  data.GetIntPath("height", mm),
			CenterX: data.GetIntPath("centerX", mm),
			CenterY: data.GetIntPath("centerY", mm),
			Mag:     data.GetIntPath("mag", mm),
		}
	}
	if m.VRTop == m.VRBottom {
		if m.MiniMap != nil {
			m.Bounds = Rect{
				X:      -m.MiniMap.CenterX,
				Y:      -m.MiniMap.CenterY,
				Width:  m.MiniMap.Width,
				Height: m.MiniMap.Height,
			}
		} else {
			const dist = 1 << 18
			m.Bounds = Rect{X: -dist / 2, Y: -dist / 2, Width: dist, Height: dist}
		}
	} else {
		m.Bounds = Rect{
			X:      m.VRLeft,
			Y:      m.VRTop,
			Width:  m.VRRight - m.VRLeft,
			Height: m.VRBottom - m.VRTop,
		}
	}

	// Portals (MapFactory.java:157-160).
	if portalRoot := bodyNode.Child("portal"); portalRoot != nil {
		pf := newPortalFactory()
		for _, pn := range portalRoot.Children() {
			p := pf.makePortal(pn)
			m.Portals = append(m.Portals, p)
			m.portalsByID[p.ID] = p
			if p.Name != "" {
				if _, exists := m.portalsByName[p.Name]; !exists {
					m.portalsByName[p.Name] = p
				}
			}
			if p.IsSpawnPoint() {
				m.spawnPoints = append(m.spawnPoints, p)
			}
		}
	}

	// Footholds (MapFactory.java:188-219).
	var (
		allFootholds []*Foothold
		lBound       data.Point
		uBound       data.Point
	)
	if fhRoot := bodyNode.Child("foothold"); fhRoot != nil {
		for _, layerNode := range fhRoot.Children() {
			layer, _ := strconv.Atoi(layerNode.Name())
			for _, groupNode := range layerNode.Children() {
				group, _ := strconv.Atoi(groupNode.Name())
				for _, fhNode := range groupNode.Children() {
					fhID, _ := strconv.Atoi(fhNode.Name())
					fh := &Foothold{
						ID:    fhID,
						Layer: layer,
						Group: group,
						X1:    data.GetIntPath("x1", fhNode),
						Y1:    data.GetIntPath("y1", fhNode),
						X2:    data.GetIntPath("x2", fhNode),
						Y2:    data.GetIntPath("y2", fhNode),
						Prev:  data.GetIntPath("prev", fhNode),
						Next:  data.GetIntPath("next", fhNode),
					}
					if fh.X1 < lBound.X {
						lBound.X = fh.X1
					}
					if fh.X2 > uBound.X {
						uBound.X = fh.X2
					}
					if fh.Y1 < lBound.Y {
						lBound.Y = fh.Y1
					}
					if fh.Y2 > uBound.Y {
						uBound.Y = fh.Y2
					}
					allFootholds = append(allFootholds, fh)
				}
			}
		}
	}
	fTree := NewFootholdTree(lBound, uBound)
	for _, fh := range allFootholds {
		fTree.Insert(fh)
	}
	m.Footholds = fTree

	// Areas and seats (MapFactory.java:220-232).
	if areaRoot := bodyNode.Child("area"); areaRoot != nil {
		for _, an := range areaRoot.Children() {
			x1 := data.GetIntPath("x1", an)
			y1 := data.GetIntPath("y1", an)
			x2 := data.GetIntPath("x2", an)
			y2 := data.GetIntPath("y2", an)
			m.Areas = append(m.Areas, Rect{X: x1, Y: y1, Width: x2 - x1, Height: y2 - y1})
		}
	}
	if seatRoot := bodyNode.Child("seat"); seatRoot != nil {
		m.Seats = seatRoot.ChildCount()
	}

	// Life spawns (MapFactory.java:58-84).
	if lifeRoot := bodyNode.Child("life"); lifeRoot != nil {
		for _, ln := range lifeRoot.Children() {
			spawn, ok := parseLifeNode(ln)
			if !ok {
				continue
			}
			m.Life = append(m.Life, spawn)
			switch spawn.Type {
			case LifeMob:
				m.MobSpawns = append(m.MobSpawns, spawn)
			case LifeNPC:
				m.NPCSpawns = append(m.NPCSpawns, spawn)
			}
		}
	}

	// Reactors (MapFactory.java:280-288).
	if reactorRoot := bodyNode.Child("reactor"); reactorRoot != nil {
		for _, rn := range reactorRoot.Children() {
			if r, ok := parseReactorNode(rn); ok {
				m.Reactors = append(m.Reactors, r)
			}
		}
	}

	m.computeDropBounds()
	return m
}

// isBlueCarnival reports whether the teams of a carnival's field share its monster places.
// Ported from server/maps/MapleMap.java:isBlueCPQMap.
func isBlueCarnival(mapID int) bool {
	switch mapID {
	case 980000501, 980000601, 980031200, 980032200, 980033200:
		return true
	}
	return false
}

// backTypes is what MapFactory.java keeps of a map's "back" layers, for the night effect.
func backTypes(bodyNode *data.Node) map[int]int {
	types := map[int]int{}
	if back := bodyNode.Child("back"); back != nil {
		for _, layer := range back.Children() {
			if n, err := strconv.Atoi(layer.Name()); err == nil {
				types[n] = data.GetIntConvertPath("type", layer, 0)
			}
		}
	}
	return types
}
