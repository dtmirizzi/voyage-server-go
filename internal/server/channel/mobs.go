package channel

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/movement"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

// Monsters move in the client of one player on their map, their controller. It sends their
// moves here, and they are passed on to the others.
//
// Everyone on a map sees all of its monsters, as with USE_MAXRANGE in config.yaml.
//
// What players do to them is in mobdamage.go and mobaggro.go.
//
// Their skills are in mobskills.go, their statuses in mobstatus.go.
//
// Not ported yet: monsters of the plife table, and the preference for players over
// bots.

const (
	respawnInterval = 10 * time.Second // RESPAWN_INTERVAL in config.yaml

	mobStance = 5 // of a new monster, in server/life/Monster.java initWithStats

	// The mobTime of a monster that appears once, when the map is loaded.
	mobTimeOnce = -1
)

// MobInfo is what the server needs of a kind of monster.
type MobInfo struct {
	Level, HP, MP int32
	DeathTime     time.Duration // how long it takes to die
	AttackMP      []int32       // what each of its attacks costs
	Exp           int32
	Boss          bool
	CP            int32 // what it gives in the Monster Carnival
	// In Nett's pyramid: whether a blow of CoolDamage or more may count as Cool, with
	// CoolDamageProb percent, and whether a miss takes it away.
	Cool                       bool
	CoolDamage, CoolDamageProb int32
	RemoveOnMiss               bool
	TagColor                   byte // of its HP bar, 0 for none
	TagBackground              byte
	Revives                    []int32       // the monsters that take its place when it has died
	Friendly                   bool          // players protect it, and others attack it
	DropPeriod                 time.Duration // between what a friendly one drops

	// Attack and defense, weapon and magic.
	PADamage, MADamage, PDDamage, MDDamage int32

	Banish *Banish // where it sends players, nil if it does not

	// SelfDestructs is for one that dies of having no more than SelfDestructHP left, in a
	// way of its own.
	SelfDestructs     bool
	SelfDestructHP    int32
	SelfDestructPlays int

	Explodes   bool // what it drops is anyone's, and spread further
	FreeForAll bool // what it drops is anyone's

	Skills []*MobSkill
	Hits   []MobHit // what its attacks do besides damage
	// LoseItems are what its blows knock out of a bag.
	LoseItems []loseItem
	Elements  map[byte]int // how elements fare against it
	// RemoveAfter is after how many seconds it goes away by itself, 0 for never. For one
	// that destroys itself, SelfDestructAfter counts instead.
	RemoveAfter       int32
	HasSelfDestruct   bool
	SelfDestructAfter int32
}

// Banish is where a monster sends players. Port of server/life/LifeFactory.java BanishInfo.
type Banish struct {
	MapID       int32
	Portal, Msg string
}

