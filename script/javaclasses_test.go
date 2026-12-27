package script

import (
	"slices"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/character"
)

// shimGame is a player with all that the Java classes ask for.
type shimGame struct {
	*game
	changed []int32
}

func (g *shimGame) Slots(character.InventoryType) (int32, int32) { return 22, 24 }
func (g *shimGame) BuffSource(stat int64) int32                  { return int32(stat) }
func (g *shimGame) ChangeJob(id int32)                           { g.changed = append(g.changed, id) }
func (g *shimGame) ResetStats()                                  {}
func (g *shimGame) OpenShop(id int32) bool                       { g.note("shop %d", id); return id == 11000 }
func (g *shimGame) SpawnPlayerNPC(mapID int32) bool              { g.note("npc %d", mapID); return true }
func (g *shimGame) BreakMarriageRing(id int32)                   { g.note("break %d", id) }
func (g *shimGame) GiveMarriageRings(to *Client, id int32)       { g.note("rings %d %d", to.Player.ID(), id) }
func (g *shimGame) RemoveFromSlot(t character.InventoryType, slot, n int16, drop bool) {
	g.note("remove slot %d %d %d %t", t, slot, n, drop)
}
func (g *shimGame) GMCommands() []CommandLevel {
	return []CommandLevel{{[]string{"help"}, []string{"Help."}}}
}
func (g *shimGame) GachaponLoot() []string                     { return []string{"menu", "loot"} }
func (g *shimGame) QuestConsumable(int32) (int32, int32, bool) { return 7, 3, true }
func (g *shimGame) CanCreateName(name string) bool             { return name == "free" }
func (g *shimGame) ItemName(int32) (string, bool)              { return "Apple", true }
func (g *shimGame) DefaultTalk(int32) string                   { return "" }
func (g *shimGame) MedalItem(int16) int32                      { return -1 }

// shim runs the body as the start of an NPC script, in which T is Java.type.
func shim(t *testing.T, body string) *shimGame {
	t.Helper()
	g := &shimGame{game: newGame(t, inline(t, map[string]string{"npc/1.js": `
		var T = Java.type;
		function check(ok) { if (ok !== true) throw new Error("check failed"); }
		function start() { ` + body + ` }`}))}
	g.c.Player, g.m.quests = g, g
	if !g.m.StartNPC(g.c, 1, -1, "") {
		t.Fatal(g.log.String())
	}
	return g
}

func TestJavaClasses(t *testing.T) {
	for name, body := range map[string]string{
		"Job": `var Job = T('client.Job');
			check(Job.BEGINNER.getId() === 0 && Job.THUNDERBREAKER3.getId() === 1511);
			check(cm.getJob() == Job.BEGINNER && cm.getPlayer().getJob() === cm.getJob() && Job.WARRIOR != Job.BEGINNER);`,
		"InventoryType": `var I = T('client.inventory.InventoryType');
			check(I.USE.getType() === 2 && I.USE.name() === "USE" && I.USE === T('client.inventory.InventoryType').USE);
			var use = cm.getPlayer().getInventory(I.USE);
			check(use.getNumFreeSlot() === 2 && !use.isFull() && !use.isFull(1) && use.isFull(2));`,
		"BuffStat": `var B = T('client.BuffStat');
			check(cm.getPlayer().getBuffSource(B.MORPH) === 2 && cm.getPlayer().getBuffSource(B.HPREC) === 0x2000000);`,
		"ExpeditionType": `var E = T('server.expeditions.ExpeditionType');
			check(E.ZAKUM.getMinSize() === 6 && E.ZAKUM.getMaxSize() === 30 && E.ARIANT.getMaxLevel() === 30);
			check(E.SCARGA.getMinLevel() === 100 && E.CWKPQ.name() === "CWKPQ");`,
		"YamlConfig": `var server = T('config.YamlConfig').config.server;
			check(server.USE_CPQ && !server.USE_ENABLE_SOLO_EXPEDITIONS && server.WEDDING_BLESS_EXP === 30000);
			check(server.WEDDING_BLESSER_SHOWFX && !server.USE_FAST_DOJO_UPGRADE && !server.USE_FULL_ARAN_SKILLSET);`,
		"Point and Rectangle": `var Point = T('java.awt.Point'), Rectangle = T('java.awt.Rectangle');
			var p = new Point(3, 4), r = new Rectangle(0, 0, 10, 10);
			check(p.x === 3 && p.getY() === 4 && new java.awt.Point(0, 0).distance(p) === 5 && new Point().x === 0);
			check(r.contains(p) && !r.contains(new Point(10, 0)) && r.width === 10);`,
		"Item": `var Item = T('client.inventory.Item'), item = new Item(4000000, 0, 3);
			check(item.getItemId() === 4000000 && item.getQuantity() === 3 && item.getPosition() === 0);`,
		"LifeFactory": `check(T('server.life.LifeFactory').getMonster(100100).getId() === 100100);`,
		"constants": `check(T('constants.game.ExpTable').getExpNeededForLevel(1) === 15);
			check(T('constants.game.ExpTable').getExpNeededForLevel(201) === 2000000000);
			check(T('constants.id.MapId').isPartyDojo(925030100) && !T('constants.id.MapId').isPartyDojo(925020000));
			check(T('net.server.channel.Channel').getRelativeWeddingTicketExpireTime(2) === 7200000);
			var Guild = T('net.server.guild.Guild');
			check(Guild.getIncreaseGuildCost(10) === 500000 && Guild.getIncreaseGuildCost(35) === 5000000);
			check(!T('net.server.Server').getInstance().canEnterDeveloperRoom());`,
		"services": `var list = T('client.command.CommandsExecutor').getInstance().getGmCommands();
			check(list.get(0).getLeft().get(0) === "help" && list.get(0).getRight().get(0) === "Help.");
			var G = T('server.gachapon.Gachapon');
			check(G.GachaponType.values()[1].name() === "HENESYS" && G.GachaponType.getLootInfo()[1] === "loot");
			var ii = T('server.ItemInformationProvider').getInstance();
			check(ii.getName(1) === "Apple" && ii.getQuestConsumablesInfo(1).exp === 7 && ii.getQuestConsumablesInfo(1).grade === 3);
			check(T('client.Character').canCreateChar("free") && !T('client.Character').canCreateChar("taken"));`,
		"Java.to": `var a = [1, 2];
			check(Java.to(a, T('net.server.world.PartyCharacter[]')) === a);`,
	} {
		t.Run(name, func(t *testing.T) { shim(t, body) })
	}
}

