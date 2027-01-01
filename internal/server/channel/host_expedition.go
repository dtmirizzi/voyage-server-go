package channel

// Expeditions: the groups that register with an NPC to fight a boss.
// Port of server/expeditions/Expedition.java, and of the expeditions of
// net/server/channel/Channel.java.

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

var _ script.ExpeditionHost = (*npcTalk)(nil)

// expeditionMinutes is getRegistrationMinutes of most types of ExpeditionType.java, and
// ariantMinutes that of the Ariant ones.
const (
	expeditionMinutes = 5 * time.Minute
	ariantMinutes     = 3 * time.Minute
)

func registrationOf(kind string) time.Duration {
	if strings.HasPrefix(kind, "ARIANT") {
		return ariantMinutes
	}
	return expeditionMinutes
}

// expeditionSizes are the least and most members of the types of ExpeditionType.java.
var expeditionSizes = map[string][2]int32{
	"BALROG_EASY": {3, 6}, "BALROG_NORMAL": {6, 30}, "SCARGA": {6, 30}, "SHOWA": {3, 30},
	"ZAKUM": {6, 30}, "HORNTAIL": {6, 30}, "CHAOS_ZAKUM": {6, 30}, "CHAOS_HORNTAIL": {6, 30},
	"ARIANT": {2, 6}, "ARIANT1": {2, 6}, "ARIANT2": {2, 6}, "PINKBEAN": {6, 30}, "CWKPQ": {10, 20},
}

// expeditionBoss tells whether a monster goes into the log: EXPEDITION_BOSSES.
func expeditionBoss(id int32) bool {
	return id >= 8800000 && id <= 8800010 || // Zakum and his arms
		id >= 8810000 && id <= 8810009 || // Horntail's parts
		id >= 9420541 && id <= 9420544 || id >= 9420546 && id <= 9420549 // Targa and Scarlion
}

type expeditionKey struct {
	channel channelKey
	kind    string
}

// expeditions are those of all channels.
type expeditions struct {
	mu  sync.Mutex
	all map[expeditionKey]*expedition
}

// expedition is server/expeditions/Expedition.java. expeditions.mu guards it.
type expedition struct {
	srv              *Server
	key              expeditionKey
	leader           *script.Client
	leaderName       string
	startMap         fieldKey
	members          []script.ExpeditionMember // the leader first
	banned           []script.ExpeditionMember
	props            map[string]string
	registering      bool
	silent           bool
	minSize, maxSize int32
	started          time.Time // when registration ends, and then when it started
	timer            *time.Timer
	bossLog          []string
}

func expeditionNotice(message string) *packet.Writer {
	return serverNoticePacket(6, "[Expedition] "+message)
}

func stopClock() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_STOP_CLOCK)
	w.WriteByteInt(0)
	return w
}

// sendTo sends to a player of the expedition's world, if online.
func (e *expedition) sendTo(id int32, w *packet.Writer) {
	e.srv.mu.Lock()
	defer e.srv.mu.Unlock()
	if m := e.online(id); m != nil {
		m.send(w)
	}
}

// online finds a player of the expedition's world. srv.mu must be held.
func (e *expedition) online(id int32) *member {
	for _, m := range e.srv.players {
		if m.id == id && m.world == e.key.channel.world {
			return m
		}
	}
	return nil
}

// broadcast is broadcastExped.
func (e *expedition) broadcast(w *packet.Writer) {
	for _, one := range e.members {
		e.sendTo(one.ID, w)
	}
}

func (e *expedition) tellGMs(message string) {
	e.srv.mu.Lock()
	defer e.srv.mu.Unlock()
	e.srv.broadcastGM(e.key.channel.world, serverNoticePacket(6, message))
}

func (e *expedition) has(id int32) bool {
	return slices.ContainsFunc(e.members, func(one script.ExpeditionMember) bool { return one.ID == id })
}