// Mob returns a kind of monster, and whether it exists.
// Port of server/life/LifeFactory.java getMonsterStats.
func (a *Assets) Mob(id int32) (MobInfo, bool) {
	info, err := a.mobs.get(id, func() (MobInfo, error) {
		root := a.read(a.mob, mobFile(id))
		if root == nil || root.Child("info") == nil {
			return MobInfo{}, errNoMob
		}
		n := root.Child("info")
		get := func(name string) int32 { return int32(data.GetIntConvertPath(name, n, 0)) }
		m := MobInfo{Level: get("level"), HP: get("maxHP"), MP: get("maxMP"), AttackMP: attackMP(root)}
		m.Exp, m.Boss = get("exp"), get("boss") > 0
		m.CP = get("getCP")
		m.Cool, m.CoolDamage, m.CoolDamageProb = n.Child("coolDamage") != nil, get("coolDamage"), get("coolDamageProb")
		m.RemoveOnMiss = get("removeOnMiss") > 0
		m.Friendly = get("damagedByMob") == 1
		m.DropPeriod = time.Duration(get("dropItemPeriod")) * 10 * time.Second
		m.Explodes, m.FreeForAll = get("explosiveReward") > 0, get("publicReward") > 0
		m.PADamage, m.MADamage, m.PDDamage, m.MDDamage = get("PADamage"), get("MADamage"), get("PDDamage"), get("MDDamage")
		if ban := n.Child("ban"); ban != nil {
			m.Banish = &Banish{
				MapID:  int32(data.GetIntPathDefault("banMap/0/field", ban, -1)),
				Portal: data.GetStringPathDefault("banMap/0/portal", ban, "sp"),
				Msg:    data.GetStringPathDefault("banMsg", ban, ""),
			}
		}
		if gauges := a.bossGauges(); m.Boss && gauges != nil && gauges.Child(strconv.Itoa(int(id))) != nil {
			m.TagColor, m.TagBackground = byte(get("hpTagColor")), byte(get("hpTagBgcolor"))
		}
		if revive := n.Child("revive"); revive != nil {
			for _, c := range revive.Children() {
				m.Revives = append(m.Revives, int32(data.GetIntConvert(c, 0)))
			}
		}
		if sd := n.Child("selfDestruction"); sd != nil {
			m.SelfDestructHP = int32(data.GetIntConvertPath("hp", sd, -1))
			m.SelfDestructs = m.SelfDestructHP > -1
			m.SelfDestructPlays = data.GetIntConvertPath("action", sd, 0)
		}
		a.mobCombat(root, &m)
		if lose := n.Child("loseItem"); lose != nil {
			for _, c := range lose.Children() {
				m.LoseItems = append(m.LoseItems, loseItem{
					id:   int32(data.GetIntConvertPath("id", c, 0)),
					prop: int32(data.GetIntConvertPath("prop", c, 0)),
					x:    int32(data.GetIntConvertPath("x", c, 0)),
				})
			}
		}
		// Of one that links to another only the attacks are the other's too, unless it has
		// its own.
		if link := get("link"); link != 0 {
			if other := a.read(a.mob, mobFile(link)); other != nil {
				if theirs := attackMP(other); len(theirs) > len(m.AttackMP) {
					copy(theirs, m.AttackMP)
					m.AttackMP = theirs
				}
			}
		}
		if die := root.Child("die1"); die != nil {
			for _, frame := range die.Children() {
				m.DeathTime += time.Duration(data.GetIntConvertPath("delay", frame, 0)) * time.Millisecond
			}
		}
		return m, nil
	})
	return info, err == nil
}

func mobFile(id int32) string { return fmt.Sprintf("%07d.img", id) }

// attackMP returns what the attacks in a monster's data cost.
func attackMP(root *data.Node) (costs []int32) {
	for i := 1; ; i++ {
		n := root.Child("attack" + strconv.Itoa(i))
		if n == nil {
			return costs
		}
		costs = append(costs, int32(data.GetIntConvertPath("info/conMP", n, 0)))
	}
}

var errNoMob = errors.New("channel: no such monster")

// field is the monsters, drops and reactors of a map on one channel. Server.mu guards all of it.
//
// It is made when the first player comes, and stays: whoever comes back finds the monsters
// where they were. Port of those parts of server/maps/MapleMap.java.
type field struct {
	key      fieldKey
	capacity int // no more than this appear; -1 for any number
	interval time.Duration
	points   []*spawnPoint // those where monsters come back
	mobs     []*mob        // the living ones, in the order they came
	drops    []*drop       // in the order they fell
	mists    []*mist
	mapState // what scripts have changed
	reactors []*reactor
	moving   []movingPart // in the order they were last changed
	land     *gamemap.Map
	lastID   int32

	event    *script.EventInstance // of an instance's map, or nil
	carnival *carnival             // the match on it, or nil
	events   *channelEvents
	boss     *guildBoss // the healer of the guild quest's boss, once a script started it

	lawnOwner int32 // the character that leases the map, 0 for none, see lawn.go
	lawnSeen  time.Time
}

type fieldKey struct {
	world, channel int
	mapID          int32
	instance       int32 // see Server.instanceNumber
}

// spawnPoint is a place where one monster at a time appears.
// Port of server/life/SpawnPoint.java.
type spawnPoint struct {
	life   gamemap.LifeSpawn
	info   MobInfo
	at     packet.Point
	taken  bool
	next   time.Time // not before this
	denied bool      // closed by a script, see MapleMap.java closeMapSpawnPoints
}

// mob is a monster on a map. Port of the fields of server/life/Monster.java that something
// uses yet.
type mob struct {
	puppeted   bool // its controller was last shown it near a puppet
	oid, id    int32
	info       MobInfo
	at         movement.Position
	hp, mp     int32
	team       int
	controller *member     // nil while nobody is there
	angry      bool        // it is after its controller
	point      *spawnPoint // nil for one that does not come back
	fake       bool        // it cannot be hit yet, see host_maps_mobs.go
	statuses   []mobStatus // what skills have done to it
	mobFight
	mobExtra          // what only scripts change, see host_events_objects.go
	hurtBy   []hurt   // the players who hit it, in the order they first did
	anger    []*anger // at them, the worst first

	stolen    bool          // something has been stolen from it
	dropEvery time.Duration // see dropsForFriends, 0 unless a blow makes it start over
	nextDrop  time.Time
}

