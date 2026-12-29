package script

import (
	"fmt"
	"strings"
)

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
	return i.methods().extend(mapMSMethods(i))
}

// mapMSMethods adds the methods that only map scripts (ms) have: intros, medal quests,
// and map-level queries. Port of scripting/map/MapScriptMethods.java.
func mapMSMethods(i *interaction) methods {
	p := i.player()
	return methods{
		"displayCygnusIntro": {func() { i.displayCygnusIntro() }},
		"displayAranIntro":   {func() { i.displayAranIntro() }},
		"startExplorerExperience": {func() { i.startExplorerExperience() }},
		"goAdventure":             {func() { i.goAdventure() }},
		"goLith":                  {func() { i.goLith() }},
		"explorerQuest":           {func(questID int32, questName string) { i.explorerQuest(questID, questName) }},
		"touchTheSky":             {func() { i.touchTheSky() }},
		"getDocked": {func() bool {
			if host, ok := p.(MapHost); ok {
				if m, ok := host.Map().(interface{ Docked() bool }); ok {
					return m.Docked()
				}
			}
			return false
		}},
		"getTransportationTime": {func(travelTime int32) int32 {
			if host, ok := p.(interface{ TransportationTime(int32) int32 }); ok {
				return host.TransportationTime(travelTime)
			}
			return travelTime
		}},
		"setMobGen": {func(mobID int32, on bool) {
			if host, ok := p.(MapHost); ok {
				if m, ok := host.Map().(interface{ SetMobGen(int32, bool) }); ok {
					m.SetMobGen(mobID, on)
				}
			}
		}},
	}
}

// Port of MapScriptMethods.java displayCygnusIntro.
func (i *interaction) displayCygnusIntro() {
	// Map IDs from constants/id/MapId.java for Cygnus intro.
	const (
		cygnusLead     = 913040100
		cygnusWarrior  = 913040101
		cygnusBowman   = 913040102
		cygnusMage     = 913040103
		cygnusPirate   = 913040104
		cygnusThief    = 913040105
		cygnusConclude = 913040106
	)
	switch i.player().MapID() {
	case cygnusLead:
		i.send(lockUI(true))
		i.send(disableUI(true))
		i.send(showIntro("Effect/Direction.img/cygnusJobTutorial/Scene0"))
	case cygnusWarrior:
		i.send(showIntro("Effect/Direction.img/cygnusJobTutorial/Scene1"))
	case cygnusBowman:
		i.send(showIntro("Effect/Direction.img/cygnusJobTutorial/Scene2"))
	case cygnusMage:
		i.send(showIntro("Effect/Direction.img/cygnusJobTutorial/Scene3"))
	case cygnusPirate:
		i.send(showIntro("Effect/Direction.img/cygnusJobTutorial/Scene4"))
	case cygnusThief:
		i.send(showIntro("Effect/Direction.img/cygnusJobTutorial/Scene5"))
	case cygnusConclude:
		i.send(lockUI(true))
		i.send(disableUI(true))
		i.send(showIntro("Effect/Direction.img/cygnusJobTutorial/Scene6"))
	}
}

// Port of MapScriptMethods.java displayAranIntro.
func (i *interaction) displayAranIntro() {
	const (
		aranTuto1     = 914090010
		aranTuto2     = 914090011
		aranTuto3     = 914090012
		aranTuto4     = 914090013
		aranPolearm   = 914090014
	)
	gender := i.player().Gender()
	switch i.player().MapID() {
	case aranTuto1:
		i.send(lockUI(true))
		i.send(disableUI(true))
		i.send(showIntro("Effect/Direction1.img/aranTutorial/Scene0"))
	case aranTuto2:
		i.send(showIntro("Effect/Direction1.img/aranTutorial/Scene1" + fmt.Sprint(gender)))
	case aranTuto3:
		i.send(showIntro("Effect/Direction1.img/aranTutorial/Scene2" + fmt.Sprint(gender)))
	case aranTuto4:
		i.send(showIntro("Effect/Direction1.img/aranTutorial/Scene3"))
	case aranPolearm:
		i.send(lockUI(true))
		i.send(disableUI(true))
		i.send(showIntro("Effect/Direction1.img/aranTutorial/HandedPoleArm" + fmt.Sprint(gender)))
	}
}

