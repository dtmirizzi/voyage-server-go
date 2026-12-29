package channel

import (
	"cmp"
	"context"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
)

// Where a new player NPC stands: on the podium of a hall of fame, or else on a grid over
// the map. Both crowd closer when there is no room, and move those that are there.
//
// Port of server/life/positioner/PlayerNPCPositioner.java and PlayerNPCPodium.java, with
// the PLAYERNPC_ settings of config.yaml.
const (
	npcInitialX  = 262
	npcInitialY  = 262
	npcAreaX     = 320
	npcAreaY     = 160
	npcAreaSteps = 4
)

// moveTo is the position part of PlayerNPC.java updatePlayerNPCPosition.
func (n *playerNPC) moveTo(m *gamemap.Map, at data.Point) {
	n.X, n.CY = int32(at.X), int32(at.Y)
	n.RX0, n.RX1 = n.X+50, n.X-50
	n.FH = 0
	if foothold := m.FindFootholdBelow(at); foothold != nil {
		n.FH = int32(foothold.ID)
	}
}

// nextPlayerNPCPosition finds room for one more, and reports false if there is none.
// srv.playerNPCs.create must be held.
func (srv *Server) nextPlayerNPCPosition(ctx context.Context, store PlayerNPCStore, world int32, m *gamemap.Map) (data.Point, bool, error) {
	p := &npcPositioner{srv: srv, ctx: ctx, store: store, world: world, m: m, key: playerNPCKey{world, int32(m.ID)}}
	if isPodiumHallOfFameMap(int32(m.ID)) {
		return p.podium()
	}
	return p.grid()
}

type npcPositioner struct {
	srv   *Server
	ctx   context.Context
	store PlayerNPCStore
	world int32
	m     *gamemap.Map
	key   playerNPCKey
}

// overlaps is isPlayerNpcNearby: java.awt.Rectangle.intersects of two areas of that size.
func overlaps(others []data.Point, at data.Point, width, height int) bool {
	return width > 0 && height > 0 && slices.ContainsFunc(others, func(other data.Point) bool {
		return max(other.X-at.X, at.X-other.X) < width && max(other.Y-at.Y, at.Y-other.Y) < height
	})
}

// cell is calcDx and calcDy.
func cell(step int) (dx, dy int) {
	return npcAreaX / (step + 1), npcAreaY/2 + npcAreaY/(1<<(step+1))
}

// scan goes over the grid of a step, and calls free for every place that none of taken is
// near, until it returns false.
func (p *npcPositioner) scan(step int, taken *[]data.Point, free func(data.Point) bool) {
	area := p.m.Bounds
	left := area.X + npcInitialX
	right, bottom := area.X+area.Width-npcInitialX, area.Y+area.Height
	dx, dy := cell(step)
	for py := area.Y + npcInitialY; py < bottom; py += dy {
		for px := left; px < right; px += dx {
			at, ok := p.m.CalcPointBelow(data.Point{X: px, Y: py})
			if ok && !overlaps(*taken, at, dx, dy) && !free(at) {
				return
			}
		}
	}
}

func (p *npcPositioner) grid() (found data.Point, ok bool, err error) {
	list := p.srv.playerNPCsOn(p.world, p.key.mapID)
	taken := make([]data.Point, len(list))
	for i, n := range list {
		taken[i] = data.Point{X: int(n.X), Y: int(n.CY)}
	}
	start := int(p.srv.playerNPCs.step[p.key])
	step, crowded := start, false
	for ; step < npcAreaSteps; step++ {
		p.scan(step, &taken, func(at data.Point) bool {
			found, ok = at, true
			return false
		})
		if ok {
			break
		}
		crowded = true
		// rearrangePlayerNpcPositions: where the ones that are there would go
		var moved []data.Point
		fits := false
		p.scan(step+1, &moved, func(at data.Point) bool {
			moved = append(moved, at)
			fits = len(moved) == len(list)
			return !fits
		})
		if !fits {
			return data.Point{}, false, nil // Java fails here
		}
		taken = moved
	}
	if step > start {
		if err := p.setArea(false, int32(min(step, npcAreaSteps-1))); err != nil {
			return data.Point{}, false, err
		}
	}
	if !ok || !crowded {
		return found, ok, nil
	}
	if len(list) == 0 {
		return data.Point{}, false, nil
	}
	// reorganizePlayerNpcs: the first places are for those there are, the next for the new one
	var placed []data.Point
	var places []data.Point
	p.scan(step, &placed, func(at data.Point) bool {
		places = append(places, at)
		if len(places) <= len(list) {
			placed = append(placed, at)
			return true
		}
		return false
	})
	if len(places) <= len(list) {
		return data.Point{}, false, nil
	}
	if err := p.rearrange(places[:len(list)]); err != nil {
		return data.Point{}, false, err
	}
	return places[len(list)], true, nil
}

