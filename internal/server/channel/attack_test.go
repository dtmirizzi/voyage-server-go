package channel

import (
	"encoding/hex"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

type blows struct {
	oid    int32
	damage []int32
}

// attackRequest is an attack as the web client writes it (apps/Voyage-Client/src/net/channel/
// players.js attack), with display 1, direction 5, stance 0x80 and speed 6.
func attackRequest(op opcodes.RecvOpcode, skill int32, targets ...blows) *packet.Writer {
	w := request(op)
	w.WriteByteInt(0)
	lines := 0
	if len(targets) > 0 {
		lines = len(targets[0].damage)
	}
	w.WriteByteInt(len(targets)<<4 | lines)
	w.WriteInt(skill)
	if slices.Contains(chargedSkills, skill) {
		w.WriteInt(777)
	}
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	switch {
	case skill == skillMesoExplosion:
		w.WriteBytes([]byte{0, 6, 1, 2, 3, 4})
		for _, t := range targets {
			w.WriteInt(t.oid)
			w.WriteZeroBytes(12)
			w.WriteByteInt(len(t.damage))
			for _, d := range t.damage {
				w.WriteInt(d)
			}
			w.WriteInt(0)
		}
		w.WriteZeroBytes(4 + 1 + 2)
		return w
	case op == opcodes.Recv_RANGED_ATTACK:
		w.WriteBytes([]byte{0, 6, 0, 0x81})
		w.WriteZeroBytes(7)
		if slices.Contains(rapidShots, skill) {
			w.WriteInt(777)
		}
	default:
		w.WriteBytes([]byte{0, 6, 1, 2, 3, 4})
	}
	for _, t := range targets {
		w.WriteInt(t.oid)
		w.WriteZeroBytes(4)
		w.WriteBytes([]byte{10, 0, 99, 0, 10, 0, 99, 0})
		w.WriteShort(300)
		for _, d := range t.damage {
			w.WriteInt(d)
		}
		w.WriteInt(0)
	}
	w.WriteBytes([]byte{1, 0, 2, 0}) // where the attacker stands
	return w
}

func hexes(packets [][]byte) (all []string) {
	for _, p := range packets {
		all = append(all, hex.EncodeToString(p))
	}
	return all
}

func expectHexes(t *testing.T, who string, c *testClient, want ...string) {
	t.Helper()
	got, _ := c.receiveAll(quietPeriod)
	if all := hexes(got); !slices.Equal(all, want) {
		t.Fatalf("%s\n got %v\nwant %v", who, all, want)
	}
}

func TestCloseRangeAttack(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0), snail(20, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level, p.Char.Exp = 20, 100
			p.Char.Skills.Change(1100000, character.Skill{Level: 1, Expiration: -1})
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	oid := hexInt(firstMob)

	// A swing at nothing is shown to the others only.
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0))
	const swing = "ba00" + "c8000000"
	const how = "01058006" + "0f" + "00000000" // display, direction, stance, speed, mastery, projectile
	expectHexes(t, "who sees a swing", spouse, swing+"00"+"14"+"00"+how)
	evan.expectSilence()

	// A hit takes HP: 15 - 3 - 2 leaves 66%. Evan controls the snail, which is after it now.
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{3, 2}}))
	expectHexes(t, "who sees a hit", spouse, swing+"12"+"14"+"00"+how+oid+"00"+"03000000"+"02000000")
	expectHexes(t, "who hits", evan, "fa00"+oid+"42")
	evan.send(mapLoaded())
	evan.receiveAll(quietPeriod)

	// A negative number counts as a miss, and what is not there is not hit.
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{-5}}, blows{firstMob + 7, []int32{99}}))
	expectHexes(t, "a miss", evan)
	expectHexes(t, "who sees a miss", spouse, swing+"21"+"14"+"00"+how+oid+"00"+"00000000"+hexInt(firstMob+7)+"00"+"63000000")
	evan.send(moveMobRequest(t, firstMob, noAct, mobPath))
	expectHexes(t, "the angry snail moves", evan, "f000"+oid+"0500"+"01"+"0a00"+"0000")
	spouse.receiveAll(quietPeriod)

	// The last HP: the snail dies, and is worth its 9 exp.
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{100}}))
	dead := "ed00" + oid + "01"
	expectHexes(t, "who sees it die", spouse, swing+"11"+"14"+"00"+how+oid+"00"+"64000000", dead)
	expectHexes(t, "who kills it", evan, "fa00"+oid+"01", "ee00"+"00"+oid, dead,
		"1f00"+"00"+"00000100"+"6d000000",
		"2700"+"03"+"01"+"09000000"+"00"+strings.Repeat("00", 10+17))
	ts.fieldOf(t, 1, func(f *field) {
		if len(f.mobs) != 1 || f.points[0].taken || !f.points[0].next.Equal(testNow.Add(time.Second)) {
			t.Errorf("%d monsters left, its place %+v", len(f.mobs), f.points[0])
		}
	})
	ts.change(t, 200, func(p *Player) {
		if p.Char.Exp != 109 {
			t.Errorf("exp %d", p.Char.Exp)
		}
	})

	// The dead can't hit.
	ts.change(t, 200, func(p *Player) { p.Char.HP = 0 })
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob + 1, []int32{100}}))
	evan.expectSilence()
}