// loadField makes the field of a map when there is none yet. It may read files, so not while
// holding srv.mu.
// Port of server/maps/MapFactory.java loadLifeFromWz and loadLifeRaw, and of
// server/maps/MapleMap.java addMonsterSpawn.
func (srv *Server) loadField(key fieldKey, m MapHandle) {
	srv.mu.Lock()
	known := srv.fields[key] != nil
	srv.mu.Unlock()
	d := mapData(m)
	if known || d == nil {
		return
	}
	f := &field{
		key: key, land: d, capacity: d.MobCapacity, interval: time.Duration(d.MobInterval) * time.Millisecond,
		lastID: firstObjectID - 1 + int32(len(d.NPCSpawns)), // see gameMap.npcs
	}
	now := srv.now()
	for _, life := range d.MobSpawns {
		info, ok := srv.data.Mob(int32(life.ID))
		if !ok {
			srv.log.Error("no such monster", "map", key.mapID, "monster", life.ID)
			continue
		}
		at := packet.Point{X: int32(life.Pos.X), Y: int32(life.Pos.Y)}
		if life.MobTime == mobTimeOnce { // it starts in the air, and its team is always 0
			f.add(&mob{id: int32(life.ID), info: info, at: standing(at, life.Foothold)})
			continue
		}
		// Java fails to load a map with a monster above nothing; here it starts in the air.
		if below, ok := d.CalcPointBelow(life.Pos); ok {
			at = packet.Point{X: int32(below.X), Y: int32(below.Y) - 1}
		}
		p := &spawnPoint{life: life, info: info, at: at, next: now}
		f.points = append(f.points, p)
		if p.ready(now) {
			f.add(p.mob(now, f.interval))
		}
	}

	srv.addReactors(f, d)
	npcs := srv.addMapLife(f, now)

	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.fields[key] == nil { // someone may have been faster
		defer func() {
			for _, n := range npcs {
				srv.placeNPC(f, n)
			}
		}()
		srv.fields[key] = f
		for _, r := range f.reactors {
			srv.enterState(f, r)
		}
		for _, m := range f.mobs {
			srv.removeAfter(f, m)
		}
	}
}

func (p *Player) field() fieldKey { return fieldKey{p.world, p.channel, p.Map.ID(), p.instance} }

func standing(at packet.Point, foothold int) movement.Position {
	return movement.Position{X: at.X, Y: at.Y, Stance: mobStance, Foothold: int16(foothold)}
}

// Port of server/life/SpawnPoint.java shouldSpawn.
func (p *spawnPoint) ready(now time.Time) bool {
	return !p.denied && p.life.MobTime >= 0 && !p.taken && !p.next.After(now)
}

// mob makes the monster that appears here now. Port of server/life/SpawnPoint.java getMonster.
func (p *spawnPoint) mob(now time.Time, interval time.Duration) *mob {
	p.taken = true
	if p.life.MobTime == 0 {
		p.next = now.Add(interval)
	}
	return &mob{
		id: int32(p.life.ID), info: p.info, at: standing(p.at, p.life.Foothold), team: p.life.Team, point: p,
	}
}

// add puts a new monster on the map, and reports false if the map is full.
func (f *field) add(m *mob) bool {
	if f.capacity != -1 && len(f.mobs) == f.capacity {
		return false
	}
	f.lastID++
	m.oid, m.hp, m.mp = f.lastID, m.info.HP, m.info.MP
	f.mobs = append(f.mobs, m)
	if f.event != nil && !m.info.Friendly {
		f.event.RegisterMonster(m)
	}
	return true
}

func (f *field) mob(oid int32) *mob {
	for _, m := range f.mobs {
		if m.oid == oid {
			return m
		}
	}
	return nil
}

// respawnLoop brings back the monsters of a channel until ctx is done.
// Port of net/server/task/RespawnTask.java and its schedule in net/server/Server.java.
func (srv *Server) respawnLoop(ctx context.Context, ch *world.Channel) {
	ticker, calming := time.NewTicker(srv.timing.respawn), time.NewTicker(angerInterval)
	defer ticker.Stop()
	defer calming.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			srv.updateFields(ch)
		case <-calming.C:
			srv.calmMobs(ch)
		}
	}
}

