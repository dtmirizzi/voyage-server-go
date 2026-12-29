package packet

import (
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

func roundTrip[T comparable](t *testing.T, name string, write func(*Writer, T), read func(*Reader) T, size int, values ...T) {
	t.Helper()
	for _, v := range values {
		w := NewWriter()
		write(w, v)
		r := NewReader(w.Bytes())
		if r.Remaining() != size {
			t.Errorf("%s(%v) wrote %d bytes, want %d", name, v, r.Remaining(), size)
		}
		if got := read(r); got != v {
			t.Errorf("%s: wrote %v, read %v", name, v, got)
		}
		if r.Remaining() != 0 {
			t.Errorf("%s(%v): %d bytes left over", name, v, r.Remaining())
		}
	}
}

func TestRoundTripNumbers(t *testing.T) {
	roundTrip(t, "WriteByte", func(w *Writer, v uint8) { _ = w.WriteByte(v) }, (*Reader).ReadUnsignedByte, 1, 0, 1, 127, 128, 255)
	roundTrip(t, "WriteByteInt", func(w *Writer, v int8) { w.WriteByteInt(int(v)) }, (*Reader).ReadSignedByte, 1, 0, 127, -1, -128)
	roundTrip(t, "WriteShort", func(w *Writer, v int16) { w.WriteShort(int(v)) }, (*Reader).ReadShort, 2, 0, 12345, -1, math.MaxInt16, math.MinInt16)
	roundTrip(t, "WriteInt", (*Writer).WriteInt, (*Reader).ReadInt, 4, 0, 1234567890, -1, math.MaxInt32, math.MinInt32)
	roundTrip(t, "WriteLong", (*Writer).WriteLong, (*Reader).ReadLong, 8, 0, -1, math.MaxInt64, math.MinInt64)
	roundTrip(t, "WriteDouble", (*Writer).WriteDouble, (*Reader).ReadDouble, 8, 0, 0.7, -1.5, math.MaxFloat64, math.Inf(-1))
	roundTrip(t, "WriteBool", (*Writer).WriteBool, func(r *Reader) bool { return r.ReadSignedByte() == 1 }, 1, true, false)
	roundTrip(t, "WritePos", (*Writer).WritePos, (*Reader).ReadPos, 4, Point{}, Point{111, 222}, Point{-5, -32768})
}

func TestRoundTripStringsAndBytes(t *testing.T) {
	for _, s := range []string{"", "a", "abc", "a\x00b", strings.Repeat("x", 32767)} {
		roundTrip(t, "WriteMapleString", (*Writer).WriteMapleString, (*Reader).ReadLengthPrefixedString, 2+len(s), s)
		n := len(s)
		roundTrip(t, "WriteASCIIString", (*Writer).WriteASCIIString, func(r *Reader) string { return string(r.ReadBytes(n)) }, n, s)
		roundTrip(t, "WriteBytes", func(w *Writer, v string) { w.WriteBytes([]byte(v)) }, func(r *Reader) string { return string(r.ReadBytes(n)) }, n, s)
	}
	roundTrip(t, "WriteZeroBytes", func(w *Writer, _ string) { w.WriteZeroBytes(3) }, func(r *Reader) string { return string(r.ReadBytes(3)) }, 3, "\x00\x00\x00")
}

// The hex in this test came from running the Java server's own PacketCreator and
// ByteBufOutPacket classes with the same arguments, not from the Go code.
func TestGoldenPackets(t *testing.T) {
	ip := []byte{192, 168, 1, 200}
	serverList := func(channels int) *Writer {
		w := NewOpcodeWriter(opcodes.Send_SERVERLIST)
		w.WriteByteInt(0)
		w.WriteMapleString("Scania")
		w.WriteByteInt(2)
		w.WriteMapleString("Hi")
		w.WriteByteInt(100)
		w.WriteByteInt(0)
		w.WriteByteInt(100)
		w.WriteByteInt(0)
		w.WriteByteInt(0)
		w.WriteByteInt(channels)
		for id := 1; id <= channels; id++ {
			w.WriteMapleString("Scania-" + string(rune('0'+id)))
			w.WriteInt(0)
			w.WriteByteInt(1)
			w.WriteByteInt(id - 1)
			w.WriteBool(false)
		}
		w.WriteShort(0)
		return w
	}

	tests := []struct {
		name  string
		build func() *Writer
		want  string
	}{
		{"getPing", func() *Writer { return NewOpcodeWriter(opcodes.Send_PING) }, "1100"},
		{"getHello", func() *Writer {
			w := NewWriter()
			w.WriteShort(0x0E)
			w.WriteShort(83)
			w.WriteShort(1)
			w.WriteByteInt(49)
			w.WriteBytes([]byte{5, 6, 7, 8})
			w.WriteBytes([]byte{1, 2, 3, 4})
			w.WriteByteInt(8)
			return w
		}, "0e005300010031050607080102030408"},
		{"getServerList, no channels", func() *Writer { return serverList(0) },
			"0a000006005363616e696102020048696400640000000000"},
		{"getServerList, two channels", func() *Writer { return serverList(2) },
			"0a000006005363616e6961020200486964006400000208005363616e69612d310000000001000008005363616e69612d32000000000101000000"},
		{"getEndOfServerList", func() *Writer {
			w := NewOpcodeWriter(opcodes.Send_SERVERLIST)
			w.WriteByteInt(0xFF)
			return w
		}, "0a00ff"},
		{"getServerIP", func() *Writer {
			w := NewOpcodeWriter(opcodes.Send_SERVER_IP)
			w.WriteShort(0)
			w.WriteBytes(ip)
			w.WriteShort(7575)
			w.WriteInt(123456)
			w.WriteZeroBytes(5)
			return w
		}, "0c000000c0a801c8971d40e201000000000000"},
		{"getChannelChange, port over 32767", func() *Writer {
			w := NewOpcodeWriter(opcodes.Send_CHANGE_CHANNEL)
			w.WriteByteInt(1)
			w.WriteBytes(ip)
			w.WriteShort(40000)
			return w
		}, "100001c0a801c8409c"},
		{"getChatText, unmappable characters", func() *Writer {
			w := NewOpcodeWriter(opcodes.Send_CHATTEXT)
			w.WriteInt(-2)
			w.WriteBool(true)
			w.WriteMapleString("h\u00e9llo \U0001F600!")
			w.WriteByteInt(1)
			return w
		}, "a200feffffff010800683f6c6c6f203f2101"},
		{"charNameResponse, empty name", func() *Writer {
			w := NewOpcodeWriter(opcodes.Send_CHAR_NAME_RESPONSE)
			w.WriteMapleString("")
			w.WriteByteInt(1)
			return w
		}, "0d00000001"},
		{"sendRecommended", func() *Writer {
			w := NewOpcodeWriter(opcodes.Send_RECOMMENDED_WORLD_MESSAGE)
			w.WriteByteInt(2)
			w.WriteInt(0)
			w.WriteMapleString("Scania")
			w.WriteInt(1)
			w.WriteMapleString("Bera")
			return w
		}, "1b00020000000006005363616e696101000000040042657261"},
		{"getShowMesoGain, negative", func() *Writer {
			w := NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO)
			w.WriteByteInt(0)
			w.WriteShort(1)
			w.WriteInt(-500)
			w.WriteShort(0)
			return w
		}, "27000001000cfeffff0000"},
		{"every primitive, with truncation", func() *Writer {
			w := NewWriter()
			w.WriteByteInt(-1)
			w.WriteByteInt(511)
			w.WriteShort(-2)
			w.WriteShort(70000)
			w.WriteInt(-3)
			w.WriteLong(math.MinInt64)
			w.WriteBool(true)
			w.WritePos(Point{-5, 40000})
			w.WriteZeroBytes(3)
			w.WriteASCIIString("ab")
			w.WriteDouble(0.7)
			return w
		}, "fffffeff7011fdffffff000000000000008001fbff409c0000006162666666666666e63f"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hex.EncodeToString(tt.build().Bytes()); got != tt.want {
				t.Errorf("\n got %s\nwant %s", got, tt.want)
			}
		})
	}
}

