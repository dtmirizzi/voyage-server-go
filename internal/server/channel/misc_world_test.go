package channel

import (
	"math"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/movement"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// miscMobs has monsters and skills with something special about them.
type miscMobs struct{ fakeData }

func (d miscMobs) Mob(id int32) (MobInfo, bool) {
	m, ok := d.fakeData.Mob(id)
	switch id {
	case 9300061: // the Moon Bunny
		m.HP, m.PADamage = 130, 0
	case 9400633:
		m.Banish = &Banish{MapID: 2, Portal: "nowhere", Msg: "Go away."}
	}
	return m, ok
}

func (d miscMobs) SkillEffect(id, level int32) (SkillEffect, bool) {
	switch id {
	case skillAuraOfBeholder:
		return SkillEffect{X: 4, HP: 100, FixDamage: -1}, level > 0
	case 3111002:
		return SkillEffect{WAtk: 100, FixDamage: -1}, true
	}
	return d.fakeData.SkillEffect(id, level)
}

func mobAt(id int32, x int) gamemap.LifeSpawn {
	l := snail(x, 0)
	l.ID = int(id)
	return l
}

// walk is a path to x, y.
func walk(t *testing.T, x, y int16) []byte {
	t.Helper()
	w := packet.NewWriter()
	if err := movement.Encode(w, []movement.Command{movement.AbsoluteMove{Pos: packet.Point{X: int32(x), Y: int32(y)}, Stance: 4, Duration: 100}}); err != nil {
		t.Fatal(err)
	}
	return w.Bytes()
}

// oneNPC is on every map.
type oneNPC struct{ npc mapNPC }

func (n oneNPC) Map(id int32) (MapHandle, error) {
	return mapWithNPCs{newMobMap(id), []mapNPC{n.npc}}, nil
}

func TestNPCsAreMovedByOne(t *testing.T) {
	t.Parallel()
	npc := mapNPC{oid: firstObjectID, id: 9000019, x: 5, y: 90, cy: 99, fh: 7, rx0: -10, rx1: 20}
	maps := oneNPC{npc}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	control := pkt(opcodes.Send_SPAWN_NPC_REQUEST_CONTROLLER, "01", le32(npc.oid), le32(npc.id), "0500"+"6300"+"01"+"0700"+"f6ff"+"1400"+"01")
	evan, got := ts.enter(t, 20, 200)
	if all := strings.Join(hexes(got), " "); !strings.Contains(all, control) {
		t.Errorf("the first one does not control the NPC: %s", all)
	}
	spouse, got := ts.enter(t, 21, 210)
	if all := strings.Join(hexes(got), " "); strings.Contains(all, control) {
		t.Error("the second one controls it too")
	}
	evan.send(mapLoaded())
	spouse.send(mapLoaded())
	evan.receiveAll(quietPeriod)
	spouse.receiveAll(quietPeriod)

	blink := req(opcodes.Recv_NPC_ACTION, npc.oid, []byte{1, 0xFF})
	blinks := pkt(opcodes.Send_NPC_ACTION, le32(npc.oid), "01ff")
	evan.send(blink)
	expectHexes(t, "who controls it", evan, blinks)
	expectHexes(t, "who sees it", spouse, blinks)
	evan.send(req(opcodes.Recv_NPC_ACTION, npc.oid, []byte{1, 2, 3, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0}))
	expectHexes(t, "a longer one", evan, pkt(opcodes.Send_NPC_ACTION, le32(npc.oid), "01020304"))
	spouse.receiveAll(quietPeriod)
	spouse.send(blink)
	spouse.expectSilence()
	evan.send(req(opcodes.Recv_NPC_ACTION, npc.oid+1, []byte{1, 0xFF}))
	evan.expectSilence()

	_ = evan.conn.Close()
	got, _ = spouse.receiveAll(quietPeriod)
	if all := strings.Join(hexes(got), " "); !strings.Contains(all, control) {
		t.Errorf("nobody controls it any more: %s", all)
	}
	spouse.send(blink)
	spouse.expect(blinks)
}

func TestWhatMonstersDo(t *testing.T) {
	t.Parallel()
	m := newMobMap(1, mobAt(100100, 0), mobAt(9300061, 10), mobAt(highDarkstar, 20))
	p := newDuo(t, miscMobs{}, m, nil)
	oid := func(i int32) string { return le32(firstMob + i) }
	hurt := func(i int32, kind string, damage, hp, most int32) string {
		return pkt(opcodes.Send_DAMAGE_MONSTER, oid(i), kind, le32(damage), le32(hp), le32(most))
	}
	dead := func(i int32, how string) string { return pkt(opcodes.Send_KILL_MONSTER, oid(i), how) }

	// Without attack a monster does no harm to another, whatever the client says.
	p.says(t, req(opcodes.Recv_MOB_DAMAGE_MOB, int(firstMob), 0, int(firstMob+9), int8(1), 5), nil, nil)

	// The friend has 130 HP, so a blow is from 0 to 51.
	p.evan.send(req(opcodes.Recv_MOB_DAMAGE_MOB_FRIENDLY, int(firstMob), 0, int(firstMob+1)))
	got, _ := p.spouse.receiveAll(quietPeriod)
	var hp int32
	p.fieldOf(t, 1, func(f *field) { hp = f.mob(firstMob + 1).hp })
	if hp < 130-51 || hexes(got)[0] != hurt(1, "01", 130-hp, hp, 130) {
		t.Errorf("%d HP left, got %v", hp, hexes(got))
	}
	p.evan.receiveAll(quietPeriod)
	p.fieldOf(t, 1, func(f *field) { f.mob(firstMob + 1).hp = 0 })
	p.evan.send(req(opcodes.Recv_MOB_DAMAGE_MOB_FRIENDLY, int(firstMob), 0, int(firstMob+1)))
	got, _ = p.spouse.receiveAll(quietPeriod)
	if all := hexes(got); len(all) != 3 || all[0] != pkt(opcodes.Send_SERVERMESSAGE, "06", mapleString(friendlyDeaths[9300061]), le32(0)) || all[1] != dead(1, "00") && all[1] != dead(1, "01") {
		t.Errorf("the bunny's end: %v", all)
	}
	p.evan.receiveAll(quietPeriod)

	p.says(t, req(opcodes.Recv_MONSTER_BOMB, int(firstMob)), nil, nil) // a snail does not explode
	p.says(t, req(opcodes.Recv_MONSTER_BOMB, int(firstMob+2)),
		[]string{dead(2, "04"), pkt(opcodes.Send_SPAWN_MONSTER_CONTROL, "00", oid(2))}, []string{dead(2, "04")})

	// A snail nobody controls goes to who comes near.
	p.fieldOf(t, 1, func(f *field) { f.mobs[0].release() })
	p.evan.receiveAll(quietPeriod)
	p.evan.send(req(opcodes.Recv_AUTO_AGGRO, int(firstMob)))
	got, _ = p.evan.receiveAll(quietPeriod)
	if len(got) != 1 || !strings.HasPrefix(hexes(got)[0], pkt(opcodes.Send_SPAWN_MONSTER_CONTROL, "02", oid(0))) {
		t.Errorf("who comes near: %v", hexes(got))
	}
	p.spouse.send(req(opcodes.Recv_AUTO_AGGRO, int(firstMob)))
	p.spouse.expectSilence()
}

func TestMobHitsMob(t *testing.T) {
	t.Parallel()
	by := &MobInfo{Level: 50, PADamage: 100, MADamage: 200}
	to := &MobInfo{Level: 1, PDDamage: 20, MDDamage: 10}
	if got := mostMobDamage(by, to, false); got != int32(225*math.Log(80)/math.Log(17)) {
		t.Errorf("at most %d", got)
	}
	if got := mostMobDamage(by, to, true); got != int32(472.5*math.Log(190)/math.Log(12)) {
		t.Errorf("at most %d by magic", got)
	}
	if got := mostMobDamage(&MobInfo{}, &MobInfo{}, true); got != 0 {
		t.Errorf("at most %d by nothing", got)
	}

	p := newDuo(t, strongMobs{}, newMobMap(1, snail(0, 0), snail(10, 0)), nil)
	from, target := int(firstMob), int(firstMob+1)
	p.evan.send(req(opcodes.Recv_MOB_DAMAGE_MOB, from, 0, target, int8(1), 4))
	expectHexes(t, "who sees it", p.spouse, pkt(opcodes.Send_DAMAGE_MONSTER, le32(firstMob+1), "00", le32(4), le32(0), le32(0)))
	p.fieldOf(t, 1, func(f *field) {
		if hp := f.mob(firstMob + 1).hp; hp != 11 {
			t.Errorf("%d HP", hp)
		}
	})
}

type strongMobs struct{ fakeData }

func (d strongMobs) Mob(id int32) (MobInfo, bool) {
	m, ok := d.fakeData.Mob(id)
	m.PADamage = 100
	return m, ok
}

// What the game data says of skills and monsters for these handlers.
func TestMiscData(t *testing.T) {
	t.Parallel()
	assets, err := OpenAssets(assetsDir(t), discard)
	if err != nil {
		t.Fatal(err)
	}
	if n := assets.SkillLevels(1001004); n != 20 {
		t.Errorf("Power Strike has %d levels", n)
	}
	if e, _ := assets.SkillEffect(skillAuraOfBeholder, 1); e.X <= 0 || e.HP <= 0 {
		t.Errorf("Aura of the Beholder: %+v", e)
	}
	if m, _ := assets.Mob(5090001); m.Banish == nil || m.Banish.MapID <= 0 || m.Banish.Msg == "" {
		t.Errorf("5090001 banishes to %+v", m.Banish)
	}
	if m, _ := assets.Mob(100100); m.Banish != nil || m.PADamage <= 0 {
		t.Errorf("a snail: %+v", m)
	}
}

func TestBanish(t *testing.T) {
	t.Parallel()
	p := newDuo(t, miscMobs{}, newMobMap(1, mobAt(9400633, 0)), func(p *Player) { p.Position = packet.Point{X: 50} })
	p.says(t, req(opcodes.Recv_MOB_BANISH_PLAYER, 100100), nil, nil)
	p.evan.send(req(opcodes.Recv_MOB_BANISH_PLAYER, 9400633))
	got, _ := p.evan.receiveAll(quietPeriod)
	if all := hexes(got); len(all) < 2 || all[0] != pkt(opcodes.Send_SERVERMESSAGE, "05", mapleString("Go away.")) || opcodeOf(got[1]) != opcodes.Send_SET_FIELD {
		t.Errorf("got %v", all)
	}
}

func TestPets(t *testing.T) {
	t.Parallel()
	p := newDuo(t, miscGame(t, "testdata", boxItems), newMobMap(1), nil)
	path := walk(t, 30, 40)
	p.says(t, req(opcodes.Recv_MOVE_PET, int64(30), int16(1), int16(2), path), nil,
		[]string{pkt(opcodes.Send_MOVE_PET, evanID, "00", "01000200", hexes([][]byte{path})[0])})
	p.change(t, 200, func(p *Player) {
		if at := p.Pets[0].Position; at.X != 30 || at.Y != 40 {
			t.Errorf("the pet is at %v", at)
		}
	})
	p.says(t, req(opcodes.Recv_MOVE_PET, int64(31), int16(1), int16(2), path), nil, nil) // not out

	chat := pkt(opcodes.Send_PET_CHAT, evanID, "00", "02", "03", mapleString("woof"), "00")
	p.says(t, req(opcodes.Recv_PET_CHAT, 30, 0, int8(2), int8(3), "woof"), []string{chat}, []string{chat})

	// The dice show 0: command 1 works half of the time, and 2 never.
	p.change(t, 200, func(p *Player) { p.Pets[0].Tameness, p.Pets[0].Level = 0, 1 })
	disobeys := pkt(opcodes.Send_PET_COMMAND, evanID, "00", "00", "02", "00", "00")
	p.says(t, req(opcodes.Recv_PET_COMMAND, 30, 0, int8(0), int8(2)), []string{disobeys}, []string{disobeys})
	p.evan.send(req(opcodes.Recv_PET_COMMAND, 30, 0, int8(0), int8(1)))
	obeys := pkt(opcodes.Send_PET_COMMAND, evanID, "00", "00", "01", "01", "00")
	expectHexes(t, "who sees a pet obey", p.spouse, pkt(opcodes.Send_SHOW_FOREIGN_EFFECT, evanID, "040000"),
		pkt(opcodes.Send_PET_COMMAND, evanID, "00", "01", "01", "00"), obeys)
	p.evan.receiveAll(quietPeriod)
	p.change(t, 200, func(p *Player) {
		if pet := p.Pets[0]; pet.Tameness != 2 || pet.Level != 2 {
			t.Errorf("tameness %d, level %d", pet.Tameness, pet.Level)
		}
	})

	p.evan.send(req(opcodes.Recv_PET_EXCLUDE_ITEMS, 30, 0, int8(1), 2000001))
	p.evan.receiveAll(quietPeriod)
	p.change(t, 200, func(p *Player) {
		if e := p.Exclusions[0]; e.PetID != 30 || len(e.Items) != 1 || e.Items[0] != 2000001 {
			t.Errorf("excluded %+v", e)
		}
	})
}

func TestSpawnPet(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	out := func() (ids [3]int32) {
		p.change(t, 200, func(p *Player) {
			for i, pet := range p.Pets {
				if pet != nil {
					ids[i] = pet.ID
				}
			}
		})
		return ids
	}
	spawn := func(slot, lead int8) {
		p.evan.send(req(opcodes.Recv_SPAWN_PET, 0, slot, int8(0), lead))
		p.evan.receiveAll(quietPeriod)
	}
	spawn(1, 0)
	expectHexes(t, "who sees it go", p.spouse, pkt(opcodes.Send_SPAWN_PET, evanID, "00", "00", "00"))
	if got := out(); got != [3]int32{} {
		t.Errorf("out: %v", got)
	}
	spawn(1, 0)
	if got, _ := p.spouse.receiveAll(quietPeriod); len(got) != 1 || !strings.HasPrefix(hexes(got)[0], pkt(opcodes.Send_SPAWN_PET, evanID, "00", "01")) {
		t.Errorf("who sees it come: %v", hexes(got))
	}
	spawn(2, 0) // without the skill it takes the place of the other
	if got := out(); got != [3]int32{31} {
		t.Errorf("out: %v", got)
	}
	p.change(t, 200, func(p *Player) { p.Char.Skills.Change(skillFollowTheLead, character.Skill{Level: 1, Expiration: -1}) })
	spawn(1, 1) // to lead
	if got := out(); got != [3]int32{30, 31} {
		t.Errorf("out: %v", got)
	}
	spawn(1, 0) // away: the other moves up
	if got := out(); got != [3]int32{31} {
		t.Errorf("out: %v", got)
	}
	spawn(3, 0) // no pet
	p.evan.expectSilence()
}

func TestSummons(t *testing.T) {
	t.Parallel()
	p := newDuo(t, miscMobs{}, newMobMap(1, snail(0, 0)), func(p *Player) {
		p.Char.Job, p.Char.HP = 1320, 500
		p.Char.Skills.Change(skillAuraOfBeholder, character.Skill{Level: 1, Expiration: -1})
	})
	p.change(t, 200, func(p *Player) {
		p.misc.summons = []*summon{{oid: 77, skill: skillBeholder, level: 1, hp: 10}, {oid: 78, skill: 3111002, level: 1}}
	})
	path := walk(t, 30, 40)
	p.says(t, req(opcodes.Recv_MOVE_SUMMON, 77, int16(1), int16(2), path), nil,
		[]string{pkt(opcodes.Send_MOVE_SUMMON, evanID, le32(77), "01000200", hexes([][]byte{path})[0])})
	p.says(t, req(opcodes.Recv_MOVE_SUMMON, 79, int16(1), int16(2), path), nil, nil)
	p.says(t, req(opcodes.Recv_DAMAGE_SUMMON, 77, int8(-1), 4, 100100), nil,
		[]string{pkt(opcodes.Send_DAMAGE_SUMMON, evanID, le32(77), "ff", le32(4), le32(100100), "00")})

	p.evan.send(req(opcodes.Recv_SUMMON_ATTACK, 78, 0, int8(4), int8(1), 0, 0, int(firstMob), 0, 0, 0, 0, int16(9), 5))
	got, _ := p.spouse.receiveAll(quietPeriod)
	if all := hexes(got); len(all) == 0 || all[0] != pkt(opcodes.Send_SUMMON_ATTACK, evanID, le32(78), "00", "04", "01", le32(firstMob), "06", le32(5)) {
		t.Errorf("who sees the attack: %v", all)
	}
	p.fieldOf(t, 1, func(f *field) {
		if f.mobs[0].hp != 10 {
			t.Errorf("%d HP", f.mobs[0].hp)
		}
	})
	p.evan.receiveAll(quietPeriod)

	heal := req(opcodes.Recv_BEHOLDER, 77, skillAuraOfBeholder, int8(6))
	p.says(t, heal, []string{pkt(opcodes.Send_STAT_CHANGED, "01", le32(int32(character.StatHP)), le16(600)),
		pkt(opcodes.Send_SHOW_ITEM_GAIN_INCHAT, "02", le32(skillBeholder), "a901")},
		[]string{pkt(opcodes.Send_SHOW_FOREIGN_EFFECT, evanID, "02", le32(skillBeholder), "01"), pkt(opcodes.Send_SUMMON_SKILL, evanID, le32(77), "06")})
	p.says(t, heal, nil, nil) // too soon
}

func TestMagicDamage(t *testing.T) {
	t.Parallel()
	for _, c := range [][3]int32{{100, 100, 81}, {500, 1800, 2268}, {900, 2500, 3155}} {
		if got := maxBaseMagic(c[0], c[1]); got != c[2] {
			t.Errorf("magic %d, int %d: %d", c[0], c[1], got)
		}
	}
}

func TestDragon(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	path := walk(t, 30, 40)
	move := req(opcodes.Recv_MOVE_DRAGON, int16(1), int16(2), path)
	p.says(t, move, nil, []string{pkt(opcodes.Send_MOVE_DRAGON, evanID, "01000200", hexes([][]byte{path})[0])})
	p.change(t, 200, func(p *Player) { p.chat.hidden = true })
	p.says(t, move, nil, nil)
}

func TestRPS(t *testing.T) {
	t.Parallel()
	npc := mapNPC{oid: firstObjectID, id: npcRPS}
	ts := startServer(t, storeOn(1, func(p *Player) { p.Char.Meso = 1500 }), oneNPC{npc}, miscGame(t, "testdata", boxItems), nil)
	evan, _ := ts.enter(t, 20, 200)
	game := func(parts ...string) string { return pkt(opcodes.Send_RPS_GAME, parts...) }
	play := func(parts ...any) []string {
		evan.send(req(opcodes.Recv_RPS_ACTION, parts...))
		got, _ := evan.receiveAll(quietPeriod)
		return hexes(got)
	}
	expect := func(what string, got []string, want ...string) {
		t.Helper()
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s: got %v and not %v", what, got, want)
		}
	}
	if got := play(int8(0)); len(got) != 3 || got[0] != game("09") {
		t.Errorf("start: %v", got)
	}
	// The dice show 0, which 1 beats.
	expect("a draw", play(int8(1), int8(0)), game("0b", "00", "00"))
	expect("a win", play(int8(1), int8(1)), game("0b", "00", "01"))
	expect("go on", play(int8(3)), game("0c"))
	expect("a win", play(int8(1), int8(1)), game("0b", "00", "02"))
	got := play(int8(4))
	if len(got) < 2 || got[len(got)-1] != game("0d") {
		t.Errorf("leave: %v", got)
	}
	ts.change(t, 200, func(p *Player) {
		if n := p.Char.Inventory(character.InventoryEtc).CountByID(rpsCertificate + 1); n != 1 || p.Char.Meso != 500 {
			t.Errorf("%d certificates, %d mesos", n, p.Char.Meso)
		}
	})
	expect("too poor", play(int8(0)), game("06"))
	ts.change(t, 200, func(p *Player) { p.Char.Meso = 1000 })
	play(int8(0))
	expect("a loss", play(int8(1), int8(2)), game("0b", "00", "ff"))
	expect("nothing to go on with", play(int8(3)), game("0d"))
	play(int8(5))
	ts.change(t, 200, func(p *Player) { p.misc.rps = &rpsGame{answering: true} })
	expect("too slow", play(int8(2)), game("0a"))
}

