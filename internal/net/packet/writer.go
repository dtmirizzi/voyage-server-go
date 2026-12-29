// Package packet is the little-endian packet codec, ported from
// net/packet/ByteBufOutPacket.java and net/packet/ByteBufInPacket.java.
package packet

import (
	"encoding/binary"
	"math"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// Point is a map position, the counterpart of java.awt.Point.
type Point struct {
	X, Y int32
}

// Writer builds an outgoing packet. The zero value is an empty packet.
// Like the Java class it is not safe for concurrent use.
type Writer struct {
	buf []byte
}

// NewWriter returns a writer with no opcode, as the handshake packet needs.
// Port of ByteBufOutPacket.java ByteBufOutPacket().
func NewWriter() *Writer {
	return &Writer{}
}

// NewOpcodeWriter returns a writer that starts with op as a short.
// Port of OutPacket.java create and ByteBufOutPacket.java ByteBufOutPacket(SendOpcode).
func NewOpcodeWriter(op opcodes.SendOpcode) *Writer {
	w := &Writer{}
	w.WriteShort(int(op))
	return w
}

// Bytes returns a copy of the packet. Port of ByteBufOutPacket.java getBytes.
func (w *Writer) Bytes() []byte {
	return append([]byte{}, w.buf...)
}

// WriteByte writes one byte. The error is always nil; it is there because go vet
// requires the io.ByteWriter signature of any method with this name.
// Port of ByteBufOutPacket.java writeByte(byte).
func (w *Writer) WriteByte(value byte) error {
	w.buf = append(w.buf, value)
	return nil
}

// WriteByteInt writes the low 8 bits of value, so it takes negative numbers too.
// Port of ByteBufOutPacket.java writeByte(int).
func (w *Writer) WriteByteInt(value int) {
	w.buf = append(w.buf, byte(value))
}

// WriteBytes writes value as is. Port of ByteBufOutPacket.java writeBytes.
func (w *Writer) WriteBytes(value []byte) {
	w.buf = append(w.buf, value...)
}

// WriteShort writes the low 16 bits of value. Port of ByteBufOutPacket.java writeShort.
func (w *Writer) WriteShort(value int) {
	w.buf = binary.LittleEndian.AppendUint16(w.buf, uint16(value))
}

// WriteInt writes 4 bytes. Port of ByteBufOutPacket.java writeInt.
func (w *Writer) WriteInt(value int32) {
	w.buf = binary.LittleEndian.AppendUint32(w.buf, uint32(value))
}

// WriteLong writes 8 bytes. Port of ByteBufOutPacket.java writeLong.
func (w *Writer) WriteLong(value int64) {
	w.buf = binary.LittleEndian.AppendUint64(w.buf, uint64(value))
}

// WriteDouble writes the IEEE 754 bits as a long. The Java codec has no such method;
// PacketCreator.java getNPCShop does it with writeLong(Double.doubleToLongBits(x)).
func (w *Writer) WriteDouble(value float64) {
	w.WriteLong(int64(math.Float64bits(value)))
}

// WriteBool writes 1 or 0 as a byte. Port of ByteBufOutPacket.java writeBool.
func (w *Writer) WriteBool(value bool) {
	if value {
		w.WriteByteInt(1)
	} else {
		w.WriteByteInt(0)
	}
}

// WriteMapleString writes a 2-byte length, then the characters, with no terminator.
// Port of ByteBufOutPacket.java writeString.
func (w *Writer) WriteMapleString(value string) {
	b := encodeASCII(value)
	w.WriteShort(len(b))
	w.WriteBytes(b)
}

// WriteASCIIString writes the characters alone: no length, terminator or padding.
// Java callers pad fixed-width fields themselves (StringUtil.getRightPaddedStr).
// Port of ByteBufOutPacket.java writeFixedString.
func (w *Writer) WriteASCIIString(value string) {
	w.WriteBytes(encodeASCII(value))
}

// WritePos writes x then y, each cut to a short. Port of ByteBufOutPacket.java writePos.
func (w *Writer) WritePos(value Point) {
	w.WriteShort(int(value.X))
	w.WriteShort(int(value.Y))
}

// WriteZeroBytes writes n zero bytes and panics if n is negative, as Java throws.
// Port of ByteBufOutPacket.java skip.
func (w *Writer) WriteZeroBytes(n int) {
	w.WriteBytes(make([]byte, n))
}

// encodeASCII matches String.getBytes(US_ASCII), the charset that
// CharsetConstants.java loads by default: an unmappable character becomes one '?'.
func encodeASCII(s string) []byte {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0x7F {
			r = '?'
		}
		b = append(b, byte(r))
	}
	return b
}