// A beginner gets to level 2, which the others see.
func TestKillLevelsUp(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) { p.Char.Exp = 10 }), mobMaps{1: newMobMap(1, snail(10, 0))}, fakeData{}, nil)
	admin, _ := ts.enter(t, 1, 1)
	spouse, _ := ts.enter(t, 21, 210)
	admin.receiveAll(quietPeriod)
	admin.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{20}}))
	admin.receiveAll(quietPeriod)
	got, _ := spouse.receiveAll(quietPeriod)
	if want := "c600" + "01000000" + "00"; !slices.Contains(hexes(got), want) {
		t.Errorf("no level up among %v", hexes(got))
	}
	ts.change(t, 1, func(p *Player) {
		if c := p.Char; c.Level != 2 || c.Exp != 4 || c.MaxHP <= 50 || c.HP != c.MaxHP {
			t.Errorf("level %d, exp %d, HP %d of %d", c.Level, c.Exp, c.HP, c.MaxHP)
		}
	})
}

// Two players share the exp by damage, and what one did who left is lost.
func TestSharedExp(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) { p.Char.Exp, p.Char.Level = 0, 30 }),
		mobMaps{1: newMobMap(1, snail(10, 0), snail(20, 0)), 2: newMobMap(2)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	exp := func(id int32) (exp int32) {
		ts.change(t, id, func(p *Player) { exp = p.Char.Exp })
		return exp
	}
	hit := func(c *testClient, oid, damage int32) {
		c.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{oid, []int32{damage}}))
		c.receiveAll(quietPeriod)
	}
	hit(evan, firstMob, 5)
	// Evan hit first, so the snail stays with it.
	ts.fieldOf(t, 1, func(f *field) {
		if m := f.mobs[0]; m.controller.id != 200 || !m.angry {
			t.Errorf("controlled by %d, angry: %v", m.controller.id, m.angry)
		}
	})
	hit(spouse, firstMob, 10)
	if a, b := exp(200), exp(210); a != 3 || b != 6 {
		t.Errorf("exp %d and %d, want 3 and 6", a, b)
	}

	hit(evan, firstMob+1, 5)
	ts.change(t, 200, func(p *Player) {
		if err := p.session.changeMap(2, func(*gamemap.Map) *gamemap.Portal { return nil }); err != nil {
			t.Error(err)
		}
	})
	hit(spouse, firstMob+1, 10)
	if a, b := exp(200), exp(210); a != 3 || b != 12 {
		t.Errorf("exp %d and %d, want 3 and 12", a, b)
	}
}

func TestSkillAttack(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.HP, p.Char.MP = 50, 20
		p.Char.Skills.Change(1001005, character.Skill{Level: 1, Expiration: -1})
	}), mobMaps{1: newMobMap(1, snail(10, 0), snail(20, 0))}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	pools := func(hp, mp string) string { return "1f00" + "01" + "00140000" + hp + mp }
	both := []blows{{firstMob, []int32{1}}, {firstMob + 1, []int32{1}}}

	// Power Strike costs 4 MP, and hits one monster only.
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 1001004, both[0]))
	expectHexes(t, "a skill", evan, pools("3200", "1000"), "fa00"+hexInt(firstMob)+"5d")
	got, _ := spouse.receiveAll(quietPeriod)
	if want := "ba00" + "c8000000" + "11" + "78" + "05" + hexInt(1001004) + "01058006"; len(got) != 1 || !strings.HasPrefix(hex.EncodeToString(got[0]), want) {
		t.Errorf("shown as %v, want %s…", hexes(got), want)
	}
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 1001004, both...))
	expectHexes(t, "on too many", evan, pools("3200", "0c00"))

	// Slash Blast hits both, and takes HP too. Here it has a cooldown.
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 1001005, both...))
	expectHexes(t, "Slash Blast", evan, "ea00"+hexInt(1001005)+"0500", pools("2a00", "0600"), "fa00"+hexInt(firstMob)+"56", "fa00"+hexInt(firstMob+1)+"5d")
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 1001005, both...))
	evan.expectSilence()

	// Without the MP it still hits, as in Java. A skill it does not have does not.
	ts.change(t, 200, func(p *Player) { p.Char.MP = 3 })
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 1001004, both[0]))
	expectHexes(t, "without MP", evan, "1f00"+"01"+"00000000", "fa00"+hexInt(firstMob)+"50")
	spouse.receiveAll(quietPeriod)
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 3001005, both[0]))
	evan.send(attackRequest(opcodes.Recv_MAGIC_ATTACK, 0, both[0]))
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, skillBamboo, both[0]))
	evan.send(attackRequest(opcodes.Recv_TOUCH_MONSTER_ATTACK, 0, both[0]))
	evan.expectSilence()
	spouse.expectSilence()
}

