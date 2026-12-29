package admin

import "net/http"

// handleAdminAPI answers the admin page's /api/* routes (AdminServer.java).
func (s *Server) handleAdminAPI(w http.ResponseWriter, r *http.Request, route string) {
	writeErr(w, 404, "No such thing.")
}

// serveStatic answers non-/api/ requests with the admin page's assets.
func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNotFound)
}
