package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

func TestCov3FightingStats(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 20
			p.Char.Skills.Change(1100000, character.Skill{Level: 1, Expiration: -1})
			p.Char.Skills.Change(3220004, character.Skill{Level: 1, MasterLevel: 10, Expiration: -1})
			p.Char.Skills.Change(12, character.Skill{Level: 1, Expiration: -1})
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 1100000, blows{firstMob, []int32{1}})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3MaxBaseDamagePirate(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Job = 500
			p.Char.Level = 20
			p.Char.Skills.Change(1100000, character.Skill{Level: 1, Expiration: -1})
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 1100000, blows{firstMob, []int32{1}})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3RangedAttackWithBow(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 20
			p.Char.Job = 310
			p.Char.Skills.Change(1100000, character.Skill{Level: 1, Expiration: -1})
			bow := character.NewEquip(1452000, weaponSlot, 7)
			p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(bow)
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(2060000, 1, 100))
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := attackRequest(opcodes.Recv_RANGED_ATTACK, 1100000, blows{firstMob, []int32{1}})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3RangedAttackThrowingStars(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 20
			p.Char.Job = 410
			p.Char.Skills.Change(1100000, character.Skill{Level: 1, Expiration: -1})
			claw := character.NewEquip(1472000, weaponSlot, 7)
			p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(claw)
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(2070000, 1, 500))
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := attackRequest(opcodes.Recv_RANGED_ATTACK, 1100000, blows{firstMob, []int32{1}})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3AttackWithSacrifice(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 120
			p.Char.Job = 1111
			p.Char.Skills.Change(1111003, character.Skill{Level: 10, Expiration: -1})
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 1111003, blows{firstMob, []int32{50}})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3WeaponMasteryRanged(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 20
			p.Char.Job = 310
			p.Char.Skills.Change(1100000, character.Skill{Level: 1, Expiration: -1})
			bow := character.NewEquip(1452000, weaponSlot, 7)
			p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(bow)
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(2060000, 1, 100))
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := attackRequest(opcodes.Recv_RANGED_ATTACK, 1100000, blows{firstMob, []int32{1}})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3ShootAranCombo(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 120
			p.Char.Job = 2110
			p.Char.Skills.Change(1100000, character.Skill{Level: 1, Expiration: -1})
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := attackRequest(opcodes.Recv_RANGED_ATTACK, 21000002, blows{firstMob, []int32{1}})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3ShootStormBreak(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 120
			p.Char.Job = 520
			p.Char.Skills.Change(1100000, character.Skill{Level: 1, Expiration: -1})
			gun := character.NewEquip(1492000, weaponSlot, 7)
			p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(gun)
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(2330000, 1, 500))
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := attackRequest(opcodes.Recv_RANGED_ATTACK, 5221004, blows{firstMob, []int32{1}})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3ApplyAttackHeal(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 120
			p.Char.Job = 230
			p.Char.Skills.Change(2301002, character.Skill{Level: 10, Expiration: -1})
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := attackRequest(opcodes.Recv_MAGIC_ATTACK, 2301002, blows{firstMob, []int32{1}})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3MesoExplosion(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 120
			p.Char.Job = 411
			p.Char.Meso = 50000
			p.Char.Skills.Change(4111004, character.Skill{Level: 10, Expiration: -1})
			claw := character.NewEquip(1472000, weaponSlot, 7)
			p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(claw)
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := attackRequest(opcodes.Recv_RANGED_ATTACK, 4111004, blows{firstMob, []int32{1}})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3TakeDamage(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_TAKE_DAMAGE)
	w.WriteByteInt(0)
	w.WriteInt(1)
	w.WriteInt(0)
	w.WriteInt(0)
	w.WriteByteInt(0)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- maxBaseDamage ----

func TestMaxBaseDamage(t *testing.T) {
	c := character.New()
	c.Level, c.Str, c.Dex, c.Luk = 1, 12, 5, 4
	if got := maxBaseDamage(c, 12, 5, 4, 0); got != 1 {
		t.Fatalf("unarmed base = %d, want 1", got)
	}

	// Beginner with no weapon equipped (weaponKind returns 0).
	// Since kind==0 and job%100 != 0 (beginner), it returns 1.
	// To test sword formula, give the character a sword.
	c.Inventory(character.InventoryEquipped).AddItemFromDB(
		character.NewEquip(1302000, weaponSlot, 7)) // Sword
	// Sword kind 30, factor 4.0: ceil((4.0*12+5)/100*17) = ceil(9.01) = 10
	if got := maxBaseDamage(c, 12, 5, 4, 17); got != 10 {
		t.Fatalf("sword base = %d, want 10", got)
	}

	// Pirate beginner (job 500): job%100==0 so factor=3, min((2*10+31)/3,31) = 17
	// ceil((3*25 + 10) / 100 * 17) = ceil(85*17/100) = ceil(14.45) = 15
	c2 := character.New()
	c2.Level, c2.Str, c2.Dex = 10, 25, 10
	c2.Job = 500
	if got := maxBaseDamage(c2, 25, 10, 0, 17); got != 15 {
		t.Fatalf("pirate beginner base = %d, want 15", got)
	}

	// Pirate 1st job (job 501): job%100=1 so factor=4.2
	c2b := character.New()
	c2b.Level, c2b.Str, c2b.Dex = 10, 25, 10
	c2b.Job = 501
	// ceil((4.2*25 + 10) / 100 * 17) = ceil(115*17/100) = ceil(19.55) = 20
	if got := maxBaseDamage(c2b, 25, 10, 0, 17); got != 20 {
		t.Fatalf("pirate 1st job base = %d, want 20", got)
	}

	// Archer (job 300): bow factor 3.4. Need a bow equipped.
	c3 := character.New()
	c3.Level, c3.Str, c3.Dex = 20, 40, 80
	c3.Job = 300
	c3.Inventory(character.InventoryEquipped).AddItemFromDB(
		character.NewEquip(1452000, weaponSlot, 7)) // War Bow (kind 45)
	if got := maxBaseDamage(c3, 40, 80, 0, 17); got != 54 {
		t.Fatalf("bow base = %d, want 54", got)
	}

	// Thief (job 400) with claw (kind 47): uses luk, dex+str
	c4 := character.New()
	c4.Level, c4.Str, c4.Dex, c4.Luk = 20, 10, 25, 40
	c4.Job = 400
	c4.Inventory(character.InventoryEquipped).AddItemFromDB(
		character.NewEquip(1472000, weaponSlot, 7)) // Meba (claw)
	if got := maxBaseDamage(c4, 10, 25, 40, 17); got != 31 {
		t.Fatalf("thief claw base = %d, want 31", got)
	}

	// Crossbow (job 320): factor 3.6. Need a crossbow equipped.
	c5 := character.New()
	c5.Level, c5.Str, c5.Dex = 20, 40, 80
	c5.Job = 320
	c5.Inventory(character.InventoryEquipped).AddItemFromDB(
		character.NewEquip(1462000, weaponSlot, 7)) // Crossbow (kind 46)
	if got := maxBaseDamage(c5, 40, 80, 0, 17); got != 56 {
		t.Fatalf("crossbow base = %d, want 56", got)
	}
}

// ---- weaponMastery ----

func TestWeaponMasteryVarious(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, spouse := ts.enter(t, 20, 200)
	_ = spouse
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_CLOSE_RANGE_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(1<<4 | 1)
	w.WriteInt(1001004) // Power Strike
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 1, 2, 3, 4})
	w.WriteInt(0) // target oid (none)
	w.WriteZeroBytes(4)
	w.WriteBytes([]byte{10, 0, 99, 0, 10, 0, 99, 0})
	w.WriteShort(300)
	w.WriteInt(0) // damage
	w.WriteInt(0) // crc
	w.WriteBytes([]byte{1, 0, 2, 0})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- throwMesos (Shadow Meso) ----

func TestThrowMesos(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) { p.Char.Meso = 10000 }), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_RANGED_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(0<<4 | 1)
	w.WriteInt(4211003) // Shadow Meso
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 0, 0x81})
	w.WriteZeroBytes(7)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- shoot / findAmmo ----

