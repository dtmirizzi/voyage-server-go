// Package gamemap models MapleStory game maps (footholds, portals, life spawns,
// bounds, and metadata) loaded lazily from extracted WZ JSON assets via package data.
//
// Ported from server/maps/MapleMap.java, MapFactory.java, MapManager.java,
// Foothold.java, FootholdTree.java, FieldLimit.java, Portal.java,
// GenericPortal.java, and PortalFactory.java.
package gamemap

import (
	"errors"
	"math"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/data"
)

const maxFootholdTreeDepth = 8

// ErrMismatchedWallY is returned by FootholdTree.FindWall when p1.Y != p2.Y,
// mirroring Java's IllegalArgumentException in FootholdTree.java:findWall.
var ErrMismatchedWallY = errors.New("gamemap: FindWall requires p1.Y == p2.Y")

// Foothold represents one directed foothold line segment (X1,Y1) -> (X2,Y2)
// belonging to a map layer and group.
//
// Ported from server/maps/Foothold.java and MapFactory.java:loadMapFromWz.
type Foothold struct {
	ID    int
	Layer int
	Group int
	X1    int
	Y1    int
	X2    int
	Y2    int
	Prev  int
	Next  int
}

// IsWall reports whether this foothold is a vertical wall (X1 == X2).
// Ported from server/maps/Foothold.java:isWall.
func (f *Foothold) IsWall() bool {
	return f.X1 == f.X2
}

// CalculateFooting returns the integer y-coordinate on f at horizontal position x.
// Ported from server/maps/Foothold.java:calculateFooting.
func (f *Foothold) CalculateFooting(x int) int {
	if f.Y1 == f.Y2 {
		return f.Y2
	}
	slope := (f.Y1 - f.Y2) / (f.X1 - f.X2)
	intercept := f.Y1 - (slope * f.X1)
	return (slope * x) + intercept
}

// calcYAt computes the sloped foothold y-coordinate at horizontal position x
// using the exact atan/cos trigonometry from FootholdTree.java:findBelow and
// MapleMap.java:calcPointBelow.
func (f *Foothold) calcYAt(x int) int {
	if f.IsWall() || f.Y1 == f.Y2 {
		return f.Y1
	}
	s1 := math.Abs(float64(f.Y2 - f.Y1))
	s2 := math.Abs(float64(f.X2 - f.X1))
	s4 := math.Abs(float64(x - f.X1))
	alpha := math.Atan(s2 / s1)
	beta := math.Atan(s1 / s2)
	s5 := math.Cos(alpha) * (s4 / math.Cos(beta))
	if f.Y2 < f.Y1 {
		return f.Y1 - int(s5)
	}
	return f.Y1 + int(s5)
}

// compareFoothold orders two footholds identically to Foothold.java:compareTo.
func compareFoothold(a, b *Foothold) int {
	if a.Y2 < b.Y1 {
		return -1
	}
	if a.Y1 > b.Y2 {
		return 1
	}
	return 0
}

// FootholdTree is the spatial quadtree indexing a map's footholds for
// foothold-below and wall queries.
//
// Once built (via Insert calls during map load), a FootholdTree is immutable
// and safe for concurrent reads from any number of goroutines.
//
// Ported from server/maps/FootholdTree.java.
type FootholdTree struct {
	nw        *FootholdTree
	ne        *FootholdTree
	sw        *FootholdTree
	se        *FootholdTree
	footholds []*Foothold
	p1        data.Point
	p2        data.Point
	center    data.Point
	depth     int
	maxDropX  int
	minDropX  int

	// Root-level index for fast count, iteration, and ID lookup.
	all  []*Foothold
	byID map[int]*Foothold
}

// NewFootholdTree creates a root FootholdTree spanning [p1, p2].
// Ported from server/maps/FootholdTree.java:FootholdTree(Point, Point).
func NewFootholdTree(p1, p2 data.Point) *FootholdTree {
	t := newFootholdTreeDepth(p1, p2, 0)
	t.byID = make(map[int]*Foothold)
	return t
}

func newFootholdTreeDepth(p1, p2 data.Point, depth int) *FootholdTree {
	// Match Java's exact center calculation: new Point((p2.x - p1.x) / 2, (p2.y - p1.y) / 2).
	return &FootholdTree{
		p1:     p1,
		p2:     p2,
		center: data.Point{X: (p2.X - p1.X) / 2, Y: (p2.Y - p1.Y) / 2},
		depth:  depth,
	}
}

// Insert adds a foothold to the tree.
// Ported from server/maps/FootholdTree.java:insert.
func (t *FootholdTree) Insert(f *Foothold) {
	if t.depth == 0 {
		if f.X1 > t.maxDropX {
			t.maxDropX = f.X1
		}
		if f.X1 < t.minDropX {
			t.minDropX = f.X1
		}
		if f.X2 > t.maxDropX {
			t.maxDropX = f.X2
		}
		if f.X2 < t.minDropX {
			t.minDropX = f.X2
		}
		t.all = append(t.all, f)
		if t.byID != nil {
			t.byID[f.ID] = f
		}
	}
	if t.depth == maxFootholdTreeDepth ||
		(f.X1 >= t.p1.X && f.X2 <= t.p2.X &&
			f.Y1 >= t.p1.Y && f.Y2 <= t.p2.Y) {
		t.footholds = append(t.footholds, f)
		return
	}
	if t.nw == nil {
		t.nw = newFootholdTreeDepth(t.p1, t.center, t.depth+1)
		t.ne = newFootholdTreeDepth(data.Point{X: t.center.X, Y: t.p1.Y}, data.Point{X: t.p2.X, Y: t.center.Y}, t.depth+1)
		t.sw = newFootholdTreeDepth(data.Point{X: t.p1.X, Y: t.center.Y}, data.Point{X: t.center.X, Y: t.p2.Y}, t.depth+1)
		t.se = newFootholdTreeDepth(t.center, t.p2, t.depth+1)
	}
	switch {
	case f.X2 <= t.center.X && f.Y2 <= t.center.Y:
		t.nw.Insert(f)
	case f.X1 > t.center.X && f.Y2 <= t.center.Y:
		t.ne.Insert(f)
	case f.X2 <= t.center.X && f.Y1 > t.center.Y:
		t.sw.Insert(f)
	default:
		t.se.Insert(f)
	}
}

