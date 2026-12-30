package channel

import (
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
)

// The texts are those of the Java commands named by each line.
func TestCommandAnswers(t *testing.T) {
	t.Parallel()
	g := newCommandGame(t)
	for _, c := range []struct {
		line string
		want []string
	}{
		{"!changel", []string{yellowText("Syntax: !changel <0=ptb, 1=esp, 2=eng>")}},
		{"!mylawn", []string{typed("Feature unavailable.")}},
		{"!gm hi", []string{typed("Your message was too short. Please provide as much detail as possible.")}},
		{"!gm help me", []string{typed("[GM Message]:Admin: help me"), typed("Your message 'help me' was sent to GMs.")}},
		{"!reportbug", []string{typed("Message too short and not sent. Please do @bug <bug>")}},
		{"!reportbug it broke", []string{typed("[Bug]:Admin: it broke"), typed("Your bug 'it broke' was submitted successfully")}},
		{"!gacha nowhere", []string{yellowText("Please use @gacha <name> where name corresponds to one of the below:"), yellowText("Henesys")}},
		{"!gacha henesys", []string{typed("The #bHenesys#k Gachapon contains the following items.")}},
		{"!equiplv", []string{}},
		{"!enableauth", []string{}},
		{"!buffme", []string{}},
		{"!goto", []string{typed("Syntax: #b@goto <map name>#k. Available areas:")}},
		{"!goto nowhere", []string{typed("Area '#rnowhere#k' is not available.")}},
		{"!whatdropsfrom", []string{typed("Please do @whatdropsfrom <monster name>")}},
		{"!whodrops", []string{typed("Please do @whodrops <item name>")}},
		{"!whodrops nothing of the kind", []string{typed("The item you searched for doesn't exist.")}},
		{"!buff", []string{yellowText("Syntax: !buff <buffid>")}},
		{"!buff 1005", []string{}},
		{"!buffmap", []string{}},
		{"!empowerme", []string{}},
		{"!cleardrops", []string{typed("Cleared dropped items")}},
		{"!clearsavelocs evan", []string{typed("Cleared evan's saved locations.")}},
		{"!clearslot", []string{yellowText("Syntax: !clearslot <all, equip, use, setup, etc or cash.>")}},
		{"!clearslot equip", []string{yellowText("Equipment Slot Cleared.")}},
		{"!clearslot use", []string{yellowText("Use Slot Cleared.")}},
		{"!clearslot setup", []string{yellowText("Set-Up Slot Cleared.")}},
		{"!clearslot etc", []string{yellowText("ETC Slot Cleared.")}},
		{"!clearslot cash", []string{yellowText("Cash Slot Cleared.")}},
		{"!clearslot all", []string{yellowText("All Slots Cleared.")}},
		{"!clearslot hat", []string{yellowText("Slothat does not exist!")}},
		{"!dc", []string{yellowText("Syntax: !dc <playername>")}},
		{"!unjail", []string{yellowText("Syntax: !unjail <playername>")}},
		{"!unjail evan", []string{typed("This player is already free.")}},
		{"!job", []string{typed("Syntax: !job <job id> <opt: IGN of another person>")}},
		{"!job 9999", []string{typed("Jobid 9999 is not available.")}},
		{"!level", []string{yellowText("Syntax: !level <newlevel>")}},
		{"!levelpro", []string{yellowText("Syntax: !levelpro <newlevel>")}},
		{"!setslot", []string{yellowText("Syntax: !setslot <newlevel>")}},
		{"!setslot 48", []string{yellowText("Slots updated.")}},
		{"!setstat", []string{yellowText("Syntax: !setstat <newstat>")}},
		{"!maxskill", []string{yellowText("Skills maxed out.")}},
		{"!resetskill", []string{yellowText("Skills reseted.")}},
		{"!search", []string{yellowText("Syntax: !search <type> <name>")}},
		{"!search item potion", []string{typed("#b2000000#k - #rRed Potion")}},
		{"!search hat potion", []string{typed("#bInvalid search.")}},
		{"!search npc nobody", []string{typed("#bNo npcs found.")}},
		{"!search mob nobody", []string{typed("#bNo mobs found.")}},
		{"!search skill nobody", []string{typed("#bNo skills found.")}},
		{"!search map nobody", []string{typed("#bNo maps found.")}},
		{"!search quest nobody", []string{typed("#bNo quests found.")}},
		{"!id", []string{yellowText("Syntax: !id <type> <query>")}},
		{"!id hat x", []string{yellowText("Your query type is not supported.")}},
		{"!id map x", []string{yellowText("Error reading file, please contact your administrator.")}},
		{"!loot", []string{}},
		{"!recharge", []string{typed("USE Recharged.")}},
		{"!unbug", []string{packetHex(chat.EnableActions())}},
		{"!warp", []string{yellowText("Syntax: !warp <mapid>")}},
		{"!warp 77", []string{yellowText("Map ID 77 is invalid.")}},
		{"!reach", []string{yellowText("Syntax: !reach <playername>")}},
		{"!reach nobody", []string{typed("Unknown player.")}},
		{"!warphere", []string{yellowText("Syntax: !warphere <playername>")}},
		{"!warphere nobody", []string{typed("Unknown player.")}},
		{"!whereami", []string{yellowText("Map ID: 1"), yellowText("Players on this map:"), typed(">> Evan - 200 - Oid: 200")}},
		{"!unhide", []string{}},
		{"!hide", []string{}},
		{"!heal", []string{}},
		{"!gmshop", []string{}},
		{"!mobskill 1", []string{}},
		{"!gachalist", []string{}},
		{"!staff", []string{}},
		{"!showrates", []string{}},
		{"!rates", []string{}},
		{"!uptime", []string{typed("Server has been online for ")}},
		{"!points", []string{yellowText("RewardPoints: 10 | VotePoints: 3")}},
		{"!online", []string{yellowText("Players in Channel 1:")}},
		{"!droplimit", []string{}},
		{"!checkgm", []string{yellowText("GM level: 6")}},
		{"!help", []string{}},
		{"!credits", []string{}},
		{"!dispose", []string{typed("You've been disposed.")}},
		{"!toggleexp", []string{}},
		{"!str x", []string{typed("That is not a valid number!")}},
	} {
		g.ahead(5 * time.Second)
		has(t, c.line, g.say(c.line), c.want...)
	}
}