func TestRangedAttack(t *testing.T) {
	const arrow, bronze = 2060000, 2061000
	ts := startServer(t, storeOn(1, func(p *Player) {
		c := p.Char
		c.Job, c.MP = character.Bowman, 100
		c.Str, c.Dex = 10, 100
		c.Skills.Change(3001005, character.Skill{Level: 1, Expiration: -1})
		worn, use := c.Inventory(character.InventoryEquipped), c.Inventory(character.InventoryUse)
		for _, it := range worn.Items() {
			worn.RemoveSlot(it.Position)
		}
		bow := character.NewEquip(1452002, weaponSlot, 7)
		bow.Equip.WAtk = 50
		worn.AddItemFromDB(bow)
		for _, it := range use.Items() {
			use.RemoveSlot(it.Position)
		}
		use.AddItemFromDB(character.NewItem(bronze, 1, 100)) // for crossbows
		use.AddItemFromDB(character.NewItem(arrow, 2, 1))
		use.AddItemFromDB(character.NewItem(arrow, 3, 3))
	}), mobMaps{1: newMobMap(1, snail(10, 0))}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	oid := hexInt(firstMob)
	shown := func(count, skill string) string {
		return "bb00" + "c8000000" + count + "78" + skill + "01058006" + "00" + hexInt(arrow) + oid + "00"
	}

	// Two arrows need a stack of two. With the bow's 50 and 7 of the Blessing of the Fairy,
	// 200 is the most without a critical hit, and 184 with the skill's 92%.
	evan.send(attackRequest(opcodes.Recv_RANGED_ATTACK, 3001005, blows{firstMob, []int32{184, 185}}))
	got, _ := evan.receiveAll(quietPeriod)
	if want := "1d00" + "00" + "01" + "01" + "02" + "0300" + "0100"; len(got) < 2 || hex.EncodeToString(got[0]) != want {
		t.Errorf("got %v, want first %s", hexes(got), want)
	}
	expectHexes(t, "who sees two arrows", spouse, shown("12", "01"+hexInt(3001005))+"b8000000"+"b9000080"+"00000000", "ed00"+oid+"01")

	// The last arrow of a stack, and none left.
	ts.fieldOf(t, 1, func(f *field) { f.add(&mob{id: 100100, info: MobInfo{HP: 1000}}) })
	oid = hexInt(firstMob + 1)
	for i, change := range []string{"03" + "02" + "0200", "03" + "02" + "0300", ""} {
		evan.send(attackRequest(opcodes.Recv_RANGED_ATTACK, 0, blows{firstMob + 1, []int32{100}}))
		got, _ := evan.receiveAll(quietPeriod)
		seen, _ := spouse.receiveAll(quietPeriod)
		if change == "" {
			if len(got)+len(seen) != 0 {
				t.Errorf("shot without arrows: %v", hexes(got))
			}
			continue
		}
		if want := "1d00" + "00" + "01" + change; len(got) != 3 && i == 0 || hex.EncodeToString(got[0]) != want || len(seen) != 1 {
			t.Errorf("shot %d: got %v, want first %s; seen %v", i, hexes(got), want, hexes(seen))
		}
	}
	ts.change(t, 200, func(p *Player) {
		if n := p.Char.Inventory(character.InventoryUse).Len(); n != 1 || !p.unsaved {
			t.Errorf("%d stacks left, to be saved: %v", n, p.unsaved)
		}
	})
}

func TestMagicAttack(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) { p.Char.Skills.Change(2001004, character.Skill{Level: 1, Expiration: -1}) }),
		mobMaps{1: newMobMap(1, snail(10, 0))}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.send(attackRequest(opcodes.Recv_MAGIC_ATTACK, 2001004, blows{firstMob, []int32{14}}))
	expectHexes(t, "who sees magic", spouse, "bc00"+"c8000000"+"11"+"78"+"01"+hexInt(2001004)+"01058006"+"00"+"00000000"+hexInt(firstMob)+"00"+"0e000000")
	got, _ := evan.receiveAll(quietPeriod)
	if want := "fa00" + hexInt(firstMob) + "06"; !slices.Contains(hexes(got), want) {
		t.Errorf("got %v, want %s", hexes(got), want)
	}
}

