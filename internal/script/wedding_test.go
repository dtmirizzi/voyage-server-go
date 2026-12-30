package script

import (
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// bride is a player with all that weddings and the other calls of wedding.go ask for.
type bride struct {
	*shimGame
	single bool
}

func (b *bride) IsMarried() bool { return !b.single }
func (b *bride) MarriageRing() (int32, bool, bool) {
	return 1112803, true, !b.single
}
func (b *bride) SetMarriageItemID(id int32)     { b.note("marriage item %d", id) }
func (b *bride) RelationshipID(id int32) int32  { return id + 1 }
func (b *bride) WorldPlayer(int32) *Client      { return b.c }
func (b *bride) ChannelPlayer(int32) *Client    { return nil }
func (b *bride) IsWeddingReserved(int32) bool   { return true }
func (b *bride) OngoingWeddingType(bool) bool   { return true }
func (b *bride) AcceptOngoingWedding(bool) bool { return true }
func (b *bride) WeddingReservationTimeLeft(id int32) *string {
	if id == 0 {
		return nil
	}
	left := "soon"
	return &left
}
func (b *bride) OngoingWedding(cathedral bool) *int32 {
	if !cathedral {
		return nil
	}
	id := int32(5)
	return &id
}
func (b *bride) IsOngoingWeddingGuest(_ bool, id int32) bool { return id == 7 }
func (b *bride) PushWeddingReservation(id int32, cathedral, premium bool, groom, partner int32) int32 {
	b.note("reserve %d %t %t %d %d", id, cathedral, premium, groom, partner)
	return 3
}
func (b *bride) WeddingReservationStatus(int32, bool) int32 { return 2 }
func (b *bride) LevelUp(takeExp bool)                       { b.note("level up %t", takeExp) }
func (b *bride) SetName(name string)                        { b.note("name %s", name) }
func (b *bride) SetChalkboard(text string)                  { b.note("board %q", text) }
func (b *bride) AllianceRank() (int32, bool)                { return 2, !b.single }
func (b *bride) DisbandGuild()                              { b.note("disband") }
func (b *bride) IncreaseGuildCapacity()                     { b.note("grow") }
func (b *bride) ClearPartyQuest()                           { b.note("no party quest") }
func (b *bride) VotePoints() int32                          { return 9 }
func (b *bride) UseVotePoints(n int32)                      { b.note("votes %d", n) }
func (b *bride) ForceUpdateItem(it *character.Item)         { b.note("update %d %d", it.ItemID, it.Expiration) }
func (b *bride) ItemInSlot(_ character.InventoryType, slot int16) *character.Item {
	if slot != 1 {
		return nil
	}
	return character.NewItem(5000000, 1, 2)
}

func TestWeddingMethods(t *testing.T) {
	for name, c := range map[string]struct {
		body   string
		single bool
		events []string
	}{
		"married": {body: `var p = cm.getPlayer();
			check(p.isMarried() && p.getMarriageRing().equipped() && p.getMarriageRing().getItemId() === 1112803);
			p.setMarriageItemId(4);
			check(p.getMGC().getAllianceRank() === 2);`, events: []string{"marriage item 4"}},
		"single": {single: true, body: `var p = cm.getPlayer();
			check(!p.isMarried() && p.getMarriageRing() == null && p.getMGC() == null);
			check(p.getMarriageInstance() == null);`},
		"player": {body: `var p = cm.getPlayer();
			p.levelUp(true); p.setName("Ann"); p.setChalkboard("hi"); p.setChalkboard(null);
			p.disbandGuild(); p.increaseGuildCapacity(); p.setPartyQuest(null);
			p.updateAreaInfo(1, "a=1");`,
			events: []string{"level up true", "name Ann", `board "hi"`, `board ""`, "disband", "grow", "no party quest", `area 1 "a=1"`}},
		"items": {body: `var I = T('client.inventory.InventoryType');
			var use = cm.getInventory(2), it = cm.getPlayer().getInventory(I.CASH).getItem(1);
			check(use.getNextFreeSlot() === 23 && cm.getInventory(I.USE).getNextFreeSlot() === 23 && cm.getInventory(9) == null);
			check(it.getItemId() === 5000000 && it.getPosition() === 1 && it.getQuantity() === 2);
			it.setExpiration(12);
			cm.getPlayer().forceUpdateItem(it);
			check(cm.getPlayer().getInventory(I.CASH).getItem(2) == null);`, events: []string{"update 5000000 12"}},
		"votes": {body: `var c = cm.getClient();
			check(c.getVotePoints() === 9);
			c.useVotePoints(3);`, events: []string{"votes 3"}},
		"world": {body: `var w = cm.getClient().getWorldServer();
			check(w.getRelationshipId(4) === 5);
			check(w.getPlayerStorage().getCharacterById(1).getName() === cm.getPlayer().getName());`},
		"channel": {body: `var s = cm.getClient().getChannelServer();
			check(s.getPlayerStorage().getCharacterById(1) == null);
			check(s.isWeddingReserved(1) && s.getOngoingWeddingType(true) && s.acceptOngoingWedding(true));
			check(s.getWeddingReservationTimeLeft(1) === "soon" && s.getWeddingReservationTimeLeft(0) === null);
			check(s.getOngoingWedding(true) === 5 && s.getOngoingWedding(false) === null);
			check(s.isOngoingWeddingGuest(true, 7) && s.getWeddingReservationStatus(1, true) === 2);
			check(s.pushWeddingReservation(5, true, false, 1, 2) === 3);`, events: []string{"reserve 5 true false 1 2"}},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGame(t, inline(t, map[string]string{"npc/1.js": `
				var T = Java.type;
				function check(ok) { if (ok !== true) throw new Error("check failed"); }
				function start() { ` + c.body + ` }`}))
			b := &bride{shimGame: &shimGame{game: g}, single: c.single}
			g.c.Player, g.m.quests = b, b
			if !g.m.StartNPC(g.c, 1, -1, "") || strings.Contains(g.log.String(), "level=ERROR") {
				t.Fatal(g.log.String())
			}
			g.expect(c.events...)
		})
	}
}

// TestGaps checks what keeps a script of an NPC read-only, and the calls of cm that do
// not exist at all.
func TestGaps(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{"npc/1.js": `
		// cm.inAComment()
		function start() { cm.sendOk("a"); cm.noSuchThing(); cm.noSuchThing(); im.other(); cm.getEventManager("x").getQueueSize(); }`}))
	if got := g.m.Gaps(g.c, "npc/1.js", "cm"); len(got) != 0 {
		t.Errorf("gaps %v", got)
	}
	if got := g.m.Unknown(g.c, "npc/1.js", "cm"); len(got) != 2 || got[0] != "noSuchThing" || got[1] != "other" {
		t.Errorf("unknown %v", got)
	}
	if got := g.m.Unknown(g.c, "npc/none.js", "cm"); len(got) != 1 {
		t.Errorf("a missing script: %v", got)
	}
}
