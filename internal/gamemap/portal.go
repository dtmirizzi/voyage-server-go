package gamemap

import (
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/data"
)

// Portal type constants from server/maps/Portal.java and MapleStory v83 map data.
const (
	PortalTypeSpawn           = 0  // "sp" spawn point
	PortalTypeTeleport        = 1  // Portal.TELEPORT_PORTAL (invisible)
	PortalTypeMap             = 2  // Portal.MAP_PORTAL (regular visible)
	PortalTypeTouch           = 3  // auto-enter on touch
	PortalTypeGate            = 5  // GenericPortal.GATE, to a party quest's next stage
	PortalTypeDoor            = 6  // Portal.DOOR_PORTAL (mystic door target)
	PortalTypeScript          = 7  // visible scripted portal
	PortalTypeScriptInvisible = 8  // invisible scripted portal
	PortalTypeScriptTouch     = 9  // touch-triggered scripted portal
	PortalTypeHidden          = 10 // hidden portal
	PortalTypeScriptHidden    = 11 // hidden scripted portal
)

// MapIDNone is the sentinel target map ID indicating no destination map.
// Ported from constants/id/MapId.java:NONE.
const MapIDNone = 999999999

// Portal represents a map portal or spawn point loaded from a map's "portal" node.
//
// Ported from server/maps/Portal.java, GenericPortal.java, and PortalFactory.java.
type Portal struct {
	ID               int
	Name             string
	TargetName       string
	TargetMap        int
	Type             int
	Pos              data.Point
	Script           string
	HorizontalImpact int
	VerticalImpact   int
	Delay            int
	HideTooltip      bool
	OnlyOnce         bool
	Status           bool
}

// IsSpawnPoint reports whether this portal is a character spawn point
// (pt == 0 or pn == "sp").
func (p *Portal) IsSpawnPoint() bool {
	return p.Type == PortalTypeSpawn || p.Name == "sp"
}

// portalFactory mirrors server/maps/PortalFactory.java, assigning sequential
// IDs starting at 0x80 to DOOR_PORTAL entries while other portals take their
// numeric node name as ID.
type portalFactory struct {
	nextDoorPortal int
}

func newPortalFactory() *portalFactory {
	return &portalFactory{nextDoorPortal: 0x80}
}

func (pf *portalFactory) makePortal(node *data.Node) *Portal {
	pt := data.GetIntPath("pt", node)
	p := &Portal{
		Name:             data.GetStringPath("pn", node),
		TargetName:       data.GetStringPath("tn", node),
		TargetMap:        data.GetIntPathDefault("tm", node, MapIDNone),
		Type:             pt,
		Pos:              data.Point{X: data.GetIntPath("x", node), Y: data.GetIntPath("y", node)},
		Script:           data.GetStringPathDefault("script", node, ""),
		HorizontalImpact: data.GetIntPath("horizontalImpact", node),
		VerticalImpact:   data.GetIntPath("verticalImpact", node),
		Delay:            data.GetIntPath("delay", node),
		HideTooltip:      data.GetIntPath("hideTooltip", node) != 0,
		OnlyOnce:         data.GetIntPath("onlyOnce", node) != 0,
		Status:           true,
	}
	if pt == PortalTypeDoor {
		p.ID = pf.nextDoorPortal
		pf.nextDoorPortal++
	} else {
		p.ID, _ = strconv.Atoi(node.Name())
	}
	return p
}
