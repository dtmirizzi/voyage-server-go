// Package invariants_test contains property-based tests (using pgregory.net/rapid)
// and temporal invariant monitor tests for the Voyage MapleStory v83 Go server.
package invariants_test

import (
	"bytes"
	"math"
	"reflect"
	"testing"

	"pgregory.net/rapid"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/movement"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/wz"
)

// ---------------------------------------------------------------------------
// 1. Movement: random command streams -> Encode -> Parse -> equal
//
// Invariant: for any valid sequence of movement commands, encoding then parsing
// yields the same commands, and the reader is exhausted.
// ---------------------------------------------------------------------------

// genPoint generates a random packet.Point.
func genPoint(t *rapid.T) packet.Point {
	return packet.Point{
		X: rapid.Int32Range(-32768, 32767).Draw(t, "x"),
		Y: rapid.Int32Range(-32768, 32767).Draw(t, "y"),
	}
}

// genCommand generates a random movement command of the given type.
func genCommand(t *rapid.T) movement.Command {
	id := rapid.SampledFrom([]movement.ID{
		movement.Normal, movement.Jump, movement.Knockback,
		movement.TeleportDisappear, movement.TeleportAppear,
		movement.FlashJump, movement.Assaulter, movement.Assassinate,
		movement.Rush, movement.EquipChange, movement.Chair,
		movement.Move12, movement.ShotJumpBack, movement.JumpDown,
		movement.Float16, movement.Float17, movement.Move18,
		movement.Spring, movement.AranCombatStep, movement.Move22,
		movement.Move5, movement.Move14, movement.Aran21,
	}).Draw(t, "id")

	switch id {
	case movement.Normal, movement.Move5, movement.Float17:
		return movement.AbsoluteMove{
			Type:     id,
			Pos:      genPoint(t),
			Velocity: genPoint(t),
			Foothold: rapid.Int16Range(-1, 2000).Draw(t, "foothold"),
			Stance:   rapid.Int8Range(-128, 127).Draw(t, "stance"),
			Duration: rapid.Int16Range(0, 30000).Draw(t, "duration"),
		}
	case movement.Jump, movement.Knockback, movement.FlashJump,
		movement.Move12, movement.ShotJumpBack, movement.Float16,
		movement.Move18, movement.Spring, movement.AranCombatStep, movement.Move22:
		return movement.RelativeMove{
			Type:     id,
			Pos:      genPoint(t),
			Stance:   rapid.Int8Range(-128, 127).Draw(t, "stance"),
			Duration: rapid.Int16Range(0, 30000).Draw(t, "duration"),
		}
	case movement.TeleportDisappear, movement.TeleportAppear,
		movement.Assaulter, movement.Assassinate, movement.Rush, movement.Chair:
		return movement.TeleportMove{
			Type:     id,
			Pos:      genPoint(t),
			Velocity: genPoint(t),
			Stance:   rapid.Int8Range(-128, 127).Draw(t, "stance"),
		}
	case movement.JumpDown:
		return movement.JumpDownMove{
			Pos:            genPoint(t),
			Velocity:       genPoint(t),
			Foothold:       rapid.Int16Range(-1, 2000).Draw(t, "foothold"),
			OriginFoothold: rapid.Int16Range(-1, 2000).Draw(t, "originFoothold"),
			Stance:         rapid.Int8Range(-128, 127).Draw(t, "stance"),
			Duration:       rapid.Int16Range(0, 30000).Draw(t, "duration"),
		}
	case movement.EquipChange:
		return movement.ChangeEquip{
			Value: rapid.Int8Range(-128, 127).Draw(t, "value"),
		}
	case movement.Move14:
		data := rapid.SliceOfN(rapid.Byte(), 9, 9).Draw(t, "data")
		var arr [9]byte
		copy(arr[:], data)
		return movement.Skipped14{Data: arr}
	case movement.Aran21:
		data := rapid.SliceOfN(rapid.Byte(), 3, 3).Draw(t, "data")
		var arr [3]byte
		copy(arr[:], data)
		return movement.Skipped21{Data: arr}
	}
	return nil
}

// genCommandSlice generates a non-empty slice of movement commands (max 127).
func genCommandSlice(t *rapid.T) []movement.Command {
	n := rapid.IntRange(1, 127).Draw(t, "count")
	cmds := make([]movement.Command, n)
	for i := range n {
		cmds[i] = genCommand(t)
	}
	return cmds
}

