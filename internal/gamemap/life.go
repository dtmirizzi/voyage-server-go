package gamemap

import (
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/data"
)

// LifeType distinguishes monster spawns ("m") from NPC spawns ("n") in a map's
// "life" node.
// Ported from server/maps/MapFactory.java:loadLifeFromWz and server/life/LifeFactory.java.
type LifeType string

const (
	LifeMob LifeType = "m"
	LifeNPC LifeType = "n"
)

// LifeSpawn describes one mob or NPC placement loaded from a map's "life" node.
//
// Ported from server/maps/MapFactory.java:loadLifeFromWz and
// server/life/AbstractLoadedLife.java.
type LifeSpawn struct {
	Index       int
	ID          int
	Type        LifeType
	Pos         data.Point
	Cy          int
	F           int
	Foothold    int
	Rx0         int
	Rx1         int
	Hide        bool
	MobTime     int
	Team        int
	LimitedName string
}

// ReactorSpawn describes one reactor placement loaded from a map's "reactor" node.
// Ported from server/maps/MapFactory.java:loadReactor.
type ReactorSpawn struct {
	ID          int
	Name        string
	Pos         data.Point
	F           int
	ReactorTime int
}

func parseLifeNode(node *data.Node) (LifeSpawn, bool) {
	idStr := data.GetStringPath("id", node)
	if idStr == "" {
		return LifeSpawn{}, false
	}
	id, err := strconv.Atoi(idStr)
	if err != nil {
		return LifeSpawn{}, false
	}
	idx, _ := strconv.Atoi(node.Name())
	return LifeSpawn{
		Index:       idx,
		ID:          id,
		Type:        LifeType(data.GetStringPath("type", node)),
		Pos:         data.Point{X: data.GetIntPath("x", node), Y: data.GetIntPath("y", node)},
		Cy:          data.GetIntPath("cy", node),
		F:           data.GetIntPathDefault("f", node, 0),
		Foothold:    data.GetIntPath("fh", node),
		Rx0:         data.GetIntPath("rx0", node),
		Rx1:         data.GetIntPath("rx1", node),
		Hide:        data.GetIntPathDefault("hide", node, 0) == 1,
		MobTime:     data.GetIntPathDefault("mobTime", node, 0),
		Team:        data.GetIntPathDefault("team", node, -1),
		LimitedName: data.GetStringPathDefault("limitedname", node, ""),
	}, true
}

func parseReactorNode(node *data.Node) (ReactorSpawn, bool) {
	idStr := data.GetStringPath("id", node)
	if idStr == "" {
		return ReactorSpawn{}, false
	}
	id, err := strconv.Atoi(idStr)
	if err != nil {
		return ReactorSpawn{}, false
	}
	return ReactorSpawn{
		ID:          id,
		Name:        data.GetStringPathDefault("name", node, ""),
		Pos:         data.Point{X: data.GetIntPath("x", node), Y: data.GetIntPath("y", node)},
		F:           data.GetIntPathDefault("f", node, 0),
		ReactorTime: data.GetIntPath("reactorTime", node),
	}, true
}
