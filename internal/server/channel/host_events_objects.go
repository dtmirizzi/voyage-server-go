package channel

// What event scripts do with the reactors, monsters and drops of a map, and with their
// world and its guilds, see script/eventobjects.go.

import (
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

var (
	_ script.ReactorMover     = (*liveMap)(nil)
	_ script.EnvironmentMover = (*liveMap)(nil)
	_ script.MonsterTender    = (*liveMap)(nil)
	_ script.ItemDropper      = (*liveMap)(nil)
	_ script.WorldAnnouncer   = (*liveMap)(nil)
	_ script.BalrogHost       = (*liveMap)(nil)
	_ script.GuildWorld       = (*channelEvents)(nil)
	_ script.WorldControl     = worldControl{}
	_ script.WorldNumbered    = (*channelEvents)(nil)
	_ script.PortalWarper     = (*liveMap)(nil)
	_ script.AliveCounter     = (*liveMap)(nil)
	_ script.MapLeaver        = (*liveMap)(nil)
	_ script.MapSetter        = (*npcTalk)(nil)
	_ script.MapSetter        = (*eventPlayer)(nil)
)

// mobExtra is what only scripts change of a monster. Server.mu guards it.
type mobExtra struct {
	noDrops    bool  // disableDrops
	hpHeld     bool  // setHpHeld: blows land, but take no HP
	barHidden  bool  // setHpBarHidden
	invincible bool  // setShut: blows do nothing to it
	disabled   bool  // setShut: out of sight
	effect     int32 // setSpawnEffect, while it is shown arriving
	healed     int64 // what it has been healed, which its exp is shared over too
	fight      *balrogFight
	// Of Horntail: whole takes what its parts lose, and restores what it is hit for itself.
	restores bool
	whole    *mob
	parent   *mob // it arrives out of this one
}

// mobShutBit is MOB_SHUT_BIT of tools/PacketCreator.java.
const mobShutBit = -1 << 31

func (m *mob) shut() bool { return m.invincible || m.disabled }

// setShut is server/life/Monster.java setShut, with tools/PacketCreator.java monsterShut.
// srv.mu must be held.
func (srv *Server) setShut(f *field, m *mob, invincible, disabled bool) {
	m.invincible, m.disabled = invincible, disabled
	w := ints(opcodes.Send_APPLY_MONSTER_STATUS, m.oid)
	w.WriteLong(0)
	w.WriteInt(0)
	w.WriteInt(mobShutBit)
	w.WriteBool(invincible)
	w.WriteBool(disabled)
	w.WriteShort(0) // delay
	w.WriteByteInt(0)
	srv.toField(f, w)
}

// healMob is server/life/Monster.java heal, and returns what it has healed. srv.mu must be
// held.
func (srv *Server) healMob(f *field, m *mob, hp, mp int32) int32 {
	if m.hp <= 0 {
		return 0
	}
	healed := max(0, min(hp, m.info.HP-m.hp))
	m.hp += healed
	m.mp = min(m.mp+mp, m.info.MP)
	if hp > 0 {
		w := ints(opcodes.Send_DAMAGE_MONSTER, m.oid)
		w.WriteByteInt(0)
		w.WriteInt(-hp)
		w.WriteInt(m.hp)
		w.WriteInt(m.info.HP)
		srv.toField(f, w)
	}
	m.healed += int64(healed)
	return healed
}

// The ids of Horntail in constants/id/MobId.java.
const (
	horntailHeadA    = 8810002
	horntailTail     = 8810009
	deadHorntailMin  = 8810010
	deadHorntailMax  = 8810017
	horntail         = 8810018
	summonHorntail   = 8810026
	horntailIntroFor = time.Second // its removeAfter
)

// SpawnHorntail is MapleMap.java spawnHorntailOnGroundBelow: an animation, out of which
// come the parts that are fought and the whole that has the HP bar.
func (l *liveMap) SpawnHorntail(at script.Point) {
	l.locked(func(srv *Server, f *field) {
		spawn := func(id int32, set func(*mob)) *mob {
			m := srv.scriptMob(f, id, packet.Point{X: at.X, Y: at.Y})
			set(m)
			if f.add(m) {
				srv.showNewMob(f, m)
			}
			return m
		}
		intro := spawn(summonHorntail, func(*mob) {})
		whole := spawn(horntail, func(m *mob) { m.parent, m.restores = intro, true })
		for id := int32(horntailHeadA); id <= horntailTail; id++ {
			spawn(id, func(m *mob) { m.parent, m.whole = intro, whole })
		}
		srv.after(horntailIntroFor, func() {
			var hear func()
			l.locked(func(srv *Server, f *field) {
				if f.mob(intro.oid) == intro {
					hear = srv.takeMob(f, intro)
				}
				intro.hp = -1
			})
			if hear != nil {
				hear()
			}
		})
	})
}

// horntailHurt is what the listeners of Horntail do when one of its monsters is hit.
// srv.mu must be held.
func (srv *Server) horntailHurt(f *field, m *mob, from *Player, damage int32) {
	switch {
	case m.restores && m.hp > 0:
		m.hp += damage
	case m.whole != nil && m.whole.hp > 1:
		// applyFakeDamage, staying alive
		m.whole.hp -= min(damage, m.whole.hp-1)
		m.whole.addHurt(from.Char.ID, int64(damage))
		srv.showBossHP(f, m.whole)
	}
}

// horntailRevived ends Horntail when the last of its parts lies dead: it dies, for who
// killed that part, and the dead parts go. srv.mu must not be held.
// Port of isHorntailDefeated and what killBy in server/life/Monster.java does then.
func (srv *Server) horntailRevived(f *field, m *mob, killer *Player) {
	if m.id < deadHorntailMin || m.id > deadHorntailMax || killer == nil {
		return
	}
	kill := func(p *Player) {
		var rewards []reward
		srv.mu.Lock()
		parts := map[int32]*mob{}
		var whole *mob
		for _, o := range f.mobs {
			switch {
			case o.id >= deadHorntailMin && o.id <= deadHorntailMax:
				parts[o.id] = o
			case o.id == horntail:
				whole = o
			}
		}
		if len(parts) == deadHorntailMax-deadHorntailMin+1 {
			if whole != nil && whole.hp > 0 {
				rewards = srv.killMobBy(f, whole, p, 1, 0)
			}
			for id := int32(deadHorntailMax); id >= deadHorntailMin; id-- {
				rewards = append(rewards, srv.killMobBy(f, parts[id], p, 1, 0)...)
			}
		}
		srv.mu.Unlock()
		for _, r := range rewards {
			r.give()
		}
	}
	if !killer.session.post(kill) {
		killer.session.log.Warn("could not end Horntail: the player is busy", "map", f.key.mapID)
	}
}

// HealMonster is Monster.java heal.
func (l *liveMap) HealMonster(oid, hp, mp int32) {
	l.locked(func(srv *Server, f *field) {
		if m := f.mob(oid); m != nil {
			healed := srv.healMob(f, m, hp, mp)
			if m.fight != nil {
				m.fight.partHealed(m, healed)
			}
			switch {
			case m.restores:
				m.hp -= healed
			case m.whole != nil && m.whole.hp > 0:
				m.whole.hp += healed
			}
		}
	})
}

// SpawnMonsterNoDrops is spawnMonsterOnGroundBelow of a monster after disableDrops.
func (l *liveMap) SpawnMonsterNoDrops(mobID int32, at script.Point) {
	l.locked(func(srv *Server, f *field) {
		m := srv.scriptMob(f, mobID, packet.Point{X: at.X, Y: at.Y})
		m.noDrops = true
		if f.add(m) {
			srv.showNewMob(f, m)
		}
	})
}

// SpawnMonsterWithEffect is MapleMap.java spawnMonsterWithEffect. Nothing comes above
// nothing.
func (l *liveMap) SpawnMonsterWithEffect(mobID, effect int32, at script.Point) {
	l.locked(func(srv *Server, f *field) {
		info, ok := srv.data.Mob(mobID)
		if !ok {
			srv.log.Error("no such monster", "map", f.key.mapID, "monster", mobID)
			return
		}
		if f.land == nil {
			return
		}
		below, ok := f.land.CalcPointBelow(data.Point{X: int(at.X), Y: int(at.Y) - 1})
		if !ok {
			return
		}
		m := &mob{id: mobID, info: info, at: standing(packet.Point{X: int32(below.X), Y: int32(below.Y) - 1}, 0)}
		m.effect = effect
		if f.add(m) {
			srv.showNewMob(f, m)
			m.effect = 0
		}
	})
}

// SetReactorState is Reactor.java setState.
func (l *liveMap) SetReactorState(oid int32, state int8) {
	l.locked(func(_ *Server, f *field) {
		if r := f.reactor(oid); r != nil {
			r.state = state
		}
	})
}

// SetReactorEventState is Reactor.java setEventState.
func (l *liveMap) SetReactorEventState(oid int32, state int8) {
	l.locked(func(_ *Server, f *field) {
		if r := f.reactor(oid); r != nil {
			r.eventState = state
		}
	})
}

// ShuffleReactorObjects is MapleMap.java shuffleReactors(List).
func (l *liveMap) ShuffleReactorObjects(oids []int32) {
	l.locked(func(_ *Server, f *field) {
		var some []*reactor
		var places []packet.Point
		for _, oid := range oids {
			if r := f.reactor(oid); r != nil {
				some, places = append(some, r), append(places, r.at)
			}
		}
		rand.Shuffle(len(places), func(i, j int) { places[i], places[j] = places[j], places[i] })
		for i, r := range some {
			r.at = places[i]
		}
	})
}

// CountAlivePlayers is MapleMap.java countAlivePlayers.
func (l *liveMap) CountAlivePlayers() (n int32) {
	for _, m := range l.members() {
		if !m.now.Load().dead {
			n++
		}
	}
	return n
}

// SetMapID is Character.java setMap(int). The map id that it sets counts only while the
// player is on no map, as in Java, where saving takes that of the map the player is on.
func (t *npcTalk) SetMapID(mapID int32) {
	if me := t.s.player; me.Map == nil {
		me.Char.MapID = mapID
	}
}

// SetMapID is setMap in the player's session.
func (e *eventPlayer) SetMapID(mapID int32) { e.do(func(t *npcTalk) { t.SetMapID(mapID) }) }

// RemovePlayer is MapleMap.java removePlayer, as the others on the map see it: the scripts
// call it for a player who is leaving, whom the server forgets itself.
func (l *liveMap) RemovePlayer(c *script.Client) {
	id := c.Player.ID()
	l.locked(func(srv *Server, _ *field) {
		w := removePlayer(id)
		srv.onField(l.key, func(o *member, _ *view) {
			if o.id != id {
				o.send(w)
			}
		})
	})
}

// MoveEnvironment is MapleMap.java moveEnvironment.
func (l *liveMap) MoveEnvironment(name string, kind int32) {
	l.locked(func(srv *Server, f *field) { srv.movePart(f, name, kind) })
}

// ToggleEnvironment is MapleMap.java toggleEnvironment.
func (l *liveMap) ToggleEnvironment(name string) {
	l.locked(func(srv *Server, f *field) { srv.toggleEnvironment(f, name) })
}

// SpawnItemDrop is MapleMap.java spawnItemDrop.
func (l *liveMap) SpawnItemDrop(from script.Point, owner *script.Client, item script.ItemStack, at script.Point,
	freeForAll, playerDrop bool,
) {
	it := character.NewItem(item.ID, 0, item.Quantity)
	ownerID := owner.Player.ID()
	l.locked(func(srv *Server, f *field) {
		if f.land == nil {
			return
		}
		d := newDrop(it, 0, ownerID, srv.now())
		start := packet.Point{X: from.X, Y: from.Y}
		to := packet.Point{X: at.X, Y: at.Y}
		d.at, d.byPlayer = f.landing(to, to), playerDrop
		if f.land.HasFieldLimit(gamemap.FieldLimitDropLimit) { // disappearingItemDrop
			d.kind = dropGone
			f.lastID++
			d.oid = f.lastID
			srv.onField(f.key, func(o *member, _ *view) { o.send(dropShown(d, o.id, dropVanishes, start, 0, srv.now())) })
			return
		}
		if freeForAll {
			d.kind = dropFree
		}
		srv.addDrop(f, d, start, 0)
	})
}

// DropLootOf is MapleMap.java dropLootOf. What drops is for who it drops for, whose session
// works it out.
func (l *liveMap) DropLootOf(mobID int32, to *script.Client, at script.Point) {
	who := sessionOf(to)
	if who == nil {
		return
	}
	var f *field
	l.locked(func(_ *Server, found *field) { f = found })
	info, ok := l.srv.data.Mob(mobID)
	if f == nil || !ok {
		return
	}
	drop := func(p *Player) {
		loot := &loot{
			srv: p.session.srv, field: f, at: packet.Point{X: at.X, Y: at.Y}, owner: p.Char.ID,
			mob: &mob{id: mobID, info: info}, hurtBy: []*member{p.member},
		}
		loot.drop(p)
	}
	if !who.post(drop) {
		who.log.Warn("could not drop loot: the player is busy", "monster", mobID)
	}
}

// WorldNotice is net/server/world/World.java dropMessage.
func (l *liveMap) WorldNotice(kind int32, message string) {
	l.srv.toWorld(l.key.world, serverNoticePacket(kind, message))
}

func serverNoticePacket(kind int32, message string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SERVERMESSAGE)
	w.WriteByteInt(int(kind))
	w.WriteMapleString(message)
	if kind == 6 { // light blue text ends with an int
		w.WriteInt(0)
	}
	return w
}

