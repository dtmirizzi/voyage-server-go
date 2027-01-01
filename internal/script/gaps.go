package script

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

var (
	comments     = regexp.MustCompile(`(?s)/\*.*?\*/|(?:^|\s)//[^\n]*`)
	managerCalls = regexp.MustCompile(`\b[qci]m\.(\w+)`)
	playerCalls  = regexp.MustCompile(`\bget(?:Player|Char)\(\)\.(\w+)`)
	memberCalls  = regexp.MustCompile(`\.(\w+)\(`)
)

// QuestGaps returns what the script of a quest mentions that is not ported, sorted: methods
// of qm and of the player, and Java classes. cannot names more methods that the caller has
// no way to do. Such a script would stop halfway, after it has given a reward but before
// the quest is done, say, and the player could do it again and again. It returns nil if
// there is no such script.
func (m *Manager) QuestGaps(c *Client, quest int16, cannot ...string) []string {
	file := m.loader.File(fmt.Sprintf("quest/%d.js", quest))
	if file == "" && m.quests.IsMedalQuest(quest) {
		file = m.loader.File("quest/medalQuest.js")
	}
	if file == "" {
		return nil
	}
	return m.gapsIn(c, file, newQuestConversation(m, c, quest, 0, true).methods(), cannot)
}

// gapsIn is QuestGaps for any script file. known are the methods of the object that the
// script gets: qm, cm or im.
func (m *Manager) gapsIn(c *Client, file string, known methods, cannot []string) []string {
	src, err := os.ReadFile(file)
	if err != nil {
		return []string{err.Error()}
	}
	text := comments.ReplaceAllString(string(src), " ")
	var gaps []string
	for _, call := range managerCalls.FindAllStringSubmatch(text, -1) {
		if _, exists := known[call[1]]; exists && !known.isPorted(call[1]) || slices.Contains(cannot, call[1]) {
			gaps = append(gaps, call[1])
		}
	}
	player := (&interaction{manager: m, client: c}).playerMethods()
	for _, call := range playerCalls.FindAllStringSubmatch(text, -1) {
		if !player.isPorted(call[1]) || slices.Contains(cannot, call[1]) {
			gaps = append(gaps, "getPlayer()."+call[1])
		}
	}
	// Whatever object it is called on: a variable may hold the player, or a map.
	objects := append(m.handles(c), player)
	for _, use := range javaUse.FindAllStringSubmatch(text, -1) {
		call, _, _ := strings.Cut(use[0], "(")
		if class, ok := javaClasses[use[1]]; ok {
			found := class(javaEnv{m, c})
			objects = append(objects, found.statics, found.instance)
		} else if call != "Java.to" && call != "Java.from" {
			gaps = append(gaps, call)
		}
	}
	for _, call := range memberCalls.FindAllStringSubmatch(text, -1) {
		name := call[1]
		if known.isPorted(name) || player.isPorted(name) || slices.Contains(gaps, name) || slices.Contains(gaps, "getPlayer()."+name) {
			continue
		}
		if slices.Contains(cannot, name) || slices.ContainsFunc(objects, func(o methods) bool {
			_, exists := o[name]
			return exists && !o.isPorted(name)
		}) {
			gaps = append(gaps, name)
		}
	}
	slices.Sort(gaps)
	return slices.Compact(gaps)
}

// handles returns the objects, besides the player, that scripts of this player can get.
func (m *Manager) handles(c *Client) []methods {
	all := []methods{m.clientHandle(c).methods, m.channelMethods(c)}
	if host, ok := c.Player.(MapHost); ok {
		all = append(all, m.mapHandle(host.Map()).methods)
	}
	if host, ok := c.Player.(EventHost); ok {
		manager := m.managerHandle(host.EventManager("")).methods
		// The unscripted manager that stands in here has no queue; scripted events do.
		for _, name := range []string{"callNextGuild", "registerGuild", "startGuildQuest"} {
			if manager != nil {
				manager[name] = []any{func() {}}
			}
		}
		all = append(all, manager, notPorted(eventNotPorted))
	}
	return all
}
