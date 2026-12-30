package login

import (
	"encoding/hex"
	"testing"
)

// Only an account that turned !fly on and has a game master is told that it is one.
// Port of tools/PacketCreator.java getAuthSuccess.
func TestFlyIsToldAtLogin(t *testing.T) {
	t.Parallel()
	s := &session{srv: &Server{store: seededStore()}, accountID: 1, characterWorlds: map[int32]int8{1: 0}}
	if s.flies(t.Context()) {
		t.Error("flies without !fly")
	}
	s.srv.LoginBypass().SetFly(1, true)
	if !s.flies(t.Context()) {
		t.Error("does not fly")
	}
	s.srv.LoginBypass().SetFly(1, false)
	if s.flies(t.Context()) {
		t.Error("still flies")
	}
	other := &session{srv: s.srv, accountID: 12}
	s.srv.LoginBypass().SetFly(12, true)
	if other.flies(t.Context()) {
		t.Error("flies without a game master")
	}
	// After the opcode, the status, the account and the gender come the flag and the admin byte.
	for fly, want := range map[bool]string{false: "0000", true: "0180"} {
		got := hex.EncodeToString(authSuccess(1, 0, "admin", fly, 1, 2).Bytes())
		if got[26:30] != want {
			t.Errorf("fly %v: %s", fly, got)
		}
	}
}
