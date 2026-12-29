package channel

// roomFor gives an alliance room for n guilds, as UpgradeAlliance does one at a time.
func roomFor(srv *Server, alliance, n int32) {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	hub.alliances[alliance].capacity = n
}