func TestCommandsThatChangeAPlayer(t *testing.T) {
	t.Parallel()
	g := newCommandGame(t)
	// What the game master is, as its own goroutine says.
	me := func(check func(*character.Character)) {
		t.Helper()
		onPlayer(t, g.testServer, 1, func(p *Player) { check(p.Char) })
	}
	g.say("!job 100")
	me(func(c *character.Character) {
		if c.Job != 100 {
			t.Errorf("job %d", c.Job)
		}
	})
	g.say("!levelpro 12")
	me(func(c *character.Character) {
		if c.Level != 12 {
			t.Errorf("level %d", c.Level)
		}
	})
	g.say("!maxstat")
	me(func(c *character.Character) {
		if c.Level != 255 || c.Str != 32767 || c.Fame != 13337 || c.MaxHP != 30000 || c.MaxMP != 30000 {
			t.Errorf("level %d, str %d, fame %d, pools %d %d", c.Level, c.Str, c.Fame, c.MaxHP, c.MaxMP)
		}
	})
	g.say("!setslot 48")
	me(func(c *character.Character) {
		for kind := character.InventoryType(1); kind < 5; kind++ {
			if got := c.Inventory(kind).SlotLimit(); got != 48 {
				t.Errorf("bag %d has %d slots", kind, got)
			}
		}
	})
	g.say("!item 2000000 5")
	g.say("!clearslot use")
	me(func(c *character.Character) {
		if n := len(c.Inventory(character.InventoryUse).Items()); n != 0 {
			t.Errorf("%d items left", n)
		}
	})

	// Another is brought over, sent to jail and let out again.
	g.say("!jail evan")
	has(t, "freed", g.say("!unjail evan"), typed("Evan was unjailed."))
	onPlayer(t, g.testServer, 200, func(p *Player) {
		if p.Char.JailExpiration != 0 {
			t.Errorf("still jailed until %d", p.Char.JailExpiration)
		}
	})
	g.say("!warp 2")
	g.say("!warphere evan")
	waitFor(t, func() bool { return g.mapOf(t, 200) == 2 })
	g.say("!warp 1")
	g.say("!reach evan")
	waitFor(t, func() bool { return g.mapOf(t, 1) == 2 })
}

