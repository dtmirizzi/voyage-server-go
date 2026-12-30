package channel

import (
	"encoding/binary"
	"encoding/hex"
	"sync"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

func takeDamageMobRequest(from, element int8, damage, mobID, oid int32, dir int8) *packet.Writer {
	w := request(opcodes.Recv_TAKE_DAMAGE)
	w.WriteInt(123456) // client timestamp
	w.WriteByteInt(int(from))
	w.WriteByteInt(int(element))
	w.WriteInt(damage)
	w.WriteInt(mobID)
	w.WriteInt(oid)
	w.WriteByteInt(int(dir))
	w.WriteZeroBytes(3) // reflect share, guardian, stance (as Voyage-Client sends)
	return w
}

func takeDamageMapRequest(from, element int8, damage int32) *packet.Writer {
	w := request(opcodes.Recv_TAKE_DAMAGE)
	w.WriteInt(123456)
	w.WriteByteInt(int(from))
	w.WriteByteInt(int(element))
	w.WriteInt(damage)
	w.WriteShort(0) // disease
	w.WriteByteInt(0)
	return w
}

func statHPMPHex(hp, mp int32) string {
	b := []byte{0x1f, 0x00, 0x01, 0x00, 0x14, 0x00, 0x00}
	b = binary.LittleEndian.AppendUint16(b, uint16(hp))
	b = binary.LittleEndian.AppendUint16(b, uint16(mp))
	return hex.EncodeToString(b)
}

func damagePlayerMobHex(charID int32, skill int8, dmg, mobID int32, dir int8, fake int32) string {
	w := packet.NewOpcodeWriter(opcodes.Send_DAMAGE_PLAYER)
	w.WriteInt(charID)
	w.WriteByteInt(int(skill))
	w.WriteInt(dmg)
	w.WriteInt(mobID)
	w.WriteByteInt(int(dir))
	w.WriteShort(0)
	w.WriteInt(dmg)
	if fake > 0 {
		w.WriteInt(fake)
	}
	return hex.EncodeToString(w.Bytes())
}

func damagePlayerMapHex(charID int32, skill int8, dmg int32) string {
	w := packet.NewOpcodeWriter(opcodes.Send_DAMAGE_PLAYER)
	w.WriteInt(charID)
	w.WriteByteInt(int(skill))
	w.WriteInt(dmg)
	w.WriteInt(dmg)
	return hex.EncodeToString(w.Bytes())
}

func newCombatFieldMaps() mobMaps {
	field := newMobMap(snailField, snail(100, 0))
	field.m.ReturnMap = int(town)
	field.m.Portals = []*gamemap.Portal{{ID: 0, Name: "sp", Type: gamemap.PortalTypeSpawn, TargetMap: gamemap.MapIDNone}}

	returnTown := newMobMap(town)
	returnTown.m.Town = true
	returnTown.m.ReturnMap = int(town)
	returnTown.m.Portals = []*gamemap.Portal{
		{ID: 0, Name: "sp", Type: gamemap.PortalTypeSpawn, TargetMap: gamemap.MapIDNone},
	}
	return mobMaps{
		snailField: field,
		town:       returnTown,
	}
}

type mobAttackFakeData struct{ fakeData }

func (mobAttackFakeData) Mob(id int32) (MobInfo, bool) {
	if id == 100100 {
		return MobInfo{Level: 1, HP: 15, MP: 50, AttackMP: []int32{10}}, true
	}
	return MobInfo{}, false
}

func TestTakeDamageMobTouchAndBroadcast(t *testing.T) {
	maps := newCombatFieldMaps()
	store := storeOn(snailField, func(p *Player) {
		p.Char.HP, p.Char.MaxHP = 200, 200
		p.Char.MP, p.Char.MaxMP = 100, 100
	})
	ts := startServer(t, store, maps, mobAttackFakeData{}, nil)

	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	spouse.receiveAll(quietPeriod)

	// Mob touch (-1) dealing 37 damage with direction 1.
	evan.send(takeDamageMobRequest(-1, 0, 37, 100100, firstMob, 1))

	// Evan receives exact STAT_CHANGED(enable=true, HP=163, MP=100) and NO DAMAGE_PLAYER echo.
	evan.expect(statHPMPHex(163, 100))
	evan.expectSilence()

	// Spouse on the same map receives exact DAMAGE_PLAYER broadcast.
	spouse.expect(damagePlayerMobHex(200, -1, 37, 100100, 1, 0))
	spouse.expectSilence()

	// Verify server-side HP state via actor inbox.
	hp, err := ask(t.Context(), ts.memberOf(t, 200).session, func(p *Player) int32 { return p.Char.HP })
	if err != nil || hp != 163 {
		t.Fatalf("server HP = (%d, %v), want 163", hp, err)
	}
}

func TestTakeDamageMobAttackDeductsMobMP(t *testing.T) {
	maps := newCombatFieldMaps()
	store := storeOn(snailField, func(p *Player) {
		p.Char.HP, p.Char.MaxHP = 200, 200
		p.Char.MP, p.Char.MaxMP = 100, 100
	})
	ts := startServer(t, store, maps, mobAttackFakeData{}, nil)

	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	spouse.receiveAll(quietPeriod)

	// Attack index 0 (AttackMP[0] == 10) dealing 25 damage.
	evan.send(takeDamageMobRequest(0, 1, 25, 100100, firstMob, -1))
	evan.expect(statHPMPHex(175, 100))
	spouse.expect(damagePlayerMobHex(200, 0, 25, 100100, -1, 0))

	ts.fieldOf(t, snailField, func(f *field) {
		m := f.mob(firstMob)
		if m == nil {
			t.Fatal("mob disappeared")
		}
		if m.mp != 40 {
			t.Fatalf("mob mp = %d, want 40 (50 - 10)", m.mp)
		}
	})
}

func TestTakeDamageIgnoresStaleOrWrongMob(t *testing.T) {
	maps := newCombatFieldMaps()
	store := storeOn(snailField, func(p *Player) {
		p.Char.HP, p.Char.MaxHP = 150, 150
		p.Char.MP, p.Char.MaxMP = 80, 80
	})
	ts := startServer(t, store, maps, mobAttackFakeData{}, nil)

	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	spouse.receiveAll(quietPeriod)

	// Wrong OID and wrong mob template ID must both be ignored.
	evan.send(takeDamageMobRequest(-1, 0, 50, 100100, firstMob+99, 0))
	evan.send(takeDamageMobRequest(-1, 0, 50, 999999, firstMob, 0))
	evan.expectSilence()
	spouse.expectSilence()

	hp, err := ask(t.Context(), ts.memberOf(t, 200).session, func(p *Player) int32 { return p.Char.HP })
	if err != nil || hp != 150 {
		t.Fatalf("server HP changed on stale mob: got %d, want 150", hp)
	}
}

func TestTakeDamageObstacleAndDodge(t *testing.T) {
	maps := newCombatFieldMaps()
	store := storeOn(snailField, func(p *Player) {
		p.Char.HP, p.Char.MaxHP = 120, 120
		p.Char.MP, p.Char.MaxMP = 60, 60
		p.Char.Job = 412 // Night Lord -> Shadow Shifter fake skill = 4020002 + (41-40)*100000 = 4120002
	})
	ts := startServer(t, store, maps, mobAttackFakeData{}, nil)

	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	spouse.receiveAll(quietPeriod)

	// Obstacle damage (-3): no mob fields, reduces HP, short DAMAGE_PLAYER broadcast.
	evan.send(takeDamageMapRequest(-3, 0, 20))
	evan.expect(statHPMPHex(100, 60))
	spouse.expect(damagePlayerMapHex(200, -3, 20))

	// Dodge (-1): HP untouched, no STAT_CHANGED, DAMAGE_PLAYER includes Shadow Shifter fake ID.
	evan.send(takeDamageMobRequest(-1, 0, -1, 100100, firstMob, 1))
	evan.expectSilence()
	spouse.expect(damagePlayerMobHex(200, -1, -1, 100100, 1, 4120002))
}

func TestTakeDamageHiddenGM(t *testing.T) {
	maps := newCombatFieldMaps()
	store := storeOn(snailField, func(p *Player) {
		p.Char.HP, p.Char.MaxHP = 200, 200
		p.Char.MP, p.Char.MaxMP = 100, 100
		if p.Char.ID == 1 {
			p.chat.hidden = true
		}
	})
	ts := startServer(t, store, maps, mobAttackFakeData{}, nil)

	admin, _ := ts.enter(t, 1, 1) // hidden GM (GMLevel=6)
	evan, _ := ts.enter(t, 20, 200)
	admin.receiveAll(quietPeriod)
	evan.receiveAll(quietPeriod)

	admin.send(takeDamageMobRequest(-1, 0, 50, 100100, firstMob, 0))
	// Hidden GM takes no HP damage and non-GM does not receive DAMAGE_PLAYER.
	admin.expectSilence()
	evan.expectSilence()

	hp, err := ask(t.Context(), ts.memberOf(t, 1).session, func(p *Player) int32 { return p.Char.HP })
	if err != nil || hp != 200 {
		t.Fatalf("hidden GM HP = %d, want 200", hp)
	}
}

func TestTakeDamageDeathExpLossAndRevive(t *testing.T) {
	maps := newCombatFieldMaps()
	store := storeOn(snailField, func(p *Player) {
		p.Char.HP, p.Char.MaxHP = 50, 200
		p.Char.MP, p.Char.MaxMP = 100, 100
		p.Char.Level = 10
		p.Char.Job = character.Warrior // non-Beginner -> loses 10% EXP (LUK < 50)
		p.Char.Luk = 10
		p.Char.Exp = 1000
	})
	ts := startServer(t, store, maps, mobAttackFakeData{}, nil)

	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.send(mapLoaded())
	evan.receiveAll(quietPeriod)
	spouse.receiveAll(quietPeriod)

	// Lethal touch (damage 999 > HP 50): clamps HP to 0, deducts 10% of ExpNeededForLevel(10),
	// sends STAT_CHANGED(HP=0, MP=100), STAT_CHANGED(EXP), EnableActions, and DAMAGE_PLAYER to spouse.
	evan.send(takeDamageMobRequest(-1, 0, 999, 100100, firstMob, 1))

	expectedLoss := character.ExpNeededForLevel(10) / 10
	expectedExp := int32(1000) - expectedLoss

	evan.expect(statHPMPHex(0, 100))
	evan.expect(hex.EncodeToString(statChanged(&Player{Char: &character.Character{}}, false, statValue{character.StatExp, expectedExp}).Bytes()))
	evan.expect("cd0000")         // unsitChairInternal: cancelChair(-1)
	evan.expect("1f000100000000") // EnableActions
	evan.expectSilence()

	spouse.expect(damagePlayerMobHex(200, -1, 999, 100100, 1, 0))

	// Member view must reflect dead=true.
	if v := ts.memberOf(t, 200).now.Load(); !v.dead {
		t.Fatal("member view dead = false after lethal damage, want true")
	}

	// Second hit while already at HP=0 must NOT deduct EXP again or re-trigger death.
	evan.send(takeDamageMobRequest(-1, 0, 10, 100100, firstMob, 1))
	evan.expect(statHPMPHex(0, 100))
	evan.expectSilence()
	spouse.expect(damagePlayerMobHex(200, -1, 10, 100100, 1, 0))

	gotExp, err := ask(t.Context(), ts.memberOf(t, 200).session, func(p *Player) int32 { return p.Char.Exp })
	if err != nil || gotExp != expectedExp {
		t.Fatalf("EXP after duplicate lethal hit = %d, want %d", gotExp, expectedExp)
	}

	// Player clicks OK on death modal -> client sends CHANGE_MAP(target=0) -> respawn to ReturnMap (town) with HP=50.
	evan.send(goTo(0, 0, 0))
	pkts, closed := evan.receiveAll(quietPeriod)
	if closed {
		t.Fatal("connection closed on revive")
	}
	wantWarp := warpHex(town, 0, 0, "")
	wantHP := hex.EncodeToString(hpChanged(revivedHP).Bytes())
	var sawWarp, sawHP bool
	for _, pkt := range pkts {
		h := hex.EncodeToString(pkt)
		if h == wantWarp {
			sawWarp = true
		}
		if h == wantHP {
			sawHP = true
		}
	}
	if !sawWarp {
		t.Fatalf("revive did not warp to ReturnMap %d (packets: %v)", town, opsOf(pkts))
	}
	if !sawHP {
		t.Fatalf("revive did not send hpChanged(%d) (packets: %v)", revivedHP, opsOf(pkts))
	}

	// Spouse on the old map sees Evan leave.
	spouse.expect("a100c8000000") // REMOVE_PLAYER_FROM_MAP(200)

	// Verify revived player state: on ReturnMap, HP=50, Stance=0, dead=false.
	st, err := ask(t.Context(), ts.memberOf(t, 200).session, func(p *Player) struct {
		mapID  int32
		hp     int32
		stance int8
	} {
		return struct {
			mapID  int32
			hp     int32
			stance int8
		}{p.Map.ID(), p.Char.HP, p.Stance}
	})
	if err != nil {
		t.Fatalf("ask revived state: %v", err)
	}
	if st.mapID != town || st.hp != revivedHP || st.stance != 0 {
		t.Fatalf("revived state = %+v, want {mapID:%d hp:%d stance:0}", st, town, revivedHP)
	}
	if v := ts.memberOf(t, 200).now.Load(); v.dead {
		t.Fatal("member view dead = true after revive, want false")
	}
}

func TestTakeDamageBeginnerNoExpLoss(t *testing.T) {
	maps := newCombatFieldMaps()
	store := storeOn(snailField, func(p *Player) {
		p.Char.HP, p.Char.MaxHP = 20, 50
		p.Char.MP, p.Char.MaxMP = 20, 50
		p.Char.Job = character.Beginner
		p.Char.Level = 5
		p.Char.Exp = 100
	})
	ts := startServer(t, store, maps, mobAttackFakeData{}, nil)

	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	evan.send(takeDamageMobRequest(-1, 0, 30, 100100, firstMob, 0))
	evan.expect(statHPMPHex(0, 20))
	evan.expect("cd0000")         // unsitChairInternal: cancelChair(-1)
	evan.expect("1f000100000000") // EnableActions (no EXP stat packet)
	evan.expectSilence()

	exp, err := ask(t.Context(), ts.memberOf(t, 200).session, func(p *Player) int32 { return p.Char.Exp })
	if err != nil || exp != 100 {
		t.Fatalf("beginner EXP = %d, want 100", exp)
	}
}

func TestTakeDamageConcurrentRaceClean(t *testing.T) {
	maps := newCombatFieldMaps()
	store := newFakeStore()
	for i := range 5 {
		id := int32(3000 + i)
		idx := i
		store.players[id] = func() *Player {
			p := seedStressPlayer(idx)()
			p.Char.ID, p.Char.AccountID = id, id
			p.Char.MapID, p.Char.SpawnPoint = snailField, 0
			p.Char.HP, p.Char.MaxHP = 100, 100
			p.Char.MP, p.Char.MaxMP = 50, 50
			return p
		}
	}
	ts := startServer(t, store, maps, mobAttackFakeData{}, nil)

	clients := make([]*testClient, 5)
	for i := range 5 {
		id := int32(3000 + i)
		c, _ := ts.enter(t, id, id)
		c.send(mapLoaded())
		clients[i] = c
	}

	var wg sync.WaitGroup
	for i := range 5 {
		c := clients[i]
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for step := range 6 {
				dmg := int32(25)
				if step == 5 {
					c.send(goTo(0, 0, 0)) // revive after lethal hits
				} else {
					c.send(takeDamageMobRequest(-1, 0, dmg, 100100, firstMob, int8(idx%2)))
				}
			}
		}(i)
	}
	wg.Wait()

	for i := range 5 {
		id := int32(3000 + i)
		waitFor(t, func() bool {
			m := ts.memberOf(t, id)
			return m != nil && m.now.Load().mapID == town && !m.now.Load().dead
		})
	}
}

func (ts *testServer) memberOf(t *testing.T, id int32) *member {
	t.Helper()
	ts.mu.Lock()
	defer ts.mu.Unlock()
	m := ts.player(0, id)
	if m == nil {
		t.Fatalf("player %d not online", id)
	}
	return m
}