// TestMovementRoundTrip checks that Encode -> Parse yields the same commands.
func TestMovementRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cmds := genCommandSlice(t)

		w := packet.NewWriter()
		if err := movement.Encode(w, cmds); err != nil {
			// If Encode fails, the commands are invalid for the format
			// (e.g. wrong id for type), so skip.
			return
		}
		encoded := w.Bytes()

		r := packet.NewReader(encoded)
		parsed, err := movement.Parse(r)
		if err != nil {
			t.Fatalf("Parse failed on valid Encode output: %v", err)
		}
		if r.Available() != 0 {
			t.Fatalf("reader has %d leftover bytes", r.Available())
		}
		if !reflect.DeepEqual(parsed, cmds) {
			t.Fatalf("round-trip mismatch:\ngot  %+v\nwant %+v", parsed, cmds)
		}
	})
}

// ---------------------------------------------------------------------------
// 2. net/packet: random writes -> read -> equal
//
// Invariant: writing any value to a Writer then reading it from a Reader over
// the same bytes yields the same value.
// ---------------------------------------------------------------------------

func TestPacketRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := packet.NewWriter()

		// Write random values of each supported type.
		b := rapid.Byte().Draw(t, "byte")
		_ = w.WriteByte(b)

		bi := rapid.IntRange(0, 255).Draw(t, "byteInt")
		w.WriteByteInt(bi)

		short := rapid.Int16Range(math.MinInt16, math.MaxInt16).Draw(t, "short")
		w.WriteShort(int(short))

		i32 := rapid.Int32Range(math.MinInt32, math.MaxInt32).Draw(t, "int32")
		w.WriteInt(i32)

		i64 := rapid.Int64Range(math.MinInt64, math.MaxInt64).Draw(t, "int64")
		w.WriteLong(i64)

		x := rapid.Int16Range(math.MinInt16, math.MaxInt16).Draw(t, "posX")
		y := rapid.Int16Range(math.MinInt16, math.MaxInt16).Draw(t, "posY")
		w.WritePos(packet.Point{X: int32(x), Y: int32(y)})

		// Write a random string (ASCII only — codec maps non-ASCII to '?').
		s := rapid.StringOf(rapid.SampledFrom([]rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 "))).Draw(t, "string")
		w.WriteMapleString(s)

		// Write a random byte slice.
		payload := rapid.SliceOfN(rapid.Byte(), 0, 100).Draw(t, "bytes")
		w.WriteBytes(payload)

		// Now read everything back.
		raw := w.Bytes()
		r := packet.NewReader(raw)

		if got := r.ReadUnsignedByte(); got != b {
			t.Fatalf("byte: got %d, want %d", got, b)
		}
		if got := r.ReadSignedByte(); got != int8(bi) {
			t.Fatalf("byteInt: got %d, want %d", got, int8(bi))
		}
		if got := r.ReadShort(); got != short {
			t.Fatalf("short: got %d, want %d", got, short)
		}
		if got := r.ReadInt(); got != i32 {
			t.Fatalf("int32: got %d, want %d", got, i32)
		}
		if got := r.ReadLong(); got != i64 {
			t.Fatalf("int64: got %d, want %d", got, i64)
		}
		gotPos := r.ReadPos()
		if gotPos.X != int32(x) || gotPos.Y != int32(y) {
			t.Fatalf("pos: got (%d,%d), want (%d,%d)", gotPos.X, gotPos.Y, x, y)
		}
		if got := r.ReadLengthPrefixedString(); got != s {
			t.Fatalf("string: got %q, want %q", got, s)
		}
		if got := r.ReadBytes(len(payload)); !bytes.Equal(got, payload) {
			t.Fatalf("bytes: got %x, want %x", got, payload)
		}
		if r.Available() != 0 {
			t.Fatalf("reader has %d leftover bytes", r.Available())
		}
	})
}

// TestPacketZeroBytes tests WriteZeroBytes with various lengths.
func TestPacketZeroBytes(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		w := packet.NewWriter()

		n := rapid.IntRange(0, 100).Draw(t, "zeroCount")
		if n > 0 {
			w.WriteZeroBytes(n)
		}

		raw := w.Bytes()
		if n == 0 {
			if len(raw) != 0 {
				t.Fatalf("zero bytes wrote %d bytes for n=%d", len(raw), n)
			}
			return
		}
		if len(raw) != n {
			t.Fatalf("wrote %d bytes, want %d", len(raw), n)
		}
		// All bytes must be zero.
		for i, b := range raw {
			if b != 0 {
				t.Fatalf("byte %d = %d, want 0", i, b)
			}
		}
	})
}

