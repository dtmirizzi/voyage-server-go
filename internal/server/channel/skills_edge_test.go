package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

func TestPiHandleExitHMCancelBeforeOpen(t *testing.T) {
	// Owner exits HM before opening -> items returned
	ts, fs, mem := setupEconServer(t)
	mkO := func() *Player {
		p := newEconPlayer(1055, 10055, "HMCancel", 910000001, packet.Point{X: 100, Y: 0})()
		p.Char.Meso = 50_000
		p.Char.Inventory(character.InventoryCash).AddItem(character.NewItem(5030000, 1, 1))
		p.Char.Inventory(character.InventoryUse).AddItem(character.NewItem(2000000, 1, 5))
		return p
	}
	owner, _ := loginEconPlayer(t, ts, fs, mem, mkO)

	// Create HM (not yet open)
	w := request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piCreate)
	_ = w.WriteByte(5)
	w.WriteMapleString("Cancel HM")
	_ = w.WriteByte(0)
	w.WriteShort(1)
	w.WriteInt(5030000)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	// Put item
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piPutItem)
	_ = w.WriteByte(byte(character.InventoryUse))
	w.WriteShort(1)
	w.WriteShort(1)
	w.WriteShort(5)
	w.WriteInt(100_000)
	owner.send(w)
	owner.receiveAll(60 * time.Millisecond)

	// Exit before opening: the items were saved with each one put in, and stay stored for
	// Fredrick (Character.java closeHiredMerchant(true)).
	w = request(opcodes.Recv_PLAYER_INTERACTION)
	_ = w.WriteByte(piExit)
	owner.send(w)
	owner.receiveAll(80 * time.Millisecond)

	if got := inspectPlayer(t, ts, 1055, func(p *Player) int { return p.Char.Inventory(character.InventoryUse).CountByID(2000000) }); got != 0 {
		t.Fatalf("owner potions after cancel = %d, want 0", got)
	}
	rows, err := mem.LoadMerchantItems(t.Context(), 1055)
	if err != nil || len(rows) != 1 || rows[0].Bundles != 1 || rows[0].Item.Quantity != 5 {
		t.Fatalf("stored: %+v, %v", rows, err)
	}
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

func TestCov3ShowBuffToOthers(t *testing.T) {
	maps := mobMaps{1: newMobMap(1)}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	spouse, _ := ts.enter(t, 21, 210)
	evan.receiveAll(quietPeriod)
	spouse.receiveAll(quietPeriod)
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

// ---- payFor (item-consuming skill) ----

func TestPayForItemConsumingSkill(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_CLOSE_RANGE_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(1<<4 | 1)
	w.WriteInt(1001004) // Power Strike, MPCon=4, no ItemCon
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 1, 2, 3, 4})
	w.WriteInt(0)
	w.WriteZeroBytes(4)
	w.WriteBytes([]byte{10, 0, 99, 0, 10, 0, 99, 0})
	w.WriteShort(300)
	w.WriteInt(0)
	w.WriteInt(0)
	w.WriteBytes([]byte{1, 0, 2, 0})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- save cooldowns ----

func TestSaveCooldowns(t *testing.T) {
	store := storeOn(1, func(p *Player) {
		p.Char.Inventory(character.InventoryUse).AddItemFromDB(
			character.NewItem(2000000, 1, 5))
	})
	ts := startServer(t, store, mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	// Use an item to trigger unsaved=true, which will eventually save.
	w := request(opcodes.Recv_USE_ITEM)
	w.WriteShort(0)
	w.WriteShort(1)
	w.WriteShort(1)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- toggle exp gain (admin chat) ----

func TestToggleExpGain(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_ADMIN_CHAT)
	w.WriteByteInt(1)
	w.WriteMapleString("")
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- giveForeignBuff (heal broadcast) ----

func TestGiveForeignBuff(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.MP = 200
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, spouse := ts.enter(t, 20, 200)
	_ = spouse
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_HEAL_OVER_TIME)
	w.WriteShort(50)
	w.WriteShort(10)
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- skill cooldown ----

func TestSkillCooldown(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Skills.Change(1001005, character.Skill{Level: 1, Expiration: -1})
		p.Char.MP = 200
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_CLOSE_RANGE_ATTACK)
	w.WriteByteInt(0)
	w.WriteByteInt(1<<4 | 1)
	w.WriteInt(1001005) // has cooldown 5s in fakeData
	w.WriteZeroBytes(8)
	w.WriteBytes([]byte{1, 5, 0x80})
	w.WriteBytes([]byte{0, 6, 1, 2, 3, 4})
	w.WriteInt(0)
	w.WriteZeroBytes(4)
	w.WriteBytes([]byte{10, 0, 99, 0, 10, 0, 99, 0})
	w.WriteShort(300)
	w.WriteInt(0)
	w.WriteInt(0)
	w.WriteBytes([]byte{1, 0, 2, 0})
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// ---- cast door ----

func TestCastDoor(t *testing.T) {
	ts := startServer(t, storeOn(1, func(p *Player) {
		p.Char.Skills.Change(2311002, character.Skill{Level: 1, Expiration: -1}) // Mystic Door
	}), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_SPECIAL_MOVE)
	w.WriteBytes([]byte{1, 0, 0, 0}) // time
	w.WriteInt(2311002)              // Mystic Door
	w.WriteByteInt(1)                // skill level
	w.WriteZeroBytes(4)              // stance, direction, position
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// TestLoadSkillsEmpty tests loadSkills with no skills.
func TestLoadSkillsEmpty(t *testing.T) {
	db := openTestDB(t)
	p := NewPlayer(character.New())
	p.Char.ID = -1
	if err := db.loadSkills(t.Context(), p); err != nil {
		t.Errorf("empty skills: %v", err)
	}
}

// TestCashItemCooldown tests the cooldown path of handleCashItem.
func TestCashItemCooldown(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryCash).AddItemFromDB(character.NewItem(5100000, 1, 1))
		}
	})
	ask2(p, req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5100000)))
	got := ask2(p, req(opcodes.Recv_USE_CASH_ITEM, int16(1), int32(5100000)))
	wantIn(t, "cooldown", got, popup("You have used a cash item recently. Wait a moment, then try again."))
}
