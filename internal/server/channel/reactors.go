package channel

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Reactors are the things on a map that react: boxes that break, levers, altars that take an
// item. Each goes from state to state when it is hit, gets its item, or has waited long
// enough, and tells its script.
//
// Scripts run in the session of whoever set the reactor off, without Server.mu.
//
// Not ported, as there is none of it yet: event instances, which most reactors of party
// quests need; and parties, which share what a reactor drops. The guardians of the Monster
// Carnival are in host_guardians.go.

const (
	reactorTouched   = 6   // of a state that ends when somebody steps in
	reactorUntouched = 7   // when the last one steps out
	reactorTakesItem = 100 // the kind of a state that ends when an item is dropped there
	reactorNoEvent   = 999 // kinds from here on just go to the next state
	reactorNoKind    = -1  // of a state in which nothing can happen

	itemReactorWait = 5 * time.Second // how long an item lies there before it is taken
	reactorBusyWait = 50 * time.Millisecond

	reactorGuardianRed, reactorGuardianBlue = 9980000, 9980001
)

// reactorInfo is what a kind of reactor does. Port of server/maps/ReactorStats.java.
type reactorInfo struct {
	states map[int8]reactorState
	lt, rb data.Point // around the reactor: where its item must lie
}

// reactorState is what can happen in a state.
type reactorState struct {
	events  []reactorEvent
	timeout time.Duration // after which it goes where its last event leads; negative for never
}

// reactorEvent is a way out of a state. Port of ReactorStats.java StateData.
type reactorEvent struct {
	kind           int
	item, quantity int32   // for reactorTakesItem
	skills         []int32 // only these do it; nil for anything
	next           int8
}

func (i *reactorInfo) kind(state int8) int {
	if events := i.states[state].events; len(events) > 0 {
		return events[0].kind
	}
	return reactorNoKind
}

func (i *reactorInfo) next(state int8, event int) int8 {
	if events := i.states[state].events; event < len(events) {
		return events[event].next
	}
	return -1
}

// reactorData is a GameData that knows reactors. Without it maps have none.
type reactorData interface {
	// reactor returns nil if there is no such reactor.
	reactor(id int32) *reactorInfo
}

func (n *NPCs) reactor(id int32) *reactorInfo {
	if d, ok := n.GameData.(reactorData); ok {
		return d.reactor(id)
	}
	return nil
}

// Port of server/maps/ReactorFactory.java getReactor, and for the guardians of the Monster
// Carnival, which no map has and Java spawns with it, of getReactorS.
func (a *Assets) reactor(id int32) *reactorInfo {
	info, _ := a.reactors.get(id, func() (*reactorInfo, error) {
		p, err := a.reactorFiles()
		if err != nil {
			return nil, nil // it has been logged
		}
		file := func(id int32) *data.Node { return a.read(p, fmt.Sprintf("%07d.img", id)) }
		root := file(id)
		if root == nil {
			return nil, nil
		}
		wholeArea := data.GetIntPath("info/activateByTouch", root) != 0
		if link := data.GetIntConvertPath("info/link", root, 0); link != 0 {
			if root = file(int32(link)); root == nil {
				return nil, nil
			}
		}
		parsed := parseReactor(root, wholeArea)
		if id == reactorGuardianRed || id == reactorGuardianBlue {
			addBareStates(parsed, root)
		}
		return parsed, nil
	})
	return info
}

// parseReactor reads the states of a reactor. The area of the first one that takes an item
// counts for all of them, or with lastArea that of the last.
func parseReactor(root *data.Node, lastArea bool) *reactorInfo {
	info := &reactorInfo{states: make(map[int8]reactorState)}
	if root.Child("0") == nil { // something to look at, such as the doors of Zakum and Papulatus
		info.states[0] = reactorState{events: []reactorEvent{{kind: reactorNoEvent}}, timeout: -1}
		return info
	}
	hasArea := false
	for i := int8(0); i >= 0; i++ {
		n := root.Child(strconv.Itoa(int(i)))
		if n == nil {
			break
		}
		events := n.Child("event")
		if events == nil {
			continue
		}
		s := reactorState{timeout: -1}
		for _, e := range events.Children() {
			if strings.EqualFold(e.Name(), "timeOut") {
				s.timeout = time.Duration(data.GetInt(e)) * time.Millisecond
				continue
			}
			ev := reactorEvent{kind: data.GetIntConvertPath("type", e, 0), next: int8(data.GetIntConvertPath("state", e, 0))}
			if ev.kind == reactorTakesItem {
				ev.item, ev.quantity = int32(data.GetIntConvertPath("0", e, 0)), int32(data.GetIntConvertPath("1", e, 1)) // no count means one
				if !hasArea || lastArea {
					info.lt, info.rb = data.GetPoint(e.Child("lt")), data.GetPoint(e.Child("rb"))
					hasArea = true
				}
			}
			if skills := e.Child("activeSkillID"); skills != nil {
				ev.skills = []int32{}
				for _, id := range skills.Children() {
					ev.skills = append(ev.skills, int32(data.GetInt(id)))
				}
			}
			s.events = append(s.events, ev)
		}
		info.states[i] = s
	}
	return info
}

