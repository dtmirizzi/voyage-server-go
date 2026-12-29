package packet

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
)

// BoundsError is the panic value of a Reader asked to go outside its packet.
type BoundsError struct {
	Op       string // the Reader method
	Position int    // the reader's position at the time
	Arg      int    // the byte count, or the offset for Seek
	Size     int    // the whole packet's size
}

func (e *BoundsError) Error() string {
	return fmt.Sprintf("packet: %s(%d) at position %d is outside a packet of %d bytes",
		e.Op, e.Arg, e.Position, e.Size)
}

// Reader reads an incoming packet.
//
// Packets come from clients, so any read can run past the end. The Java codec throws
// there, which abandons the handler; Reader panics with a *BoundsError to do the same.
// Whoever dispatches packets must recover it (see Recover).
type Reader struct {
	buf []byte
	pos int
}

// NewReader returns a reader over data, without copying it.
// Port of ByteBufInPacket.java ByteBufInPacket(ByteBuf).
func NewReader(data []byte) *Reader {
	return &Reader{buf: data}
}

// Recover turns a Reader's panic into an error and lets every other panic through.
// It must be deferred directly: defer packet.Recover(&err).
func Recover(err *error) {
	switch r := recover().(type) {
	case nil:
	case *BoundsError:
		*err = r
	default:
		panic(r)
	}
}

// next consumes n bytes. A failed read does not move the position.
func (r *Reader) next(op string, n int) []byte {
	if n < 0 || n > r.Available() {
		panic(&BoundsError{Op: op, Position: r.pos, Arg: n, Size: len(r.buf)})
	}
	b := r.buf[r.pos : r.pos+n]
	r.pos += n
	return b
}

// Bytes returns a copy of the unread bytes, not of the whole packet.
// Port of ByteBufInPacket.java getBytes.
func (r *Reader) Bytes() []byte {
	return append([]byte{}, r.buf[r.pos:]...)
}

// ReadSignedByte reads one signed byte. It is not called ReadByte because go vet
// requires the io.ByteReader signature of any method with that name.
// Port of ByteBufInPacket.java readByte.
func (r *Reader) ReadSignedByte() int8 {
	return int8(r.next("ReadSignedByte", 1)[0])
}

// ReadUnsignedByte reads one byte as 0 to 255. Port of ByteBufInPacket.java readUnsignedByte.
func (r *Reader) ReadUnsignedByte() uint8 {
	return r.next("ReadUnsignedByte", 1)[0]
}

// ReadShort reads a signed 2-byte number. Port of ByteBufInPacket.java readShort.
func (r *Reader) ReadShort() int16 {
	return int16(binary.LittleEndian.Uint16(r.next("ReadShort", 2)))
}

// ReadInt reads a signed 4-byte number. Port of ByteBufInPacket.java readInt.
func (r *Reader) ReadInt() int32 {
	return int32(binary.LittleEndian.Uint32(r.next("ReadInt", 4)))
}

// ReadLong reads a signed 8-byte number. Port of ByteBufInPacket.java readLong.
func (r *Reader) ReadLong() int64 {
	return int64(binary.LittleEndian.Uint64(r.next("ReadLong", 8)))
}

// ReadDouble reads what Writer.WriteDouble writes. The Java codec has no counterpart.
func (r *Reader) ReadDouble() float64 {
	return math.Float64frombits(uint64(r.ReadLong()))
}

// ReadPos reads x then y as signed shorts. Port of ByteBufInPacket.java readPos.
func (r *Reader) ReadPos() Point {
	x := r.ReadShort()
	y := r.ReadShort()
	return Point{X: int32(x), Y: int32(y)}
}

// ReadLengthPrefixedString reads a signed 2-byte length and that many characters.
// A negative length panics; either way a bad length has itself been consumed.
// Port of ByteBufInPacket.java readString.
func (r *Reader) ReadLengthPrefixedString() string {
	n := int(r.ReadShort())
	return decodeASCII(r.next("ReadLengthPrefixedString", n))
}

// ReadBytes reads n bytes into a new slice. Port of ByteBufInPacket.java readBytes.
func (r *Reader) ReadBytes(n int) []byte {
	return append([]byte{}, r.next("ReadBytes", n)...)
}

// Skip passes over n bytes. Port of ByteBufInPacket.java skip.
func (r *Reader) Skip(n int) {
	r.next("Skip", n)
}

// Available returns the number of unread bytes. Port of ByteBufInPacket.java available.
func (r *Reader) Available() int {
	return len(r.buf) - r.pos
}

// Remaining is Available under the name the Go side uses.
func (r *Reader) Remaining() int {
	return r.Available()
}

// Seek moves to an offset from the packet's start; the end itself is allowed.
// Port of ByteBufInPacket.java seek.
func (r *Reader) Seek(offset int) {
	if offset < 0 || offset > len(r.buf) {
		panic(&BoundsError{Op: "Seek", Position: r.pos, Arg: offset, Size: len(r.buf)})
	}
	r.pos = offset
}

// Position returns the offset of the next read. Port of ByteBufInPacket.java getPosition.
func (r *Reader) Position() int {
	return r.pos
}

// String dumps the whole packet in hex with '_' at the position.
// Port of ByteBufInPacket.java toString.
func (r *Reader) String() string {
	return fmt.Sprintf("ByteBufInPacket[%X_%X]", r.buf[:r.pos], r.buf[r.pos:])
}

// decodeASCII matches new String(bytes, US_ASCII): a byte over 0x7F becomes U+FFFD.
func decodeASCII(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		if c > 0x7F {
			sb.WriteRune('\uFFFD')
		} else {
			sb.WriteByte(c)
		}
	}
	return sb.String()
}
