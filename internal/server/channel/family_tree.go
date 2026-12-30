package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The family trees: client/Family.java and client/FamilyEntry.java. Java's pointers to
// seniors and juniors are character ids here, resolved in socialHub.familyByChar, and a
// junior of 0 is an empty place. Everything below needs socialHub.mu.

// Settings of config.yaml.
const (
	familyRepPerKill     = 4   // FAMILY_REP_PER_KILL
	familyRepPerBossKill = 20  // FAMILY_REP_PER_BOSS_KILL
	familyRepPerLevelUp  = 200 // FAMILY_REP_PER_LEVELUP
)

type socialFamilyEntry struct {
	familyID int32
	charID   int32
	name     string
	// job and level are what the character had when it was last seen.
	job      int16
	level    int32
	seniorID int32
	juniors  [familyMaxJuniors]int32

	reputation   int32
	totalRep     int32
	todayRep     int32
	repsToSenior int32
	totalJuniors int32
	totalSeniors int32
	used         [11]bool // entitlements
	repChanged   bool     // the reputation is to be saved
}

type socialFamily struct {
	id          int32
	world       int
	name        string
	message     string
	leaderID    int32
	generations int32
	entries     map[int32]*socialFamilyEntry
}

// familyNote is a packet to send once the hub is unlocked.
type familyNote struct {
	world int
	id    int32
	w     *packet.Writer
}

func (srv *Server) sendFamilyNotes(notes []familyNote) {
	for _, n := range notes {
		if m, _ := srv.findOnlineByID(n.world, n.id); m != nil {
			m.send(n.w)
		}
	}
}

// newFamilyEntry is the constructor of FamilyEntry.java.
func newFamilyEntry(familyID, charID int32, name string, level int32, job int16) *socialFamilyEntry {
	return &socialFamilyEntry{familyID: familyID, charID: charID, name: name, level: level, job: job}
}

// seen keeps what the entry shows of its character. Java asks the Character while it is
// online. Java also means to keep it at logout, but its cacheOffline is given null, so
// there it keeps the values of the server's start.
func (e *socialFamilyEntry) seen(c *character.Character) {
	e.name, e.level, e.job = c.Name, c.Level, int16(c.Job)
}

// familySeen is seen for a character that may have no family.
func (srv *Server) familySeen(c *character.Character) {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if e := hub.familyByChar[c.ID]; e != nil {
		e.seen(c)
	}
}

// newFamily is new Family(-1, world) and World.addFamily.
func (h *socialHub) newFamily(world int) *socialFamily {
	h.nextFamilyID++
	for h.families[h.nextFamilyID] != nil {
		h.nextFamilyID++
	}
	f := &socialFamily{id: h.nextFamilyID, world: world, entries: map[int32]*socialFamilyEntry{}}
	h.families[f.id] = f
	return f
}

func (h *socialHub) addFamilyEntry(f *socialFamily, e *socialFamilyEntry) {
	f.entries[e.charID] = e
	h.familyByChar[e.charID] = e
}

func (f *socialFamily) setLeader(e *socialFamilyEntry) { f.leaderID, f.name = e.charID, e.name }

func (e *socialFamilyEntry) juniorCount() int {
	n := 0
	for _, id := range e.juniors {
		if id > 0 {
			n++
		}
	}
	return n
}

// addJunior is FamilyEntry.java addJunior. Only the new junior counts, not those below it.
func (h *socialHub) addJunior(senior, junior *socialFamilyEntry) bool {
	for i := range senior.juniors {
		if senior.juniors[i] == 0 {
			senior.juniors[i] = junior.charID
			h.addJuniorCount(senior, 1)
			h.addFamilyEntry(h.families[senior.familyID], junior)
			return true
		}
	}
	return false
}

func (e *socialFamilyEntry) removeJunior(id int32) bool {
	for i := range e.juniors {
		if e.juniors[i] == id {
			e.juniors[i] = 0
			return true
		}
	}
	return false
}

func (h *socialHub) addJuniorCount(e *socialFamilyEntry, n int32) {
	for ; e != nil; e = h.familyByChar[e.seniorID] {
		e.totalJuniors += n
	}
}

// addSeniorCount goes down the tree, and moves it to another family if one is given.
func (h *socialHub) addSeniorCount(e *socialFamilyEntry, n int32, f *socialFamily) {
	if f != nil {
		e.familyID = f.id
	}
	e.totalSeniors += n
	for _, id := range e.juniors {
		if j := h.familyByChar[id]; j != nil {
			h.addSeniorCount(j, n, f)
		}
	}
}

