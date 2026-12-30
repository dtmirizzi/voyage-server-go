package script

import (
	"os"
	"slices"
)

// Gaps returns what the script file of an NPC or an item mentions that is not ported for this
// player, sorted, see Client.Unported. global is "cm" for an NPC's and "im" for an item's.
// The tests use it to find the scripts that can't change the player.
func (m *Manager) Gaps(c *Client, path, global string) []string {
	cm := newConversation(m, c, 0, -1, "", global == "im")
	return m.gapsIn(c, m.loader.File(path), cm.methods(), m.Cannot)
}

// Unknown returns the methods of cm or im that the script file calls and that do not
// exist at all here, sorted.
func (m *Manager) Unknown(c *Client, path, global string) []string {
	src, err := os.ReadFile(m.loader.File(path))
	if err != nil {
		return []string{err.Error()}
	}
	known := newConversation(m, c, 0, -1, "", global == "im").methods()
	var unknown []string
	for _, call := range managerCalls.FindAllStringSubmatch(comments.ReplaceAllString(string(src), " "), -1) {
		if _, ok := known[call[1]]; !ok {
			unknown = append(unknown, call[1])
		}
	}
	slices.Sort(unknown)
	return slices.Compact(unknown)
}
