package channel

import "context"

// The portal-script "pi" host methods that PortalPlayerInteraction.java provides
// to every portal script (not just to guests).

// HasLevel30Character reports whether the account has a character of level 30 or
// more. Port of scripting/portal/PortalPlayerInteraction.java hasLevel30Character.
func (t *npcTalk) HasLevel30Character() bool {
	level, err := t.s.srv.store.MaxCharacterLevel(context.Background(), t.p.Char.AccountID)
	if err != nil {
		t.s.log.Error("could not check the account's characters", "account", t.p.Char.AccountID, "err", err)
		return false
	}
	return level >= 30
}

// RunMapScript runs a map-folder script (such as "onUserEnter/highposition").
// Port of scripting/portal/PortalPlayerInteraction.java runMapScript.
func (t *npcTalk) RunMapScript(path string) {
	if game := t.game(); game != nil && game.scripts != nil {
		game.scripts.RunMapScript(t.client, path)
	}
}