// setSenior is FamilyEntry.java setSenior without the saving. The senior stays set when it
// has no room left, as in Java.
func (h *socialHub) setSenior(e, senior *socialFamilyEntry) bool {
	var id int32
	if senior != nil {
		id = senior.charID
	}
	if e.seniorID == id {
		return false
	}
	old := h.familyByChar[e.seniorID]
	e.seniorID = id
	if senior == nil {
		if old != nil {
			old.removeJunior(e.charID)
		}
		return false
	}
	if !h.addJunior(senior, e) {
		return false
	}
	if e.repsToSenior != 0 {
		e.repChanged = true
	}
	e.repsToSenior = 0
	h.addSeniorCount(e, 1, nil)
	e.totalSeniors = senior.totalSeniors + 1
	return true
}

// doFullCount counts the tree again, from the leader. Java sums the juniors' own sums and
// never counts the juniors themselves, so every total of juniors comes to 0.
func (h *socialHub) doFullCount(root *socialFamilyEntry) {
	if root == nil {
		return
	}
	var walk func(e *socialFamilyEntry, seniors int32) (highest, juniors int32)
	walk = func(e *socialFamilyEntry, seniors int32) (int32, int32) {
		e.totalSeniors = seniors
		highest, juniors := seniors, int32(0)
		for _, id := range e.juniors {
			if j := h.familyByChar[id]; j != nil {
				g, n := walk(j, seniors+1)
				juniors += n
				highest = max(highest, g)
			}
		}
		e.totalJuniors = juniors
		return highest, juniors
	}
	highest, _ := walk(root, 0)
	h.families[root.familyID].generations = highest + 1
}

// branch calls f for e and everyone below it.
func (h *socialHub) branch(e *socialFamilyEntry, f func(*socialFamilyEntry)) {
	f(e)
	for _, id := range e.juniors {
		if j := h.familyByChar[id]; j != nil {
			h.branch(j, f)
		}
	}
}

// ---- reputation ----

// gainReputation is FamilyEntry.java gainReputation: e gains, and hears from whom.
func (h *socialHub) gainReputation(e *socialFamilyEntry, gain int32, countsInTotal bool, from string) familyNote {
	if gain != 0 {
		e.repChanged = true
	}
	e.reputation += gain
	e.todayRep += gain
	if gain > 0 && countsInTotal {
		e.totalRep += gain
	}
	var world int
	if f := h.families[e.familyID]; f != nil {
		world = f.world
	}
	return familyNote{world, e.charID, familyRepGainPacket(gain, from)}
}

// giveReputationToSenior is FamilyEntry.java giveReputationToSenior. A junior of a higher
// level than its senior gives half.
func (h *socialHub) giveReputationToSenior(e *socialFamilyEntry, gain int32, superSenior bool) (notes []familyNote) {
	senior := h.familyByChar[e.seniorID]
	if senior == nil {
		return nil
	}
	if senior.level < e.level && gain > 0 {
		gain /= 2
	}
	notes = append(notes, h.gainReputation(senior, gain, true, e.name))
	if gain > 0 {
		e.repsToSenior += gain
		e.repChanged = true
	}
	if superSenior {
		if s := h.familyByChar[senior.seniorID]; s != nil {
			notes = append(notes, h.gainReputation(s, gain, true, e.name))
		}
	}
	return notes
}

// familyKillRep gives the seniors their part of a kill.
// Port of server/life/Monster.java giveFamilyRep.
func (s *session) familyKillRep(mobID int32) {
	info, ok := s.srv.data.Mob(mobID)
	if !ok {
		return
	}
	gain := int32(familyRepPerKill)
	if info.Boss {
		gain = familyRepPerBossKill
	}
	if info.HP <= 1 {
		gain = 0 // trash mobs do not count
	}
	hub := s.srv.social()
	hub.mu.Lock()
	var notes []familyNote
	if e := hub.familyByChar[s.player.Char.ID]; e != nil {
		e.seen(s.player.Char)
		notes = hub.giveReputationToSenior(e, gain, true)
	}
	hub.mu.Unlock()
	s.srv.sendFamilyNotes(notes)
}

// familyLevelUp is the family part of client/Character.java levelUp.
func (s *session) familyLevelUp() {
	c := s.player.Char
	hub := s.srv.social()
	hub.mu.Lock()
	var notes []familyNote
	if e := hub.familyByChar[c.ID]; e != nil {
		e.seen(c)
		notes = hub.giveReputationToSenior(e, familyRepPerLevelUp, true)
		if senior := hub.familyByChar[e.seniorID]; senior != nil { // only the direct senior is told
			notes = append(notes, familyNote{s.player.world, senior.charID, familyLevelUpPacket(c.Level, c.Name)})
		}
	}
	hub.mu.Unlock()
	s.srv.sendFamilyNotes(notes)
}
