package opcodes

import "testing"

// Counts of RecvOpcode.values() and SendOpcode.values(), taken by running the
// Java server's own classes.
const (
	javaRecvCount = 181
	javaSendCount = 310
)

// Send opcodes the port has and Java's SendOpcode does not: scripts call
// setDirectionStatus and sendDirectionInfo, which this Java tree never defines.
var goOnlySend = []SendOpcode{Send_DIRECTION_STATUS, Send_DIRECTION_INFO}

// The name maps are keyed by constant, so a duplicated value does not compile:
// the map size is the number of enum values.
func TestOpcodeCounts(t *testing.T) {
	if got := len(recvNames); got != javaRecvCount {
		t.Errorf("recv opcodes = %d, want %d", got, javaRecvCount)
	}
	if got, want := len(sendNames), javaSendCount+len(goOnlySend); got != want {
		t.Errorf("send opcodes = %d, want %d (%d from Java and %d of our own)", got, want, javaSendCount, len(goOnlySend))
	}
}

func TestOpcodeValues(t *testing.T) {
	recv := map[RecvOpcode]int{
		Recv_CUSTOM_PACKET: 0x3713, Recv_LOGIN_PASSWORD: 0x01, Recv_PONG: 0x18,
		Recv_WHISPER: 0x78, Recv_MAPLETV: 0xFFFE, Recv_USE_HAMMER: 0x104,
	}
	for op, want := range recv {
		if int(op) != want {
			t.Errorf("%s = %#x, want %#x", op, int(op), want)
		}
	}
	send := map[SendOpcode]int{
		Send_LOGIN_STATUS: 0x00, Send_PING: 0x11, Send_WHISPER: 0x87,
		Send_SPAWN_NPC: 0x101, Send_VEGA_SCROLL: 0x166,
	}
	for op, want := range send {
		if int(op) != want {
			t.Errorf("%s = %#x, want %#x", op, int(op), want)
		}
	}
}

func TestOpcodeString(t *testing.T) {
	if got := Recv_LOGIN_PASSWORD.String(); got != "LOGIN_PASSWORD" {
		t.Errorf("got %q", got)
	}
	if got := Send_PING.String(); got != "PING" {
		t.Errorf("got %q", got)
	}
	if got := SendOpcode(0xABC).String(); got != "0xabc" {
		t.Errorf("got %q", got)
	}
}