func TestCarnival(t *testing.T) {
	t.Parallel()
	red, blue, second := snail(-50, 0), snail(50, 0), snail(70, 0)
	red.Team, blue.Team, second.Team = 0, 1, 1
	m := newMobMap(1, red, blue, second)
	m.m.Carnival = &gamemap.Carnival{Mobs: []gamemap.CarnivalMob{{ID: 9300127, Cost: 7}, {ID: 9300128, Cost: 50}}, MaxMobs: 2}
	p := newDuo(t, fakeData{}, m, nil)
	refused := func(why string) []string {
		return []string{pkt(opcodes.Send_MONSTER_CARNIVAL_MESSAGE, why), enabled}
	}
	buy := func(tab, n int8) *packet.Writer { return req(opcodes.Recv_MONSTER_CARNIVAL, tab, n) }
	p.says(t, buy(0, 0), refused("01"), nil) // it is in no match
	match := &carnival{}
	p.change(t, 200, func(p *Player) { p.misc.carnival = &carnivalPlayer{match: match, team: 1, cp: 30, total: 40} })
	p.says(t, buy(0, 1), refused("01"), nil)
	p.says(t, buy(0, 9), refused("01"), nil)
	p.says(t, buy(2, 0), refused("01"), nil) // fakeData knows no guardians

	p.evan.send(buy(0, 0))
	got, _ := p.evan.receiveAll(quietPeriod)
	all := strings.Join(hexes(got), " ")
	for _, want := range []string{le32(9300127), pkt(opcodes.Send_MONSTER_CARNIVAL_OBTAINED_CP, le16(23), le16(40)),
		pkt(opcodes.Send_MONSTER_CARNIVAL_SUMMON, "0000", mapleString("Evan"))} {
		if !strings.Contains(all, want) {
			t.Errorf("no %s in %s", want, all)
		}
	}
	p.fieldOf(t, 1, func(f *field) {
		if last := f.mobs[len(f.mobs)-1]; last.id != 9300127 || last.at.X != 50 {
			t.Errorf("a %d at %v", last.id, last.at)
		}
	})
	p.evan.send(buy(0, 0))
	p.evan.receiveAll(quietPeriod)
	p.spouse.receiveAll(quietPeriod)
	p.fieldOf(t, 1, func(f *field) { // Java's getRandomSP: the next place that is not the first
		if last := f.mobs[len(f.mobs)-1]; last.at.X != 70 {
			t.Errorf("the second at %v", last.at)
		}
	})
	p.says(t, buy(0, 0), refused("02"), nil) // two is the most
	p.change(t, 200, func(p *Player) {
		if p.misc.carnival.cp != 16 {
			t.Errorf("%d CP left", p.misc.carnival.cp)
		}
	})
}