// begin is beginRegistration. expeditions.mu must be held.
func (e *expedition) begin(all *expeditions, leader int32) {
	e.registering = true
	wait := registrationOf(e.key.kind)
	e.started = e.srv.now().Add(wait)
	e.sendTo(leader, clockShown(int32(wait/time.Second)))
	if !e.silent {
		notice := expeditionNotice(e.leaderName + " has been declared the expedition captain. Please register for the expedition.")
		e.srv.mu.Lock()
		e.srv.onField(e.startMap, func(o *member, _ *view) {
			if o.id != leader {
				o.send(notice)
			}
		})
		e.srv.mu.Unlock()
		e.sendTo(leader, expeditionNotice("You have become the expedition captain. Gather enough people for your team then talk to the NPC to start."))
	}
	e.timer = e.srv.after(wait, func() {
		all.mu.Lock()
		defer all.mu.Unlock()
		if !e.registering || all.all[e.key] != e {
			return
		}
		delete(all.all, e.key)
		if strings.HasPrefix(e.key.kind, "ARIANT") { // their waiting room has no way out
			e.warpTo(ariantLobbyMap)
		}
		if !e.silent {
			e.srv.mu.Lock()
			e.srv.toField(e.srv.fields[e.startMap], expeditionNotice("The time limit has been reached. Expedition has been disbanded."))
			e.srv.mu.Unlock()
		}
		e.dispose(false)
	})
}

// dispose is dispose. expeditions.mu must be held.
func (e *expedition) dispose(logged bool) {
	e.broadcast(stopClock())
	if e.timer != nil {
		e.timer.Stop()
	}
	if logged && !e.registering {
		e.tellGMs(e.key.kind + " Expedition with leader " + e.leaderName + " finished after " + e.since())
		var names []string
		for _, one := range e.members {
			names = append(names, one.Name)
		}
		e.srv.log.Info("expedition over", "type", e.key.kind, "members", strings.Join(names, ", "), "bosses", strings.Join(e.bossLog, "; "))
	}
}

// since is getTimeString.
func (e *expedition) since() string {
	d := e.srv.now().Sub(e.started)
	return fmt.Sprintf("%d Minutes and %d Seconds", int(d/time.Minute)%60, int(d/time.Second)%60)
}

// start is start.
func (e *expedition) start() {
	e.registering = false
	for _, one := range e.members { // registerExpeditionAttempt, of those who are online
		if m, _ := e.srv.findOnlineByID(e.key.channel.world, one.ID); m != nil {
			e.srv.attemptBoss(one.ID, e.key.kind, true)
		}
	}
	e.broadcast(stopClock())
	if !e.silent {
		e.broadcast(expeditionNotice("The expedition has started! Good luck, brave heroes!"))
	}
	e.started = e.srv.now()
	e.tellGMs("[Expedition] " + e.key.kind + " Expedition started with leader: " + e.leaderName)
}

// add is addMemberInt: 0 if the player is registered now. allowed is addMember's look at
// the boss log: 4 is its no.
func (e *expedition) add(id int32, name string, allowed func() bool) int32 {
	switch {
	case !e.registering:
		return 1
	case e.isBanned(id):
		return 2
	case len(e.members) >= int(e.maxSize):
		return 3
	case allowed != nil && !allowed():
		return 4
	}
	if !e.has(id) {
		e.members = append(e.members, script.ExpeditionMember{ID: id, Name: name})
	}
	e.sendTo(id, clockShown(int32(e.started.Sub(e.srv.now())/time.Second)))
	if !e.silent {
		e.broadcast(expeditionNotice(name + " has joined the expedition!"))
	}
	return 0
}

// remove is removeMember.
func (e *expedition) remove(id int32) bool {
	i := slices.IndexFunc(e.members, func(one script.ExpeditionMember) bool { return one.ID == id })
	if i < 0 {
		return false
	}
	name := e.members[i].Name
	e.members = slices.Delete(e.members, i, i+1)
	e.sendTo(id, stopClock())
	if !e.silent {
		e.broadcast(expeditionNotice(name + " has left the expedition."))
		e.sendTo(id, expeditionNotice("You have left this expedition."))
	}
	return true
}

