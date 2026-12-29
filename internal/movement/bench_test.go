package movement

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// benchmarkPath returns a typical 8-step movement path as bytes.
// Mix of common movement types: normal, jump, flash jump, teleport.
func benchmarkPath() []byte {
	w := packet.NewWriter()
	w.WriteByteInt(8) // count

	// 1. Absolute (normal)
	w.WriteByteInt(int(Normal))
	w.WritePos(pt(100, 200))
	w.WritePos(pt(0, 0))
	w.WriteShort(7)   // foothold
	w.WriteByteInt(0) // stance
	w.WriteShort(0)   // duration

	// 2. Relative (jump)
	w.WriteByteInt(int(Jump))
	w.WritePos(pt(-50, 300))
	w.WriteByteInt(2) // stance
	w.WriteShort(120) // duration

	// 3. Relative (flash jump)
	w.WriteByteInt(int(FlashJump))
	w.WritePos(pt(200, -100))
	w.WriteByteInt(4) // stance
	w.WriteShort(80)  // duration

	// 4. Teleport
	w.WriteByteInt(int(TeleportAppear))
	w.WritePos(pt(500, 0))
	w.WritePos(pt(0, 0))
	w.WriteByteInt(0) // stance

	// 5. Absolute (move5)
	w.WriteByteInt(int(Move5))
	w.WritePos(pt(300, 400))
	w.WritePos(pt(10, -5))
	w.WriteShort(7)   // foothold
	w.WriteByteInt(2) // stance
	w.WriteShort(150) // duration

	// 6. Relative (knockback)
	w.WriteByteInt(int(Knockback))
	w.WritePos(pt(-200, 0))
	w.WriteByteInt(1) // stance
	w.WriteShort(200) // duration

	// 7. Absolute (float17)
	w.WriteByteInt(int(Float17))
	w.WritePos(pt(0, 0))
	w.WritePos(pt(0, 0))
	w.WriteShort(0)   // foothold
	w.WriteByteInt(0) // stance
	w.WriteShort(50)  // duration

	// 8. Chair (teleport layout)
	w.WriteByteInt(int(Chair))
	w.WritePos(pt(0, 0))
	w.WritePos(pt(0, 0))
	w.WriteByteInt(0) // stance

	return w.Bytes()
}

func BenchmarkParse(b *testing.B) {
	b.ReportAllocs()
	data := benchmarkPath()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := packet.NewReader(data)
		_, _ = Parse(r)
	}
}

func BenchmarkEncode(b *testing.B) {
	b.ReportAllocs()
	r := packet.NewReader(benchmarkPath())
	cmds, err := Parse(r)
	if err != nil {
		b.Fatalf("Parse: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := packet.NewWriter()
		_ = Encode(w, cmds)
	}
}

func BenchmarkParseAllLayouts(b *testing.B) {
	b.ReportAllocs()
	// One of every layout type
	w := packet.NewWriter()
	w.WriteByteInt(7)

	// Absolute
	w.WriteByteInt(int(Normal))
	w.WritePos(pt(0, 0))
	w.WritePos(pt(0, 0))
	w.WriteShort(0)
	w.WriteByteInt(0)
	w.WriteShort(0)

	// Relative
	w.WriteByteInt(int(Jump))
	w.WritePos(pt(0, 0))
	w.WriteByteInt(0)
	w.WriteShort(0)

	// Teleport
	w.WriteByteInt(int(TeleportAppear))
	w.WritePos(pt(0, 0))
	w.WritePos(pt(0, 0))
	w.WriteByteInt(0)

	// JumpDown
	w.WriteByteInt(int(JumpDown))
	w.WritePos(pt(0, 0))
	w.WritePos(pt(0, 0))
	w.WriteShort(0)
	w.WriteShort(0)
	w.WriteByteInt(0)
	w.WriteShort(0)

	// ChangeEquip
	w.WriteByteInt(int(EquipChange))
	w.WriteByteInt(0)

	// Skipped14
	w.WriteByteInt(int(Move14))
	w.WriteBytes(make([]byte, 9))

	// Skipped21
	w.WriteByteInt(int(Aran21))
	w.WriteBytes(make([]byte, 3))

	data := w.Bytes()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := packet.NewReader(data)
		_, _ = Parse(r)
	}
}
