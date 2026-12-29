package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// portaling marks that the player is going through a portal script, so that warp is
// allowed (portal scripts are not quest scripts, and would otherwise be refused).
// It is set by enterPortal before calling the script and cleared after.
func (t *npcTalk) setPortaling(v bool) { t.portaling = v }

// makePortal builds a script.Portal from a gamemap.Portal.
func makePortal(p *gamemap.Portal) script.Portal {
	return script.Portal{
		ID:         int32(p.ID),
		Name:       p.Name,
		ScriptName: p.Script,
	}
}

// enterScriptedPortal runs the portal script for the given portal.
// Returns true if the script warped the player (script returned true).
// On false or panic, the caller should send EnableActions.
// Port of GenericPortal.java enterPortal for the scripted branch.
func (s *session) enterScriptedPortal(portal *gamemap.Portal) (entered bool) {
	game, ok := s.srv.data.(*NPCs)
	if !ok || game == nil || game.scripts == nil {
		return false
	}

	talk := s.npcTalk()
	talk.setPortaling(true)
	defer func() {
		if r := recover(); r != nil {
			s.log.Warn("portal script panicked", "character", s.player.Char.ID,
				"map", s.player.Map.ID(), "portal", portal.Name, "script", portal.Script,
				"panic", r)
			entered = false
		}
		talk.setPortaling(false)
	}()

	sp := makePortal(portal)
	entered = game.scripts.EnterPortal(talk.client, sp)
	return entered
}