func TestAdminCommands(t *testing.T) {
	t.Parallel()
	p := newDuo(t, miscGame(t, "testdata", boxItems), newMobMap(1, snail(0, 0)), nil)
	admin, _ := p.enter(t, 1, 1)
	p.evan.receiveAll(quietPeriod)
	p.spouse.receiveAll(quietPeriod)
	do := func(parts ...any) string {
		admin.send(req(opcodes.Recv_ADMIN_COMMAND, parts...))
		got, _ := admin.receiveAll(quietPeriod)
		return strings.Join(hexes(got), " ")
	}
	expect := func(what, got string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %s in %s", what, w, got)
			}
		}
	}
	p.says(t, req(opcodes.Recv_ADMIN_COMMAND, int8(adminExp), 5), nil, nil) // not for players

	do(int8(adminExp), 5)
	do(int8(adminDropItem), int8(4))
	p.change(t, 1, func(p *Player) {
		if p.Char.Exp != 5 || p.Char.Inventory(character.InventoryEtc).Item(1) != nil {
			t.Errorf("exp %d, item %v", p.Char.Exp, p.Char.Inventory(character.InventoryEtc).Item(1))
		}
	})
	expect("who is here", do(int8(adminWho), int8(0)), mapleString("USERS ON THIS MAP: Evan Spouse Admin "))
	expect("monster HP", do(int8(adminMobHP), 100100), mapleString("MISSINGNO: 15"))
	expect("a warning", do(int8(adminWarn), "spouse", "behave"), pkt(opcodes.Send_ADMIN_RESULT, "1e01"))
	p.spouse.expect(pkt(opcodes.Send_SERVERMESSAGE, "01", mapleString("behave")))
	expect("a warning to nobody", do(int8(adminWarn), "Nobody", "behave"), pkt(opcodes.Send_ADMIN_RESULT, "1e00"))
	expect("the old ban", do(int8(adminBan)), mapleString("Please use !ban <IGN> <Reason>"))
	do(int8(adminSummon), 100101, 3)
	p.fieldOf(t, 1, func(f *field) {
		if len(f.mobs) != 4 {
			t.Errorf("%d monsters", len(f.mobs))
		}
	})
	do(int8(adminKill), 100101, 3) // among the first three are two of them
	p.fieldOf(t, 1, func(f *field) {
		if len(f.mobs) != 2 {
			t.Errorf("%d monsters are left", len(f.mobs))
		}
	})
	do(int8(adminQuestReset), int16(1000))
	p.evan.receiveAll(quietPeriod)
	p.spouse.receiveAll(quietPeriod)

	do(int8(adminSend), "Evan", 2)
	if got := p.mapOf(t, 200); got != 2 {
		t.Errorf("Evan is on map %d", got)
	}
	expect("a block", do(int8(adminBlock), "Nobody", int8(1), -1, "bad"), pkt(opcodes.Send_ADMIN_RESULT, "0601"))
	expect("a block", do(int8(adminBlock), "Linked", int8(1), -1, "bad"), pkt(opcodes.Send_ADMIN_RESULT, "0400"))
	expect("a block", do(int8(adminBlock), "Spouse", int8(1), 3, "bad"), pkt(opcodes.Send_ADMIN_RESULT, "0400"))
	p.store.mu.Lock()
	if b := p.store.misc; len(b.banned) != 1 || b.banned[0] != "Linked" || len(b.blocked) != 1 || b.blocked[0] != 21 {
		t.Errorf("banned %v, blocked %v", b.banned, b.blocked)
	}
	p.store.mu.Unlock()
}