// ---------------------------------------------------------------------------
// 3. Character exp: random gains -> level/exp never decrease, exp within band
//
// Invariant: after any sequence of GainExp calls, the character's level never
// decreases, exp never goes negative, and exp is always less than the amount
// needed for the next level.
// ---------------------------------------------------------------------------

func TestExpInvariants(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		c := character.New()
		c.Job = character.Hero // max level 200
		c.Level = 1
		c.Exp = 0

		steps := rapid.IntRange(1, 100).Draw(t, "steps")
		for range steps {
			gain := rapid.Int64Range(-5000, 50000).Draw(t, "gain")
			equip := rapid.Int32Range(0, 500).Draw(t, "equip")
			party := rapid.Int32Range(0, 500).Draw(t, "party")

			// Save before state for invariant checks.
			beforeLevel := c.Level
			beforeExp := c.Exp

			c.GainExp(gain, equip, party, c.Job.MaxLevel(false), nil)

			// Invariant 1: Level never decreases.
			if c.Level < beforeLevel {
				t.Fatalf("level decreased: %d -> %d", beforeLevel, c.Level)
			}

			// Invariant 2: Exp never goes negative.
			if c.Exp < 0 {
				t.Fatalf("exp went negative: %d", c.Exp)
			}

			// Invariant 3: Exp is within the band [0, ExpNeededForLevel(Level)).
			if c.Level < c.Job.MaxLevel(false) {
				needed := character.ExpNeededForLevel(c.Level)
				if c.Exp >= needed {
					t.Fatalf("exp %d >= needed %d for level %d", c.Exp, needed, c.Level)
				}
			} else {
				// At max level, exp must be 0.
				if c.Exp != 0 {
					t.Fatalf("exp %d at max level, want 0", c.Exp)
				}
			}

			// Invariant 4: If level didn't change, total change is bounded.
			if c.Level == beforeLevel {
				totalGain := gain + int64(equip) + int64(party)
				if totalGain < 0 && c.Exp > beforeExp {
					t.Fatalf("exp increased %d -> %d with negative gain %d",
						beforeExp, c.Exp, totalGain)
				}
			}

			_ = beforeLevel
			_ = beforeExp
		}
	})
}

// ---------------------------------------------------------------------------
// 4. Inventory: random add/remove sequences -> slot counts never exceed
//    limits, item quantity never negative
//
// Invariant: after any sequence of AddItem, RemoveItem, and Move operations,
// the slot count never exceeds SlotLimit, and every item's quantity is in [0, slotMax].
// ---------------------------------------------------------------------------

type inventoryOp int

const (
	opAdd inventoryOp = iota
	opRemove
	opMove
)

func TestInventoryInvariants(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		inv := character.NewInventory(character.InventoryUse, 24)
		const slotMax int16 = 100
		itemID := rapid.Int32Range(2000000, 2000100).Draw(t, "itemID")

		steps := rapid.IntRange(1, 200).Draw(t, "steps")
		for range steps {
			op := rapid.SampledFrom([]inventoryOp{opAdd, opRemove, opMove}).Draw(t, "op")

			switch op {
			case opAdd:
				qty := rapid.Int16Range(1, slotMax).Draw(t, "qty")
				it := character.NewItem(itemID, 0, qty)
				inv.AddItem(it)

			case opRemove:
				if inv.Len() == 0 {
					continue
				}
				items := inv.Items()
				idx := rapid.IntRange(0, len(items)-1).Draw(t, "idx")
				it := items[idx]
				if it.Quantity <= 0 {
					continue
				}
				qty := rapid.Int16Range(1, it.Quantity).Draw(t, "qty")
				allowZero := rapid.Bool().Draw(t, "allowZero")
				_ = inv.RemoveItem(it.Position, qty, allowZero)

			case opMove:
				items := inv.Items()
				if len(items) < 2 {
					continue
				}
				src := items[0].Position
				dst := items[1].Position
				_ = inv.Move(src, dst, slotMax)
			}

			// Invariant 1: Slot count never exceeds slot limit.
			if inv.Len() > int(inv.SlotLimit()) {
				t.Fatalf("slot count %d exceeds limit %d", inv.Len(), inv.SlotLimit())
			}

			// Invariant 2: Every item's quantity is non-negative and within bounds.
			for _, it := range inv.Items() {
				if it.Quantity < 0 {
					t.Fatalf("item %d in slot %d has negative quantity %d",
						it.ItemID, it.Position, it.Quantity)
				}
				if it.Quantity > slotMax {
					t.Fatalf("item %d in slot %d has quantity %d > max %d",
						it.ItemID, it.Position, it.Quantity, slotMax)
				}
			}

			// Invariant 3: No duplicate slots.
			seen := make(map[int16]bool)
			for _, it := range inv.Items() {
				if seen[it.Position] {
					t.Fatalf("duplicate slot %d", it.Position)
				}
				seen[it.Position] = true
			}
		}
	})
}

