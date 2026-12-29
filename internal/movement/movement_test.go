package movement

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func encode(t *testing.T, cmds []Command) []byte {
	t.Helper()
	w := packet.NewWriter()
	if err := Encode(w, cmds); err != nil {
		t.Fatal(err)
	}
	return w.Bytes()
}

func pt(x, y int32) packet.Point { return packet.Point{X: x, Y: y} }

// The hex is laid out by hand from the reads in AbstractMovementPacketHandler.java,
// with a space between fields.
func TestParse(t *testing.T) {
	tests := []struct {
		name, hex string
		want      []Command
	}{
		{
			"absolute (0, 5, 17)",
			"03" +
				"00 0100 0200 0300 0400 0500 06 0700" +
				"05 ffff feff 0080 ff7f ffff 80 ffff" +
				"11 d4fe 1301 83ff 0000 2a00 03 fe01",
			[]Command{
				AbsoluteMove{Normal, pt(1, 2), pt(3, 4), 5, 6, 7},
				AbsoluteMove{Move5, pt(-1, -2), pt(-32768, 32767), -1, -128, -1},
				AbsoluteMove{Float17, pt(-300, 275), pt(-125, 0), 42, 3, 510},
			},
		},
		{
			"relative (1, 2, 6, 12, 13, 16, 18, 19, 20, 22)",
			"0a" +
				"01 0100 0200 03 0400" +
				"02 f9ff d5fd 06 1e00" +
				"06 0000 0000 ff 0000" +
				"0c 0100 0200 03 0400" +
				"0d 0100 0200 03 0400" +
				"10 0100 0200 03 0400" +
				"12 0100 0200 03 0400" +
				"13 0100 0200 03 0400" +
				"14 0100 0200 03 0400" +
				"16 0100 0200 03 0400",
			[]Command{
				RelativeMove{Jump, pt(1, 2), 3, 4},
				RelativeMove{Knockback, pt(-7, -555), 6, 30},
				RelativeMove{FlashJump, pt(0, 0), -1, 0},
				RelativeMove{Move12, pt(1, 2), 3, 4},
				RelativeMove{ShotJumpBack, pt(1, 2), 3, 4},
				RelativeMove{Float16, pt(1, 2), 3, 4},
				RelativeMove{Move18, pt(1, 2), 3, 4},
				RelativeMove{Spring, pt(1, 2), 3, 4},
				RelativeMove{AranCombatStep, pt(1, 2), 3, 4},
				RelativeMove{Move22, pt(1, 2), 3, 4},
			},
		},
		{
			"teleport (3, 4, 7, 8, 9, 11)",
			"06" +
				"03 0100 0200 0300 0400 05" +
				"04 ffff feff fdff fcff fb" +
				"07 0100 0200 0300 0400 05" +
				"08 0100 0200 0300 0400 05" +
				"09 0100 0200 0300 0400 05" +
				"0b 0100 0200 0300 0400 05",
			[]Command{
				TeleportMove{TeleportDisappear, pt(1, 2), pt(3, 4), 5},
				TeleportMove{TeleportAppear, pt(-1, -2), pt(-3, -4), -5},
				TeleportMove{Assaulter, pt(1, 2), pt(3, 4), 5},
				TeleportMove{Assassinate, pt(1, 2), pt(3, 4), 5},
				TeleportMove{Rush, pt(1, 2), pt(3, 4), 5},
				TeleportMove{Chair, pt(1, 2), pt(3, 4), 5},
			},
		},
		{"change equip (10)", "02 0a 01 0a ff", []Command{ChangeEquip{1}, ChangeEquip{-1}}},
		{"skipped (14)", "01 0e 010203040506070809", []Command{Skipped14{[9]byte{1, 2, 3, 4, 5, 6, 7, 8, 9}}}},
		{
			"jump down (15)", "01 0f 0100 0200 0300 fcff 0500 6300 07 3c00",
			[]Command{JumpDownMove{pt(1, 2), pt(3, -4), 5, 99, 7, 60}},
		},
		{"skipped (21)", "01 15 010203", []Command{Skipped21{[3]byte{1, 2, 3}}}},
		{
			// A wrong length for either skipped command would derail what follows.
			"mixed",
			"05 0e ffffffffffffffffff 01 0100 0200 03 0400 15 ffffff 0a 07 00 0100 0200 0300 0400 0500 06 0700",
			[]Command{
				Skipped14{[9]byte{255, 255, 255, 255, 255, 255, 255, 255, 255}},
				RelativeMove{Jump, pt(1, 2), 3, 4},
				Skipped21{[3]byte{255, 255, 255}},
				ChangeEquip{7},
				AbsoluteMove{Normal, pt(1, 2), pt(3, 4), 5, 6, 7},
			},
		},
	}
	seen := make(map[ID]bool)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := unhex(t, tt.hex)
			// What comes before and after a path is not its business: the client's
			// MOVE_PLAYER goes on with the keypad states.
			r := packet.NewReader(append(append([]byte{0xAA}, data...), 0xBB, 0xCC))
			r.Skip(1)
			got, err := Parse(r)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
			if r.Position() != 1+len(data) {
				t.Errorf("reader at %d, want %d", r.Position(), 1+len(data))
			}
			if out := encode(t, got); !bytes.Equal(out, data) {
				t.Errorf("encoded %x\nwant    %x", out, data)
			}
			for _, c := range got {
				seen[c.ID()] = true
			}
		})
	}
	for id := Normal; id <= Move22; id++ {
		if !seen[id] {
			t.Errorf("no case for command %d", id)
		}
	}
}