// The texts are those of the Java commands named by each line.
func TestCommandAnswersOfQuestsMapsAndTimers(t *testing.T) {
	t.Parallel()
	g := newCommandGame(t)
	for _, c := range []struct {
		line string
		want []string
	}{
		{"!pos", []string{typed("Position: ("), typed("Foothold ID: ")}},
		{"!npc", []string{yellowText("Syntax: !npc <npcid>")}},
		{"!npc 9010000", []string{}},
		{"!openportal", []string{yellowText("Syntax: !openportal <portalid>")}},
		{"!closeportal", []string{yellowText("Syntax: !closeportal <portalid>")}},
		{"!closeportal sp", []string{}},
		{"!openportal sp", []string{}},
		{"!startquest", []string{yellowText("Syntax: !startquest <questid>")}},
		{"!completequest", []string{yellowText("Syntax: !completequest <questid>")}},
		{"!resetquest", []string{yellowText("Syntax: !resetquest <questid>")}},
		{"!completequest 1000", []string{typed("QUESTID 1000 not started or already completed.")}},
		{"!startquest 1000", []string{typed("QUEST 1000 started.")}},
		{"!startquest 1000", []string{typed("QUESTID 1000 already started/completed.")}},
		{"!completequest 1000", []string{typed("QUEST 1000 completed.")}},
		{"!resetquest 1000", []string{typed("QUEST 1000 reseted.")}},
		{"!seed", []string{yellowText("This command can only be used in HPQ.")}},
		{"!startmapevent", []string{}},
		{"!stopmapevent", []string{}},
		{"!timerall", []string{yellowText("Syntax: !timerall <seconds>|remove")}},
		{"!timerall 9", []string{packetHex(clockShown(9))}},
		{"!timerall remove", []string{packetHex(stopClock())}},
		{"!timer evan 9", []string{}},
		{"!maxenergy", []string{packetHex(dojoEnergyPacket(10000))}},
		{"!reloadshops", []string{}},
		{"!pe", []string{yellowText("Failed to load pe.txt")}},
		{"!unban", []string{yellowText("Syntax: !unban <playername>")}},
		{"!unban gone", []string{typed("Unbanned gone")}},
		{"!horntail", []string{}},
		{"!warpworld", []string{yellowText("Syntax: !warpworld <worldid>")}},
		{"!warpworld 5", []string{typed("Invalid world; highest number available: 0")}},
		{"!warpworld -1", []string{typed("Unexpected error when changing worlds")}},
		{"!saveall", []string{}},
		{"!warpmap", []string{yellowText("Syntax: !warpmap <mapid>")}},
		{"!warparea", []string{yellowText("Syntax: !warparea <mapid>")}},
	} {
		g.ahead(5 * time.Second)
		has(t, c.line, g.say(c.line), c.want...)
	}
	// Those near are taken along.
	g.say("!warparea 2")
	waitFor(t, func() bool { return g.mapOf(t, 1) == 2 && g.mapOf(t, 200) == 2 })
	g.say("!warpmap 1")
	waitFor(t, func() bool { return g.mapOf(t, 1) == 1 && g.mapOf(t, 200) == 1 })
}