// addBareStates gives each state that has no event one that only leads on, as
// ReactorFactory.java getReactorS does: to the next state, or nowhere once a state has had
// an event of its own.
func addBareStates(info *reactorInfo, root *data.Node) {
	found := false
	for i := int8(0); i >= 0; i++ {
		n := root.Child(strconv.Itoa(int(i)))
		if n == nil {
			break
		}
		if n.ChildByPath("event/0") != nil {
			found = true
			continue
		}
		next := i + 1
		if found {
			next = -1
		}
		info.states[i] = reactorState{events: []reactorEvent{{kind: reactorNoEvent, next: next}}}
	}
}

// reactor is a reactor on a map. Port of server/maps/Reactor.java. Server.mu guards it.
type reactor struct {
	oid, id int32
	info    *reactorInfo
	name    string
	at      packet.Point
	facing  int
	delay   time.Duration // after which it is back when it has been destroyed; 0 for it stays

	state    int8
	gone     bool // destroyed, and not back yet
	hitting  bool // someone is setting it off
	attacked bool // by a blow, the last time
	hungry   bool // it would take an item

	touching map[int32]bool // the characters standing in it

	eventState int8 // setEventState: which item of the state it takes, or anyEventState
	itemEvent  int8 // with anyEventState, that of the item just taken

	timeout  *time.Timer
	waiting  int // counts the timeouts, so that one which was stopped too late does nothing
	respawns int // counts the destructions, so that a forced return is the only one
}

func (r *reactor) kind() int { return r.info.kind(r.state) }

// takes reports whether the reactor waits for this very drop.
func (r *reactor) takes(d *drop) bool {
	if r.kind() != reactorTakesItem || d.item == nil || d.taken {
		return false
	}
	x, y := int(d.at.X-r.at.X), int(d.at.Y-r.at.Y)
	return r.itemEventOf(d) >= 0 && x >= r.info.lt.X && x < r.info.rb.X && y >= r.info.lt.Y && y < r.info.rb.Y
}

// anyEventState has a reactor take any of the items of its state.
const anyEventState = -1

// itemEventOf is which of the state's events a drop sets off, or -1.
// Port of server/maps/Reactor.java getItemEvent.
func (r *reactor) itemEventOf(d *drop) int {
	events := r.info.states[r.state].events
	first, last := int(r.eventState), int(r.eventState)
	if r.eventState == anyEventState {
		first, last = 0, len(events)-1
	}
	for i := first; i <= last; i++ {
		if i >= 0 && i < len(events) && events[i].item == d.item.ItemID && events[i].quantity == int32(d.item.Quantity) {
			return i
		}
	}
	return -1
}

// movingPart is a part of a map that a reactor has set going, or stopped.
type movingPart struct {
	name string
	kind int32
}

// addReactors puts the reactors of its map on a field that nobody else knows yet. It may
// read files.
// Port of server/maps/MapFactory.java loadReactor.
func (srv *Server) addReactors(f *field, m *gamemap.Map) {
	d, ok := srv.data.(reactorData)
	if !ok {
		return
	}
	for _, spawn := range m.Reactors {
		info := d.reactor(int32(spawn.ID))
		if info == nil {
			srv.log.Error("no such reactor", "map", f.key.mapID, "reactor", spawn.ID)
			continue
		}
		f.lastID++
		f.reactors = append(f.reactors, &reactor{
			oid: f.lastID, id: int32(spawn.ID), info: info, name: spawn.Name,
			at:     packet.Point{X: int32(spawn.Pos.X), Y: int32(spawn.Pos.Y)},
			facing: spawn.F, delay: time.Duration(spawn.ReactorTime) * time.Second, hungry: true,
		})
	}
}

