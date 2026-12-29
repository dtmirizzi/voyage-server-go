package channel

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Synthetic maps and scripts for the party quests with their own rules.

const pqMob, pqMobHP = int32(9300184), 1000 // a boss of the dojo, and of the carnival its monster

type pqGameData struct{ mapGameData }

func (d pqGameData) Mob(id int32) (MobInfo, bool) {
	if id == pqMob {
		return MobInfo{Level: 1, HP: pqMobHP, Exp: 1, Boss: true, TagColor: 1, CP: 7}, true
	}
	return d.mapGameData.Mob(id)
}

// SkillEffect also knows the Bamboo of a beginner.
func (d pqGameData) SkillEffect(id, level int32) (SkillEffect, bool) {
	if id%10000000 == skillBamboo && level == 1 {
		return SkillEffect{MobCount: 1}, true
	}
	return d.mapGameData.SkillEffect(id, level)
}

func (d pqGameData) guardian(num int32) (guardianKind, bool) {
	if num > 1 {
		return guardianKind{}, false
	}
	return guardianKind{cost: 3, skill: 150 + num, level: 1}, true
}

// reactor knows the guardians, which are hit four times.
func (d pqGameData) reactor(id int32) *reactorInfo {
	if id != reactorGuardianRed && id != reactorGuardianBlue {
		return d.mapGameData.reactor(id)
	}
	info := &reactorInfo{states: map[int8]reactorState{}}
	for state := int8(1); state <= 4; state++ {
		info.states[state] = reactorState{events: []reactorEvent{{next: state + 1}}, timeout: -1}
	}
	return info
}

type pqServer struct {
	*testServer
	later   *alarms
	clients map[int32]*testClient
}

// party puts players in a party of their own, the first one leading it.
func (p *pqServer) party(members ...int32) {
	hub := p.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	party := &socialParty{id: members[0], leaderID: members[0]}
	for _, id := range members {
		party.members = append(party.members, &partyMember{id: id, name: fmt.Sprint(id), level: 40, channel: 1, online: true})
		hub.partyByChar[id] = party.id
	}
	hub.parties[party.id] = party
}

// pqMap is the data of a map with ground, a portal to spawn at and an NPC.
func pqMap(info, more string) string {
	if info != "" {
		info = ", " + info
	}
	return `{"info": {"returnMap": 999999999, "VRTop": -500, "VRBottom": 500, "VRLeft": -900, "VRRight": 900` + info + `},
		"foothold": {"1": {"0": {"1": {"x1": -900, "y1": 100, "x2": 900, "y2": 100, "prev": 0, "next": 0}}}},
		"portal": {"0": {"pn": "sp", "pt": 0, "x": 0, "y": 90, "tm": 999999999, "tn": ""},
			"1": {"pn": "sp", "pt": 0, "x": 10, "y": 90, "tm": 999999999, "tn": ""},
			"2": {"pn": "sp", "pt": 0, "x": 20, "y": 90, "tm": 999999999, "tn": ""}},
		"life": {"0": {"type": "n", "id": "9000000", "x": -10, "y": 90, "fh": 1, "cy": 100, "rx0": -60, "rx1": 40}}` + more + `}`
}

