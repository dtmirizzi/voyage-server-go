package movement

import "github.com/dtmirizzi/voyage-go/internal/net/packet"

// Position is where something on a map is and how it stands.
type Position struct {
	X, Y     int32
	Stance   int8  // odd when facing left
	Foothold int16 // the platform under it, 0 in the air
}

// FacingLeft reports whether the stance faces left.
// Port of server/maps/AbstractAnimatedMapObject.java:50 isFacingLeft.
func (p Position) FacingLeft() bool {
	return p.Stance%2 != 0
}

// MonsterYOffset is the yOffset monsters are moved with, which keeps bosses from
// sinking out of the stage. Port of the argument at MoveLifeHandler.java:160; every
// other handler passes 0.
const MonsterYOffset = -2

// Apply returns where a path leaves a character. Port of
// AbstractMovementPacketHandler.java:160 updatePosition with a yOffset of 0.
//
//   - AbsoluteMove sets the position, the foothold and the stance.
//   - RelativeMove, TeleportMove and JumpDownMove set the stance only, so the server's
//     idea of the position lags until the next AbsoluteMove.
//   - ChangeEquip, Skipped14 and Skipped21 change nothing.
//
// Java takes the client's word for all of it: it does not compare the path's start with
// the position it has, and has no rule to correct a mismatch.
func Apply(pos Position, cmds []Command) Position {
	return ApplyOffset(pos, cmds, 0)
}

// ApplyOffset is Apply with yOffset added to the y of each AbsoluteMove; see
// MonsterYOffset. Java keeps a foothold for characters and monsters only, so for a
// summon or a dragon the Foothold means nothing.
// Port of AbstractMovementPacketHandler.java:160 updatePosition.
func ApplyOffset(pos Position, cmds []Command, yOffset int32) Position {
	for _, c := range cmds {
		switch c := c.(type) {
		case AbsoluteMove: // lines 169-189
			pos.X, pos.Y = c.Pos.X, c.Pos.Y+yOffset
			pos.Foothold = c.Foothold
			pos.Stance = c.Stance
		case RelativeMove: // lines 190-206
			pos.Stance = c.Stance
		case TeleportMove: // lines 207-220
			pos.Stance = c.Stance
		case JumpDownMove: // lines 239-246
			pos.Stance = c.Stance
		}
	}
	return pos
}

// ApplyPet returns where a path leaves a pet. It differs from Apply in that a
// TeleportMove sets the position too, since it is a kind of AbsoluteLifeMovement in
// Java, and that the foothold is never set.
//
// It reports false if the path has only ids 14 and 21. Java counts that as empty, and
// does not pass it on. After an error from Parse a pet must not be moved at all.
//
// Port of client/inventory/Pet.java:318 updatePosition and the check at
// AbstractMovementPacketHandler.java:154.
func ApplyPet(pos Position, cmds []Command) (Position, bool) {
	ok := false
	for _, c := range cmds {
		switch c := c.(type) {
		case Skipped14, Skipped21:
			continue
		case AbsoluteMove:
			pos.X, pos.Y, pos.Stance = c.Pos.X, c.Pos.Y, c.Stance
		case TeleportMove:
			pos.X, pos.Y, pos.Stance = c.Pos.X, c.Pos.Y, c.Stance
		case RelativeMove:
			pos.Stance = c.Stance
		case JumpDownMove:
			pos.Stance = c.Stance
		}
		ok = true
	}
	return pos, ok
}

// Idle returns the path the server sends for something that stands still, to put it
// where the server has it. As in Java, its foothold is 0.
// Port of server/maps/AbstractAnimatedMapObject.java:54 getIdleMovement.
func Idle(pos Position) []Command {
	return []Command{AbsoluteMove{Type: Normal, Pos: packet.Point{X: pos.X, Y: pos.Y}, Stance: pos.Stance}}
}
