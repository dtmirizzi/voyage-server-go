package script

import (
	"fmt"
	"os"
	"regexp"
	"slices"
)

var (
	comments     = regexp.MustCompile(`(?s)/\*.*?\*/|(?:^|\s)//[^\n]*`)
	managerCalls = regexp.MustCompile(`\b[qc]m\.(\w+)`)
	playerCalls  = regexp.MustCompile(`\bget(?:Player|Char)\(\)\.(\w+)`)
	javaClasses  = regexp.MustCompile(`\bJava\.\w+`)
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
	src, err := os.ReadFile(file)
	if err != nil {
		return []string{err.Error()}
	}
	text := comments.ReplaceAllString(string(src), " ")
	missing := slices.Concat(interactionNotPorted, conversationNotPorted, questNotPorted, cannot)
	var gaps []string
	for _, call := range managerCalls.FindAllStringSubmatch(text, -1) {
		if slices.Contains(missing, call[1]) {
			gaps = append(gaps, call[1])
		}
	}
	known := (&interaction{manager: m, client: c}).playerMethods()
	for _, call := range playerCalls.FindAllStringSubmatch(text, -1) {
		if _, ok := known[call[1]]; !ok || slices.Contains(cannot, call[1]) {
			gaps = append(gaps, "getPlayer()."+call[1])
		}
	}
	gaps = append(gaps, javaClasses.FindAllString(text, -1)...)
	slices.Sort(gaps)
	return slices.Compact(gaps)
}