func (f *field) reactor(oid int32) *reactor {
	for _, r := range f.reactors {
		if r.oid == oid {
			return r
		}
	}
	return nil
}

// showReactors shows a player who entered a map its reactors. srv.mu must be held.
// Port of the reactors in server/maps/MapleMap.java sendObjectPlacement.
func (srv *Server) showReactors(p *Player) {
	if f := srv.fields[p.field()]; f != nil {
		for _, r := range f.reactors {
			if !r.gone {
				p.send(reactorShown(r))
			}
		}
	}
}

func (srv *Server) toField(f *field, w *packet.Writer) {
	srv.onField(f.key, func(o *member, _ *view) { o.send(w) })
}

// The state machine.

// resetReactor puts a reactor into a state, whatever it is in. srv.mu must be held.
// Port of server/maps/Reactor.java resetReactorActions.
func (srv *Server) resetReactor(f *field, r *reactor, state int8) {
	r.state = state
	srv.enterState(f, r)
}

// enterState starts what a reactor waits for in its state. srv.mu must be held.
// Port of server/maps/Reactor.java refreshReactorTimeout and tryForceHitReactor.
func (srv *Server) enterState(f *field, r *reactor) {
	srv.startTimeout(f, r)
	r.hungry = true
	for _, d := range f.drops {
		if r.takes(d) {
			srv.feedLater(f, r, d)
		}
	}
}

// startTimeout has a reactor go on by itself if its state says so. srv.mu must be held.
// Port of server/maps/Reactor.java refreshReactorTimeout.
func (srv *Server) startTimeout(f *field, r *reactor) {
	r.stopTimeout()
	if s, ok := r.info.states[r.state]; ok && s.timeout >= 0 {
		n := r.waiting
		r.timeout = srv.after(s.timeout, func() {
			srv.mu.Lock()
			defer srv.mu.Unlock()
			if r.waiting == n {
				srv.resetReactor(f, r, r.info.next(r.state, len(s.events)-1))
				srv.toField(f, reactorHit(r, 0))
			}
		})
	}
}

func (r *reactor) stopTimeout() {
	r.waiting++
	if r.timeout != nil {
		r.timeout.Stop()
		r.timeout = nil
	}
}

// destroyReactor takes a reactor away until its time has come. srv.mu must be held.
// Port of server/maps/Reactor.java destroy, delayedRespawn and respawn, for one that comes
// back: the others are not destroyed.
func (srv *Server) destroyReactor(f *field, r *reactor) {
	if r.gone {
		return
	}
	r.gone = true
	r.stopTimeout()
	r.respawns++
	n := r.respawns
	srv.after(r.delay, func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if r.respawns != n {
			return
		}
		srv.resetReactor(f, r, 0)
		r.gone = false
		clear(r.touching) // a new one to the players: whoever stands in it says so again
		srv.toField(f, reactorShown(r))
	})
	srv.toField(f, reactorDestroyed(r))
}

// blow is how a reactor is set off.
type blow struct {
	attack bool // by a player's attack, and not by an item or a script
	stance int
	skill  int32
	// where the player was, as the client has it
	charPos int32
}

// hitReactor sets a reactor off. by is who did it, whose goroutine must be the one calling,
// or nil if that player is not there any more; then no script runs. While one is setting it
// off, it does not react to others.
// Port of server/maps/Reactor.java hitReactor.
func (srv *Server) hitReactor(f *field, r *reactor, b blow, by *session) {
	srv.mu.Lock()
	if r.hitting || r.gone || r.kind() == reactorNoKind {
		srv.mu.Unlock()
		return
	}
	r.hitting, r.attacked = true, b.attack
	r.stopTimeout()
	if by != nil && srv.cfg.game().UseDebug {
		by.tell(chat.NoticePinkText, fmt.Sprintf("Hitted REACTOR %d with POS %d , STANCE %d , SkillID %d , STATE %d STATESIZE %d",
			r.id, b.charPos, b.stance, b.skill, r.state, len(r.info.states[r.state].events)))
	}
	srv.mu.Unlock()
	defer func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		r.hitting = false
	}()

	srv.runReactor(by, f, r, script.ReactorHit)
	srv.mu.Lock()
	acts, goesOn := srv.advance(f, r, b)
	srv.mu.Unlock()
	if acts {
		srv.runReactor(by, f, r, script.ReactorAct)
	}
	if goesOn {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		srv.enterState(f, r)
	}
}