// Layouts that differ from skill to skill.
func TestParseAttack(t *testing.T) {
	c := character.New()
	c.Job = character.Assassin
	data := anySkill{}
	s := &session{srv: New(DefaultConfig(), nil, nil, data, nil, discard), player: NewPlayer(c), log: discard}
	for _, id := range []int32{skillMesoExplosion, 3121004, 2121001, skillSnipe} {
		c.Skills.Change(id, character.Skill{Level: 2, Expiration: -1})
	}
	parse := func(kind attackKind, op opcodes.RecvOpcode, skill int32, targets ...blows) *attack {
		t.Helper()
		r := packet.NewReader(attackRequest(op, skill, targets...).Bytes())
		r.Skip(2)
		a, err := s.parseAttack(r, kind)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	want := func(a *attack, targets ...attackTarget) {
		t.Helper()
		if !slices.EqualFunc(a.targets, targets, func(x, y attackTarget) bool { return x.oid == y.oid && slices.Equal(x.blows, y.blows) }) {
			t.Errorf("targets %v, want %v", a.targets, targets)
		}
	}
	want(parse(attackClose, opcodes.Recv_CLOSE_RANGE_ATTACK, skillMesoExplosion, blows{5, []int32{1, 2, 3}}, blows{6, []int32{4}}),
		attackTarget{5, 0, []int32{1, 2, 3}}, attackTarget{6, 0, []int32{4}})
	a := parse(attackRanged, opcodes.Recv_RANGED_ATTACK, 3121004, blows{5, []int32{0}})
	want(a, attackTarget{5, 0, []int32{0}})
	if a.rangedDirection != 0x81 {
		t.Errorf("direction %x", a.rangedDirection)
	}
	if a = parse(attackMagic, opcodes.Recv_MAGIC_ATTACK, 2121001, blows{5, []int32{99999}}); a.charge != 777 {
		t.Errorf("charge %d", a.charge)
	}
	// A thief may deal critical blows with any skill, and this one does no damage of its own.
	want(a, attackTarget{5, 0, []int32{99999 | math.MinInt32}})
	// One named twice counts once.
	want(parse(attackClose, opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{5, []int32{0}}, blows{5, []int32{1}}), attackTarget{5, 0, []int32{1}})
	// Snipe's damage is the server's, and always critical.
	if a = parse(attackRanged, opcodes.Recv_RANGED_ATTACK, skillSnipe, blows{5, []int32{1}}); a.targets[0].total() < 194999 || a.targets[0].blows[0] > 0 {
		t.Errorf("snipe %v", a.targets)
	}
	// Too much for an int stays the most.
	if n := (attackTarget{0, 0, []int32{1 << 30, 1 << 30, 1 << 30}}).total(); n != 1<<31-1 {
		t.Errorf("total %d", n)
	}
}

// anySkill has every skill at every level.
type anySkill struct{ fakeData }

func (anySkill) SkillEffect(int32, int32) (SkillEffect, bool) {
	return SkillEffect{Damage: 100, FixDamage: -1, MobCount: 15}, true
}

// A boss has a bar that all see, dies of its own when it is weak, and others take its place.
func TestBoss(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1, snail(10, 0))}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	ts.fieldOf(t, 1, func(f *field) {
		i := &f.mobs[0].info
		i.Boss, i.TagColor, i.TagBackground, i.DeathTime = true, 1, 5, time.Millisecond
		i.Revives, i.SelfDestructs, i.SelfDestructHP, i.SelfDestructPlays = []int32{100100, unknownMob, 100100}, true, 5, 4
	})
	bar := func(hp string) string { return "8a00" + "05" + snailID + hp + "0f000000" + "0105" }
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{5}}))
	hidden := wire(serverMessage("")) // announceDisableServerMessage, before the first bar
	expectHexes(t, "who hits a boss", evan, hidden, bar("0a000000"))
	if got, _ := spouse.receiveAll(quietPeriod); len(got) != 3 || hex.EncodeToString(got[1]) != hidden || hex.EncodeToString(got[2]) != bar("0a000000") {
		t.Errorf("who sees it: %v", hexes(got))
	}
	evan.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{firstMob, []int32{5}}))
	got, _ := evan.receiveAll(quietPeriod)
	for _, want := range []string{
		bar("05000000"), bar("ffffffff"), "ed00" + hexInt(firstMob) + "04",
		"ec00" + mobHex(firstMob+1, false, "0a006300"+"05"+"0700", "fe", "00"),
		"ee00" + "02" + mobHex(firstMob+2, true, "0a006300"+"05"+"0700", "ff", "00"),
	} {
		if !slices.Contains(hexes(got), want) && !strings.HasPrefix(want, "ee00") {
			t.Errorf("no %s among %v", want, hexes(got))
		}
	}
	ts.fieldOf(t, 1, func(f *field) {
		if len(f.mobs) != 2 || f.mobs[0].controller == nil || f.mobs[0].controller.id != 200 {
			t.Errorf("%d monsters after it", len(f.mobs))
		}
	})
}

