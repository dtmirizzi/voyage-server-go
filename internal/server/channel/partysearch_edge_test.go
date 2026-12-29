package channel

import (
	"testing"
)

func TestSearchJob(t *testing.T) {
	t.Parallel()
	cases := []struct {
		job, want int32
	}{
		{0, 0},       // beginner
		{1000, 0},    // novice (1000%1000==0)
		{100, 100},   // warrior < 600
		{112, 110},   // page -> 110
		{500, 500},   // pirate < 600
		{2100, 2100}, // aran >= 1000
		{2211, 2200}, // evan -> 2200
		{900, 900},   // GM -> 900 (default)
	}
	for _, c := range cases {
		if got := searchJob(c.job); got != c.want {
			t.Errorf("searchJob(%d) = %d, want %d", c.job, got, c.want)
		}
	}
}

func TestInVicinity(t *testing.T) {
	t.Parallel()
	// Same 10000000 block (a/10000000 < 90).
	if !inVicinity(100000000, 101000000) {
		t.Error("same block should be true")
	}
	if inVicinity(100000000, 200000000) {
		t.Error("different block should be false")
	}
	// 90+ block: a/10000000 >= 90, uses a/10000000 == b/1000000.
	// a=900000000: a/10000000=90. b/1000000 must be 90.
	if !inVicinity(900000000, 90000000) {
		t.Error("90+ block matching should be true")
	}
	if inVicinity(900000000, 91000000) {
		t.Error("90+ block not matching should be false")
	}
}
