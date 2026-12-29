package channel

import "strconv"

// runEnterMapScripts runs onUserEnter/<mapid> (and, the first time this session
// enters the map, onFirstUserEnter/<mapid>) when the client has finished loading
// a map. Port of server/maps/MapleMap.java playerEntered's MapScriptManager calls
// (MapFactory.java defaults onUserEnter and onFirstUserEnter to the map id).
func (s *session) runEnterMapScripts() {
	p := s.player
	if p == nil {
		return
	}
	mid := p.Map.ID()
	if s.enteredMaps == nil {
		s.enteredMaps = map[int32]bool{}
	}
	first := !s.enteredMaps[mid]
	s.enteredMaps[mid] = true

	game, ok := s.srv.data.(*NPCs)
	if !ok || game == nil || game.scripts == nil {
		return
	}

	t := s.npcTalk()
	t.setPortaling(true)
	defer func() {
		t.setPortaling(false)
		if r := recover(); r != nil {
			s.log.Warn("map script panicked", "map", mid, "err", r)
		}
	}()

	id := strconv.Itoa(int(mid))
	if first {
		game.scripts.RunMapScript(t.client, "onFirstUserEnter/"+id)
	}
	game.scripts.RunMapScript(t.client, "onUserEnter/"+id)
}