func TestHide(t *testing.T) {
	t.Parallel()
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 210 {
			p.Char.SetGMLevel(3)
		}
	}), mobMaps{1: newMobMap(1, snail(0, 0))}, fakeData{}, nil)
	admin, _ := ts.enter(t, 1, 1)
	evan, _ := ts.enter(t, 20, 200)
	gm, _ := ts.enter(t, 21, 210)
	all := []*testClient{admin, evan, gm}
	clear := func() {
		for _, c := range all {
			c.receiveAll(quietPeriod)
		}
	}
	clear()
	const id = "01000000"
	hide := func(on int8) { admin.send(req(opcodes.Recv_ADMIN_COMMAND, int8(adminHide), on)) }
	hide(1)
	got, _ := evan.receiveAll(quietPeriod)
	if all := hexes(got); len(all) != 2 || all[0] != pkt(opcodes.Send_REMOVE_PLAYER_FROM_MAP, id) || !strings.HasPrefix(all[1], pkt(opcodes.Send_SPAWN_MONSTER_CONTROL)) {
		t.Errorf("a player sees %v", all)
	}
	expectHexes(t, "a game master", gm, pkt(opcodes.Send_GIVE_FOREIGN_BUFF, id, "0000000000000000", "0000000000040000", "0000", le32(0), "0000"))
	clear()

	// Its moves are not for players, nor is it for those who come.
	admin.send(req(opcodes.Recv_MOVE_PLAYER, make([]byte, 9), walk(t, 5, 6)))
	evan.expectSilence()
	if got, _ := gm.receiveAll(quietPeriod); len(got) != 1 {
		t.Errorf("a game master sees %v", hexes(got))
	}
	_ = evan.conn.Close()
	clear()
	evan, got = ts.enter(t, 20, 200)
	all[1] = evan
	for _, h := range hexes(got) {
		if strings.HasPrefix(h, pkt(opcodes.Send_SPAWN_PLAYER, id)) {
			t.Error("a player who comes sees the hidden one")
		}
	}
	clear()
	hide(0)
	if got, _ := evan.receiveAll(quietPeriod); len(got) != 1 || !strings.HasPrefix(hexes(got)[0], pkt(opcodes.Send_SPAWN_PLAYER, id)) {
		t.Errorf("shown again: %v", hexes(got))
	}
}

