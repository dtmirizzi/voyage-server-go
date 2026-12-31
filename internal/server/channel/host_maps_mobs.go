package channel

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// What scripts do with the monsters of a map.

// Port of constants/id/MobId.java.
const (
	zakumBody     = 8800000
	zakumFirstArm = 8800003
	zakumLastArm  = 8800010
)

func isZakumArm(id int32) bool { return id >= zakumFirstArm && id <= zakumLastArm }

func (f *field) hasZakumArm() bool {
	return slices.ContainsFunc(f.mobs, func(m *mob) bool { return isZakumArm(m.id) })
}

// shielded reports whether a monster cannot be hurt: Zakum's body while it has an arm.
// Port of the start of server/maps/MapleMap.java damageMonster.
func (f *field) shielded(m *mob) bool { return m.id == zakumBody && f.hasZakumArm() }

// armKilled makes Zakum's body real once a player has killed its last arm.
// srv.mu must be held. Port of that part of server/maps/MapleMap.java killMonster.
func (srv *Server) armKilled(f *field, dead *mob) {
	if !isZakumArm(dead.id) || f.hasZakumArm() {
		return
	}
	i := slices.IndexFunc(f.mobs, func(m *mob) bool { return m.id == zakumBody })
	if i < 0 {
		return
	}
	body := f.mobs[i]
	body.fake = false
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_MONSTER) // makeMonsterReal
	w.WriteInt(body.oid)
	w.WriteByteInt(5)
	w.WriteInt(body.id)
	writeMobStatuses(w, body)
	w.WritePos(packet.Point{X: body.at.X, Y: body.at.Y})
	w.WriteByteInt(int(body.at.Stance))
	w.WriteShort(0)
	w.WriteShort(int(body.at.Foothold))
	w.WriteShort(-1)
	w.WriteInt(0)
	srv.toField(f, w)
	srv.giveMob(f, body)
	srv.showBossHP(f, body)
}

// spawnFakeMob shows a monster that cannot be hit.
// Port of tools/PacketCreator.java spawnFakeMonster.
func spawnFakeMob(m *mob) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_MONSTER_CONTROL)
	w.WriteByteInt(1)
	w.WriteInt(m.oid)
	w.WriteByteInt(5)
	w.WriteInt(m.id)
	writeMobStatuses(w, m)
	w.WritePos(packet.Point{X: m.at.X, Y: m.at.Y})
	w.WriteByteInt(int(m.at.Stance))
	w.WriteShort(0)
	w.WriteShort(int(m.at.Foothold))
	w.WriteShort(-2)
	w.WriteByteInt(m.team)
	w.WriteInt(0)
	return w
}

// scriptMob makes a monster that stands on the ground below a place, and comes once.
// Port of server/maps/MapleMap.java getGroundBelow, as spawnMonsterOnGroundBelow uses it.
func (srv *Server) scriptMob(f *field, id int32, at packet.Point) *mob {
	info, ok := srv.data.Mob(id)
	if !ok {
		panic(fmt.Sprintf("there is no monster %d", id))
	}
	if f.land != nil {
		if below, ok := f.land.CalcPointBelow(data.Point{X: int(at.X), Y: int(at.Y) - 14}); ok {
			at = packet.Point{X: int32(below.X), Y: int32(below.Y) - 1}
		}
	}
	return &mob{id: id, info: info, at: standing(at, 0)}
}

// SpawnMonster is MapleMap.java spawnMonsterOnGroundBelow.
func (l *liveMap) SpawnMonster(mobID int32, at script.Point) {
	l.locked(func(srv *Server, f *field) {
		if m := srv.scriptMob(f, mobID, packet.Point{X: at.X, Y: at.Y}); f.add(m) {
			srv.showNewMob(f, m)
		}
	})
}

// SpawnInAir is MapleMap.java spawnMonster.
func (l *liveMap) SpawnInAir(mobID int32, at script.Point) {
	l.locked(func(srv *Server, f *field) {
		m := srv.scriptMob(f, mobID, packet.Point{X: at.X, Y: at.Y})
		m.at = standing(packet.Point{X: at.X, Y: at.Y}, 0)
		if f.add(m) {
			srv.showNewMob(f, m)
		}
	})
}