// Port of MapScriptMethods.java startExplorerExperience.
func (i *interaction) startExplorerExperience() {
	gender := i.player().Gender()
	switch i.player().MapID() {
	case 1020100: // Swordman
		i.send(showIntro("Effect/Direction3.img/swordman/Scene" + fmt.Sprint(gender)))
	case 1020200: // Magician
		i.send(showIntro("Effect/Direction3.img/magician/Scene" + fmt.Sprint(gender)))
	case 1020300: // Archer
		i.send(showIntro("Effect/Direction3.img/archer/Scene" + fmt.Sprint(gender)))
	case 1020400: // Rogue
		i.send(showIntro("Effect/Direction3.img/rogue/Scene" + fmt.Sprint(gender)))
	case 1020500: // Pirate
		i.send(showIntro("Effect/Direction3.img/pirate/Scene" + fmt.Sprint(gender)))
	}
}

// Port of MapScriptMethods.java goAdventure.
func (i *interaction) goAdventure() {
	i.send(lockUI(true))
	i.send(disableUI(true))
	gender := i.player().Gender()
	i.send(showIntro("Effect/Direction3.img/goAdventure/Scene" + fmt.Sprint(gender)))
}

// Port of MapScriptMethods.java goLith.
func (i *interaction) goLith() {
	i.send(lockUI(true))
	i.send(disableUI(true))
	gender := i.player().Gender()
	i.send(showIntro("Effect/Direction3.img/goLith/Scene" + fmt.Sprint(gender)))
}

// Port of MapScriptMethods.java explorerQuest.
func (i *interaction) explorerQuest(questID int32, questName string) {
	p := i.player()
	if p.QuestStatus(questID) == QuestCompleted {
		return
	}
	if p.QuestStatus(questID) != QuestStarted {
		if !p.ForceStartQuest(questID, 9000066) {
			return
		}
	}
	// For explorer quests, we record the map visit.
	// The progress is stored as a comma-separated list of map IDs visited.
	progress := p.QuestProgress(questID, 0)
	mapID := fmt.Sprint(p.MapID())
	if strings.Contains(progress, mapID) {
		return
	}
	if progress != "" {
		progress += ","
	}
	progress += mapID
	p.SetQuestProgress(questID, 0, progress)

	// Parse the info number from the quest's requirements.
	// The infoNumber for explorer quests points to another quest whose progress
	// tracks the total regions required.
	infoNumber := questID - 29000 + 1 // heuristic: infoNumber = questId offset

	// Count unique regions visited
	parts := strings.Split(progress, ",")
	count := int32(len(parts))

	p.SetQuestProgress(questID, infoNumber, fmt.Sprint(count))

	// Show progress
	if count >= 5 { // All regions explored
		i.send(earnTitle("Earned the " + questName + " title!"))
		i.send(showInfoText("You have earned the <" + questName + "> title has been rewarded. Please see NPC Dalair to receive your Medal."))
		i.send(showQuestCompletion(questID))
	} else {
		i.send(earnTitle(fmt.Sprint(count) + "/5 regions explored."))
		i.send(earnTitle("Trying for the " + questName + " title."))
		i.send(showInfoText("You made progress on the " + questName + " title. " + fmt.Sprint(count) + "/5"))
	}
}

// Port of MapScriptMethods.java touchTheSky.
func (i *interaction) touchTheSky() {
	const questTouchTheSky = 29004
	p := i.player()
	if p.QuestStatus(questTouchTheSky) != QuestStarted {
		if !p.ForceStartQuest(questTouchTheSky, 9000066) {
			return
		}
	}
	progress := p.QuestProgress(questTouchTheSky, 0)
	mapID := fmt.Sprint(p.MapID())
	if strings.Contains(progress, mapID) {
		return
	}
	if progress != "" {
		progress += ","
	}
	progress += mapID
	p.SetQuestProgress(questTouchTheSky, 0, progress)

	parts := strings.Split(progress, ",")
	count := int32(len(parts))
	p.SetQuestProgress(questTouchTheSky, 1, fmt.Sprint(count))

	i.send(earnTitle(fmt.Sprint(count) + "/5 Completed"))
	i.send(earnTitle("The One Who's Touched the Sky title in progress."))
	if count >= 5 {
		i.send(showInfoText("The One Who's Touched the Sky title has been rewarded. Please see NPC Dalair to receive your Medal."))
		i.send(showQuestCompletion(questTouchTheSky))
	} else {
		i.send(showInfoText("The One Who's Touched the Sky title in progress. " + fmt.Sprint(count) + "/5 Completed"))
	}
}
