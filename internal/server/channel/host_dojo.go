package channel

import (
	"math"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The Mu Lung Dojo. Port of the dojo of net/server/channel/Channel.java, and of what
// client/Character.java and the damage handlers do in one.

var (
	_ script.DojoHost     = (*npcTalk)(nil)
	_ script.DojoFighter  = (*npcTalk)(nil)
	_ script.DojoKeeper   = (*npcTalk)(nil)
	_ script.DojoStudent  = (*npcTalk)(nil)
	_ script.ScriptMemory = (*npcTalk)(nil)
	_ script.DojoArena    = (*liveMap)(nil)
)

// From constants/id/MapId.java and MobId.java, and config.yaml.
const (
	dojoSoloBase, dojoPartyBase = 925020000, 925030000
	dojoExit                    = 925020002
	dojoPartyFirst, dojoLast    = 925030100, 925033804

	dojoBossFirst, dojoBossLast = 9300184, 9300215

	dojoSlots        = 20 // 0 to 4 for parties, then 5 to 19 for one player each
	dojoPartySlots   = 5
	dojoEnergyFull   = 10000 // client/Character.java setDojoEnergy
	dojoEnergyAttack = 100   // DOJO_ENERGY_ATK
	dojoEnergyHurt   = 20    // DOJO_ENERGY_DMG

	skillSecretFirst, skillSecondLast = 1010, 1011 // of every kind of beginner
)

// isPqSkillMap and isPqSkill are from constants/game/GameConstants.java: skills that
// a player has in the dojo and the pyramid without having learned them.
func isPqSkillMap(mapID int32) bool {
	return isDojo(mapID) || mapID >= 926010100 && mapID <= 926023500 // Nett's pyramid
}

func isPqSkill(skill int32) bool {
	kind := skill % 10000000
	return skill >= 20000014 && skill <= 20000018 || skill == 10000013 || skill == 20001013 ||
		kind >= 1009 && kind <= 1011 || kind == 1020
}

func isDojo(mapID int32) bool { return mapID >= dojoSoloBase && mapID <= dojoLast }

func isDojoBoss(mobID int32) bool { return mobID >= dojoBossFirst && mobID <= dojoBossLast }

func dojoStageOf(mapID int32) int32 { return mapID / 100 % 100 }

// dojoSlot is Channel.java getDojoSlot.
func dojoSlot(mapID int32) int32 {
	slot := mapID % 100
	if mapID/10000 == 92502 {
		slot += dojoPartySlots
	}
	return slot
}

// dojoChannel is what a channel keeps of its dojos.
type dojoChannel struct {
	used    uint32
	stage   [dojoSlots]int32 // the furthest one cleared
	finish  [dojoSlots]time.Time
	task    [dojoSlots]*time.Timer
	turn    [dojoSlots]int  // tells a stale task from the one that counts
	parties map[int32]int32 // the slot of a party
}

// dojo calls do with the dojos of a channel, holding pq.mu.
func (srv *Server) dojo(where channelKey, do func(*dojoChannel)) {
	srv.pq.mu.Lock()
	defer srv.pq.mu.Unlock()
	d := srv.pq.dojos[where]
	if d == nil {
		if srv.pq.dojos == nil {
			srv.pq.dojos = map[channelKey]*dojoChannel{}
		}
		d = &dojoChannel{parties: map[int32]int32{}}
		srv.pq.dojos[where] = d
	}
	do(d)
}

func (d *dojoChannel) free(slot, party int32) {
	d.used &^= 1 << slot
	if _, ok := d.parties[party]; ok && party != 0 {
		delete(d.parties, party)
		return
	}
	for id, of := range d.parties {
		if of == slot {
			delete(d.parties, id)
			return
		}
	}
}

func (t *npcTalk) here() channelKey { return channelKey{t.p.world, t.p.channel} }

// LookupPartyDojo is Channel.java lookupPartyDojo.
func (t *npcTalk) LookupPartyDojo(partyID int32) int32 {
	slot := int32(-1)
	t.s.srv.dojo(t.here(), func(d *dojoChannel) {
		if s, ok := d.parties[partyID]; ok {
			slot = s
		}
	})
	return slot
}

// IngressDojo is Channel.java ingressDojo.
func (t *npcTalk) IngressDojo(partyDojo bool, party *script.Party, fromStage int32) int32 {
	srv, where := t.s.srv, t.here()
	result := int32(-1)
	srv.dojo(where, func(d *dojoChannel) {
		list, most, base := d.used>>dojoPartySlots, int32(dojoSlots-dojoPartySlots), int32(dojoSoloBase)
		if partyDojo {
			list, most, base = d.used, dojoPartySlots, dojoPartyBase
		}
		slot := int32(0)
		for ; list&1 != 0; list >>= 1 {
			slot++
		}
		if slot >= most {
			return
		}
		mapID := base + 100*(fromStage+1) + slot
		taken := dojoSlot(mapID)
		if party != nil {
			if _, ok := d.parties[party.ID]; ok {
				result = -2
				return
			}
			d.parties[party.ID] = taken
		}
		d.used |= 1 << taken
		d.stage[taken] = -1
		srv.startDojo(where, d, mapID)
		result = slot
	})
	return result
}

// startDojo starts the clock of a dojo. Port of Channel.java startDojoSchedule. pq.mu must
// be held.
func (srv *Server) startDojo(where channelKey, d *dojoChannel, mapID int32) {
	slot, stage := dojoSlot(mapID), dojoStageOf(mapID)
	if stage <= d.stage[slot] {
		return
	}
	minutes := stage/6 + 5
	if stage > 36 {
		minutes = 15
	}
	clock := time.Duration(minutes) * time.Minute
	if d.task[slot] != nil {
		d.task[slot].Stop()
	}
	d.turn[slot]++
	turn := d.turn[slot]
	// TIMES UP shows for 3 seconds before the players are taken out.
	d.task[slot] = srv.after(clock+3*time.Second, func() { srv.dojoTimeUp(where, mapID, turn) })
	d.finish[slot] = srv.now().Add(clock)
}

func (srv *Server) dojoTimeUp(where channelKey, mapID int32, turn int) {
	slot, stage, delta := dojoSlot(mapID), dojoStageOf(mapID), mapID%100
	stale := false
	srv.dojo(where, func(d *dojoChannel) { stale = d.turn[slot] != turn })
	if stale {
		return
	}
	base := int32(dojoSoloBase)
	if slot < dojoPartySlots {
		base = dojoPartyBase
	}
	party := int32(0)
	for i := int32(0); i < 5 && stage+i <= 38; i++ {
		for _, m := range srv.membersOn(fieldKey{where.world, where.channel, base + 100*(stage+i) + delta, 0}) {
			srv.changeMember(m, func(t *npcTalk) {
				if isDojo(t.p.Map.ID()) {
					t.ChangeMap(dojoExit)
				}
			})
			party = srv.partyOf(m.id)
		}
	}
	srv.dojo(where, func(d *dojoChannel) { d.free(slot, party) })
}

// ResetDojoMap is Channel.java resetDojoMap.
func (t *npcTalk) ResetDojoMap(fromMapID int32) {
	maps := int32(2)
	if dojoStageOf(fromMapID) <= 36 {
		maps = 5
	}
	for i := range maps {
		if where, ok := t.s.warpMap(t.s, fromMapID+100*i).(script.MapChanger); ok {
			where.Reset(1, false)
		}
	}
}

// FreeDojoSectionIfEmpty is Channel.java freeDojoSectionIfEmpty.
func (t *npcTalk) FreeDojoSectionIfEmpty(mapID int32) { t.s.srv.freeDojoIfEmpty(t.here(), mapID) }

func (srv *Server) freeDojoIfEmpty(where channelKey, mapID int32) {
	stage, delta := dojoStageOf(mapID), mapID%100
	base := int32(dojoSoloBase)
	if mapID >= dojoPartyBase {
		base = dojoPartyBase
	}
	for i := int32(0); i < 5 && stage+i <= 38; i++ {
		if len(srv.membersOn(fieldKey{where.world, where.channel, base + 100*(stage+i) + delta, 0})) > 0 {
			return
		}
	}
	srv.dojo(where, func(d *dojoChannel) { d.free(dojoSlot(mapID), 0) })
}

// ResetDojo is Channel.java resetDojo.
func (t *npcTalk) ResetDojo(mapID int32) {
	t.s.srv.dojo(t.here(), func(d *dojoChannel) { d.stage[dojoSlot(mapID)] = -1 })
}

// DismissDojoSchedule is Channel.java dismissDojoSchedule.
func (t *npcTalk) DismissDojoSchedule(mapID int32, party *script.Party) {
	slot, id := dojoSlot(mapID), int32(0)
	if party != nil {
		id = party.ID
	}
	t.s.srv.dojo(t.here(), func(d *dojoChannel) {
		if dojoStageOf(mapID) <= d.stage[slot] {
			return
		}
		if d.task[slot] != nil {
			d.task[slot].Stop()
			d.task[slot] = nil
			d.turn[slot]++
		}
		d.free(slot, id)
	})
}

// SetDojoProgress is Channel.java setDojoProgress.
func (t *npcTalk) SetDojoProgress(mapID int32) (further bool) {
	slot, stage := dojoSlot(mapID), dojoStageOf(mapID)
	t.s.srv.dojo(t.here(), func(d *dojoChannel) {
		if further = d.stage[slot] < stage; further {
			d.stage[slot] = stage
		}
	})
	return further
}

// ShowDojoClock is client/Character.java showDojoClock, shown in the rooms of bosses only.
func (t *npcTalk) ShowDojoClock() {
	id := t.p.Map.ID()
	if !isDojo(id) || dojoStageOf(id)%6 == 0 {
		return
	}
	var finish time.Time
	t.s.srv.dojo(t.here(), func(d *dojoChannel) { finish = d.finish[dojoSlot(id)] })
	left := finish.Sub(t.s.srv.now())
	if finish.IsZero() { // Java's is 0, long ago
		left = 0
	}
	t.s.send(clockShown(int32(left / time.Second)))
}

// SpawnDojoMonster is MapleMap.java spawnDojoMonster and spawnMonsterWithEffect.
func (l *liveMap) SpawnDojoMonster(mobID int32, boss bool) {
	l.locked(func(srv *Server, f *field) {
		spots := [...]packet.Point{{X: 140, Y: 0}, {X: 190, Y: 7}, {X: 187, Y: 7}}
		m := srv.scriptMob(f, mobID, spots[srv.random(int32(len(spots)))])
		if !boss {
			m.info.Boss = false
		}
		if f.add(m) {
			srv.showNewMob(f, m)
		}
	})
}

// gainDojoEnergy adds to the energy of a player that is on a dojo map, and shows it.
func (s *session) gainDojoEnergy(amount int32) {
	if !isDojo(s.player.Map.ID()) {
		return
	}
	t := s.npcTalk()
	t.SetDojoEnergy(t.dojoEnergy + amount)
	s.send(dojoEnergyPacket(t.dojoEnergy))
}

// useDojoEnergy is what a secret skill of the dojo does before anything: it takes a full
// bar. Port of the parts of CloseRangeDamageHandler.java and SpecialMoveHandler.java.
func (s *session) useDojoEnergy() {
	s.npcTalk().dojoEnergy = 0
	s.send(dojoEnergyPacket(0))
	s.send(chat.ServerNotice(5, "As you used the secret skill, your energy bar has been reset."))
}

// dojoDamage is what the blows of an attack do to a monster: the Bamboo does at most 30% of
// a dojo boss's HP with each. Port of the part of AbstractDealDamageHandler.java.
func dojoDamage(skill int32, m *mob, t attackTarget) int32 {
	if !isDojoBoss(m.id) || skill%10000000 != skillBamboo {
		return t.total()
	}
	most := int32(math.Ceil(0.3 * float64(m.info.HP)))
	total := int64(0)
	for _, blow := range t.blows {
		if blow < 0 { // a critical one, see total
			blow += math.MaxInt32
		}
		total += int64(min(blow, most))
	}
	return int32(min(total, math.MaxInt32))
}

// The dojo's part of a character, which is stored with it.

func (t *npcTalk) DojoPoints() int32          { return t.p.Char.DojoPoints }
func (t *npcTalk) SetDojoPoints(n int32)      { t.p.Char.DojoPoints = n }
func (t *npcTalk) DojoEnergy() int32          { return t.dojoEnergy }
func (t *npcTalk) SetDojoEnergy(n int32)      { t.dojoEnergy = min(n, dojoEnergyFull) }
func (t *npcTalk) DojoStage() int32           { return t.p.Char.DojoStage }
func (t *npcTalk) SetDojoStage(n int32)       { t.p.Char.DojoStage = n }
func (t *npcTalk) VanquisherStage() int32     { return t.p.Char.VanquisherStage }
func (t *npcTalk) SetVanquisherStage(n int32) { t.p.Char.VanquisherStage = n }
func (t *npcTalk) VanquisherKills() int32     { return t.p.Char.VanquisherKills }
func (t *npcTalk) SetVanquisherKills(n int32) { t.p.Char.VanquisherKills = n }
func (t *npcTalk) FinishedDojoTutorial() bool { return t.p.Char.FinishedDojoTutorial }
func (t *npcTalk) SetFinishedDojoTutorial()   { t.p.Char.FinishedDojoTutorial = true }

// Which map scripts were seen. Like Java's, it is gone with the next channel.

func (t *npcTalk) EnteredScript(name string, mapID int32) {
	if _, ok := t.entered[mapID]; ok {
		return
	}
	if t.entered == nil {
		t.entered = map[int32]string{}
	}
	t.entered[mapID] = name
}

func (t *npcTalk) HasEntered(name string) bool {
	for _, seen := range t.entered {
		if seen == name {
			return true
		}
	}
	return false
}

func (t *npcTalk) HasEnteredMap(name string, mapID int32) bool {
	seen, ok := t.entered[mapID]
	return ok && seen == name
}

func (t *npcTalk) ResetEnteredScript() { delete(t.entered, t.p.Map.ID()) }