// SpawnFakeMonster is MapleMap.java spawnFakeMonsterOnGroundBelow, which does not look at
// how full the map is.
func (x *reactorScript) SpawnFakeMonster(id, atX, atY int32) {
	srv := x.s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.addFakeMob(x.f, id, packet.Point{X: atX, Y: atY})
}

// addFakeMob puts a monster that cannot be hit on the map. srv.mu must be held.
func (srv *Server) addFakeMob(f *field, id int32, at packet.Point) {
	m := srv.scriptMob(f, id, at)
	m.fake = true
	f.lastID++
	m.oid, m.hp, m.mp = f.lastID, m.info.HP, m.info.MP
	f.mobs = append(f.mobs, m)
	srv.toField(f, spawnFakeMob(m))
}

// DestroyNPC is scripting/reactor/ReactorActionManager.java destroyNpc.
func (x *reactorScript) DestroyNPC(id int32) {
	if where := x.s.liveMap(x.f.key); where != nil {
		where.DestroyNPC(id)
	}
}

// mapMonitorPeriod is how often server/maps/MapMonitor.java looks at its map.
const mapMonitorPeriod = 5 * time.Second

// CreateMapMonitor is server/maps/MapMonitor.java: once nobody is on the map, its monsters
// and drops go and its reactors start over. Java also opens the named portal; nothing closes
// portals here.
func (x *reactorScript) CreateMapMonitor(mapID int32, _ string) {
	key := x.f.key
	key.mapID = mapID
	where := x.s.liveMap(key)
	if where == nil {
		return
	}
	srv := x.s.srv
	var look func()
	look = func() {
		if len(where.members()) > 0 {
			srv.after(mapMonitorPeriod, look)
			return
		}
		where.KillAllMonsters()
		where.ClearDrops()
		where.ResetReactors()
	}
	srv.after(mapMonitorPeriod, look)
}

// KillAllMonsters is MapleMap.java killAllMonsters.
func (l *liveMap) KillAllMonsters() {
	l.killWhere(func(*mob) bool { return true })
}

// KillAllMonstersNotFriendly is MapleMap.java killAllMonstersNotFriendly.
func (l *liveMap) KillAllMonstersNotFriendly() {
	l.killWhere(func(m *mob) bool { return !m.info.Friendly })
}

// killWhere is killAll. The event of the map hears of the monsters before this returns, as
// in Java.
func (l *liveMap) killWhere(which func(*mob) bool) {
	var heard []func()
	l.locked(func(srv *Server, f *field) { heard = srv.killAll(f, which) })
	for _, hear := range heard {
		hear()
	}
}

// killAll closes the spawn points and removes monsters without a killer. It returns what has
// the event of the field hear of them, to be called without srv.mu, which must be held.
// Port of server/maps/MapleMap.java killAllMonsters and killAllMonstersNotFriendly.
func (srv *Server) killAll(f *field, which func(*mob) bool) (heard []func()) {
	for _, p := range f.points {
		p.denied = true
	}
	for _, m := range slices.Clone(f.mobs) {
		if which(m) {
			if hear := srv.takeMob(f, m); hear != nil {
				heard = append(heard, hear)
			}
		}
	}
	return heard
}

// KillMonsters is MapleMap.java killMonster(int) and killMonsterWithDrops. The script's
// player counts as the killer, where Java takes one on the map, as an event's script does.
func (l *liveMap) KillMonsters(mobID int32, withDrops bool) {
	var f *field
	l.locked(func(_ *Server, found *field) { f = found })
	if f == nil {
		return
	}
	kill := func(s *session) { (&reactorScript{s: s, f: f}).KillMonsters(mobID, withDrops) }
	if l.s != nil {
		kill(l.s)
		return
	}
	if here := l.members(); len(here) > 0 {
		e := newEventPlayer(here[0].session, here[0])
		e.do(func(t *npcTalk) { kill(t.s) })
	}
}

// CloseSpawnPoints is MapleMap.java closeMapSpawnPoints.
func (l *liveMap) CloseSpawnPoints() {
	l.locked(func(_ *Server, f *field) {
		for _, p := range f.points {
			p.denied = true
		}
	})
}

