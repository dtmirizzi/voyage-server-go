package channel

import "time"

// location is config.yaml's TIMEZONE, which net/server/Server.java makes the default one.
// An unknown name is GMT, as TimeZone.getTimeZone has it.
func (srv *Server) location() *time.Location {
	if loc, err := time.LoadLocation(srv.cfg.game().Timezone); err == nil {
		return loc
	}
	return time.UTC
}

// gameTime is now in that zone.
func (srv *Server) gameTime() time.Time { return srv.now().In(srv.location()) }
