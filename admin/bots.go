package admin

import "net/http"

// handleBots answers /api/bots routes (BotApi.java). Replaced by the bot API port.
func (s *Server) handleBots(w http.ResponseWriter, r *http.Request, route string) {
	writeErr(w, 404, "not implemented")
}