// advance takes a reactor to its next state. It reports whether the script is to act, and
// whether something can happen in the new state. srv.mu must be held.
//
// A state that leads back to an earlier one, or nowhere, is the last.
func (srv *Server) advance(f *field, r *reactor, b blow) (acts, goesOn bool) {
	kind := r.kind()
	if kind == reactorNoKind || kind >= reactorNoEvent {
		r.state++
		srv.toField(f, reactorHit(r, b.stance))
		return r.id != reactorGuardianRed && r.id != reactorGuardianBlue, true
	}
	if kind == 2 && (b.stance == 0 || b.stance == 2) {
		return false, false // such as the plants in Kerning's swamp, from the left
	}
	for i, e := range r.info.states[r.state].events {
		if r.eventState == anyEventState && i < int(r.itemEvent) {
			continue
		}
		if e.skills != nil && !slices.Contains(e.skills, b.skill) {
			continue
		}
		r.state = e.next
		next := r.info.next(r.state, i)
		if next < r.state && kind < reactorTakesItem && r.delay > 0 {
			srv.destroyReactor(f, r)
			return true, false
		}
		srv.toField(f, reactorHit(r, b.stance))
		if next < r.state && kind >= reactorTakesItem {
			srv.startTimeout(f, r) // it goes back by itself when its data says so
		}
		return next <= r.state, next >= r.state
	}
	return false, false
}

// feedReactors has the first reactor that waits for a drop take it. srv.mu must be held.
// Port of server/maps/MapleMap.java activateItemReactors.
func (srv *Server) feedReactors(f *field, d *drop) {
	for _, r := range f.reactors {
		if r.takes(d) {
			srv.feedLater(f, r, d)
			return
		}
	}
}

func (srv *Server) feedLater(f *field, r *reactor, d *drop) {
	srv.after(itemReactorWait, func() { srv.feedReactor(f, r, d) })
}

// feedReactor has a reactor take a drop, if both are still there, which sets it off in the
// name of the drop's owner.
// Port of ActivateItemReactor in server/maps/MapleMap.java.
func (srv *Server) feedReactor(f *field, r *reactor, d *drop) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if r.hitting {
		srv.after(reactorBusyWait, func() { srv.feedReactor(f, r, d) })
		return
	}
	if r.kind() != reactorTakesItem || !r.hungry || d.taken || f.drop(d.oid) != d {
		return
	}
	event := r.itemEventOf(d)
	if event < 0 {
		return
	}
	r.hungry, r.itemEvent = false, int8(event)
	srv.removeDrop(f, d, dropRemoved(d.oid, 0, 0))
	owner := srv.player(f.key.world, d.owner)
	if owner == nil || !owner.session.post(func(p *Player) { srv.hitReactor(f, r, blow{}, p.session) }) {
		go srv.hitReactor(f, r, blow{}, nil)
	}
	if r.delay > 0 {
		srv.after(r.delay, func() {
			srv.mu.Lock()
			defer srv.mu.Unlock()
			srv.resetReactor(f, r, 0)
			r.gone = false
			clear(r.touching)
			clear(r.touching) // a new one to the players: whoever stands in it says so again
			srv.toField(f, reactorHit(r, 0))
		})
	}
}

// reactorHere returns a reactor on the player's map, or nil.
func (s *session) reactorHere(oid int32) (*field, *reactor) {
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	f := s.srv.fields[s.player.field()]
	if f == nil {
		return nil, nil
	}
	return f, f.reactor(oid)
}

// handleReactorHit sets off a reactor that the player's attack reached.
// Port of net/server/channel/handlers/ReactorHitHandler.java.
func (s *session) handleReactorHit(p *packet.Reader) {
	oid := p.ReadInt()
	charPos := p.ReadInt()
	stance := p.ReadShort()
	p.Skip(4)
	skill := p.ReadInt()
	if f, r := s.reactorHere(oid); r != nil {
		s.srv.hitReactor(f, r, blow{attack: true, stance: int(stance), skill: skill, charPos: charPos}, s)
	}
}

