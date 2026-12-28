package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
)

func TestCov3FightingStats(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 20
			p.Char.Skills.Change(1100000, character.Skill{Level: 1})
			p.Char.Skills.Change(3220004, character.Skill{Level: 1, MasterLevel: 10})
			p.Char.Skills.Change(12, character.Skill{Level: 1})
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
			p.Char.Skills.Change(1100000, character.Skill{Level: 1})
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
			p.Char.Skills.Change(1100000, character.Skill{Level: 1})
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
			p.Char.Skills.Change(1100000, character.Skill{Level: 1})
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
			p.Char.Skills.Change(1100000, character.Skill{Level: 1})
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
			p.Char.Skills.Change(1100000, character.Skill{Level: 1})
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
			p.Char.Skills.Change(1100000, character.Skill{Level: 1})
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

func TestCov3CooldownOnSkill(t *testing.T) {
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

func TestCov3UseUpItem(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 20
			p.Char.Job = 310
			p.Char.Skills.Change(1100000, character.Skill{Level: 1})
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

func TestCov3SkillBuffBeginner(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 10
			p.Char.Skills.Change(1001, character.Skill{Level: 1, Expiration: -1})
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3SingleStatBuff(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 30
			p.Char.Job = 411
			p.Char.Skills.Change(4101004, character.Skill{Level: 10, Expiration: -1})
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_SKILL_EFFECT)
	w.WriteShort(1)
	w.WriteInt(4101004)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3CancelBuff(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 30
			p.Char.Job = 411
			p.Char.Skills.Change(4101004, character.Skill{Level: 10, Expiration: -1})
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_CANCEL_BUFF)
	w.WriteInt(4101004)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3CancelItemEffect(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_CANCEL_ITEM_EFFECT)
	w.WriteInt(0)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3SkillBuffBooster(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 30
			p.Char.Job = 111
			p.Char.Skills.Change(1101004, character.Skill{Level: 5, Expiration: -1})
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_SKILL_EFFECT)
	w.WriteShort(1)
	w.WriteInt(1101004)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3SkillBuffMysticDoor(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 70
			p.Char.Job = 231
			p.Char.Skills.Change(2311002, character.Skill{Level: 5, Expiration: -1})
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_SKILL_EFFECT)
	w.WriteShort(1)
	w.WriteInt(2311002)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3HandleSpecialMove(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 70
			p.Char.Job = 231
			p.Char.Skills.Change(2311002, character.Skill{Level: 5, Expiration: -1})
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_SPECIAL_MOVE)
	w.WriteInt(2311002)
	w.WriteZeroBytes(8)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3ItemMove(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_ITEM_MOVE)
	w.WriteByteInt(1)
	w.WriteShort(1)
	w.WriteShort(2)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3ItemSort(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_ITEM_SORT)
	w.WriteByteInt(2)
	w.WriteByteInt(0)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3UseItem(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3UseReturnScroll(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(2030000)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3HandleSkillBook(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(2280000, 2, 1))
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_SKILL_BOOK)
	w.WriteShort(0)
	w.WriteShort(2)
	w.WriteShort(1)
	w.WriteInt(0)
	w.WriteInt(0)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3HandleMountFood(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_MOUNT_FOOD)
	w.WriteInt(0)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3HandlePetFood(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_PET_FOOD)
	w.WriteInt(0)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3PetCommand(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_PET_COMMAND)
	w.WriteInt(30)
	w.WriteByteInt(0)
	w.WriteZeroBytes(7)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3SpawnPet(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_SPAWN_PET)
	w.WriteInt(30)
	w.WriteByteInt(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3MovePet(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_MOVE_PET)
	w.WriteInt(30)
	w.WriteZeroBytes(1 + 8*2 + 4)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3EquipItem(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_ITEM_MOVE)
	w.WriteByteInt(1)
	w.WriteShort(1)
	w.WriteShort(-5)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3ScrollItem(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(2040000)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3Chair(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventorySetup).AddItemFromDB(character.NewItem(3010000, 1, 1))
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(3010000)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3ClosestSpawn(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(2030000)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3MobDrop(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0))}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 120
			p.Char.Skills.Change(1100000, character.Skill{Level: 1})
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := attackRequest(opcodes.Recv_CLOSE_RANGE_ATTACK, 1100000, blows{firstMob, []int32{9999}})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3MesoDrop(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_MESO_DROP)
	w.WriteInt(100)
	w.WriteInt(0)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3Heal(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_HEAL_OVER_TIME)
	w.WriteShort(100)
	w.WriteShort(50)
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

func TestCov3NpcTalk(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_NPC_TALK)
	w.WriteInt(0)
	w.WriteByteInt(0)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3PetLoot(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_PET_LOOT)
	w.WriteInt(30)
	w.WriteInt(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3SkillBookUse(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(2280000, 2, 1))
		}
	}), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_SKILL_BOOK)
	w.WriteShort(0)
	w.WriteShort(2)
	w.WriteShort(1)
	w.WriteInt(1121000)
	w.WriteInt(10)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3ChangeChannel(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_CHANGE_CHANNEL)
	w.WriteByteInt(2)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3HandleItemMoveChair(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_ITEM_MOVE)
	w.WriteByteInt(3)
	w.WriteShort(1)
	w.WriteShort(0)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3TakeOffItem(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_ITEM_MOVE)
	w.WriteByteInt(1)
	w.WriteShort(-5)
	w.WriteShort(0)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

func TestCov3ShowBuffToOthers(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	spouse.receiveAll(quietPeriod)
}

func TestCov3ServerMobCount(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0), snail(20, 1))}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
}

func TestCov3ClampPools(t *testing.T) {
	p := seedEvan()
	p.Char.HP = -100
	p.Char.MP = -100
	p.clampPools()
	if p.Char.HP < 0 || p.Char.MP < 0 {
		t.Fatal("clampPools should not allow negative pools")
	}
}

func TestCov3MaxPools(t *testing.T) {
	p := seedEvan()
	maxHP, maxMP := p.maxPools()
	if maxHP <= 0 || maxMP <= 0 {
		t.Fatalf("maxPools: HP=%d MP=%d", maxHP, maxMP)
	}
}

func TestCov3WearRing(t *testing.T) {
	p := seedEvan()
	ring := p.Char.Inventory(character.InventoryEquipped).FindByID(1112001)
	if ring != nil {
		p.wearRing(ring, false)
	}
}

func TestCov3MountFood(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
	w := request(opcodes.Recv_USE_MOUNT_FOOD)
	w.WriteInt(0)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}
