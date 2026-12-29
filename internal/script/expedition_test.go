package script

import (
	"slices"
	"strings"
	"testing"
)

// boss is a player on a channel with one expedition, a dojo and maps that take NPCs.
type boss struct {
	*game
	exped  *Expedition
	banned []int32
}

func (b *boss) Expedition(kind string) *Expedition {
	if kind != "ZAKUM" {
		return nil
	}
	return b.exped
}

func (b *boss) CreateExpedition(kind string, silent bool, minPlayers, maxPlayers int32) int32 {
	b.note("create %s %t %d %d", kind, silent, minPlayers, maxPlayers)
	return 1
}
func (b *boss) EndExpedition(e *Expedition) { b.note("end %d", len(e.Members)) }
func (b *boss) LookupPartyDojo(id int32) int32 {
	return id + 1
}
func (b *boss) IngressDojo(partyDojo bool, party *Party, stage int32) int32 {
	b.note("ingress %t %t %d", partyDojo, party != nil, stage)
	return 0
}
func (b *boss) ResetDojoMap(id int32)           { b.note("reset %d", id) }
func (b *boss) FreeDojoSectionIfEmpty(id int32) { b.note("free %d", id) }
func (b *boss) SetDojoStage(stage int32)        { b.note("stage %d", stage) }
func (b *boss) Map() Map                        { return spawnMap{b.where(b.mapID)} }

type spawnMap struct{ *fakeMap }

func (m spawnMap) SpawnNPC(id int32, at Point) { m.g.note("npc %d %d %d", id, at.X, at.Y) }

func runBoss(t *testing.T, b *boss, body string) string {
	t.Helper()
	b.game = newGame(t, inline(t, map[string]string{"npc/1.js": `
		var Type = Java.type('server.expeditions.ExpeditionType');
		function check(ok) { if (ok !== true) throw new Error("check failed"); }
		function start() { ` + body + ` }`}))
	b.c.Player = b
	b.m.StartNPC(b.c, 1, -1, "")
	return b.log.String()
}

func TestExpedition(t *testing.T) {
	b := &boss{}
	if log := runBoss(t, b, `check(cm.getExpedition(Type.ZAKUM) === null);
		check(cm.createExpedition(Type.ZAKUM) === 1 && cm.createExpedition(Type.SHOWA, true, 2, 3) === 1);`); log != "" {
		t.Fatal(log)
	}
	b.expect("create ZAKUM false 0 0", "create SHOWA true 2 3")

	b = &boss{}
	b.exped = &Expedition{
		Members:     []ExpeditionMember{{7, "Tester"}, {8, "Other"}},
		Registering: true,
		Add:         func(c *Client) string { return "welcome " + c.Player.Name() },
		Ban:         func(id int32) { b.banned = append(b.banned, id) },
	}
	// The leader is the player of the game that runBoss makes.
	b.exped.Leader = &Client{Player: &game{}}
	log := runBoss(t, b, `var e = cm.getExpedition(Type.ZAKUM), me = cm.getPlayer();
		check(e.isRegistering() && !e.isInProgress() && e.contains(me));
		check(e.getLeader().getName() === "Tester" && e.addMember(me) === "welcome Tester");
		var all = e.getMemberList();
		check(all.size() === 2 && all.get(1).getKey() === 8 && all.get(1).getValue() === "Other");
		e.ban(all.get(1));
		check(cm.getExpeditionMemberNames(Type.ZAKUM) === "Tester, Other, ");
		cm.endExpedition(e);`)
	if log != "" {
		t.Fatal(log)
	}
	b.expect("end 2")
	if !slices.Equal(b.banned, []int32{8}) {
		t.Errorf("banned %v", b.banned)
	}
	if log := runBoss(t, &boss{}, `cm.isLeaderExpedition(Type.ZAKUM);`); !strings.Contains(log, "no such expedition") {
		t.Error(log)
	}
}

func TestSpawnNPCAndDojo(t *testing.T) {
	b := &boss{}
	log := runBoss(t, b, `cm.spawnNpc(1104002, new java.awt.Point(850, 0), cm.getMap());
		var channel = cm.getClient().getChannelServer();
		check(channel.lookupPartyDojo(null) === -1);
		check(channel.ingressDojo(false, 6) === 0 && channel.ingressDojo(true, null, 0) === 0);
		channel.resetDojoMap(925030100);
		channel.freeDojoSectionIfEmpty(925030100);
		cm.getPlayer().setDojoStage(2);`)
	if log != "" {
		t.Fatal(log)
	}
	b.expect("npc 1104002 850 0", "ingress false false 6", "ingress true false 0",
		"reset 925030100", "free 925030100", "stage 2")
}