// Port of server/maps/MapManager.java updateMaps and server/maps/MapleMap.java
// mobMpRecovery. net/server/task/RespawnTask.java has only the channel's own maps updated:
// an event's copy gets no monsters back and no MP, unless the event sees to it.
func (srv *Server) updateFields(ch *world.Channel) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for key, f := range srv.fields {
		if key.world != ch.WorldID() || key.channel != ch.ID() {
			continue
		}
		srv.expireDrops(f)
		if key.instance != 0 {
			continue
		}
		srv.respawnMobs(f)
		for _, m := range f.mobs {
			m.mp = min(m.mp+m.info.Level, m.info.MP)
		}
	}
}

// respawnMobs brings back monsters in random places, if anyone is there. The more players
// there are, up to 6, the more monsters: from 3/4 of the places to all of them.
// Port of server/maps/MapleMap.java respawn, getNumShouldSpawn and spawnMonster.
func (srv *Server) respawnMobs(f *field) {
	players := 0
	srv.onField(f.key, func(*member, *view) { players++ })
	if players == 0 || f.noSummons {
		return
	}
	rate := 0.70 + float64(0.05*float64(min(6, players))) // the conversion rounds it, as Java does
	missing := int(math.Ceil(rate*float64(len(f.points)))) - len(f.mobs)
	if srv.cfg.game().UseEnableFullRespawn {
		missing = len(f.points) - len(f.mobs)
	}
	now := srv.now()
	for _, i := range rand.Perm(len(f.points)) {
		if missing <= 0 {
			return
		}
		p := f.points[i]
		if !p.ready(now) {
			continue
		}
		missing--
		m := p.mob(now, f.interval)
		if !f.add(m) {
			continue // its place stays taken for good, as in Java
		}
		srv.showNewMob(f, m)
	}
}

// showNewMob shows a monster that has just been added.
// Port of server/maps/MapleMap.java spawnMonster and updateBossSpawn.
func (srv *Server) showNewMob(f *field, m *mob) {
	w := spawnMob(m, true)
	srv.onField(f.key, func(o *member, _ *view) { o.send(w) })
	srv.giveMob(f, m)
	srv.showBossHP(f, m)
	srv.dropsForFriends(f, m)
	srv.buffNewMob(f, m)
	srv.removeAfter(f, m)
	srv.seizeLawn(f, m)
}

// removeMob kills a monster without a killer. Its place is free again after its mobTime, or
// once it has died.
// Port of server/maps/MapleMap.java killMonster for no character, and of monsterKilled in
// server/life/SpawnPoint.java.
func (srv *Server) removeMob(f *field, m *mob) {
	if hear := srv.takeMob(f, m); hear != nil {
		go hear() // srv.mu is held
	}
}

// take takes a dead monster off the map, and lets its place have another in time.
func (f *field) take(m *mob, now time.Time) {
	for i, o := range f.mobs {
		if o == m {
			f.mobs = append(f.mobs[:i:i], f.mobs[i+1:]...)
			break
		}
	}
	if m.caller != nil {
		m.caller.called--
	}
	if p := m.point; p != nil {
		wait := m.info.DeathTime
		if p.life.MobTime > 0 {
			wait = time.Duration(p.life.MobTime) * time.Second
		}
		p.taken, p.next = false, now.Add(wait)
	}
}

// showMobs shows a player who entered a map its monsters, and lets it control those that
// nobody does. srv.mu must be held.
// Port of the monsters in server/maps/MapleMap.java sendObjectPlacement.
func (srv *Server) showMobs(p *Player) {
	f := srv.fields[p.field()]
	if f == nil {
		return
	}
	for _, m := range f.mobs {
		if m.fake {
			p.send(spawnFakeMob(m))
			continue
		}
		p.send(spawnMob(m, false))
		srv.giveMob(f, m)
	}
}

