package channel

// The chat log of USE_ENABLE_CHAT_LOG. Port of server/ChatLogger.java.

import "github.com/dtmirizzi/voyage-go/internal/chat"

var _ chat.Recorder = (*chatPlayerAdapter)(nil)

func (s *session) logChat(kind, message string) {
	if s.srv.cfg.game().UseChatLog {
		s.log.Info("chat", "type", kind, "name", s.player.Char.Name, "message", message)
	}
}

// LogChat logs a line that was said.
func (a *chatPlayerAdapter) LogChat(kind, text string) { a.s.logChat(kind, text) }
