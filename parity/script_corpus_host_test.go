package parity

import (
	"regexp"
	"strconv"

	"github.com/dtmirizzi/voyage-go/script"
)

// The optional interfaces of script/, on the corpus player: enough of a world for a script
// to go on, with the player alone on every map.

func (p *corpusPlayer) Map() script.Map             { return corpusMap{p, p.mapID} }
func (p *corpusPlayer) WarpMap(id int32) script.Map { return corpusMap{p, id} }
func (*corpusPlayer) Position() script.Point        { return script.Point{} }
func (p *corpusPlayer) client() *script.Client      { return &script.Client{Player: p, Sink: p} }

var (
	reReactorName = regexp.MustCompile(`getReactorByName\("(\w+)"\)`)
	reReactorID   = regexp.MustCompile(`getReactorById\((\d+)\)`)
)

// setUp gives the world what the script of that source expects there: the reactors that it
// looks for by name or id.
func (p *corpusPlayer) setUp(src string) {
	add := func(id int, name string) {
		p.reactors = append(p.reactors, script.MapObject{OID: int32(1000 + len(p.reactors)), ID: int32(id), Name: name})
	}
	for _, m := range reReactorName.FindAllStringSubmatch(src, -1) {
		add(0, m[1])
	}
	for _, m := range reReactorID.FindAllStringSubmatch(src, -1) {
		if id, err := strconv.Atoi(m[1]); err == nil {
			add(id, "")
		}
	}
}

func (*corpusPlayer) World() int32              { return 0 }
func (*corpusPlayer) Channel() int32            { return 1 }
func (*corpusPlayer) Disconnect()               {}
func (*corpusPlayer) StoredVar(int32) int32     { return 0 }
func (*corpusPlayer) SetStoredVar(int32, int32) {}

func (*corpusPlayer) Storage() *script.Storage {
	return script.NewStorage(1, 4, 0, nil, script.StorageData{})
}

type corpusMap struct {
	p  *corpusPlayer
	id int32
}

func (m corpusMap) ID() int32        { return m.id }
func (corpusMap) Name() string       { return "Map" }
func (corpusMap) ReturnMapID() int32 { return 100000000 }
func (m corpusMap) ReturnMap() script.Map {
	return corpusMap{m.p, 100000000}
}

func (m corpusMap) Players() []*script.Client {
	if m.id != m.p.mapID {
		return nil
	}
	return []*script.Client{m.p.client()}
}

func (corpusMap) Broadcast([]byte)   {}
func (corpusMap) WarpEveryone(int32) {}
func (corpusMap) Portal(name string) *script.MapPortal {
	return &script.MapPortal{Name: name, SetState: func(bool) {}, SetScript: func(string) {}}
}

// Objects has the NPC of the conversation, which has object id -1, and the reactors of setUp.
func (m corpusMap) Objects(kind script.ObjectKind) []script.MapObject {
	switch kind {
	case script.NPCs:
		return []script.MapObject{{OID: -1, ID: 9010000}}
	case script.Reactors:
		return m.p.reactors
	}
	return nil
}

func (corpusMap) Areas() []script.Rect             { return make([]script.Rect, 9) }
func (corpusMap) KillAllMonsters()                 {}
func (corpusMap) Reset(int32, bool)                {}
func (corpusMap) SpawnAll(int32, bool)             {}
func (corpusMap) DestroyNPC(int32)                 {}
func (corpusMap) SpawnMonster(int32, script.Point) {}
func (corpusMap) ToggleDrops()                     {}
func (corpusMap) ForceReactor(int32, int8)         {}
func (corpusMap) HitReactor(int32, *script.Client) {}
func (corpusMap) ShuffleReactors()                 {}
func (corpusMap) TakeItem(int32)                   {}
