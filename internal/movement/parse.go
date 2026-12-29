package movement

import (
	"errors"
	"fmt"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ErrEmpty is a path with no commands. The count is a signed byte, so that includes
// 128 and up. Java ignores such packets.
// Port of tools/exceptions/EmptyMovementException.java.
var ErrEmpty = errors.New("movement: empty path")

// Parse reads a path. The reader ends up after its last command; what follows in the
// packet is left alone.
//
// The error is ErrEmpty, an *UnknownCommandError or, if the packet ends too soon, a
// *packet.BoundsError, perhaps wrapped. In every case Java does not pass the path on.
// The commands before the bad one are returned with the error, because Java applies
// commands as it reads them: except for a pet, they have moved the character by the
// time it finds the bad one. (Java even applies the part it read of a cut-off
// AbsoluteMove; that is not reproduced.)
//
// Port of AbstractMovementPacketHandler.java:46 parseMovement, which reads the same
// bytes as updatePosition at line 160. Unlike parseMovement it keeps ids 14 and 21, and
// does not reject a path of nothing else: only pets are read with parseMovement, and
// ApplyPet has that check.
func Parse(r *packet.Reader) (cmds []Command, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("movement: command %d: %w", len(cmds), err)
		}
	}()
	defer packet.Recover(&err)

	count := r.ReadSignedByte()
	if count < 1 {
		return nil, ErrEmpty
	}
	for range count {
		c, err := parseCommand(r)
		if err != nil {
			return cmds, err
		}
		cmds = append(cmds, c)
	}
	return cmds, nil
}

// parseCommand reads one command, panicking like the reader if the packet ends.
// Port of the loop body at AbstractMovementPacketHandler.java:53-151.
func parseCommand(r *packet.Reader) (Command, error) {
	id := ID(r.ReadSignedByte())
	// Go evaluates the reads of a composite literal in the order written.
	switch layoutOf(id) {
	case layoutAbsolute: // lines 58-64
		return AbsoluteMove{
			Type:     id,
			Pos:      r.ReadPos(),
			Velocity: r.ReadPos(),
			Foothold: r.ReadShort(),
			Stance:   r.ReadSignedByte(),
			Duration: r.ReadShort(),
		}, nil
	case layoutRelative: // lines 81-84
		return RelativeMove{
			Type:     id,
			Pos:      r.ReadPos(),
			Stance:   r.ReadSignedByte(),
			Duration: r.ReadShort(),
		}, nil
	case layoutTeleport: // lines 97-101
		return TeleportMove{
			Type:     id,
			Pos:      r.ReadPos(),
			Velocity: r.ReadPos(),
			Stance:   r.ReadSignedByte(),
		}, nil
	case layoutJumpDown: // lines 125-132
		return JumpDownMove{
			Pos:            r.ReadPos(),
			Velocity:       r.ReadPos(),
			Foothold:       r.ReadShort(),
			OriginFoothold: r.ReadShort(),
			Stance:         r.ReadSignedByte(),
			Duration:       r.ReadShort(),
		}, nil
	case layoutEquip: // line 111
		return ChangeEquip{Value: r.ReadSignedByte()}, nil
	case layoutSkip9: // line 108
		return Skipped14{Data: [9]byte(r.ReadBytes(9))}, nil
	case layoutSkip3: // line 145
		return Skipped21{Data: [3]byte(r.ReadBytes(3))}, nil
	}
	return nil, &UnknownCommandError{ID: id} // lines 148-150
}
