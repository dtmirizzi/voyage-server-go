package channel

import "github.com/dtmirizzi/voyage-go/internal/gamemap"

// mapExister is a Maps that can tell whether the game data still has a map.
type mapExister interface{ MapExists(id int32) bool }

var _ mapExister = GameMaps{}

// MapExists asks the files, not the maps already read.
// Port of server/maps/MapFactory.java mapExists.
func (g GameMaps) MapExists(id int32) bool { return g.Registry.Exists(int(id)) }

func (srv *Server) mapExists(id int32) bool {
	m, ok := srv.maps.(mapExister)
	return !ok || m.MapExists(id)
}

// forceChangeMap takes the player to that very map: the channel's own for number 0, else an
// event's copy, joining that event and leaving their own.
// Port of client/Character.java forceChangeMap.
func (s *session) forceChangeMap(mapID, number int32, choose func(*gamemap.Map) *gamemap.Portal) error {
	c := s.npcTalk().client
	if in := s.eventInstance(); in != nil {
		s.eventHook(func() { in.ChangedMap(c, noMap) })
	}
	if target := s.srv.instance(number); number != 0 && target != nil {
		s.eventHook(func() {
			if mine := s.eventInstance(); mine != nil {
				mine.ExitPlayer(c)
				if len(mine.Players()) == 0 {
					mine.Dispose()
				}
			}
			target.Rejoin(c)
		})
	}
	if err := s.moveTo(mapID, choose, nil, &number); err != nil {
		return err
	}
	if in := s.eventInstance(); in != nil {
		s.eventHook(func() { in.AfterChangedMap(c, mapID) })
	}
	return nil
}