// rearrange moves the NPCs, in the order of their script ids, and shows them anew.
func (p *npcPositioner) rearrange(places []data.Point) error {
	list := slices.Clone(p.srv.playerNPCsOn(p.world, p.key.mapID))
	slices.SortFunc(list, func(a, b playerNPC) int { return cmp.Compare(a.ScriptID, b.ScriptID) })
	for _, n := range list {
		p.srv.toPlayerNPCMap(p.world, p.key.mapID, removeNPCController(n.ID), removePlayerNPC(n.ID))
	}
	var failed error
	for i := range list {
		list[i].moveTo(p.m, places[i])
		if err := p.store.MovePlayerNPC(p.ctx, list[i]); err != nil {
			failed = err
		}
	}
	p.srv.setPlayerNPCs(p.world, p.key.mapID, list)
	for _, n := range list {
		p.srv.toPlayerNPCMap(p.world, p.key.mapID, spawnPlayerNPC(n), playerNPCLooks(n))
	}
	return failed
}

// setArea is World.java setPlayerNpcMapStep and setPlayerNpcMapPodiumData.
func (p *npcPositioner) setArea(podium bool, value int32) error {
	all := &p.srv.playerNPCs
	values := all.step
	if podium {
		values = all.podium
	}
	_, exists := values[p.key]
	if err := p.store.SetPlayerNPCArea(p.ctx, podium, exists, value, p.world, p.key.mapID); err != nil {
		return err
	}
	values[p.key] = value
	return nil
}

// podiumPosition is calcNextPos of PlayerNPCPodium.java, with step places on each of the
// three platforms.
func podiumPosition(rank, step int) data.Point {
	platform := rank / step
	x, y := 70, 40
	switch platform {
	case 0:
		x, y = -50, -47
	case 1:
		x = -170
	}
	return data.Point{X: x + 100*(rank%step+1)/(step+1), Y: y}
}

func (p *npcPositioner) podium() (data.Point, bool, error) {
	podium, ok := p.srv.playerNPCs.podium[p.key]
	if !ok {
		podium = 1
	}
	step, count := int(podium%(1<<5)), int(podium/(1<<5))
	encode := func(step, count int) int32 { return int32(count*(1<<5) + step) }
	var at data.Point
	if count >= 3*step {
		if step >= npcAreaSteps {
			return data.Point{}, false, nil
		}
		if err := p.setArea(true, encode(step+1, count+1)); err != nil {
			return data.Point{}, false, err
		}
		list := p.srv.playerNPCsOn(p.world, p.key.mapID)
		if len(list) == 0 {
			return data.Point{}, false, nil
		}
		places := make([]data.Point, len(list))
		for i := range places {
			places[i] = podiumPosition(i, step+1)
		}
		if err := p.rearrange(places); err != nil {
			return data.Point{}, false, err
		}
		at = podiumPosition(len(list), step+1)
	} else {
		if err := p.setArea(true, encode(step, count+1)); err != nil {
			return data.Point{}, false, err
		}
		at = podiumPosition(count, step)
	}
	// MapleMap.java getGroundBelow
	ground, ok := p.m.CalcPointBelow(data.Point{X: at.X, Y: at.Y - 14})
	ground.Y--
	return ground, ok, nil
}