// handleReactorTouch tells the script of a reactor that the player walked onto it, or off
// it. What that does is up to the script.
// Port of net/server/channel/handlers/TouchReactorHandler.java.
func (s *session) handleReactorTouch(p *packet.Reader) {
	oid := p.ReadInt()
	inside := p.ReadSignedByte() != 0
	f, r := s.reactorHere(oid)
	if r == nil || !s.srv.setTouching(r, s.player.Char.ID, inside) {
		return
	}
	event := script.ReactorUntouch
	if inside {
		event = script.ReactorTouch
	}
	s.srv.runReactor(s, f, r, event)
}

// setTouching notes that a character stepped in or out, and reports false when that was
// known already. Port of server/maps/Reactor.java setTouching.
func (srv *Server) setTouching(r *reactor, character int32, inside bool) bool {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if r.touching[character] == inside {
		return false
	}
	if !inside {
		delete(r.touching, character)
		return true
	}
	if r.touching == nil {
		r.touching = map[int32]bool{}
	}
	r.touching[character] = true
	return true
}

// countTouching is how many stand in the reactor: whoever left the map (or the game) while
// in it doesn't any more. srv.mu must be held.
func (srv *Server) countTouching(f *field, r *reactor) int {
	here := map[int32]bool{}
	srv.onField(f.key, func(m *member, _ *view) { here[m.id] = true })
	maps.DeleteFunc(r.touching, func(id int32, _ bool) bool { return !here[id] })
	return len(r.touching)
}

// Step is ReactorActionManager.java step: the reactor goes on when that is what its state
// waits for. Out counts once nobody is left in it.
func (x *reactorScript) Step(inside bool) {
	srv := x.s.srv
	srv.mu.Lock()
	waits := reactorUntouched
	if inside {
		waits = reactorTouched
	}
	goes := x.r.kind() == waits && (inside || srv.countTouching(x.f, x.r) == 0)
	srv.mu.Unlock()
	if goes {
		x.Hit()
	}
}

// DropOwn is ReactorActionManager.java dropOwn: every entry of the customs folder is tried
// for itself, more often by the drop rate of whoever set the reactor off.
func (x *reactorScript) DropOwn() {
	srv := x.s.srv
	book := srv.book()
	if book == nil {
		return
	}
	own, _ := book.customReactorDrops(x.r.id)
	rate := int64(x.s.dropRate())
	var entries []reactorFall
	for _, d := range own {
		if int64(srv.random(1000000)) < int64(d.Chance)*rate {
			entries = append(entries, reactorFall{d.ItemID, d.Min + srv.random(d.Max-d.Min+1), cmp.Or(max(d.Quest, 0), -1)})
		}
	}
	at := x.r.at
	x.dropAll(entries, at.X, at.Y)
}

// DropItemFor is ReactorActionManager.java dropItemFor.
func (x *reactorScript) DropItemFor(item, minutes int32) {
	s, srv := x.s, x.s.srv
	book := srv.book()
	if book == nil {
		return
	}
	it := character.NewItem(item, 0, 1)
	if character.ItemInventoryType(item) == character.InventoryEquip {
		it = book.newEquip(item)
	}
	now := srv.now()
	it.Expiration = now.Add(time.Duration(minutes) * time.Minute).UnixMilli()
	from := x.at()
	made := newDrop(it, 0, s.player.Char.ID, now)
	made.kind, made.at, made.quest, made.dropper = dropOwned, x.f.landing(x.r.at, from), -1, x.r.oid
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.addDrop(x.f, made, from, 0)
}

// What scripts do with a reactor.

func (srv *Server) runReactor(by *session, f *field, r *reactor, event script.ReactorEvent) {
	if by == nil || by.player == nil {
		return
	}
	t := by.npcTalk()
	game := t.game()
	if game == nil || game.scripts == nil {
		return
	}
	defer func(was bool) { t.reacting = was }(t.reacting) // one script can set off another
	t.reacting = true
	game.scripts.RunReactor(t.client, &reactorScript{s: by, f: f, r: r}, event)
}

// reactorScript is the script.Reactor of someone who set a reactor off.
type reactorScript struct {
	s *session
	f *field
	r *reactor
}

func (x *reactorScript) ID() int32       { return x.r.id }
func (x *reactorScript) ObjectID() int32 { return x.r.oid }
func (x *reactorScript) Name() string    { return x.r.name }
func (x *reactorScript) Position() (_, _ int32) {
	at := x.at()
	return at.X, at.Y
}

// at is where the reactor stands; scripts can shuffle reactors.
func (x *reactorScript) at() packet.Point {
	x.s.srv.mu.Lock()
	defer x.s.srv.mu.Unlock()
	return x.r.at
}
func (x *reactorScript) MapID() int32 { return x.f.key.mapID }
func (x *reactorScript) Hit()         { x.s.srv.hitReactor(x.f, x.r, blow{}, x.s) }

