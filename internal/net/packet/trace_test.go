package packet

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

type opName string

func (n opName) String() string { return string(n) }

func TestTrace(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, nil))
	Trace(log, "ClientSend", opName("PONG"), []byte{0x18, 0, 'h', 'i'}, ReceivedTraceLimit)
	if !strings.Contains(out.String(), "ClientSend:PONG [18] (4) <HEX> 18 00 68 69 <TEXT> ..hi") {
		t.Error(out.String())
	}
	out.Reset()
	Trace(log, "ClientSend", opName("PONG"), []byte{0x18, 0, 1}, 2)
	if !strings.Contains(out.String(), "18 00 ...") {
		t.Error(out.String())
	}
	out.Reset()
	Trace(log, "ClientSend", opName("PONG"), []byte{1}, 2)
	if out.Len() != 0 {
		t.Error("no opcode, yet", out.String())
	}
}
