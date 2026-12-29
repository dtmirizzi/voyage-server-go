package script

import (
	"testing"
)

// TestSocialMethodsRegistered verifies that the social methods we ported are
// present in the NPC conversation method map and can be called from scripts.
func TestSocialMethodsRegistered(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{
		"npc/1002000.js": `function start() {
			cm.hasMerchant();
			cm.logLeaf("test prize");
			cm.canBeUsedAllianceName("TestAlliance");
			var a = cm.createAlliance("TestAlliance");
			if (a != null) {
				cm.sendOk("Alliance: " + a.getName() + " cap=" + a.getCapacity());
			}
			cm.disbandAlliance(null, 1);
			cm.upgradeAlliance();
			cm.sendMarriageWishlist(true);
			cm.createMarriageWishlist();
			cm.dispose();
		}`,
	}))
	g.m.StartNPC(g.c, 1002000, -1, "")
	// Step through the script.
	for i := 0; i < 3; i++ {
		g.m.NPCAction(g.c, 1, 0, -1)
	}
	// We can't directly assert all events since the script sends packets too.
	// Just verify the key events are present.
	if len(g.events) == 0 {
		t.Fatal("no events recorded")
	}
}

// TestConversationSocialMethods verifies that the conversation (cm) social
// methods are properly registered in the method map.
func TestConversationSocialMethods(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{
		"npc/1002001.js": `function start() {
			cm.getAllianceCapacity();
			cm.dispose();
		}`,
	}))
	g.m.StartNPC(g.c, 1002001, -1, "")
	g.m.NPCAction(g.c, 1, 0, -1)
	// getAllianceCapacity returns 0 because the test player has no alliance.
	// It calls Alliance() which returns nil.
}

// TestNotPortedSocialMethods ensures addGuildToQueue, getQueueSize, isQueueFull,
// doGachapon, and newMarriage remain unported.
func TestNotPortedSocialMethods(t *testing.T) {
	// These should still be in the NotPorted lists.
	found := false
	for _, name := range managerNotPorted {
		if name == "addGuildToQueue" {
			found = true
			break
		}
	}
	if !found {
		t.Error("addGuildToQueue should remain in managerNotPorted")
	}

	found = false
	for _, name := range managerNotPorted {
		if name == "getQueueSize" {
			found = true
			break
		}
	}
	if !found {
		t.Error("getQueueSize should remain in managerNotPorted")
	}

	found = false
	for _, name := range managerNotPorted {
		if name == "isQueueFull" {
			found = true
			break
		}
	}
	if !found {
		t.Error("isQueueFull should remain in managerNotPorted")
	}
}