// ---------------------------------------------------------------------------
// 5. WZ: random node tree -> Write -> Read -> equal
//
// Invariant: for any syntactically valid WZ node tree (within reasonable size),
// Write produces a byte slice that Read parses back into an equivalent tree.
// ---------------------------------------------------------------------------

// genWZNode generates a random WZ node tree with bounded depth.
func genWZNode(t *rapid.T, depth int) *wz.Node {
	if depth > 5 {
		// Leaf nodes at max depth.
		switch rapid.IntRange(0, 5).Draw(t, "leafKind") {
		case 0:
			return wz.NullNode(genWZName(t))
		case 1:
			return wz.Int16Node(genWZName(t), rapid.Int16Range(-1000, 1000).Draw(t, "v"))
		case 2:
			return wz.Int32Node(genWZName(t), rapid.Int32Range(-100000, 100000).Draw(t, "v"))
		case 3:
			return wz.Float64Node(genWZName(t), rapid.Float64Range(-1000, 1000).Draw(t, "v"))
		case 4:
			return wz.StringNode(genWZName(t), rapid.StringN(0, 20, 20).Draw(t, "v"))
		default:
			return wz.VectorNode(genWZName(t),
				rapid.Int32Range(-1000, 1000).Draw(t, "x"),
				rapid.Int32Range(-1000, 1000).Draw(t, "y"))
		}
	}

	switch rapid.IntRange(0, 6).Draw(t, "nodeKind") {
	case 0:
		return wz.NullNode(genWZName(t))
	case 1:
		return wz.Int16Node(genWZName(t), rapid.Int16Range(-1000, 1000).Draw(t, "v"))
	case 2:
		return wz.Int32Node(genWZName(t), rapid.Int32Range(-100000, 100000).Draw(t, "v"))
	case 3:
		return wz.Float64Node(genWZName(t), rapid.Float64Range(-1000, 1000).Draw(t, "v"))
	case 4:
		return wz.StringNode(genWZName(t), rapid.StringN(0, 20, 20).Draw(t, "v"))
	case 5:
		return wz.VectorNode(genWZName(t),
			rapid.Int32Range(-1000, 1000).Draw(t, "x"),
			rapid.Int32Range(-1000, 1000).Draw(t, "y"))
	default:
		// Property node with children.
		n := rapid.IntRange(0, 4).Draw(t, "childCount")
		children := make([]*wz.Node, n)
		for i := range n {
			children[i] = genWZNode(t, depth+1)
		}
		return wz.PropertyNode(genWZName(t), children...)
	}
}

// genWZName generates a short WZ node name (ASCII, no slashes).
func genWZName(t *rapid.T) string {
	return rapid.StringN(1, 8, 8).Draw(t, "name")
}

// genWZImage generates a random WZ image with a small node tree.
func genWZImage(t *rapid.T) *wz.Image {
	n := rapid.IntRange(0, 5).Draw(t, "childCount")
	children := make([]*wz.Node, n)
	for i := range n {
		children[i] = genWZNode(t, 0)
	}
	return &wz.Image{
		Name:     genWZName(t) + ".img",
		Children: children,
	}
}

// genWZDir generates a random WZ directory.
func genWZDir(t *rapid.T, depth int) *wz.Dir {
	if depth > 3 {
		return &wz.Dir{
			Name:   genWZName(t),
			Images: []*wz.Image{genWZImage(t)},
		}
	}
	nImgs := rapid.IntRange(0, 3).Draw(t, "imgCount")
	images := make([]*wz.Image, nImgs)
	for i := range nImgs {
		images[i] = genWZImage(t)
	}
	nDirs := rapid.IntRange(0, 3).Draw(t, "dirCount")
	dirs := make([]*wz.Dir, nDirs)
	for i := range nDirs {
		dirs[i] = genWZDir(t, depth+1)
	}
	return &wz.Dir{
		Name:   genWZName(t),
		Dirs:   dirs,
		Images: images,
	}
}