func (x *reactorScript) State() int32 {
	x.s.srv.mu.Lock()
	defer x.s.srv.mu.Unlock()
	return int32(x.r.state)
}

func (x *reactorScript) HitByAttack() bool {
	x.s.srv.mu.Lock()
	defer x.s.srv.mu.Unlock()
	return x.r.attacked
}

// AllInState is the port of server/maps/MapleMap.java isAllReactorState.
func (x *reactorScript) AllInState(id, state int32) bool {
	x.s.srv.mu.Lock()
	defer x.s.srv.mu.Unlock()
	return !slices.ContainsFunc(x.f.reactors, func(r *reactor) bool { return r.id == id && int32(r.state) != state })
}

// ReactorDrop is something that a kind of reactor can drop, one time in Chance.
type ReactorDrop struct{ ItemID, Chance, Quest int32 }

// ReactorStore is what a Store can have besides: what reactors drop. *DB implements it.
type ReactorStore interface {
	ReactorDrops(ctx context.Context, reactorID int32) ([]ReactorDrop, error)
}

// ReactorDrops is the port of the query of scripting/reactor/ReactorScriptManager.java
// getDrops.
func (d *DB) ReactorDrops(ctx context.Context, reactorID int32) (drops []ReactorDrop, err error) {
	err = d.each(ctx, func(row character.Row) error {
		var r ReactorDrop
		err := row.Scan(&r.ItemID, &r.Chance, &r.Quest)
		drops = append(drops, r)
		return err
	}, "SELECT itemid, chance, questid FROM reactordrops WHERE reactorid = ? AND chance >= 0", reactorID)
	return drops, err
}

