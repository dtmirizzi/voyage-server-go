package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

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
			p.Char.Skills.Change(1100000, character.Skill{Level: 1, Expiration: -1})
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

func TestCov3ServerMobCount(t *testing.T) {
	maps := mobMaps{1: newMobMap(1, snail(10, 0), snail(20, 1))}
	ts := startServer(t, storeOn(1, nil), maps, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)
}

// ---- customDrops ----

func TestCustomDrops(t *testing.T) {
	b := &questBook{}
	drops, ok := b.customDrops(100100)
	if ok {
		t.Fatalf("expected no custom drops with empty book, got %v", drops)
	}
}

// ---- consume drop ----

func TestConsumeDrop(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1)}, fakeData{}, nil)
	evan, _ := ts.enter(t, 20, 200)
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_ITEM_PICKUP)
	w.WriteInt(0)     // tick
	w.WriteByteInt(0) // type
	w.WriteInt(1)     // oid
	w.WriteShort(0)   // x
	w.WriteShort(0)   // y
	evan.send(w)
	evan.receiveAll(quietPeriod)
}
