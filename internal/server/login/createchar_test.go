package login

import (
	"encoding/hex"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Drives CHECK_CHAR_NAME and CREATE_CHAR over a real login session and checks the
// exact packet headers and result bytes the web client expects.
func TestCreateCharOverSocket(t *testing.T) {
	conn, _ := startSession(t, testServer(t, DefaultConfig(), seededStore()), tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	c.send(passwordRequest("admin", "parity-test"))
	got := c.receive()
	if got[:8] != "00000000" {
		t.Fatalf("login failed: %s", got)
	}

	// checkName on a free name: opcode 0d00, string "NewHero42", used byte 00.
	nw := request(opcodes.Recv_CHECK_CHAR_NAME)
	nw.WriteMapleString("NewHero42")
	c.send(nw)
	got = c.receive()
	b, _ := hex.DecodeString(got)
	r := packet.NewReader(b[2:])
	if len(b) < 4 || b[0] != 0x0d {
		t.Fatalf("checkName packet = %x", b)
	}
	if name := r.ReadLengthPrefixedString(); name != "NewHero42" {
		t.Fatalf("name = %q", name)
	}
	if used := r.ReadUnsignedByte(); used != 0 {
		t.Fatalf("free name used = %d", used)
	}

	// createChar job 0 (Cygnus Noblesse): ADD_NEW_CHAR_ENTRY (0e00) + result 00.
	w := request(opcodes.Recv_CREATE_CHAR)
	w.WriteMapleString("NewHero42")
	for _, v := range []int32{0, 20000, 30030, 0, 0, 1040002, 1060002, 1072001, 1302000} {
		w.WriteInt(v)
	}
	w.WriteByteInt(0)
	c.send(w)
	got = c.receive()
	if got[:6] != "0e0000" { // 0e00 opcode, 00 success
		t.Fatalf("createChar response prefix = %s, want 0e0000", got[:min(12, len(got))])
	}

	// Duplicate name now refused with 0x1E -> 0e001e.
	c.send(w)
	got = c.receive()
	if got[:6] != "0e001e" {
		t.Fatalf("duplicate create response = %s, want 0e001e", got[:min(12, len(got))])
	}
}
