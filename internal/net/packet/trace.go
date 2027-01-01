package packet

// USE_DEBUG_SHOW_PACKET's log of what goes over the wire.
// Port of net/packet/logging/InPacketLogger.java and OutPacketLogger.java.

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
)

// How long a packet may be and still be logged whole: Java's LOG_CONTENT_THRESHOLDs.
const (
	ReceivedTraceLimit = 3_000
	SentTraceLimit     = 50_000
)

// Trace logs a packet, which begins with its opcode. who is "ClientSend" or
// "ServerSend", name the opcode's. Of a longer one than limit only the opcode is shown.
func Trace(log *slog.Logger, who string, name fmt.Stringer, content []byte, limit int) {
	if len(content) < 2 {
		return
	}
	if len(content) > limit {
		log.LogAttrs(context.Background(), slog.LevelInfo, hexOf(content[:2])+" ...")
		return
	}
	text := slices.Clone(content)
	for i, b := range text {
		if b < ' ' || b > '~' {
			text[i] = '.'
		}
	}
	log.Info(fmt.Sprintf("%s:%s [%X] (%d) <HEX> %s <TEXT> %s", who, name,
		int(content[0])|int(content[1])<<8, len(content), hexOf(content), text))
}

func hexOf(b []byte) string { return fmt.Sprintf("% X", b) }