// SetMobGen is MapleMap.java setMobGen.
func (l *liveMap) SetMobGen(mobID int32, on bool) {
	l.locked(func(_ *Server, f *field) {
		for _, p := range f.points {
			if int32(p.life.ID) == mobID {
				p.denied = !on
			}
		}
	})
}

// Reset is MapleMap.java resetMapObjects. Java's difficulty and party quest flag only change
// monsters whose stats are changeable, and LifeFactory makes none so.
func (l *liveMap) Reset(_ int32, _ bool) {
	l.ClearDrops()
	l.KillAllMonsters()
	l.locked(func(srv *Server, f *field) {
		srv.resetReactors(f)
		for _, p := range f.points {
			p.denied = false
		}
		srv.spawnFromData(f, func(mobTime int) bool { return mobTime == mobTimeOnce })
	})
}

// SpawnAll is MapleMap.java spawnAllMonstersFromMapSpawnList. See Reset for its arguments.
func (l *liveMap) SpawnAll(_ int32, _ bool) {
	l.locked(func(srv *Server, f *field) { srv.spawnFromData(f, func(int) bool { return true }) })
}

// spawnFromData adds a monster for the spawns of the map data that are wanted. They are not
// the respawning ones: they are gone once dead. srv.mu must be held.
func (srv *Server) spawnFromData(f *field, wanted func(mobTime int) bool) {
	if f.land == nil {
		return
	}
	for _, life := range f.land.MobSpawns {
		info, ok := srv.data.Mob(int32(life.ID))
		if !ok || !wanted(life.MobTime) {
			continue
		}
		at := packet.Point{X: int32(life.Pos.X), Y: int32(life.Pos.Y)}
		if below, ok := f.land.CalcPointBelow(life.Pos); ok && life.MobTime != mobTimeOnce {
			at = packet.Point{X: int32(below.X), Y: int32(below.Y) - 1}
		}
		m := &mob{id: int32(life.ID), info: info, at: standing(at, life.Foothold), team: life.Team}
		if f.add(m) {
			srv.showNewMob(f, m)
		}
	}
}

// AllowSummonState is MapleMap.java allowSummonState.
func (l *liveMap) AllowSummonState(allowed bool) {
	l.locked(func(_ *Server, f *field) { f.noSummons = !allowed })
}

// InstanceMapRespawn is MapleMap.java instanceMapRespawn.
func (l *liveMap) InstanceMapRespawn() {
	l.locked(func(srv *Server, f *field) {
		now := srv.now()
		srv.refill(f, func(p *spawnPoint) bool { return p.ready(now) })
	})
}

// InstanceMapForceRespawn is MapleMap.java instanceMapForceRespawn: closed places and those
// that are not due count too.
func (l *liveMap) InstanceMapForceRespawn() {
	l.locked(func(srv *Server, f *field) {
		srv.refill(f, func(p *spawnPoint) bool { return p.life.MobTime >= 0 && !p.taken })
	})
}

// refill brings back monsters, in random places, until there are as many as places.
// srv.mu must be held.
func (srv *Server) refill(f *field, ready func(*spawnPoint) bool) {
	if f.noSummons {
		return
	}
	missing, now := len(f.points)-len(f.mobs), srv.now()
	for _, i := range rand.Perm(len(f.points)) {
		if missing <= 0 {
			return
		}
		if p := f.points[i]; ready(p) {
			missing--
			if m := p.mob(now, f.interval); f.add(m) {
				srv.showNewMob(f, m)
			}
		}
	}
}

// Monster skills that scripts have monsters do to themselves: weakenAreaBoss. Only those
// that give a status without more are here, and only these two statuses, which scripts use.
// Port of server/life/MobSkill.java applyEffect, server/life/Monster.java applyMonsterBuff
// and client/status/MonsterStatus.java.
// The guardians of the Monster Carnival use the others.
var mobSkillStatus = map[int32]int32{
	100: statusWAtkUp, 110: statusWAtkUp,
	101: statusMAtkUp, 111: statusMAtkUp,
	102: statusWDefUp, 112: statusWDefUp,
	103: statusMDefUp, 113: statusMDefUp,
	140: statusWeaponImmunity,
	141: statusMagicImmunity,
	150: 0x1,       // PAD gives WATK
	151: 0x4,       // MAD gives MATK
	152: 0x2,       // PDR gives WDEF
	153: 0x8,       // MDR gives MDEF
	154: 0x10,      // ACC
	155: 0x20,      // EVA gives AVOID
	156: 0x40,      // SPEED
	157: 0x4000000, // SEAL_SKILL
}

