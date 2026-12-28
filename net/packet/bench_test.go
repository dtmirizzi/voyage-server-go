package packet

import (
	"fmt"
	"testing"
)

func BenchmarkWriter(b *testing.B) {
	b.ReportAllocs()
	// Build a representative packet: opcode + mixed fields
	pt := Point{X: -12345, Y: 6789}
	payload := make([]byte, 64)
	for i := range payload {
		payload[i] = byte(i)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w := NewWriter()
		w.WriteShort(0x1234)                 // opcode
		w.WriteByteInt(0x55)                 // header flag
		w.WriteInt(1_000_000)                // some integer
		w.WriteShort(32000)                  // short value
		w.WriteBool(true)                    // bool flag
		w.WritePos(pt)                       // position
		w.WriteMapleString("HelloMapleStory") // string
		w.WriteBytes(payload)                // blob
		_ = w.Bytes()
	}
}

func BenchmarkReader(b *testing.B) {
	b.ReportAllocs()
	// Build the same packet the writer benchmark produces
	pt := Point{X: -12345, Y: 6789}
	payload := make([]byte, 64)
	for i := range payload {
		payload[i] = byte(i)
	}
	w := NewWriter()
	w.WriteShort(0x1234)
	w.WriteByteInt(0x55)
	w.WriteInt(1_000_000)
	w.WriteShort(32000)
	w.WriteBool(true)
	w.WritePos(pt)
	w.WriteMapleString("HelloMapleStory")
	w.WriteBytes(payload)
	data := w.Bytes()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := NewReader(data)
		_ = r.ReadShort()                     // opcode
		_ = r.ReadUnsignedByte()              // header flag
		_ = r.ReadInt()                       // integer
		_ = r.ReadShort()                     // short
		_ = r.ReadSignedByte() != 0           // bool
		_ = r.ReadPos()                       // position
		_ = r.ReadLengthPrefixedString()      // string
		_ = r.ReadBytes(64)                   // blob
	}
}

func BenchmarkWriteMapleString(b *testing.B) {
	b.ReportAllocs()
	sizes := []int{0, 8, 32, 128, 256}
	for _, size := range sizes {
		s := string(make([]byte, size))
		b.Run(fmt.Sprintf("len=%d", size), func(b *testing.B) {
			w := NewWriter()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				w.WriteMapleString(s)
				w.buf = w.buf[:0]
			}
		})
	}
}

func BenchmarkReadLengthPrefixedString(b *testing.B) {
	b.ReportAllocs()
	sizes := []int{0, 8, 32, 128, 256}
	for _, size := range sizes {
		s := string(make([]byte, size))
		// Pre-encode the string
		w := NewWriter()
		w.WriteMapleString(s)
		data := w.Bytes()

		b.Run(fmt.Sprintf("len=%d", size), func(b *testing.B) {
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				r := NewReader(data)
				_ = r.ReadLengthPrefixedString()
			}
		})
	}
}