func TestSpecialPortal(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	p.says(t, req(opcodes.Recv_CHANGE_MAP_SPECIAL, int8(1), "nowhere", int16(0)), []string{enabled}, nil)
}

func TestTeleportRock(t *testing.T) {
	t.Parallel()
	const rock = 2320000
	target := newMobMap(2)
	target.m.ForcedReturnMap = gamemap.MapIDNone
	store := storeOn(1, func(p *Player) { p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(rock, 9, 2)) })
	ts := startServer(t, store, mobMaps{1: newMobMap(1), 2: target}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	left := func() (n int) {
		ts.change(t, 200, func(p *Player) { n = int(p.Char.Inventory(character.InventoryUse).CountByID(rock)) })
		return n
	}
	evan.send(req(opcodes.Recv_USE_TELEPORT_ROCK, int16(8), rock, int8(0), 2))
	evan.expect(enabled) // not in that slot
	evan.send(req(opcodes.Recv_USE_TELEPORT_ROCK, int16(9), rock, int8(0), 100000000))
	evan.receiveAll(quietPeriod)
	if at, n := ts.mapOf(t, 200), left(); at != 1 || n != 2 {
		t.Errorf("to another continent: on map %d, %d left", at, n)
	}
	evan.send(req(opcodes.Recv_USE_TELEPORT_ROCK, int16(9), rock, int8(0), 2))
	evan.receiveAll(quietPeriod)
	if at, n := ts.mapOf(t, 200), left(); at != 2 || n != 1 {
		t.Errorf("on map %d, %d left", at, n)
	}
}