func (t *FootholdTree) getRelevants(p data.Point, list []*Foothold) []*Foothold {
	list = append(list, t.footholds...)
	if t.nw != nil {
		switch {
		case p.X <= t.center.X && p.Y <= t.center.Y:
			list = t.nw.getRelevants(p, list)
		case p.X > t.center.X && p.Y <= t.center.Y:
			list = t.ne.getRelevants(p, list)
		case p.X <= t.center.X && p.Y > t.center.Y:
			list = t.sw.getRelevants(p, list)
		default:
			list = t.se.getRelevants(p, list)
		}
	}
	return list
}

func (t *FootholdTree) findWallR(p1, p2 data.Point) *Foothold {
	for _, f := range t.footholds {
		if f.IsWall() && f.X1 >= p1.X && f.X1 <= p2.X &&
			f.Y1 >= p1.Y && f.Y2 <= p1.Y {
			return f
		}
	}
	if t.nw != nil {
		if p1.X <= t.center.X && p1.Y <= t.center.Y {
			if ret := t.nw.findWallR(p1, p2); ret != nil {
				return ret
			}
		}
		if (p1.X > t.center.X || p2.X > t.center.X) && p1.Y <= t.center.Y {
			if ret := t.ne.findWallR(p1, p2); ret != nil {
				return ret
			}
		}
		if p1.X <= t.center.X && p1.Y > t.center.Y {
			if ret := t.sw.findWallR(p1, p2); ret != nil {
				return ret
			}
		}
		if (p1.X > t.center.X || p2.X > t.center.X) && p1.Y > t.center.Y {
			return t.se.findWallR(p1, p2)
		}
	}
	return nil
}

// FindWall searches for a vertical wall intersecting the horizontal segment
// from p1 to p2 (which must share the same Y coordinate).
// Ported from server/maps/FootholdTree.java:findWall.
func (t *FootholdTree) FindWall(p1, p2 data.Point) (*Foothold, error) {
	if p1.Y != p2.Y {
		return nil, ErrMismatchedWallY
	}
	return t.findWallR(p1, p2), nil
}

// FindBelow returns the highest non-wall foothold directly at or below point p
// (in MapleStory's +Y-downward coordinate system), or nil if none exists.
// Ported from server/maps/FootholdTree.java:findBelow.
func (t *FootholdTree) FindBelow(p data.Point) *Foothold {
	if t == nil {
		return nil
	}
	relevants := t.getRelevants(p, nil)
	var xMatches []*Foothold
	for _, fh := range relevants {
		if fh.X1 <= p.X && fh.X2 >= p.X {
			xMatches = append(xMatches, fh)
		}
	}
	slices.SortStableFunc(xMatches, compareFoothold)
	for _, fh := range xMatches {
		if fh.IsWall() {
			continue
		}
		if fh.Y1 != fh.Y2 {
			if fh.calcYAt(p.X) >= p.Y {
				return fh
			}
		} else if fh.Y1 >= p.Y {
			return fh
		}
	}
	return nil
}

// CalcPointBelow projects p straight down onto the foothold returned by FindBelow.
// Ported from server/maps/MapleMap.java:calcPointBelow.
func (t *FootholdTree) CalcPointBelow(p data.Point) (data.Point, bool) {
	fh := t.FindBelow(p)
	if fh == nil {
		return data.Point{}, false
	}
	return data.Point{X: p.X, Y: fh.calcYAt(p.X)}, true
}

// Count returns the total number of footholds inserted into the root tree.
func (t *FootholdTree) Count() int {
	if t == nil {
		return 0
	}
	return len(t.all)
}

// All returns a shallow copy of all footholds in insertion order.
func (t *FootholdTree) All() []*Foothold {
	if t == nil || len(t.all) == 0 {
		return nil
	}
	out := make([]*Foothold, len(t.all))
	copy(out, t.all)
	return out
}

// ByID returns the foothold with the given numeric ID, or nil if absent.
func (t *FootholdTree) ByID(id int) *Foothold {
	if t == nil || t.byID == nil {
		return nil
	}
	return t.byID[id]
}

// X1 returns the tree's left bound. Ported from FootholdTree.java:getX1.
func (t *FootholdTree) X1() int { return t.p1.X }

// X2 returns the tree's right bound. Ported from FootholdTree.java:getX2.
func (t *FootholdTree) X2() int { return t.p2.X }

// Y1 returns the tree's top bound. Ported from FootholdTree.java:getY1.
func (t *FootholdTree) Y1() int { return t.p1.Y }

// Y2 returns the tree's bottom bound. Ported from FootholdTree.java:getY2.
func (t *FootholdTree) Y2() int { return t.p2.Y }

// MaxDropX returns the rightmost foothold X coordinate.
// Ported from FootholdTree.java:getMaxDropX.
func (t *FootholdTree) MaxDropX() int { return t.maxDropX }

// MinDropX returns the leftmost foothold X coordinate.
// Ported from FootholdTree.java:getMinDropX.
func (t *FootholdTree) MinDropX() int { return t.minDropX }
