package channel

import (
	"math"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// TestStorageMode6And8 tests storage arrange (mode 6) and close (mode 8).
func TestStorageMode6And8(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 15
		}
	})
	p.change(t, 200, func(p *Player) { p.session.storage() })
	wantIn(t, "arrange", ask2(p, req(opcodes.Recv_STORAGE, int8(6))),
		pkt(opcodes.Send_STORAGE, "0f"))
	if got := ask2(p, req(opcodes.Recv_STORAGE, int8(8))); got != "" {
		t.Errorf("close: expected silence, got %s", got)
	}
}

// TestStorageLevelTooLow tests the level < 15 path.
func TestStorageLevelTooLow(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 14
		}
	})
	wantIn(t, "level too low", ask2(p, req(opcodes.Recv_STORAGE, int8(5), int16(1), 4000000, int16(1))),
		popup("You may only use the storage once you have reached level 15."))
}

// TestStorageGMBlocked tests the GM blocked path for storage.
func TestStorageGMBlocked(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 15
			p.Char.SetGMLevel(2)
		}
	})
	p.change(t, 200, func(p *Player) { p.session.storage() })
	got := ask2(p, req(opcodes.Recv_STORAGE, int8(4), int8(character.InventoryEtc), int8(0)))
	wantIn(t, "GM blocked popup", got, popup("You cannot use the storage as a GM of this level."))
}

func TestClearKarma(t *testing.T) {
	t.Parallel()
	// Item without karma flag: unchanged.
	it := character.NewItem(4000000, 1, 1)
	clearKarma(it)
	if it.Flag != 0 {
		t.Errorf("no karma flag should stay 0, got %d", it.Flag)
	}
	// Item with karma flag: karma is cleared, untradeable is set.
	it.Flag = karmaFlag(it) | character.FlagUntradeable
	clearKarma(it)
	if hasKarma(it) {
		t.Error("karma should be cleared")
	}
	if it.Flag&character.FlagUntradeable == 0 {
		t.Error("untradeable should be set")
	}
}

// Taking out more mesos than the player has room for takes what fits.
func TestStorageMesosClamped(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 15
			p.Char.Meso = math.MaxInt32 - 40
		}
	})
	p.change(t, 200, func(p *Player) { p.session.storage().SetMeso(100) })
	ask2(p, req(opcodes.Recv_STORAGE, int8(7), int32(100)))
	p.change(t, 200, func(p *Player) {
		if got := p.session.storage().Meso(); got != 60 || p.Char.Meso != math.MaxInt32 {
			t.Error("storage", got, "player", p.Char.Meso)
		}
	})
}