func TestJavaClassesOfThePlayer(t *testing.T) {
	g := shim(t, `var p = cm.getPlayer(), Job = T('client.Job');
		cm.changeJob(Job.BLAZEWIZARD1); p.changeJob(Job.BLAZEWIZARD2);
		T('server.ShopFactory').getInstance().getShop(11000).sendShop(cm.getClient());
		T('server.life.PlayerNPC').spawnPlayerNPC(102000004, p);
		var ring = T('net.server.channel.handlers.RingActionHandler');
		ring.giveMarriageRings(p, p, 1112803); ring.breakMarriageRing(p, 1112803);
		T('client.inventory.manipulator.InventoryManipulator')
			.removeFromSlot(cm.getClient(), T('client.inventory.InventoryType').CASH, 1, 1, true);`)
	g.expect("shop 11000", "npc 102000004", "rings 7 1112803", "break 1112803", "remove slot 5 1 1 true")
	if !slices.Equal(g.changed, []int32{1200, 1210}) {
		t.Errorf("%v", g.changed)
	}
}

func TestPackets(t *testing.T) {
	for src, want := range map[string]string{
		`P.showEffect("a")`:                   "8a0003" + str("a"),
		`P.playSound("a")`:                    "8a0004" + str("a"),
		`P.musicChange("a")`:                  "8a0006" + str("a"),
		`P.crogBoatPacket(true)`:              "94000a04",
		`P.crogBoatPacket(false)`:             "94000a05",
		`P.getClock(10)`:                      "9300020a000000",
		`P.serverNotice(6, "a")`:              "440006" + str("a") + "00000000",
		`P.earnTitleMessage("a")`:             "7a00" + str("a"),
		`P.showSpecialEffect(9)`:              "ce0009",
		`P.playPortalSound()`:                 "ce0007",
		`P.showForeignEffect(9)`:              "c600ffffffff09",
		`P.showForeignEffect(7, 9)`:           "c6000700000009",
		`P.openRPSNPC()`:                      "38010853548900",
		`P.bunnyPacket()`:                     "270009" + str("Protect the Moon Bunny!!!"),
		`W.OnWeddingProgress(false, 1, 2, 3)`: "400103" + "01000000" + "02000000",
		`W.OnWeddingProgress(true, 1, 2, 3)`:  "4101" + "01000000" + "02000000",
	} {
		g := shim(t, `var P = T('tools.PacketCreator'), W = T('tools.packets.WeddingPackets');
			cm.getPlayer().sendPacket(`+src+`);`)
		g.expect(want)
		g = shim(t, `var P = T('tools.PacketCreator'), W = T('tools.packets.WeddingPackets');
			cm.getClient().sendPacket(`+src+`);`)
		g.expect(want)
	}
}

func TestBroadcastMessage(t *testing.T) {
	g := shim(t, `var sent = T('tools.PacketCreator').playPortalSound();
		cm.getMap().broadcastMessage(sent);
		cm.getMap().broadcastMessage(cm.getPlayer(), sent, false);`)
	g.expect("map 104000000 ce0007")
}

// A method that is not ported fails the script and says so.
func TestJavaClassStubs(t *testing.T) {
	for src, want := range map[string]string{
		`Java.type('server.life.LifeFactory').getMonster(1).setBoss(true)`:                  "setBoss: panic: this method is not ported",
		`Java.type('net.server.Server').getInstance().getWorld(0)`:                          "getWorld: panic: this method is not ported",
		`Java.type('server.ShopFactory').getInstance().getShop(1).sendShop(cm.getClient())`: "not ported",
		`Java.type('client.command.CommandsExecutor').getInstance().getGmCommands()`:        "not ported",
		`new (Java.type('java.awt.Point'))(1.5, 0)`:                                         "no overload",
	} {
		g := newGame(t, inline(t, map[string]string{"npc/1.js": "function start() { " + src + "; }"}))
		if g.m.StartNPC(g.c, 1, -1, ""); !strings.Contains(g.log.String(), want) {
			t.Errorf("%s: %s", src, g.log.String())
		}
	}
}

// A quest that would stop halfway at a service of the server is a gap.
func TestQuestGapsOfServices(t *testing.T) {
	g := newGame(t, inline(t, map[string]string{
		"quest/1.js": `function start() { Java.type('server.ItemInformationProvider').getInstance().getQuestConsumablesInfo(1); }`,
		"quest/2.js": `function start() { var P = Java.type('java.awt.Point'); Java.to([], Java.type('client.Job')); }`,
	}))
	if got := g.m.QuestGaps(g.c, 1); !slices.Equal(got, []string{"getQuestConsumablesInfo"}) {
		t.Errorf("%q", got)
	}
	if got := g.m.QuestGaps(g.c, 2); got != nil {
		t.Errorf("%q", got)
	}
}
