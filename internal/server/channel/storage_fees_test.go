package channel

import (
	"log/slog"
	"testing"
)

// The fees are the NPC's info/trunkPut and info/trunkGet, or 100 and 0.
func TestTrunkFeesOfTheGameData(t *testing.T) {
	t.Parallel()
	book, err := openQuestBook(assetsDir(t), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{data: cashData{book: book}}
	for _, c := range []struct{ npc, put, get int32 }{
		{1022005, 100, 0}, // no such NPC: the defaults
		{2041008, 100, 0},
		{2020004, 150, 0},
		{9030100, 500, 1000},
	} {
		if put, get := srv.trunkFees(c.npc); put != c.put || get != c.get {
			t.Error(c.npc, put, get)
		}
	}
}