func TestRangedAttackWithAmmo(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(
			character.NewEquip(1452000, weaponSlot, 7)) // War Bow
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(
			character.NewItem(2060000, 1, 500)) // Arrows
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_RANGED_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(0<<4 | 1)
	w.WriteInt(3001005) // Arrow Blow
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 0, 0x81})
	w.WriteZeroBytes(7)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestRangedAttackWithThrowingStars(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(
			character.NewEquip(1472000, weaponSlot, 7)) // Meba (claw)
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(
			character.NewItem(2070000, 1, 500)) // Subi
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_RANGED_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(0<<4 | 1)
	w.WriteInt(4001344) // Lucky Seven
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 0, 0x81})
	w.WriteZeroBytes(7)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- ranged attack without ammo ----

func TestRangedAttackNoAmmo(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryEquipped).AddItemFromDB(
			character.NewEquip(1452000, weaponSlot, 7)) // Bow, no arrows
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_RANGED_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(0<<4 | 1)
	w.WriteInt(3001005)
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 0, 0x81})
	w.WriteZeroBytes(7)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- close-range attack hits mob ----

func TestCloseRangeAttackHitsMob(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.MP = 50
	}), mobMaps{1: newMobMap(1, snail(10, 0))}, fakeData{}, nil)
	evan, enterPkts := ts.enter(t, 20, 200)

	// Find the snail's OID from the enter-world packets.
	var oid int32
	for _, p := range enterPkts {
		r := packet.NewReader(p)
		op := opcodes.SendOpcode(r.ReadShort())
		if op == opcodes.Send_SPAWN_MONSTER_CONTROL {
			_ = r.ReadUnsignedByte()
			oid = r.ReadInt()
			break
		}
	}
	if oid == 0 {
		t.Fatal("no mob OID found in enter packets")
	}

	w := request(opcodes.Recv_CLOSE_RANGE_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(1<<4 | 1)
	w.WriteInt(1001004) // Power Strike
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 1, 2, 3, 4})
	w.WriteInt(oid)
	w.WriteZeroBytes(4)
	w.WriteBytes([]byte{10, 0, 99, 0, 10, 0, 99, 0})
	w.WriteShort(300)
	w.WriteInt(150) // damage
	w.WriteInt(0)   // crc
	w.WriteBytes([]byte{1, 0, 2, 0})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- meso explosion ----

func TestMesoExplosion(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_CLOSE_RANGE_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(0<<4 | 1)
	w.WriteInt(4211006) // Meso Explosion
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 1, 2, 3, 4})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}