// toWorld is net/server/world/World.java broadcastPacket.
func (srv *Server) toWorld(world int, w *packet.Writer) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, m := range srv.players {
		if m.world == world {
			m.send(w)
		}
	}
}

// guildKey is a guild of a world.
type guildKey struct {
	world int
	guild int32
}

// WorldID is the id of the world, for the scripts that change it.
func (ce *channelEvents) WorldID() int32 { return int32(ce.ch.WorldID()) }

// QueueGuild is World.java isGuildQueued and putGuildQueued.
func (ce *channelEvents) QueueGuild(guildID int32) bool {
	_, waiting := ce.srv.events.queued.LoadOrStore(guildKey{ce.ch.WorldID(), guildID}, true)
	return !waiting
}

// UnqueueGuild is removeGuildQueued.
func (ce *channelEvents) UnqueueGuild(guildID int32) {
	ce.srv.events.queued.Delete(guildKey{ce.ch.WorldID(), guildID})
}

// GuildNotice is net/server/guild/Guild.java dropMessage.
func (ce *channelEvents) GuildNotice(guildID int32, message string) {
	hub := ce.srv.social()
	var ids []int32
	hub.mu.Lock()
	if g := hub.guilds[guildID]; g != nil && g.world == ce.ch.WorldID() {
		ids = g.memberIDs()
	}
	hub.mu.Unlock()
	ce.srv.broadcastToIDs(ce.ch.WorldID(), ids, 0, serverNoticePacket(6, message))
}

