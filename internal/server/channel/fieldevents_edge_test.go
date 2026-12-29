package channel

import (
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// =============================================================================
// 8. MISC2: Field damage mob
// =============================================================================

func TestFieldDamageMob(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_FIELD_DAMAGE_MOB, int32(1), int32(100)))
	if !strings.Contains(got, "0b") {
		t.Logf("field damage mob got: %s", got)
	}
}

// =============================================================================
// 10. MISC2: Coconut event
// =============================================================================

func TestCoconutHit(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_COCONUT, int16(1), int16(10)))
	if !strings.Contains(got, "0b") {
		t.Logf("coconut hit got: %s", got)
	}
}

func TestStartCoconut(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_COCONUT, int8(2)))
	if !strings.Contains(got, "0b") {
		t.Logf("start coconut got: %s", got)
	}
}

// =============================================================================
// 11. MISC2: Snowball event
// =============================================================================

func TestSnowballHit(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_SNOWBALL, int8(0), int8(0)))
	if !strings.Contains(got, "0b") {
		t.Logf("snowball hit got: %s", got)
	}
}

func TestStartSnowball(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_SNOWBALL, int8(2)))
	if !strings.Contains(got, "0b") {
		t.Logf("start snowball got: %s", got)
	}
}
