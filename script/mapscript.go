package script

// Map scripts (`scripts/map/<path>.js`, run with `start(ms)`).
// Port of scripting/map/MapScriptManager.java runMapScript.

// RunMapScript runs the map script at path (such as "onUserEnter/130030000") with
// `ms` passed to `start`. It returns whether the script ran without error.
func (m *Manager) RunMapScript(c *Client, path string) (ok bool) {
	if c == nil || c.Player == nil {
		return false
	}
	// A script calling something the bridge has not ported must not take down a
	// player's session or leave them half-moved: report failure like Java catching
	// a ScriptException in MapScriptManager.
	defer func() {
		if r := recover(); r != nil {
			m.log.Warn("map script panicked", "path", path, "err", r)
			ok = false
		}
	}()
	rt := m.load("map/" + path + ".js")
	if rt == nil {
		return false
	}
	if _, err := rt.Invoke("start", mapScriptMethods(m, c)); err != nil {
		m.log.Warn("map script failed", "path", path, "err", err)
		return false
	}
	return true
}

// mapScriptMethods is the "ms" of map scripts. Java's MapScriptMethods extends
// AbstractPlayerInteraction, so it gets the base interaction method set.
func mapScriptMethods(m *Manager, c *Client) methods {
	i := &interaction{manager: m, client: c, questNPC: npcMapleAdministrator}
	return i.methods()
}