// worldControl changes a world for the scripts.
type worldControl struct{ srv *Server }

// world finds a world by the events of one of its channels.
func (c worldControl) world(id int32) *channelEvents {
	c.srv.events.mu.Lock()
	defer c.srv.events.mu.Unlock()
	for key, ce := range c.srv.events.channels {
		if key.world == int(id) {
			return ce
		}
	}
	return nil
}

// SetExpRate is net/server/world/World.java setExpRate.
func (c worldControl) SetExpRate(worldID, rate int32) {
	if ce := c.world(worldID); ce != nil {
		w := ce.ch.World()
		rates := w.Rates()
		rates.Exp = int(rate)
		w.SetRates(rates)
	}
}

// BroadcastWorld is World.java broadcastPacket.
func (c worldControl) BroadcastWorld(worldID int32, payload []byte) {
	c.srv.toWorld(int(worldID), rawPacket(payload))
}

// balrogFight is server/life/BalrogFight.java: a body and two claws that are fought, and one
// more monster that stands for all of him, which has the HP bar. Server.mu guards it.
type balrogFight struct {
	l                   *liveMap
	f                   *field
	whole, body         *mob
	parts               []*mob
	heldDamage          int64
	awake, hiding, over bool
	altar               *reactor
	timer               *time.Timer
}

