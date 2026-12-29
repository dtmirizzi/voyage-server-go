// Package movement reads, applies and writes the movement paths of characters,
// monsters, summons, dragons and pets.
//
// A path is a command count, then that many commands of an id and a layout that
// depends on it. Port of server/movement/*.java and
// net/server/channel/handlers/AbstractMovementPacketHandler.java.
//
// Java passes a path on to the other players as the raw bytes it came in, not as
// parsed commands (tools/PacketCreator.java:2262 rebroadcastMovementList). A handler
// can do the same with the bytes between the reader's positions before and after Parse,
// or use Encode, which gives the same bytes.
package movement

import (
	"fmt"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ID is a movement command id, a signed byte as in Java.
type ID int8

// The v83 command ids. The names are from the comments in
// AbstractMovementPacketHandler.java:54-140; those Java does not explain have numbers.
const (
	Normal            ID = 0
	Jump              ID = 1
	Knockback         ID = 2
	TeleportDisappear ID = 3
	TeleportAppear    ID = 4
	Move5             ID = 5
	FlashJump         ID = 6
	Assaulter         ID = 7
	Assassinate       ID = 8
	Rush              ID = 9
	EquipChange       ID = 10
	Chair             ID = 11
	Move12            ID = 12
	ShotJumpBack      ID = 13
	Move14            ID = 14 // "jump down (?)", but JumpDown is what the server treats as one
	JumpDown          ID = 15
	Float16           ID = 16
	Float17           ID = 17
	Move18            ID = 18
	Spring            ID = 19
	AranCombatStep    ID = 20
	Aran21            ID = 21 // "causes aran to do weird stuff when attacking"
	Move22            ID = 22
)

// layout is the shape of a command after its id.
type layout uint8

const (
	layoutUnknown layout = iota
	layoutAbsolute
	layoutRelative
	layoutTeleport
	layoutJumpDown
	layoutEquip
	layoutSkip9
	layoutSkip3
)

// layoutOf is the switch of AbstractMovementPacketHandler.java:54-151.
func layoutOf(id ID) layout {
	switch id {
	case Normal, Move5, Float17:
		return layoutAbsolute
	case Jump, Knockback, FlashJump, Move12, ShotJumpBack, Float16, Move18, Spring, AranCombatStep, Move22:
		return layoutRelative
	case TeleportDisappear, TeleportAppear, Assaulter, Assassinate, Rush, Chair:
		return layoutTeleport
	case JumpDown:
		return layoutJumpDown
	case EquipChange:
		return layoutEquip
	case Move14:
		return layoutSkip9
	case Aran21:
		return layoutSkip3
	}
	return layoutUnknown
}

// Command is one step of a path: an AbsoluteMove, RelativeMove, TeleportMove,
// JumpDownMove, ChangeEquip, Skipped14 or Skipped21.
type Command interface {
	// ID returns the command id.
	ID() ID
	layout() layout
	write(w *packet.Writer) // everything after the id
}

// AbsoluteMove is a move to a point (ids 0, 5 and 17), and the only command that tells
// the server where a character is. Port of server/movement/AbsoluteLifeMovement.java.
type AbsoluteMove struct {
	Type     ID
	Pos      packet.Point
	Velocity packet.Point // Java's pixelsPerSecond or "wobble"
	Foothold int16        // 0 in the air
	Stance   int8         // Java's newstate
	Duration int16        // milliseconds
}

// RelativeMove is a jump, knockback and the like (ids 1, 2, 6, 12, 13, 16, 18, 19, 20
// and 22). Pos is not a place on the map: the client sends a speed in it.
// Port of server/movement/RelativeLifeMovement.java.
type RelativeMove struct {
	Type     ID
	Pos      packet.Point
	Stance   int8
	Duration int16
}

// TeleportMove is a jump to a point (ids 3, 4, 7, 8, 9 and 11).
// Port of server/movement/TeleportMovement.java.
//
// Java's fields are kept, but they do not match what the client sends. The nine bytes
// after the id are a point, a foothold, a stance and a duration to the client
// (apps/Voyage-Client/src/net/proto.js writeMovement), so Velocity.X is really the
// foothold, the low byte of Velocity.Y the stance and its high byte the low byte of the
// duration, and Stance the high byte of the duration: normally 0.
type TeleportMove struct {
	Type     ID
	Pos      packet.Point
	Velocity packet.Point
	Stance   int8
}

// JumpDownMove is a drop through a platform (id 15).
// Port of server/movement/JumpDownMovement.java.
type JumpDownMove struct {
	Pos            packet.Point
	Velocity       packet.Point
	Foothold       int16
	OriginFoothold int16 // the one dropped from
	Stance         int8
	Duration       int16
}

// ChangeEquip is a change of equipment on the way (id 10).
// Port of server/movement/ChangeEquip.java.
type ChangeEquip struct {
	Value int8 // Java's wui
}

// Skipped14 is id 14, which Java skips over (AbstractMovementPacketHandler.java:107).
// The bytes are kept for Encode.
type Skipped14 struct{ Data [9]byte }

// Skipped21 is id 21, which Java skips over (AbstractMovementPacketHandler.java:140).
// The bytes are kept for Encode.
type Skipped21 struct{ Data [3]byte }

// ID implements Command.
func (c AbsoluteMove) ID() ID { return c.Type }

// ID implements Command.
func (c RelativeMove) ID() ID { return c.Type }

// ID implements Command.
func (c TeleportMove) ID() ID { return c.Type }

// ID implements Command.
func (JumpDownMove) ID() ID { return JumpDown }

// ID implements Command.
func (ChangeEquip) ID() ID { return EquipChange }

// ID implements Command.
func (Skipped14) ID() ID { return Move14 }

// ID implements Command.
func (Skipped21) ID() ID { return Aran21 }

func (AbsoluteMove) layout() layout { return layoutAbsolute }
func (RelativeMove) layout() layout { return layoutRelative }
func (TeleportMove) layout() layout { return layoutTeleport }
func (JumpDownMove) layout() layout { return layoutJumpDown }
func (ChangeEquip) layout() layout  { return layoutEquip }
func (Skipped14) layout() layout    { return layoutSkip9 }
func (Skipped21) layout() layout    { return layoutSkip3 }

// UnknownCommandError is a command id the server does not know. Its length is unknown
// too, so the rest of the path cannot be read.
type UnknownCommandError struct {
	ID ID
}

func (e *UnknownCommandError) Error() string {
	return fmt.Sprintf("movement: unknown command %d", e.ID)
}