// Each case, and the position after it, matches what the Java class does: it throws
// where ok is false.
func TestReaderBounds(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		read func(*Reader)
		ok   bool
		pos  int
	}{
		{"short from one byte", []byte{1}, func(r *Reader) { r.ReadShort() }, false, 0},
		{"byte from nothing", nil, func(r *Reader) { r.ReadSignedByte() }, false, 0},
		{"negative string length", []byte{255, 255}, func(r *Reader) { r.ReadLengthPrefixedString() }, false, 2},
		{"string length past the end", []byte{5, 0, 1}, func(r *Reader) { r.ReadLengthPrefixedString() }, false, 2},
		{"seek to the end", []byte{1, 2}, func(r *Reader) { r.Seek(2) }, true, 2},
		{"seek past the end", []byte{1, 2}, func(r *Reader) { r.Seek(3) }, false, 0},
		{"seek negative", []byte{1, 2}, func(r *Reader) { r.Seek(-1) }, false, 0},
		{"skip negative", []byte{1, 2}, func(r *Reader) { r.Skip(-1) }, false, 0},
		{"skip past the end", []byte{1, 2}, func(r *Reader) { r.Skip(3) }, false, 0},
		{"read negative count", []byte{1, 2}, func(r *Reader) { r.ReadBytes(-1) }, false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewReader(tt.data)
			err := func() (err error) {
				defer Recover(&err)
				tt.read(r)
				return nil
			}()
			var bounds *BoundsError
			if tt.ok && err != nil || !tt.ok && !errors.As(err, &bounds) {
				t.Errorf("err = %v, want ok = %v", err, tt.ok)
			}
			if r.Position() != tt.pos {
				t.Errorf("position = %d, want %d", r.Position(), tt.pos)
			}
		})
	}
}