// The values of BalrogFight.java.
const (
	balrogFirstHiding = 100 * time.Second // from his left claw breaking free
	balrogNextHiding  = 90 * time.Second  // from the end of the last one
	balrogAltarWatch  = 200 * time.Millisecond
	balrogAltars      = 3
	altarOut          = 0
	altarLit          = 1
	altarBroken       = 4
	altarExpired      = 5
)

// NewBalrogFight is the constructor of BalrogFight.java.
func (l *liveMap) NewBalrogFight(wholeID, bodyID, rightClawID, sealedClawID int32, at script.Point) script.BalrogFight {
	fight := &balrogFight{l: l}
	l.locked(func(srv *Server, f *field) {
		fight.f = f
		spawn := func(id int32, set func(*mob)) *mob {
			m := srv.scriptMob(f, id, packet.Point{X: at.X, Y: at.Y})
			set(m)
			if f.add(m) {
				srv.showNewMob(f, m)
			}
			return m
		}
		fight.whole = spawn(wholeID, func(m *mob) { m.hpHeld, m.barHidden, m.disabled = true, true, true })
		fight.body = spawn(bodyID, func(m *mob) {
			m.noDrops = true // his treasure is in the next room
			fight.addPart(m)
		})
		spawn(rightClawID, fight.addPart)
		spawn(sealedClawID, func(m *mob) { m.hpHeld = true })
	})
	return fight
}

func (b *balrogFight) addPart(part *mob) {
	part.hpHeld = !b.awake
	part.fight = b
	b.parts = append(b.parts, part)
}

