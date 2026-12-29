package login

import (
	"context"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// handleCustomPacket is GM-4-only debug packet echo, any login state.
// Port of net/server/handlers/CustomPacketHandler.java (validateState = true).
func (s *session) handleCustomPacket(_ context.Context, p *packet.Reader) error {
	if p.Available() > 0 && s.gmLevel == 4 {
		w := packet.NewWriter()
		w.WriteBytes(p.Bytes())
		s.send(w)
	}
	return nil
}
