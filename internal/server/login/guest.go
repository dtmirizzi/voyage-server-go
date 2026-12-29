package login

import (
	"context"

	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// handleGuestLogin sends the guest terms and then takes the packet as a password login.
// As in Java it is only handled when already logged in.
// Port of net/server/handlers/login/GuestLoginHandler.java.
func (s *session) handleGuestLogin(ctx context.Context, p *packet.Reader) error {
	s.send(guestTOS())
	return s.handleLoginPassword(ctx, p)
}