func TestChangeChannel(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	refused := pkt(opcodes.Send_BLOCKED_SERVER, "01")
	change := func(to int8) *packet.Writer { return req(opcodes.Recv_CHANGE_CHANNEL, to-1, 0) }
	p.says(t, change(2), []string{pkt(opcodes.Send_SERVERMESSAGE, "01", mapleString("Channel 2 is currently disabled. Try another channel.")), refused}, nil)
	p.mu.Lock()
	p.open[channelKey{0, 2}] = true
	p.mu.Unlock()
	p.change(t, 200, func(p *Player) {
		p.session.srv.cfg.ChannelAddr = func(string, int, int) (net.IP, int, error) { return net.IPv4(10, 1, 2, 3), 7576, nil }
		p.Char.HP = 0
	})
	p.says(t, change(2), []string{refused}, nil) // the dead stay
	p.change(t, 200, func(p *Player) { p.Char.HP = 10 })
	p.evan.send(change(2))
	got, _ := p.evan.receiveAll(quietPeriod)
	if all := hexes(got); len(all) == 0 || all[len(all)-1] != pkt(opcodes.Send_CHANGE_CHANNEL, "01", "0a010203", le16(7576)) {
		t.Fatalf("got %v", all)
	}
	p.spouse.receiveAll(quietPeriod)
	p.store.mu.Lock()
	if state := p.store.states[20]; state != database.ServerTransition || len(p.store.saves) == 0 {
		t.Errorf("state %v, %d saves", state, len(p.store.saves))
	}
	p.store.mu.Unlock()

	// What the old connection still sends goes nowhere, and the player can come back.
	p.evan.send(req(opcodes.Recv_FACE_EXPRESSION, 3))
	p.evan.send(loggedInRequest(200))
	p.evan.expectSilence()
	_ = p.evan.conn.Close()
	time.Sleep(quietPeriod)
	p.store.mu.Lock()
	state := p.store.states[20]
	p.store.mu.Unlock()
	if state != database.ServerTransition {
		t.Errorf("the state after the old connection is gone: %v", state)
	}
	next := dial(t, p.addr)
	next.send(loggedInRequest(200))
	if got, closed := next.receiveAll(quietPeriod); closed || len(got) == 0 {
		t.Error("the next channel does not let it in")
	}

	p.spouse.send(change(1)) // where it is
	if _, closed := p.spouse.receiveAll(quietPeriod); !closed {
		t.Error("the same channel")
	}
}