// showMobsAgain shows a player whose client has loaded the map its monsters anew, and has it
// control all of them, whoever did before. srv.mu must be held.
// Port of net/server/channel/handlers/PlayerMapTransitionHandler.java.
func (srv *Server) showMobsAgain(p *Player) {
	f := srv.fields[p.field()]
	if f == nil || p.chat.hidden {
		return
	}
	for _, m := range f.mobs {
		mine := m.controller == p.member
		if mine {
			p.send(stopControl(m.oid))
		}
		p.send(killMob(m.oid, 0))
		p.send(killMob(m.oid, 1))
		if mine {
			m.release()
		}
		if m.fake {
			p.send(spawnFakeMob(m))
			continue
		}
		p.send(spawnMob(m, false))
		m.control(p.member, false)
	}
}

// releaseMobs gives the monsters and the NPCs a player controls to others. It must no longer be on the
// field, and srv.mu must be held.
// Port of client/Character.java releaseControlledMonsters.
func (srv *Server) releaseMobs(key fieldKey, m *member) {
	srv.handOverNPCs(key, m)
	f := srv.fields[key]
	if f == nil {
		return
	}
	for _, mob := range f.mobs {
		if mob.controller == m {
			mob.release()
			srv.giveMob(f, mob)
		}
	}
}

// giveMob finds a controller for a monster without one: who controls the fewest, but
// anyone alive before the dead. A hidden game master controls none.
// Port of server/life/Monster.java aggroUpdateController and getNextControllerCandidate.
func (srv *Server) giveMob(f *field, m *mob) {
	if m.controller != nil || m.fake {
		return
	}
	var next *member
	var dead, found bool
	srv.onField(f.key, func(o *member, v *view) {
		if v.hidden {
			return
		}
		if found {
			return
		}
		if nearPuppet(f, m, o) { // a puppet settles it
			next, found = o, true
		} else if next == nil || dead && !v.dead || dead == v.dead && o.mobs < next.mobs {
			next, dead = o, v.dead
		}
	})
	if next != nil {
		m.control(next, false)
	}
}

// control makes a player the controller, whom an angry monster is after.
// Port of server/life/Monster.java aggroSwitchController.
func (m *mob) control(by *member, angry bool) {
	if m.controller == by {
		return
	}
	m.release()
	m.controller, m.angry = by, angry
	by.mobs++
	by.send(controlMob(m))
}

// release takes the monster from its controller. Port of server/life/Monster.java
// aggroRemoveController.
func (m *mob) release() {
	if m.controller == nil {
		return
	}
	m.controller.send(stopControl(m.oid))
	m.controller.mobs--
	m.controller, m.angry = nil, false
}

// handleMoveMob moves a monster as its controller says, and shows it to the others.
//
// The controller gets an answer to every move, or it would let the monster stand still. The
// answer may tell it to use a skill, see mobskills.go. An attack that the monster lacks the MP
// for is not shown to the others.
//
// Port of net/server/channel/handlers/MoveLifeHandler.java handlePacket.
func (s *session) handleMoveMob(p *packet.Reader) error {
	me := s.player
	if !me.mapLoaded { // it may still move those of the map it left
		return nil
	}
	oid, moveID := p.ReadInt(), p.ReadShort()
	flags, act := p.ReadSignedByte(), p.ReadSignedByte()
	target := [2]byte(p.ReadBytes(2)) // of an attack, or a skill and its level
	option := p.ReadShort()
	p.Skip(8 + 1 + 4)
	start := p.ReadPos()
	start.Y += movement.MonsterYOffset
	from := p.Position()
	cmds, pathErr := movement.Parse(p)
	var path []byte
	if pathErr == nil {
		length := p.Position() - from
		p.Seek(from)
		path = p.ReadBytes(length)
	}

	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	f := s.srv.fields[me.field()]
	if f == nil {
		return nil
	}
	m := f.mob(oid)
	if m == nil || m.controller != me.member {
		return nil
	}
	const firstAttack, firstSkill = 24, 42 // Java has no upper bounds, though it means to
	isSkill := act >= firstSkill
	if act < firstAttack {
		target = [2]byte{}
	} else if isSkill {
		s.srv.castMobSkill(f, m, me.member, int32(target[0]), int32(target[1]))
	} else if !m.attack(int(act-firstAttack) / 2) {
		act, option = -1, 0
	}
	var next *MobSkill
	if !isSkill && flags == 0 {
		next = m.nextMobSkill()
	}
	if s.srv.cmds.showMoveLife.Load() { // Port of the log of MoveLifeHandler.java
		s.log.Debug("moved a monster", "monster", m.id, "rawAct", act, "opt", option, "skill", target[0],
			"level", target[1], "allowSkill", !isSkill && flags == 0, "mobMp", m.mp)
	}
	s.send(mobMoveAnswer(m, moveID, next))

	m.at = movement.ApplyOffset(m.at, cmds, movement.MonsterYOffset)
	if errors.Is(pathErr, movement.ErrEmpty) {
		return nil
	}
	if pathErr != nil {
		return pathErr
	}
	w := moveMob(oid, !isSkill && flags == 0, act, target, option, start, path)
	s.srv.othersOnMap(me, func(o *member, _ *view) { o.send(w) })
	return nil
}