func TestRecoverPassesOtherPanics(t *testing.T) {
	defer func() {
		if r := recover(); r != "other" {
			t.Errorf("recovered %v, want the original panic", r)
		}
	}()
	var err error
	defer Recover(&err)
	panic("other")
}

func TestReaderNavigation(t *testing.T) {
	r := NewReader([]byte{40, 41, 42, 43, 44, 45})
	r.Skip(1)
	r.ReadShort()
	if r.Position() != 3 || r.Available() != 3 || r.Remaining() != 3 {
		t.Errorf("position %d, available %d, remaining %d", r.Position(), r.Available(), r.Remaining())
	}
	r.Seek(2)
	if got := r.ReadSignedByte(); got != 42 {
		t.Errorf("after Seek(2) read %d", got)
	}
	r.Seek(0)
	if got := r.ReadSignedByte(); got != 40 {
		t.Errorf("after Seek(0) read %d", got)
	}
}

func TestReaderBytesAndString(t *testing.T) {
	r := NewReader([]byte{1, 2, 3})
	r.ReadSignedByte()
	if got := hex.EncodeToString(r.Bytes()); got != "0203" {
		t.Errorf("Bytes = %s, want only the unread part", got)
	}
	if got := r.String(); got != "ByteBufInPacket[01_0203]" {
		t.Errorf("String = %s", got)
	}
}

func TestReadStringNonASCII(t *testing.T) {
	r := NewReader([]byte{2, 0, 0xE9, 0x41})
	if got := r.ReadLengthPrefixedString(); got != "\uFFFDA" {
		t.Errorf("got %q", got)
	}
}

func TestReturnedSlicesAreCopies(t *testing.T) {
	w := NewWriter()
	w.WriteShort(1)
	w.Bytes()[0] = 9
	r := NewReader(w.Bytes())
	r.ReadBytes(2)[0] = 9
	r.Seek(0)
	if got := r.ReadShort(); got != 1 {
		t.Errorf("a returned slice shares memory with the packet: read %d", got)
	}
}