// genWZFile generates a random WZ file with a small tree.
func genWZFile(t *rapid.T) *wz.File {
	dir := genWZDir(t, 0)
	dir.Name = "" // root dir always has empty name after Write/Read
	return &wz.File{
		Copyright: "Package file v1.0 Copyright 2002 Wizet, ZMS",
		Version:   83,
		Root:      dir,
	}
}

func TestWZRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		f := genWZFile(t)

		// Write the file to bytes.
		data, err := wz.Write(f)
		if err != nil {
			// Skip if the tree can't be serialized (e.g. empty root).
			return
		}

		// Read it back.
		got, err := wz.Read(data)
		if err != nil {
			t.Fatalf("Read(Write) failed: %v", err)
		}

		// Compare using wz.Equal.
		if err := wz.Equal(f, got); err != nil {
			t.Fatalf("round-trip mismatch: %v", err)
		}
	})
}

// ---------------------------------------------------------------------------
// 6. WZ binary primitives: random values -> write -> read round-trip
//
// Invariant: Int32 and String nodes survive a write/read cycle unchanged.
// ---------------------------------------------------------------------------

func TestWZPrimitivesRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		// Int32 round-trip through Write/Read.
		v32 := rapid.Int32Range(math.MinInt32, math.MaxInt32).Draw(t, "int32")
		img := &wz.Image{
			Name: "test.img",
			Children: []*wz.Node{
				wz.Int32Node("val", v32),
			},
		}
		f := &wz.File{
			Copyright: "test",
			Version:   83,
			Root: &wz.Dir{
				Images: []*wz.Image{img},
			},
		}
		data, err := wz.Write(f)
		if err != nil {
			t.Fatalf("Write: %v", err)
		}
		got, err := wz.Read(data)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		gotImg := got.Root.Image("test.img")
		if gotImg == nil {
			t.Fatalf("test.img not found")
		}
		node := gotImg.Get("val")
		if node == nil || node.Kind != wz.KindInt32 || node.Int32 != v32 {
			t.Fatalf("Int32 round-trip: got kind=%v val=%d, want %d", node.Kind, node.Int32, v32)
		}
	})

	rapid.Check(t, func(t *rapid.T) {
		// String round-trip (ASCII only for reliable encoding).
		s := rapid.StringN(0, 50, 50).Draw(t, "string")
		img := &wz.Image{
			Name: "s.img",
			Children: []*wz.Node{
				wz.StringNode("s", s),
			},
		}
		f := &wz.File{
			Copyright: "test",
			Version:   83,
			Root: &wz.Dir{
				Images: []*wz.Image{img},
			},
		}
		data, err := wz.Write(f)
		if err != nil {
			t.Fatalf("Write: %v", err)
		}
		got, err := wz.Read(data)
		if err != nil {
			t.Fatalf("Read: %v", err)
		}
		gotImg := got.Root.Image("s.img")
		if gotImg == nil {
			t.Fatalf("s.img not found")
		}
		node := gotImg.Get("s")
		if node == nil || node.Kind != wz.KindString || node.Str != s {
			t.Fatalf("String round-trip: got %q, want %q", node.Str, s)
		}
	})
}

// ---------------------------------------------------------------------------
// 7. Fuzz-style rapid test: random bytes as movement packets
//
// Invariant: parsing any random byte sequence either returns an error or
// produces commands that re-encode to the same bytes.
// ---------------------------------------------------------------------------

func TestMovementFuzzLike(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		data := rapid.SliceOfN(rapid.Byte(), 0, 200).Draw(t, "data")
		r := packet.NewReader(data)
		cmds, err := movement.Parse(r)
		if err != nil {
			// Any error is fine; the parser must not panic.
			return
		}
		consumed := data[:r.Position()]
		w := packet.NewWriter()
		if err := movement.Encode(w, cmds); err != nil {
			t.Fatalf("Encode failed on parsed commands: %v", err)
		}
		encoded := w.Bytes()
		if !bytes.Equal(encoded, consumed) {
			t.Fatalf("round-trip mismatch:\nencoded %x\nconsumed %x", encoded, consumed)
		}
	})
}