func (e *expedition) isBanned(id int32) bool {
	return slices.ContainsFunc(e.banned, func(one script.ExpeditionMember) bool { return one.ID == id })
}

// drop is removeMember(int): for one who may not be online, without a word to the others.
func (e *expedition) drop(id int32) {
	e.members = slices.DeleteFunc(e.members, func(one script.ExpeditionMember) bool { return one.ID == id })
	e.sendTo(id, stopClock())
}

// ban is ban.
func (e *expedition) ban(id int32) {
	if e.isBanned(id) {
		return
	}
	banned := script.ExpeditionMember{ID: id}
	if i := slices.IndexFunc(e.members, func(one script.ExpeditionMember) bool { return one.ID == id }); i >= 0 {
		banned = e.members[i]
	}
	e.banned = append(e.banned, banned)
	name := ""
	e.members = slices.DeleteFunc(e.members, func(one script.ExpeditionMember) bool {
		if one.ID == id {
			name = one.Name
		}
		return one.ID == id
	})
	if !e.silent {
		e.broadcast(expeditionNotice(name + " has been banned from the expedition."))
	}
	e.sendTo(id, stopClock())
	if !e.silent {
		e.sendTo(id, expeditionNotice("You have been banned from this expedition."))
	}
	if strings.HasPrefix(e.key.kind, "ARIANT") {
		if m, _ := e.srv.findOnlineByID(e.key.channel.world, id); m != nil {
			e.srv.changeMember(m, func(n *npcTalk) {
				if err := n.s.changeMap(ariantLobbyMap, portalByID(0)); err != nil {
					panic(err)
				}
			})
		}
	}
}

func (t *npcTalk) expeditionKey(kind string) expeditionKey {
	return expeditionKey{channelKey{t.s.player.member.world, t.s.player.member.channel}, kind}
}

// snapshot is the expedition as scripts see it now. expeditions.mu must be held; what the
// scripts call later takes it again.
func (all *expeditions) snapshot(e *expedition, events *channelEvents) *script.Expedition {
	locked := func(f func()) {
		all.mu.Lock()
		defer all.mu.Unlock()
		f()
	}
	view := &script.Expedition{
		Leader:      e.leader,
		Members:     slices.Clone(e.members),
		Banned:      slices.Clone(e.banned),
		Registering: e.registering,
		Refresh: func() (now *script.Expedition) {
			locked(func() { now = all.snapshot(e, events) })
			return now
		},
		Add: func(c *script.Client) (told string) {
			id, name := c.Player.ID(), c.Player.Name()
			locked(func() {
				switch e.add(id, name, func() bool { return e.srv.attemptBoss(id, e.key.kind, false) }) {
				case 1:
					told = "Sorry, this expedition is already underway. Registration is closed!"
				case 2:
					told = "Sorry, you've been banned from this expedition by #b" + e.leaderName + "#k."
				case 3:
					told = "Sorry, this expedition is full!"
				case 4:
					told = "Sorry, you've already reached the quota of attempts for this expedition! Try again another day..."
				default:
					told = "You have registered for the expedition successfully!"
				}
			})
			return told
		},
		AddInt: func(c *script.Client) (code int32) {
			id, name := c.Player.ID(), c.Player.Name()
			locked(func() { code = e.add(id, name, nil) })
			return code
		},
		Ban:                func(id int32) { locked(func() { e.ban(id) }) },
		FinishRegistration: func() { locked(func() { e.registering = false }) },
		Remove:             func(id int32) (was bool) { locked(func() { was = e.remove(id) }); return was },
		Drop:               func(id int32) { locked(func() { e.drop(id) }) },
		Unban: func(id int32) {
			locked(func() {
				e.banned = slices.DeleteFunc(e.banned, func(one script.ExpeditionMember) bool { return one.ID == id })
			})
		},
		ShowClock: func(c *script.Client) {
			locked(func() { e.sendTo(c.Player.ID(), clockShown(int32(e.started.Sub(e.srv.now())/time.Second))) })
		},
		Withdraw: func() {
			locked(func() {
				if all.all[e.key] == e {
					delete(all.all, e.key)
					e.timer.Stop()
				}
			})
		},
		Start: func() { locked(e.start) },
		Property: func(key string) (value string, ok bool) {
			locked(func() { value, ok = e.props[key] })
			return value, ok
		},
		SetProperty: func(key, value string) { locked(func() { e.props[key] = value }) },
		BossKilled: func(id int32) {
			name := "MISSINGNO"
			if game, ok := e.srv.data.(*NPCs); ok {
				name = game.mobName(id)
			}
			locked(func() {
				if expeditionBoss(id) {
					e.bossLog = append(e.bossLog, fmt.Sprintf(">%s was killed after %s - %s\r\n",
						name, e.since(), e.srv.now().Format("15:04:05")))
				}
			})
		},
		Dispose: func(cleared bool) {
			locked(func() {
				if all.all[e.key] == e {
					delete(all.all, e.key)
					e.dispose(cleared)
				}
			})
		},
	}
	if events != nil {
		for _, one := range e.members {
			if c := events.PlayerByID(one.ID); c != nil {
				view.Active = append(view.Active, c)
			}
		}
	}
	return view
}