// newPQServer starts a server with Evan (200) and Spouse (210) on the map of that id.
func newPQServer(t *testing.T, start int32, maps map[int32]string, scripts map[string]string, change func(*Player)) *pqServer {
	t.Helper()
	assets := t.TempDir()
	write := func(path, content string) {
		path = filepath.Join(assets, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("String/Map.img.json", `{"maple": {}}`)
	for id, content := range maps {
		write(fmt.Sprintf("Map/Map/Map%d/%09d.img.json", id/100000000, id), content)
	}
	registry, err := gamemap.NewRegistryFromAssets(assets)
	if err != nil {
		t.Fatal(err)
	}
	names, err := data.Parse([]byte(`{"9000000": {"name": "Keeper"}}`), "Npc.img")
	if err != nil {
		t.Fatal(err)
	}
	states, err := data.Parse([]byte(`{"0": {"event": {"0": {"type": 0, "state": 1}}}}`), "0007001.img")
	if err != nil {
		t.Fatal(err)
	}
	game := bagGame(t, new(int32))
	game.GameData = pqGameData{mapGameData{reactorFake{info: parseReactor(states, false)}}}
	game.names = func() *data.Node { return names }
	game.mobs = func() *data.Node { return names }
	game.scripts = script.NewManager(script.Loader{ScriptsDir: writeScripts(t, scripts)}, game.book, discard)

	p := &pqServer{later: &alarms{}, clients: map[int32]*testClient{}}
	p.testServer = startServer(t, &shopStore{fakeStore: storeOn(start, change)}, GameMaps{registry}, game, func(srv *Server) {
		srv.after = p.later.after
	})
	p.clients[200], _ = p.enter(t, 20, 200)
	p.clients[210], _ = p.enter(t, 21, 210)
	for _, id := range []int32{200, 210} {
		p.clients[id].send(mapLoaded())
		p.clients[id].receiveAll(quietPeriod)
	}
	p.clients[200].receiveAll(quietPeriod)
	return p
}

// do runs something on a player's session, as a script that may change the player would.
func (p *pqServer) do(t *testing.T, id int32, what func(*npcTalk)) {
	t.Helper()
	if failed := onSession(t, p.testServer, id, func(s *session) error { return allowed(s.player, what) }); failed != nil {
		t.Fatal(failed)
	}
}

func (p *pqServer) got(id int32) string { return received(p.clients[id]) }

// waitMap waits until a player is on a map.
func (p *pqServer) waitMap(t *testing.T, id, mapID int32) {
	t.Helper()
	waitFor(t, func() bool {
		return onSession(t, p.testServer, id, func(s *session) int32 { return s.player.Map.ID() }) == mapID
	})
}

func wantPacket(t *testing.T, got, want, what string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Errorf("%s: no %s in%s", what, want, got)
	}
}

func hexOf(s string) string { return hex.EncodeToString([]byte(s)) }

func clockHex(seconds int32) string { return le16(int(opcodes.Send_CLOCK)) + "02" + le32(seconds) }

// A script reaches the other players of its party, which are not on its own goroutine.
func TestPartyQuestOtherPlayer(t *testing.T) {
	t.Parallel()
	p := newPQServer(t, 1, map[int32]string{1: pqMap("", "")}, nil, nil)
	onSession(t, p.testServer, 200, func(s *session) bool {
		m, _ := s.srv.findOnlineByID(0, 210)
		other := s.clientOf(m).Player
		fighter, contender := other.(script.DojoFighter), other.(script.Contender)
		fighter.SetDojoPoints(4)
		fighter.SetDojoEnergy(20000)
		contender.SetTeam(1)
		contender.SetChallenged(true)
		contender.LeaveLobby()
		contender.AnswerChallenge(true) // nobody asked
		if got := fighter.DojoPoints(); got != 4 {
			t.Errorf("%d points", got)
		}
		if got := fighter.DojoEnergy(); got != dojoEnergyFull {
			t.Errorf("%d energy", got)
		}
		if contender.Team() != 1 || contender.InColiseum() || !s.srv.pq.isChallenged(210) {
			t.Error("the other player is not as it was set")
		}
		return true
	})
}

func TestGuardianData(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "Skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Skill", "MCGuardian.img.json"),
		[]byte(`{"0": {"spendCP": 17, "mobSkillID": 150, "level": 1}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	skills, err := data.NewProvider(filepath.Join(dir, "Skill"))
	if err != nil {
		t.Fatal(err)
	}
	assets := &Assets{skill: skills, log: discard}
	game := &NPCs{GameData: assets}
	if kind, ok := game.guardian(0); !ok || kind != (guardianKind{17, 150, 1}) {
		t.Errorf("guardian %+v %t", kind, ok)
	}
	if _, ok := game.guardian(9); ok {
		t.Error("there is no guardian 9")
	}
}
