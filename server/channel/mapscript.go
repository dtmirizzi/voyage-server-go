package channel

import (
	"strconv"
)

// runEnterMapScripts runs a map's onUserEnter script (and, the first time this
// session enters the map, its onFirstUserEnter script) when the client has
// finished loading the map.
//
// The script NAME is the map's own onUserEnter / onFirstUserEnter field, not the
// map id: map 10000's is "go10000" (which unlocks the UI the intro left locked).
// MapFactory.java defaults each field to the map id string when the map data
// leaves it out, and gamemap already applies that default.
//
// Port of server/maps/MapleMap.java playerEntered's MapScriptManager calls
// (MapScriptManager.java runMapScript).
func (s *session) runEnterMapScripts() {
	p := s.player
	if p == nil {
		return
	}
	where, ok := p.Map.(gameMap)
	if !ok || where.m == nil {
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

	if first {
		if name := where.m.OnFirstUserEnter; name != "" {
			game.scripts.RunMapScript(t.client, "onFirstUserEnter/"+name)
		}
	}
	if name := where.m.OnUserEnter; name != "" {
		game.scripts.RunMapScript(t.client, "onUserEnter/"+name)
	} else {
		// A map whose data has no onUserEnter field still uses its id, as Java's
		// MapFactory default does (the field is then the id string).
		game.scripts.RunMapScript(t.client, "onUserEnter/"+strconv.Itoa(int(mid)))
	}
}