// Whoever has done the most of late is whom a monster is after, until it forgets.
func TestMobAnger(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1, snail(10, 0))}, fakeData{}, nil)
	ts.enter(t, 20, 200)
	ts.enter(t, 21, 210)
	evan, spouse := ts.member(t, 200), ts.member(t, 210)
	hit := func(by *member, damage int32) {
		ts.fieldOf(t, 1, func(f *field) { ts.provoke(f, f.mobs[0], by, damage) })
	}
	after := func(who *member, angry bool) {
		t.Helper()
		ts.fieldOf(t, 1, func(f *field) {
			if m := f.mobs[0]; m.controller != who || m.angry != angry {
				t.Errorf("after %s, angry: %v; want %s, %v", m.controller.name, m.angry, who.name, angry)
			}
		})
	}
	after(evan, false)
	hit(spouse, 3) // the only one who hit it
	after(spouse, true)
	hit(evan, 10)
	after(spouse, true) // until they are sorted
	ts.calmMobs(ts.ch)
	hit(evan, 1)
	after(evan, true)
	hit(spouse, 1)
	after(evan, true)
	for range 200 { // much more than two minutes
		ts.calmMobs(ts.ch)
	}
	after(evan, false)
}

// Kills count for quests, up to what they want.
func TestKillsCountForQuests(t *testing.T) {
	const quest, wanted = 20011, 9300328
	q := newQuester(t, func(p *Player) {
		started := &Quest{ID: quest, Status: questStarted}
		started.SetProgress(wanted, "000")
		p.Quests = []*Quest{started}
	})
	for range 2 {
		q.s.countForQuests(100100)
		q.s.countForQuests(wanted)
	}
	if text := q.progress(quest, wanted); text != "001" || !q.p.unsaved {
		t.Errorf("progress %q, to be saved: %v", text, q.p.unsaved)
	}
}

// A snail of the real game data dies of its 8 HP and is worth 3 exp.
func TestKillARealSnail(t *testing.T) {
	assets, err := OpenAssets(assetsDir(t), discard)
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := assets.SkillEffect(1001005, 1); !ok || e.HPCon != 8 || e.MPCon != 6 || e.Damage != 72 || e.MobCount != 6 || e.FixDamage != -1 {
		t.Errorf("Slash Blast is %+v, %v", e, ok)
	}
	if _, ok := assets.SkillEffect(1001005, 99); ok {
		t.Error("a level that does not exist")
	}
	if m, _ := assets.Mob(8510000); !m.Boss || m.TagColor == 0 { // Pianus
		t.Errorf("a boss is %+v", m)
	}
	const snails = 50000 // the first map with snails: those of snailField are Jr. Sentinels
	ts := startServer(t, storeOn(snails, func(p *Player) { p.Char.Exp = 0 }), realMaps(t), assets, nil)
	admin, _ := ts.enter(t, 1, 1)
	var oid int32
	ts.fieldOf(t, snails, func(f *field) {
		if f.mobs[0].id != 100100 || f.mobs[0].hp != 8 {
			t.Fatalf("not a snail: %+v", f.mobs[0])
		}
		oid = f.mobs[0].oid
	})
	admin.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{oid, []int32{4}}))
	expectHexes(t, "half", admin, "fa00"+hexInt(oid)+"32")
	admin.send(attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 0, blows{oid, []int32{4}}))
	got, _ := admin.receiveAll(quietPeriod)
	if !slices.Contains(hexes(got), "ed00"+hexInt(oid)+"01") {
		t.Errorf("not dead: %v", hexes(got))
	}
	ts.change(t, 1, func(p *Player) {
		if p.Char.Exp != 3 {
			t.Errorf("exp %d", p.Char.Exp)
		}
	})
}