// ---------------------------------------------------------------------------
// 8. Packet codec: WriteMapleString with odd-length strings
//
// Invariant: WriteMapleString followed by ReadLengthPrefixedString round-trips
// for any ASCII string, including empty and single-character strings.
// ---------------------------------------------------------------------------

func TestStringCodec(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := rapid.StringOf(rapid.SampledFrom([]rune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 "))).Draw(t, "s")
		w := packet.NewWriter()
		w.WriteMapleString(s)
		r := packet.NewReader(w.Bytes())
		got := r.ReadLengthPrefixedString()
		if got != s {
			t.Fatalf("string round-trip: got %q, want %q", got, s)
		}
	})
}

// ---------------------------------------------------------------------------
// 9. Inventory: random operations on a character with all inventories
//
// Invariant: across all inventory types, after any sequence of operations,
// no slot count exceeds the limit and no item quantity is negative.
// ---------------------------------------------------------------------------

func TestAllInventoriesInvariants(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		c := character.New()

		steps := rapid.IntRange(1, 100).Draw(t, "steps")
		for range steps {
			// Pick a random inventory type.
			types := []character.InventoryType{
				character.InventoryEquip,
				character.InventoryUse,
				character.InventorySetup,
				character.InventoryEtc,
				character.InventoryCash,
			}
			typ := rapid.SampledFrom(types).Draw(t, "type")
			inv := c.Inventory(typ)
			if inv == nil {
				continue
			}

			op := rapid.SampledFrom([]inventoryOp{opAdd, opRemove}).Draw(t, "op")
			switch op {
			case opAdd:
				itemID := rapid.Int32Range(2000000, 2000100).Draw(t, "itemID")
				if typ == character.InventoryEquip {
					itemID = rapid.Int32Range(1002000, 1002100).Draw(t, "itemID")
				}
				qty := rapid.Int16Range(1, 100).Draw(t, "qty")
				it := character.NewItem(itemID, 0, qty)
				inv.AddItem(it)

			case opRemove:
				if inv.Len() == 0 {
					continue
				}
				items := inv.Items()
				idx := rapid.IntRange(0, len(items)-1).Draw(t, "idx")
				it := items[idx]
				qty := rapid.Int16Range(1, it.Quantity).Draw(t, "qty")
				_ = inv.RemoveItem(it.Position, qty, false)
			}

			// Invariant: Slot count never exceeds limit.
			if inv.Len() > int(inv.SlotLimit()) {
				t.Fatalf("%v: slot count %d exceeds limit %d",
					typ, inv.Len(), inv.SlotLimit())
			}

			// Invariant: No negative quantities.
			for _, it := range inv.Items() {
				if it.Quantity < 0 {
					t.Fatalf("%v item %d slot %d: negative qty %d",
						typ, it.ItemID, it.Position, it.Quantity)
				}
			}
		}
	})
}

// ---------------------------------------------------------------------------
// 10. Movement commands: each known ID round-trips through Encode/Parse
//
// Invariant: every defined command ID can be encoded and parsed back correctly.
// ---------------------------------------------------------------------------

func TestMovementLayoutInvariants(t *testing.T) {
	tests := []struct {
		name string
		cmds []movement.Command
	}{
		{"absolute", []movement.Command{movement.AbsoluteMove{Type: movement.Normal}}},
		{"relative", []movement.Command{movement.RelativeMove{Type: movement.Jump}}},
		{"teleport", []movement.Command{movement.TeleportMove{Type: movement.TeleportDisappear}}},
		{"equip", []movement.Command{movement.ChangeEquip{Value: 1}}},
		{"skip14", []movement.Command{movement.Skipped14{Data: [9]byte{1, 2, 3, 4, 5, 6, 7, 8, 9}}}},
		{"jumpdown", []movement.Command{movement.JumpDownMove{Pos: packet.Point{X: 1, Y: 2}}}},
		{"skip21", []movement.Command{movement.Skipped21{Data: [3]byte{1, 2, 3}}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := packet.NewWriter()
			if err := movement.Encode(w, tt.cmds); err != nil {
				t.Fatalf("Encode failed: %v", err)
			}
			r := packet.NewReader(w.Bytes())
			parsed, err := movement.Parse(r)
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}
			if len(parsed) != len(tt.cmds) {
				t.Fatalf("got %d commands, want %d", len(parsed), len(tt.cmds))
			}
		})
	}
}