// partDamaged is monsterDamaged of the listener of a part. srv.mu must be held.
func (b *balrogFight) partDamaged(part *mob, from *Player, damage int32) {
	switch {
	case !b.awake:
		b.heldDamage += int64(damage)
	case (!b.hiding || part != b.body) && b.whole.hp > 1:
		// applyFakeDamage, staying alive
		b.whole.hp -= min(damage, b.whole.hp-1)
		b.whole.addHurt(from.Char.ID, int64(damage))
		b.l.srv.showBossHP(b.f, b.whole)
	}
}

// partHealed is monsterHealed. srv.mu must be held.
func (b *balrogFight) partHealed(part *mob, healed int32) {
	if b.awake && part != b.whole && b.whole.hp > 0 {
		b.whole.hp += healed
	}
}

// HeldDamage is getHeldDamage.
func (b *balrogFight) HeldDamage() (held int64) {
	b.l.locked(func(*Server, *field) { held = b.heldDamage })
	return held
}

// AddPart is addPart.
func (b *balrogFight) AddPart(oid int32) {
	b.l.locked(func(_ *Server, f *field) {
		if m := f.mob(oid); m != nil {
			b.addPart(m)
		}
	})
}

// Wake is wake.
func (b *balrogFight) Wake() {
	b.l.locked(func(srv *Server, f *field) {
		b.awake = true
		for _, part := range b.parts {
			part.hpHeld = false
		}
		b.whole.barHidden = false
		srv.toField(f, bossHP(b.whole))
		b.timer = srv.after(balrogFirstHiding, b.hide)
	})
}

// hide is hide: he turns dark to recover, and an altar lights up. Java also has him call
// small Balrogs, with monster skills, which are not ported.
func (b *balrogFight) hide() {
	b.l.locked(func(srv *Server, f *field) {
		if b.over || b.body.hp <= 0 {
			return
		}
		b.hiding = true
		b.body.hpHeld = true
		srv.setShut(f, b.body, false, true)
		srv.setShut(f, b.whole, false, false) // he turns dark...
		srv.setShut(f, b.whole, true, false)  // ...and nothing touches him
		name := "totem" + strconv.Itoa(1+rand.IntN(balrogAltars))
		b.altar = nil
		for _, r := range f.reactors {
			if r.name == name {
				b.altar = r
			}
		}
		if b.altar == nil {
			srv.log.Error("no altar for Balrog", "map", f.key.mapID, "reactor", name)
			return
		}
		srv.resetReactor(f, b.altar, altarLit) // forceHitReactor
		srv.toField(f, reactorHit(b.altar, 0))
		srv.toField(f, serverNoticePacket(6, "Use regular attacks to strike the altar and call Balrog, who is recovering his strength."))
		b.timer = srv.after(balrogAltarWatch, b.watchAltar)
	})
}

// watchAltar is watchAltar.
func (b *balrogFight) watchAltar() {
	b.l.locked(func(srv *Server, f *field) {
		if b.over || !b.hiding {
			return
		}
		switch b.altar.state {
		case altarBroken:
			b.comeBack(srv, f, false)
		case altarExpired, altarOut:
			b.comeBack(srv, f, true)
		default:
			b.timer = srv.after(balrogAltarWatch, b.watchAltar)
		}
	})
}

func (b *balrogFight) comeBack(srv *Server, f *field, recovered bool) {
	if recovered {
		b.partHealed(b.body, srv.healMob(f, b.body, b.body.info.HP-b.body.hp, 0))
		srv.toField(f, bossHP(b.whole))
	}
	srv.setShut(f, b.whole, false, true)
	srv.setShut(f, b.body, false, false)
	b.body.hpHeld = false
	b.hiding = false
	b.timer = srv.after(balrogNextHiding, b.hide)
}

func (b *balrogFight) stop() {
	b.over = true
	if b.timer != nil {
		b.timer.Stop()
	}
}

// Stop is stop: no more hiding.
func (b *balrogFight) Stop() {
	b.l.locked(func(*Server, *field) { b.stop() })
}

// Finish is finish: all three parts are down, and he goes too.
func (b *balrogFight) Finish() {
	var hear func()
	b.l.locked(func(srv *Server, f *field) {
		b.stop()
		b.whole.hurtBy = nil // forgetAttackers
		srv.setShut(f, b.whole, true, false)
		if f.mob(b.whole.oid) == b.whole {
			hear = srv.takeMob(f, b.whole)
		}
	})
	if hear != nil {
		hear()
	}
}