// attack pays for one of the monster's attacks, and reports whether it can.
// Port of server/life/Monster.java canUseAttack, of which the cooldown does nothing.
func (m *mob) attack(i int) bool {
	const known = 8 // MonsterInformationProvider.java getMobAttackInfo
	if i >= min(known, len(m.info.AttackMP)) || m.mp < m.info.AttackMP[i] {
		return false
	}
	m.mp -= m.info.AttackMP[i]
	return true
}

// spawnMob shows a monster. A new one fades in.
// Port of tools/PacketCreator.java spawnMonster.
func spawnMob(m *mob, isNew bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_MONSTER)
	writeMob(w, m, isNew)
	return w
}

// controlMob has a client move a monster. It is told if the monster is after the player.
// Port of tools/PacketCreator.java controlMonster.
func controlMob(m *mob) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_MONSTER_CONTROL)
	if m.angry {
		w.WriteByteInt(2)
	} else {
		w.WriteByteInt(1)
	}
	writeMob(w, m, false)
	return w
}

// Port of tools/PacketCreator.java spawnMonsterInternal.
func writeMob(w *packet.Writer, m *mob, isNew bool) {
	w.WriteInt(m.oid)
	if m.controller == nil {
		w.WriteByteInt(5)
	} else {
		w.WriteByteInt(1)
	}
	w.WriteInt(m.id)
	writeMobStatuses(w, m)
	w.WritePos(packet.Point{X: m.at.X, Y: m.at.Y})
	w.WriteByteInt(int(m.at.Stance))
	w.WriteShort(int(m.at.Foothold))
	w.WriteShort(0) // its first foothold, which Java never sets
	if m.parent != nil && m.parent.hp > 0 {
		w.WriteByteInt(-3)
		w.WriteInt(m.parent.oid)
	} else if m.effect > 0 { // encodeParentlessMobSpawnEffect
		w.WriteByteInt(int(m.effect))
		w.WriteInt(0)
	} else if isNew {
		w.WriteByteInt(-2)
	} else {
		w.WriteByteInt(-1)
	}
	w.WriteByteInt(m.team)
	w.WriteInt(0)
}

// Port of tools/PacketCreator.java stopControllingMonster.
func stopControl(oid int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_MONSTER_CONTROL)
	w.WriteByteInt(0)
	w.WriteInt(oid)
	return w
}

// killMob takes a monster away: 0 at once, 1 as it dies.
// Port of tools/PacketCreator.java killMonster.
func killMob(oid int32, animation int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_KILL_MONSTER)
	w.WriteInt(oid)
	w.WriteByteInt(animation)
	return w
}

// mobMoveAnswer lets a controller go on moving a monster, says whether it is after the player,
// and which skill it is to use, if any. Port of tools/PacketCreator.java moveMonsterResponse.
func mobMoveAnswer(m *mob, moveID int16, next *MobSkill) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MOVE_MONSTER_RESPONSE)
	w.WriteInt(m.oid)
	w.WriteShort(int(moveID))
	w.WriteBool(m.angry)
	w.WriteShort(int(m.mp))
	if next == nil {
		w.WriteZeroBytes(2)
	} else {
		w.WriteByteInt(int(next.ID))
		w.WriteByteInt(int(next.Level))
	}
	return w
}

// moveMob shows a monster's path, passed on as its controller sent it.
// Port of tools/PacketCreator.java moveMonster.
func moveMob(oid int32, maySkill bool, act int8, target [2]byte, option int16, start packet.Point, path []byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MOVE_MONSTER)
	w.WriteInt(oid)
	w.WriteByteInt(0)
	w.WriteBool(maySkill)
	w.WriteByteInt(int(act))
	w.WriteBytes(target[:])
	w.WriteShort(int(option))
	w.WritePos(start)
	w.WriteBytes(path)
	return w
}
