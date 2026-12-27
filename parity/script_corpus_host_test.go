package parity

import (
	"regexp"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/character"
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
	reIntProperty = regexp.MustCompile(`getIntProperty\("(\w+)"( \+)?`)
	reFirstMap    = regexp.MustCompile(` - (\d{9})\) / `)
	reReactorID   = regexp.MustCompile(`getReactorById\((\d+)\)`)
)

// setUp gives the world what the script of that source expects there: the reactors that it
// looks for by name or id, and some more.
func (p *corpusPlayer) setUp(src string) {
	// The player leads an event whose script has set up the numbers that this one reads.
	event := p.EventManager("Corpus").NewInstance("Corpus1", script.EventHooks{
		Map:    p.WarpMap,
		Invoke: func(string, *script.EventInstance, *script.Client) {},
	})
	for _, m := range reIntProperty.FindAllStringSubmatch(src, -1) {
		if m[2] == "" {
			event.SetProperty(m[1], "0")
			continue
		}
		for n := -1; n < 10; n++ { // the number of a stage or player
			event.SetProperty(m[1]+strconv.Itoa(n), "0")
		}
	}
	event.SetStageRewards([]int32{100}, []int32{100})
	event.Register(p.client())
	event.SetLeader(p.ID())
	event.SetGrid(p.ID(), 0)
	event.SetProperty("stg1_b1", "0") // of a book, by its object id
	for n := range 10 {
		event.SetProperty("stage6_comb"+strconv.Itoa(n), "0123012301")
	}
	// Some stages count from the map of the first one.
	if m := reFirstMap.FindStringSubmatch(src); m != nil {
		if id, err := strconv.Atoi(m[1]); err == nil {
			p.mapID = int32(id)
		}
	}
	add := func(id int, name string) {
		p.reactors = append(p.reactors, script.MapObject{OID: int32(1000 + len(p.reactors)), ID: int32(id), Name: name})
	}
	for range 25 { // puzzles pick some at random, and would look forever in an empty room
		add(9000, "statue")
	}
	for n := range 9 {
		add(9001, "lever"+strconv.Itoa(n+1))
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

func (*corpusPlayer) ExpRate() int32                              { return 1 }
func (*corpusPlayer) MesoRate() int32                             { return 1 }
func (*corpusPlayer) HasEmptySlot(character.InventoryType) bool   { return true }
func (p *corpusPlayer) EventInstance() *script.EventInstance      { return p.event }
func (p *corpusPlayer) SetEventInstance(in *script.EventInstance) { p.event = in }

// Every event exists, has room for the player's party, and starts.
func (*corpusPlayer) EventManager(name string) *script.EventManager {
	return &script.EventManager{
		Name:     name,
		Start:    func(script.EventStart) bool { return true },
		Eligible: func(online []script.PartyMember) []script.PartyMember { return online },
	}
}

// The player leads a party that has nobody else.
func (p *corpusPlayer) Party() *script.Party {
	return &script.Party{ID: 1, LeaderID: 1, Members: []script.PartyMember{{
		ID: 1, Level: 50, JobID: 100, MapID: p.mapID, Channel: 1, Name: p.Name(), Online: true, Client: p.client(),
	}}}
}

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

// Objects has the NPC of the conversation, and the reactors of setUp.
func (m corpusMap) Objects(kind script.ObjectKind) []script.MapObject {
	switch kind {
	case script.NPCs:
		return []script.MapObject{{OID: script.CorpusNPCOID, ID: 9010000}}
	case script.Reactors:
		return m.p.reactors
	}
	return nil
}

func (corpusMap) Areas() []script.Rect                            { return make([]script.Rect, 9) }
func (corpusMap) KillAllMonsters()                                {}
func (corpusMap) Reset(int32, bool)                               {}
func (corpusMap) SpawnAll(int32, bool)                            {}
func (corpusMap) DestroyNPC(int32)                                {}
func (corpusMap) SpawnMonster(int32, script.Point)                {}
func (corpusMap) ToggleDrops()                                    {}
func (corpusMap) ForceReactor(int32, int8)                        {}
func (corpusMap) HitReactor(int32, *script.Client, time.Duration) {}
func (corpusMap) ShuffleReactors()                                {}
func (corpusMap) TakeItem(int32)                                  {}
