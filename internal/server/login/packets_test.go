package login

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/testclient"
)

// Regression test for F-1 in docs/FINDINGS.md: job 2001 got a 2-byte SP instead of the
// SP table, which shifted everything after it.
func TestCharListEvanSPTable(t *testing.T) {
	const mapID = 0x11223344
	for _, tt := range []struct{ job, length int }{
		{0, 147},    // SP as a short
		{2000, 147}, // Aran's beginner has no table
		{2001, 146}, // an empty table is 1 byte
		{2200, 146},
		{2210, 146},
		{2218, 146},
	} {
		evan := database.Character{ID: 1, Name: "evan", Level: 1, Job: tt.job, SP: make([]int, 10), Map: mapID}
		body := charList([]database.Character{evan}, 2, 3).Bytes()[2:]
		if len(body) != tt.length {
			t.Errorf("job %d: %d bytes, want %d", tt.job, len(body), tt.length)
		}

		// A second character shows that the first one ends where the client thinks.
		next := database.Character{ID: 2, Name: "next", Level: 7, SP: make([]int, 10), Map: mapID + 1}
		body = charList([]database.Character{evan, next}, 2, 3).Bytes()[2:]
		list, err := testclient.ParseCharList(body)
		if err != nil {
			t.Errorf("job %d: %v", tt.job, err)
			continue
		}
		if len(list.Characters) != 2 || list.Slots != 3 {
			t.Errorf("job %d: %d characters, %d slots", tt.job, len(list.Characters), list.Slots)
			continue
		}
		a, b := list.Characters[0].Stats, list.Characters[1].Stats
		if a.MapID != mapID || b.Name != "next" || b.MapID != mapID+1 {
			t.Errorf("job %d: map %#x, then %q on map %#x", tt.job, a.MapID, b.Name, b.MapID)
		}
	}
}