// The paths are the output of writeMovement in apps/Voyage-Client/src/net/proto.js, the
// client the Java server is used with, run in Node on the values given here.
func TestClientPaths(t *testing.T) {
	walk := AbsoluteMove{Normal, pt(-300, 275), pt(-125, 0), 42, 3, 510}
	jump := RelativeMove{Jump, pt(-7, -555), 6, 30}
	down := JumpDownMove{pt(1, 2), pt(3, -4), 0, 99, 7, 60}
	// The client sent x 100, y -200, foothold 17, stance 5, duration 270 (0x010e).
	// Java splits that differently; see TeleportMove.
	teleport := TeleportMove{TeleportDisappear, pt(100, -200), pt(17, 0x0e05), 1}
	tests := []struct {
		name, hex string
		want      []Command
		end       Position
	}{
		{"walk and jump", "0400d4fe130183ff00002a0003fe0101f9ffd5fd061e000f010002000300fcff00006300073c0000d4fe130183ff00002a0003fe01",
			[]Command{walk, jump, down, walk}, Position{-300, 275, 3, 42}},
		{"teleport", "0103640038ff1100050e01", []Command{teleport}, Position{9, 9, 1, 9}},
		{"equip", "010a01", []Command{ChangeEquip{1}}, Position{9, 9, 9, 9}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := unhex(t, tt.hex)
			got, err := Parse(packet.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
			if out := encode(t, got); !bytes.Equal(out, data) {
				t.Errorf("encoded %x", out)
			}
			if end := Apply(Position{9, 9, 9, 9}, got); end != tt.end {
				t.Errorf("ends at %+v, want %+v", end, tt.end)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	for _, s := range []string{"00", "80", "ff"} {
		if cmds, err := Parse(packet.NewReader(unhex(t, s))); !errors.Is(err, ErrEmpty) || cmds != nil {
			t.Errorf("count %s: %v, %v", s, cmds, err)
		}
	}
	for _, s := range []string{"17", "80", "ff"} { // 23, -128, -1
		data := unhex(t, "03 0a 01"+s+"000000000000000000000000000000")
		cmds, err := Parse(packet.NewReader(data))
		var unknown *UnknownCommandError
		if !errors.As(err, &unknown) || unknown.ID != ID(int8(data[3])) {
			t.Errorf("command %s: %v", s, err)
		}
		if !slices.Equal(cmds, []Command{ChangeEquip{1}}) {
			t.Errorf("command %s: commands before it %v", s, cmds)
		}
	}
}

// TestParseTruncated cuts a path with every kind of command at every byte.
func TestParseTruncated(t *testing.T) {
	cmds := []Command{
		AbsoluteMove{Type: Normal}, RelativeMove{Type: Jump}, TeleportMove{Type: Rush},
		JumpDownMove{}, ChangeEquip{}, Skipped14{}, Skipped21{},
	}
	data := encode(t, cmds)
	ends := []int{1} // where each command ends
	for i := range cmds {
		ends = append(ends, len(encode(t, cmds[:i+1])))
	}
	for n := range data {
		got, err := Parse(packet.NewReader(data[:n]))
		var bounds *packet.BoundsError
		if !errors.As(err, &bounds) {
			t.Fatalf("%d of %d bytes: %v", n, len(data), err)
		}
		whole := 0
		for whole < len(cmds) && ends[whole+1] <= n {
			whole++
		}
		if !slices.Equal(got, cmds[:whole]) {
			t.Errorf("%d bytes gave %v, want the first %d commands", n, got, whole)
		}
	}
}

// size is the length of each command after its id, from the reads in Java.
var size = map[ID]int{
	0: 13, 5: 13, 17: 13,
	1: 7, 2: 7, 6: 7, 12: 7, 13: 7, 16: 7, 18: 7, 19: 7, 20: 7, 22: 7,
	3: 9, 4: 9, 7: 9, 8: 9, 9: 9, 11: 9,
	10: 1, 14: 9, 15: 15, 21: 3,
}

// TestRoundTrip parses random bytes in the shape of a path and encodes them again.
func TestRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for range 5000 {
		n := 1 + rng.IntN(127)
		data := []byte{byte(n)}
		for range n {
			id := ID(rng.IntN(23))
			data = append(data, byte(id))
			for range size[id] {
				data = append(data, byte(rng.Uint32()))
			}
		}
		r := packet.NewReader(data)
		cmds, err := Parse(r)
		if err != nil {
			t.Fatalf("%x: %v", data, err)
		}
		if len(cmds) != n || r.Available() != 0 {
			t.Fatalf("%x: %d of %d commands, %d bytes left", data, len(cmds), n, r.Available())
		}
		if out := encode(t, cmds); !bytes.Equal(out, data) {
			t.Fatalf("got  %x\nwant %x", out, data)
		}
	}
}

// FuzzParse checks that any bytes either fail or come back the same.
func FuzzParse(f *testing.F) {
	f.Add([]byte{1, 10, 1})
	f.Add([]byte{2, 14, 1, 2, 3, 4, 5, 6, 7, 8, 9, 21, 1, 2, 3})
	f.Fuzz(func(t *testing.T, data []byte) {
		r := packet.NewReader(data)
		cmds, err := Parse(r)
		if err != nil {
			return
		}
		if out := encode(t, cmds); !bytes.Equal(out, data[:r.Position()]) {
			t.Fatalf("got  %x\nwant %x", out, data[:r.Position()])
		}
	})
}

func TestEncodeErrors(t *testing.T) {
	for name, cmds := range map[string][]Command{
		"none":         nil,
		"too many":     slices.Repeat([]Command{ChangeEquip{}}, 128),
		"wrong id":     {ChangeEquip{}, AbsoluteMove{Type: Jump}},
		"unknown id":   {RelativeMove{Type: 23}},
		"teleport id0": {TeleportMove{}},
	} {
		w := packet.NewWriter()
		if err := Encode(w, cmds); err == nil || len(w.Bytes()) != 0 {
			t.Errorf("%s: error %v, wrote %x", name, err, w.Bytes())
		}
	}
	if len(encode(t, slices.Repeat([]Command{ChangeEquip{}}, 127))) != 1+127*2 {
		t.Error("127 commands")
	}
}

func TestApply(t *testing.T) {
	start := Position{X: 10, Y: 20, Stance: 4, Foothold: 7}
	abs := AbsoluteMove{Normal, pt(-5, 32767), pt(1, 1), 3, 2, 100}
	tests := []struct {
		name      string
		cmds      []Command
		want, pet Position
		petOK     bool
	}{
		{"nothing", nil, start, start, false},
		{"absolute", []Command{abs}, Position{-5, 32767, 2, 3}, Position{-5, 32767, 2, 7}, true},
		{"into the air", []Command{AbsoluteMove{Type: Float17, Pos: pt(1, 2)}}, Position{1, 2, 0, 0}, Position{1, 2, 0, 7}, true},
		{"relative", []Command{RelativeMove{Jump, pt(100, 100), 6, 1}}, Position{10, 20, 6, 7}, Position{10, 20, 6, 7}, true},
		{"teleport", []Command{TeleportMove{TeleportAppear, pt(100, 200), pt(0, 0), -1}}, Position{10, 20, -1, 7}, Position{100, 200, -1, 7}, true},
		{"jump down", []Command{JumpDownMove{pt(100, 200), pt(0, 0), 8, 9, 7, 1}}, Position{10, 20, 7, 7}, Position{10, 20, 7, 7}, true},
		{"change equip", []Command{ChangeEquip{9}}, start, start, true},
		{"skipped", []Command{Skipped14{[9]byte{1}}, Skipped21{[3]byte{1}}}, start, start, false},
		{"last one wins", []Command{RelativeMove{Jump, pt(1, 1), 6, 1}, abs, ChangeEquip{1}, RelativeMove{Jump, pt(1, 1), 9, 1}},
			Position{-5, 32767, 9, 3}, Position{-5, 32767, 9, 7}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Apply(start, tt.cmds); got != tt.want {
				t.Errorf("Apply = %+v, want %+v", got, tt.want)
			}
			if got, ok := ApplyPet(start, tt.cmds); got != tt.pet || ok != tt.petOK {
				t.Errorf("ApplyPet = %+v, %v, want %+v, %v", got, ok, tt.pet, tt.petOK)
			}
		})
	}

	low := []Command{AbsoluteMove{Type: Normal, Pos: pt(0, -32768)}, RelativeMove{Type: Jump}}
	if got := ApplyOffset(start, low, MonsterYOffset); got.Y != -32770 { // an int in Java too
		t.Errorf("monster at y %d", got.Y)
	}
}

func TestFacingLeft(t *testing.T) {
	for stance, want := range map[int8]bool{0: false, 4: false, 5: true, -1: true, -2: false, -128: false} {
		if (Position{Stance: stance}).FacingLeft() != want {
			t.Errorf("stance %d faces left: %v", stance, !want)
		}
	}
}

func TestIdle(t *testing.T) {
	got := encode(t, Idle(Position{X: -300, Y: 275, Stance: 5, Foothold: 42}))
	// AbstractAnimatedMapObject.java createIdleMovementPacket with bytes 2-5 and 12 set.
	if want := unhex(t, "01 00 d4fe 1301 0000 0000 0000 05 0000"); !bytes.Equal(got, want) || len(got) != 15 {
		t.Errorf("got  %x\nwant %x", got, want)
	}
}
