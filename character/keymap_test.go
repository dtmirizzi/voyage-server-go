package character

import "testing"

// The default key configuration must include Alt = jump (53) and Ctrl = attack (52),
// or a character created in game has no way to act.
// Port of constants/game/GameConstants.java DEFAULT_KEY / DEFAULT_ACTION.
func TestDefaultKeymapHasJumpAndAttack(t *testing.T) {
	byKey := map[int32][3]int32{}
	for _, k := range DefaultKeymap() {
		byKey[k[0]] = k
	}
	if k, ok := byKey[56]; !ok || k[2] != 53 {
		t.Fatalf("key 56 (Alt) should be action 53 (JUMP): %v ok=%v", k, ok)
	}
	if k, ok := byKey[29]; !ok || k[2] != 52 {
		t.Fatalf("key 29 (Ctrl) should be action 52 (ATTACK): %v ok=%v", k, ok)
	}
	if len(DefaultKeymap()) != 40 {
		t.Fatalf("default keymap has %d rows, want 40", len(DefaultKeymap()))
	}
}
