package testclient

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Regression test for a Pass 2 finding: captures kept PICs and PINs as they were.
func TestRecorderRedactsSecrets(t *testing.T) {
	const secret = "123456"
	str := func(s string) []byte {
		w := packet.NewWriter()
		w.WriteMapleString(s)
		return w.Bytes()
	}
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	id, world := []byte{1, 2, 3, 4}, []byte{0, 0, 0, 0}
	machine := join(str("00-11-22-33-44-55"), str("001122334455_ABCDEF12"))

	record := func(dir Direction, op opcodes.RecvOpcode, payload []byte) ([]byte, bool) {
		rec := NewRecorder()
		rec.Observer()(PacketEvent{Direction: dir, Opcode: uint16(op), OpcodeName: op.String(), Payload: payload})
		ex := rec.Snapshot("", "", "", Hello{}).Exchanges[0]
		got, err := hex.DecodeString(ex.PayloadHex)
		if err != nil {
			t.Fatal(err)
		}
		if ex.PayloadLen != len(got) {
			t.Errorf("%v: length %d of %d bytes", op, ex.PayloadLen, len(got))
		}
		return got, ex.Redacted
	}

	for _, tt := range []struct {
		op            opcodes.RecvOpcode
		before, after []byte
	}{
		{opcodes.Recv_LOGIN_PASSWORD, str("admin"), []byte{0, 0, 0, 0, 0, 0, 1, 2, 3, 4}},
		{opcodes.Recv_AFTER_LOGIN, []byte{1, 0}, nil},
		{opcodes.Recv_AFTER_LOGIN, []byte{2, 0}, nil},
		{opcodes.Recv_REGISTER_PIN, []byte{1}, nil},
		{opcodes.Recv_DELETE_CHAR, nil, id},
		{opcodes.Recv_CHAR_SELECT_WITH_PIC, nil, join(id, machine)},
		{opcodes.Recv_VIEW_ALL_WITH_PIC, nil, join(id, world, machine)},
		{opcodes.Recv_REGISTER_PIC, join([]byte{1}, id, machine), nil},
		{opcodes.Recv_VIEW_ALL_PIC_REGISTER, join([]byte{1}, id, world, machine), nil},
	} {
		payload := join(tt.before, str(secret), tt.after)
		original := bytes.Clone(payload)
		got, redacted := record(DirClientToServer, tt.op, payload)
		if want := join(tt.before, str("REDACTED"), tt.after); !redacted || !bytes.Equal(got, want) {
			t.Errorf("%v: redacted %v\n got %x\nwant %x", tt.op, redacted, got, want)
		}
		if !bytes.Equal(payload, original) {
			t.Errorf("%v: the packet itself was changed", tt.op)
		}

		// Cut off inside the secret, nothing may be kept.
		got, redacted = record(DirClientToServer, tt.op, payload[:len(tt.before)+2+len(secret)-1])
		if !redacted || len(got) != 0 {
			t.Errorf("%v cut off: redacted %v, got %x", tt.op, redacted, got)
		}
	}

	for _, tt := range []struct {
		dir     Direction
		op      opcodes.RecvOpcode
		payload []byte
	}{
		{DirClientToServer, opcodes.Recv_AFTER_LOGIN, []byte{1, 1}},
		{DirClientToServer, opcodes.Recv_AFTER_LOGIN, []byte{0}},
		{DirClientToServer, opcodes.Recv_REGISTER_PIN, []byte{0}},
		{DirClientToServer, opcodes.Recv_CHAR_SELECT, join(id, machine)},
		{DirServerToClient, opcodes.Recv_CHAR_SELECT_WITH_PIC, str(secret)}, // the same number is another packet
	} {
		if got, redacted := record(tt.dir, tt.op, tt.payload); redacted || !bytes.Equal(got, tt.payload) {
			t.Errorf("%v %v: redacted %v, got %x", tt.dir, tt.op, redacted, got)
		}
	}
}
