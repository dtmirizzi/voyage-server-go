package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

func TestMultiChatBuddy(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), mobMaps{1: newMobMap(1), 2: newMobMap(2)}, fakeData{}, nil)
	evan, spouse := ts.enter(t, 20, 200)
	_ = spouse
	evan.receiveAll(quietPeriod)

	w := request(opcodes.Recv_MULTI_CHAT)
	w.WriteByteInt(int(chat.MultiChatBuddy))
	w.WriteMapleString("Hey buddy!")
	evan.send(w)
	evan.receiveAll(quietPeriod)
}

// =============================================================================
// 4. BUDDY — uncovered branches
// =============================================================================

func TestSocialBuddyAddSelf(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_BUDDYLIST_MODIFY)
	w.WriteByteInt(1)
	w.WriteMapleString("Alice")
	w.WriteMapleString("Friends")
	ss.alice.send(w)

	packets, closed := ss.alice.receiveAll(200 * time.Millisecond)
	if closed {
		t.Fatal("alice closed unexpectedly")
	}
	for _, pkt := range packets {
		r := packet.NewReader(pkt)
		if r.Available() >= 2 && opcodes.SendOpcode(r.ReadShort()) == opcodes.Send_BUDDYLIST {
			t.Fatal("received buddy list packet after adding self")
		}
	}
}

func TestSocialBuddyAddInvalidName(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_BUDDYLIST_MODIFY)
	w.WriteByteInt(1)
	w.WriteMapleString("AB")
	w.WriteMapleString("Friends")
	ss.alice.send(w)
	ss.drain(ss.alice)
}

func TestSocialBuddyAddNonExistent(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_BUDDYLIST_MODIFY)
	w.WriteByteInt(1)
	w.WriteMapleString("NonExistent")
	w.WriteMapleString("Friends")
	ss.alice.send(w)

	r := ss.recvOp(t, ss.alice, opcodes.Send_SERVERMESSAGE)
	_ = r.ReadUnsignedByte()
	if msg := r.ReadLengthPrefixedString(); msg != "A character called \"NonExistent\" does not exist" {
		t.Fatalf("add non-existent msg = %q", msg)
	}
}

func TestSocialBuddyRefresh(t *testing.T) {
	ss := newSocialServer(t)

	w := request(opcodes.Recv_BUDDYLIST_MODIFY)
	w.WriteByteInt(0)
	ss.bob.send(w)

	ss.recvOpMatch(t, ss.bob, opcodes.Send_BUDDYLIST, func(p *packet.Reader) bool {
		return p.Available() >= 2 && p.ReadUnsignedByte() == 0x07
	})
}

// TestLoadBuddiesEmpty tests loadBuddies with no buddies.
func TestLoadBuddiesEmpty(t *testing.T) {
	db := openTestDB(t)
	p := NewPlayer(character.New())
	p.Char.ID = -1
	if err := db.loadBuddies(t.Context(), p); err != nil {
		t.Errorf("empty buddies: %v", err)
	}
}