func (srv *Server) reactorDrops(id int32) []ReactorDrop {
	table, err := srv.loot.reactors.get(id, func() ([]ReactorDrop, error) {
		store, ok := srv.store.(ReactorStore)
		if !ok {
			return nil, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		return store.ReactorDrops(ctx, id)
	})
	if err != nil {
		srv.log.Error("could not load what a reactor drops", "reactor", id, "err", err)
	}
	return table
}

// reactorFall is one thing of a row that a reactor drops: mesos with item 0, and the quest
// it is for, or -1.
type reactorFall struct{ item, quantity, quest int32 }

// DropFrom is ReactorActionManager.java dropFrom: every entry is tried for itself.
func (x *reactorScript) DropFrom(d script.ReactorDropFrom) {
	var entries []reactorFall
	for _, entry := range d.Entries {
		if x.s.srv.random(1000000) < entry.Chance {
			entries = append(entries, reactorFall{entry.ItemID, entry.Quantity, -1})
		}
	}
	x.dropAll(entries, d.X, d.Y)
}

// dropAll drops these in any order, from the left to the right. Port of
// ReactorActionManager.java dropAll.
func (x *reactorScript) dropAll(entries []reactorFall, atX, atY int32) {
	s, srv, now := x.s, x.s.srv, x.s.srv.now()
	if srv.book() == nil {
		return
	}
	for i := len(entries) - 1; i > 0; i-- {
		j := srv.random(int32(i) + 1)
		entries[i], entries[j] = entries[j], entries[i]
	}
	mesoRate := int32(s.ch.World().Rates().Meso)
	left := atX - 12*int32(len(entries))
	type fallen struct {
		*drop
		delay int16
	}
	var drops []fallen
	from := x.at()
	for i, entry := range entries {
		at := x.f.landing(packet.Point{X: left + 25*int32(i), Y: atY}, from)
		var made *drop
		if entry.item == 0 {
			made = newDrop(nil, entry.quantity*mesoRate, s.player.Char.ID, now)
			made.kind, made.at = dropFree, x.f.landing(at, at)
		} else {
			it := character.NewItem(entry.item, 0, int16(entry.quantity))
			if character.ItemInventoryType(entry.item) == character.InventoryEquip {
				it = srv.book().newEquip(entry.item)
				srv.randomizeStats(it.Equip)
			}
			made = newDrop(it, 0, s.player.Char.ID, now)
			made.kind, made.at, made.quest = dropOwned, at, entry.quest
		}
		made.dropper = x.r.oid
		drops = append(drops, fallen{made, int16(200 * i)})
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, d := range drops {
		srv.addDrop(x.f, d.drop, from, d.delay)
	}
}

func (x *reactorScript) Drop(d script.ReactorDrop) {
	s, srv, book := x.s, x.s.srv, x.s.srv.book()
	if book == nil {
		return
	}
	rates := s.ch.World().Rates()
	mesos := ReactorDrop{Quest: -1}
	var rows []ReactorDrop
	if d.Meso && srv.random(d.MesoChance) < 1 {
		rows = append(rows, mesos)
	}
	for _, row := range srv.reactorDrops(x.r.id) {
		if srv.random(row.Chance) < s.dropRate() {
			rows = append(rows, row)
		}
	}
	for int32(len(rows)) < d.MinItems {
		rows = append(rows, mesos)
	}
	rows = x.arrange(rows, book)

	left, now := d.X, srv.now()
	if len(rows)%2 == 0 {
		left -= 12
	}
	if d.Delayed {
		left -= 12 * int32(len(rows))
	}
	type fallen struct {
		*drop
		delay int16
	}
	var drops []fallen
	from := x.at()
	for i, row := range rows {
		at, wait := packet.Point{X: left, Y: d.Y}, int16(0)
		switch n := int32(i) + 1; {
		case d.Delayed:
			at.X += 25 * int32(i)
			wait = int16(200 * i)
		case n%2 == 0:
			at.X += 25 * ((n + 1) / 2)
		default:
			at.X -= 25 * (n / 2)
		}
		at = x.f.landing(at, from)
		var made *drop
		if row.ItemID == 0 {
			made = newDrop(nil, (srv.random(d.MaxMeso-d.MinMeso)+d.MinMeso)*int32(rates.Meso), s.player.Char.ID, now)
			made.kind, made.at = dropFree, x.f.landing(at, at)
		} else {
			it := character.NewItem(row.ItemID, 0, 1)
			if character.ItemInventoryType(row.ItemID) == character.InventoryEquip {
				it = book.newEquip(row.ItemID)
				srv.randomizeStats(it.Equip)
			}
			made = newDrop(it, 0, s.player.Char.ID, now)
			made.kind, made.at, made.quest = dropOwned, at, row.Quest
		}
		made.dropper = x.r.oid
		drops = append(drops, fallen{made, wait})
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, d := range drops {
		srv.addDrop(x.f, d.drop, from, d.delay)
	}
}

// arrange shuffles drops so that what everybody sees ends up in the middle, then what the
// player needs for a quest, and what nobody sees at the ends.
// Port of scripting/reactor/ReactorActionManager.java assembleReactorDropEntries.
func (x *reactorScript) arrange(rows []ReactorDrop, book *questBook) []ReactorDrop {
	var kinds [3][]ReactorDrop
	for _, row := range rows {
		k := 0
		if row.ItemID != 0 && book.itemInfo(row.ItemID).quest {
			if k = 1; !x.s.needs(row.Quest, row.ItemID) {
				k = 2
			}
		}
		kinds[k] = append(kinds[k], row)
	}
	var left, right []ReactorDrop
	n := 0
	for _, rows := range kinds {
		for i := len(rows) - 1; i > 0; i-- {
			j := x.s.srv.random(int32(i) + 1)
			rows[i], rows[j] = rows[j], rows[i]
		}
		for _, row := range rows {
			if n%2 == 0 {
				left = append(left, row)
			} else {
				right = append(right, row)
			}
			n++
		}
	}
	slices.Reverse(left)
	return append(left, right...)
}

// SpawnMonsters is the port of server/maps/MapleMap.java spawnMonsterOnGroundBelow, or
// without onGround of spawnMonster.
func (x *reactorScript) SpawnMonsters(id, quantity, atX, atY int32, onGround bool) {
	srv := x.s.srv
	info, ok := srv.data.Mob(id)
	if !ok {
		srv.log.Error("no such monster", "reactor", x.r.id, "monster", id)
		return
	}
	at := packet.Point{X: atX, Y: atY}
	if onGround {
		if below, ok := x.f.land.CalcPointBelow(data.Point{X: int(atX), Y: int(atY) - 1}); ok {
			at = packet.Point{X: int32(below.X), Y: int32(below.Y) - 1}
		}
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for range quantity {
		m := &mob{id: id, info: info, at: standing(at, 0)}
		if !x.f.add(m) {
			return // the map is full
		}
		srv.showNewMob(x.f, m)
	}
}

func (x *reactorScript) HasMonster(id int32) bool {
	x.s.srv.mu.Lock()
	defer x.s.srv.mu.Unlock()
	return slices.ContainsFunc(x.f.mobs, func(m *mob) bool { return m.id == id })
}

// KillMonsters is the port of server/maps/MapleMap.java killMonster(int) and
// killMonsterWithDrops. The player counts as the killer, where Java takes the first one on
// the map.
func (x *reactorScript) KillMonsters(id int32, withDrops bool) {
	var rewards []reward
	func() {
		x.s.srv.mu.Lock()
		defer x.s.srv.mu.Unlock()
		for _, m := range slices.Clone(x.f.mobs) {
			if m.id == id {
				rewards = append(rewards, x.s.srv.killMobBy(x.f, m, x.s.player, 1, 0)...)
			}
		}
	}()
	for _, r := range rewards {
		if r.after != nil {
			x.s.eventHook(r.after) // the session may be doing this for who has the events' lock
		} else if r.loot == nil || withDrops {
			r.give()
		}
	}
}

// SpawnNPC adds an NPC to the map, for good.
// Port of scripting/AbstractPlayerInteraction.java spawnNpc.
func (x *reactorScript) SpawnNPC(id, atX, atY int32) {
	x.s.srv.spawnMapNPC(x.f, id, atX, atY)
}

// MoveEnvironment is the port of server/maps/MapleMap.java moveEnvironment.
func (x *reactorScript) MoveEnvironment(name string, kind int32) {
	x.s.srv.mu.Lock()
	defer x.s.srv.mu.Unlock()
	x.s.srv.movePart(x.f, name, kind)
}

// ToggleEnvironment is the port of server/maps/MapleMap.java toggleEnvironment.
func (x *reactorScript) ToggleEnvironment(name string) {
	x.s.srv.mu.Lock()
	defer x.s.srv.mu.Unlock()
	x.s.srv.toggleEnvironment(x.f, name)
}

// toggleEnvironment moves a part that does not, and stops one that does. srv.mu must be
// held.
func (srv *Server) toggleEnvironment(f *field, name string) {
	kind := int32(1)
	if slices.Contains(f.moving, movingPart{name, 1}) {
		kind = 2
	}
	srv.movePart(f, name, kind)
}

// movePart moves a part of the map and remembers it, for the obstacles that can then hurt.
// srv.mu must be held.
func (srv *Server) movePart(f *field, name string, kind int32) {
	w := packet.NewOpcodeWriter(opcodes.Send_FIELD_OBSTACLE_ONOFF)
	w.WriteMapleString(name)
	w.WriteInt(kind)
	srv.toField(f, w)
	hub := misc2Of(srv)
	hub.mu.Lock()
	if hub.environment[f.key] == nil {
		hub.environment[f.key] = map[string]int{}
	}
	hub.environment[f.key][name] = int(kind)
	hub.mu.Unlock()
	f.moving = append(slices.DeleteFunc(f.moving, func(p movingPart) bool { return p.name == name }), movingPart{name, kind})
}

// Later runs something in the player's session after a while.
func (x *reactorScript) Later(wait time.Duration, do func()) {
	x.s.srv.after(wait, func() { x.s.post(func(*Player) { do() }) })
}

// reactorShown is the port of tools/PacketCreator.java spawnReactor.
func reactorShown(r *reactor) *packet.Writer {
	w := ints(opcodes.Send_REACTOR_SPAWN, r.oid, r.id)
	w.WriteByteInt(int(r.state))
	w.WritePos(r.at)
	w.WriteByteInt(r.facing)
	w.WriteMapleString(r.name)
	return w
}

// reactorHit is the port of tools/PacketCreator.java triggerReactor.
func reactorHit(r *reactor, stance int) *packet.Writer {
	w := ints(opcodes.Send_REACTOR_HIT, r.oid)
	w.WriteByteInt(int(r.state))
	w.WritePos(r.at)
	w.WriteByteInt(stance)
	w.WriteShort(0)
	w.WriteByteInt(5) // the time between frames
	return w
}

// reactorDestroyed is the port of tools/PacketCreator.java destroyReactor.
func reactorDestroyed(r *reactor) *packet.Writer {
	w := ints(opcodes.Send_REACTOR_DESTROY, r.oid)
	w.WriteByteInt(int(r.state))
	w.WritePos(r.at)
	return w
}