const statusWeaponImmunity, statusMagicImmunity = 0x40000, 0x80000

// mobStatus is a status that a monster has.
type mobStatus struct {
	bit, x, skill, level int32
	gen                  *int  // of the effect that it is part of
	first                bool  // in the first of the two masks
	reflect              int32 // what one that reflects sends back
}

// mobSkillInfo is what a level of a monster's skill does.
type mobSkillInfo struct {
	x        int32
	duration time.Duration
	happens  bool
}

// mobSkillData is a GameData that knows monsters' skills.
type mobSkillData interface {
	mobSkill(skill, level int32) (mobSkillInfo, bool)
}

func (n *NPCs) mobSkill(skill, level int32) (mobSkillInfo, bool) {
	if d, ok := n.GameData.(mobSkillData); ok {
		return d.mobSkill(skill, level)
	}
	return mobSkillInfo{}, false
}

// Port of server/life/MobSkillFactory.java loadMobSkill. Java divides prop by 100 as a whole
// number, so a skill with less than 100 never happens.
func (a *Assets) mobSkill(skill, level int32) (mobSkillInfo, bool) {
	root := a.read(a.skill, "MobSkill.img")
	if root == nil {
		return mobSkillInfo{}, false
	}
	n := root.ChildByPath(fmt.Sprintf("%d/level/%d", skill, level))
	if n == nil {
		return mobSkillInfo{}, false
	}
	return mobSkillInfo{
		x:        int32(data.GetIntPathDefault("x", n, 1)),
		duration: time.Duration(data.GetIntPathDefault("time", n, 0)) * time.Second,
		happens:  data.GetIntPathDefault("prop", n, 100)/100 >= 1,
	}, true
}

// ApplyMobSkill has a monster of the map get the status of a skill, for as long as the
// skill's level says.
func (l *liveMap) ApplyMobSkill(oid, skill, level int32) {
	d, ok := l.s.srv.data.(mobSkillData)
	if !ok {
		return
	}
	info, ok := d.mobSkill(skill, level)
	bit := mobSkillStatus[skill]
	if !ok || bit == 0 {
		panic(fmt.Sprintf("there is no monster skill %d of level %d", skill, level))
	}
	if !info.happens {
		return
	}
	l.locked(func(srv *Server, f *field) {
		m := f.mob(oid)
		if m == nil {
			return
		}
		srv.giveMobStatus(f, m, mobStatus{bit: bit, x: info.x, skill: skill, level: level, gen: new(int)}, info.duration)
	})
}

// giveMobStatus gives a monster a status for that long. srv.mu must be held.
func (srv *Server) giveMobStatus(f *field, m *mob, status mobStatus, duration time.Duration) {
	srv.putStatuses(f, m, []mobStatus{status})
	srv.after(duration, func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		srv.endEffect(f, m, status.gen)
	})
}

// writeMobStatuses writes a monster's statuses into the packets that show it.
// Port of tools/PacketCreator.java encodeTemporary.
func writeMobStatuses(w *packet.Writer, m *mob) {
	first, second := statusMasks(m.statuses)
	if m.shut() {
		second |= mobShutBit
	}
	w.WriteZeroBytes(8) // the client's mask is four ints, and the statuses are in the last two
	w.WriteInt(first)
	w.WriteInt(second)
	for _, s := range m.statuses {
		writeMobStatus(w, s)
	}
	writeReflect(w, m.statuses)
	if m.shut() {
		w.WriteBool(m.invincible)
		w.WriteBool(m.disabled)
	}
}

// writeMobStatus writes a status of a monster's skill, which has a level, or of a player's.
func writeMobStatus(w *packet.Writer, s mobStatus) {
	w.WriteShort(int(s.x))
	if s.level > 0 {
		w.WriteShort(int(s.skill))
		w.WriteShort(int(s.level))
	} else {
		w.WriteInt(s.skill)
	}
	w.WriteShort(-1)
}

// mobStatusGone takes a status of the second mask away.
func mobStatusGone(oid, bit int32) *packet.Writer { return mobStatusesGone(oid, 0, bit) }