// Expedition is the channel's expedition of that type, or nil.
func (t *npcTalk) Expedition(kind string) *script.Expedition {
	all, key := &t.s.srv.expeditions, t.expeditionKey(kind)
	events := t.s.srv.eventsOf(key.channel.world, key.channel.channel)
	all.mu.Lock()
	defer all.mu.Unlock()
	if e := all.all[key]; e != nil {
		return all.snapshot(e, events)
	}
	return nil
}

// CreateExpedition has the player lead a new one, and returns 0, 1 if the player has no
// attempts left, or -1 if there is one already. Port of scripting/AbstractPlayerInteraction.java createExpedition.
func (t *npcTalk) CreateExpedition(kind string, silent bool, minPlayers, maxPlayers int32) int32 {
	me := t.s.player
	all, key := &t.s.srv.expeditions, t.expeditionKey(kind)
	events := t.s.srv.eventsOf(key.channel.world, key.channel.channel)
	var leader *script.Client
	if events != nil {
		leader = events.PlayerByID(me.Char.ID)
	}
	if leader == nil {
		leader = t.client
	}
	sizes := expeditionSizes[kind]
	if minPlayers == 0 {
		minPlayers = sizes[0]
		if game, ok := t.s.srv.data.(*NPCs); ok && game.scripts.Settings.SoloExpeditions {
			minPlayers = 1
		}
	}
	if maxPlayers == 0 {
		maxPlayers = sizes[1]
	}
	name := me.Char.Name
	if !t.s.srv.attemptBoss(me.Char.ID, kind, false) {
		return 1
	}
	all.mu.Lock()
	defer all.mu.Unlock()
	if all.all[key] != nil {
		return -1
	}
	e := &expedition{
		srv: t.s.srv, key: key, leader: leader, leaderName: name, startMap: me.field(),
		members: []script.ExpeditionMember{{ID: me.Char.ID, Name: name}}, props: map[string]string{},
		silent: silent, minSize: minPlayers, maxSize: maxPlayers,
	}
	if all.all == nil {
		all.all = map[expeditionKey]*expedition{}
	}
	all.all[key] = e
	e.begin(all, me.Char.ID)
	return 0
}

// EndExpedition disbands it. Port of endExpedition.
func (t *npcTalk) EndExpedition(e *script.Expedition) {
	if e != nil && e.Dispose != nil {
		e.Dispose(true)
	}
}

// warpTo sends the members who are online to a map: warpExpeditionTeam.
func (e *expedition) warpTo(mapID int32) {
	for _, one := range e.members {
		if m, _ := e.srv.findOnlineByID(e.key.channel.world, one.ID); m != nil {
			e.srv.changeMember(m, func(n *npcTalk) {
				if err := n.s.changeMap(mapID, portalByID(0)); err != nil {
					panic(err)
				}
			})
		}
	}
}
