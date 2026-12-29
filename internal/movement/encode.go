package movement

import (
	"fmt"
	"math"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Encode writes a path as Parse reads it, giving the bytes a parsed path came from.
// It writes nothing and returns an error if there are no commands, more than fit the
// count, or one whose Type is not an id of its kind.
//
// Port of tools/PacketCreator.java:2270 serializeMovementList and the serialize methods
// of server/movement/*.java. Java never calls it, passing on the raw bytes instead,
// and it would lose ids 14 and 21, which it does not keep.
func Encode(w *packet.Writer, cmds []Command) error {
	if len(cmds) == 0 {
		return ErrEmpty
	}
	if len(cmds) > math.MaxInt8 {
		return fmt.Errorf("movement: %d commands in a path, at most %d fit", len(cmds), math.MaxInt8)
	}
	for i, c := range cmds {
		if layoutOf(c.ID()) != c.layout() {
			return fmt.Errorf("movement: command %d: %T cannot have id %d", i, c, c.ID())
		}
	}
	w.WriteByteInt(len(cmds))
	for _, c := range cmds {
		w.WriteByteInt(int(c.ID()))
		c.write(w)
	}
	return nil
}

func (c AbsoluteMove) write(w *packet.Writer) {
	w.WritePos(c.Pos)
	w.WritePos(c.Velocity)
	w.WriteShort(int(c.Foothold))
	w.WriteByteInt(int(c.Stance))
	w.WriteShort(int(c.Duration))
}

func (c RelativeMove) write(w *packet.Writer) {
	w.WritePos(c.Pos)
	w.WriteByteInt(int(c.Stance))
	w.WriteShort(int(c.Duration))
}

func (c TeleportMove) write(w *packet.Writer) {
	w.WritePos(c.Pos)
	w.WritePos(c.Velocity)
	w.WriteByteInt(int(c.Stance))
}

func (c JumpDownMove) write(w *packet.Writer) {
	w.WritePos(c.Pos)
	w.WritePos(c.Velocity)
	w.WriteShort(int(c.Foothold))
	w.WriteShort(int(c.OriginFoothold))
	w.WriteByteInt(int(c.Stance))
	w.WriteShort(int(c.Duration))
}

func (c ChangeEquip) write(w *packet.Writer) { w.WriteByteInt(int(c.Value)) }
func (c Skipped14) write(w *packet.Writer)   { w.WriteBytes(c.Data[:]) }
func (c Skipped21) write(w *packet.Writer)   { w.WriteBytes(c.Data[:]) }
