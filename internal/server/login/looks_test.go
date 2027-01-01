package login

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// A new character has to look as MakeCharInfo.img offers it, or it is refused with 9.
// CharacterFactory.java, MakeCharInfo.java verifyCharacter.
func TestCreateCharLooks(t *testing.T) {
	t.Parallel()
	list := `{"0": {"0": 20000}, "1": {"0": 30000}, "2": {"0": 7}, "3": {"0": 0},
		"4": {"0": 1040002}, "5": {"0": 1060002}, "6": {"0": 1072001}, "7": {"0": 1302000}}`
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "Etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Etc", "MakeCharInfo.img.json"),
		[]byte(`{"Info": {"CharMale": `+list+`, "CharFemale": `+list+`}, "PremiumCharMale": `+list+`}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ok, err := LoadLooks(dir)
	if err != nil {
		t.Fatal(err)
	}
	good := Looks{Face: 20000, Hair: 30007, Top: 1040002, Bottom: 1060002, Shoes: 1072001, Wear: 1302000}
	with := func(change func(*Looks)) Looks {
		l := good
		change(&l)
		return l
	}
	for name, c := range map[string]struct {
		looks Looks
		want  bool
	}{
		"a beginner":        {good, true},
		"a woman":           {with(func(l *Looks) { l.Gender = 1 }), true},
		"a noblesse":        {with(func(l *Looks) { l.Job = 1000 }), true},
		"a legend, unknown": {with(func(l *Looks) { l.Job = 2000 }), false},
		"a warrior":         {with(func(l *Looks) { l.Job = 100 }), false},
		"another face":      {with(func(l *Looks) { l.Face++ }), false},
		"another color":     {with(func(l *Looks) { l.Hair-- }), false},
		"another weapon":    {with(func(l *Looks) { l.Wear++ }), false},
		"bare feet":         {with(func(l *Looks) { l.Shoes = 0 }), false},
	} {
		if got := ok(c.looks); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	if _, err := LoadLooks(t.TempDir()); err == nil {
		t.Error("loaded nothing")
	}

	cfg := DefaultConfig()
	cfg.ValidLooks = ok
	conn, _ := startSession(t, testServer(t, cfg, seededStore()), tcpAddr("127.0.0.1"))
	client := handshake(t, conn)
	client.send(passwordRequest("admin", "parity-test"))
	client.receive()
	w := request(opcodes.Recv_CREATE_CHAR)
	w.WriteMapleString("Dressed42")
	for _, v := range []int32{1, 20000, 30000, 7, 0, 1442000, 1060002, 1072001, 1302000} {
		w.WriteInt(v)
	}
	w.WriteByteInt(0)
	client.send(w)
	if got := client.receive(); got != "0e00"+"09" {
		t.Errorf("answered %s", got)
	}
}
