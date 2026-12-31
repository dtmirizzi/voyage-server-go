package channel

import (
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

var reEventFunction = regexp.MustCompile(`(?m)^function (\w+)\(([^)]*)\)`)

// eventFunctions are the functions of an event script and their parameters.
func eventFunctions(t *testing.T, file string) map[string]string {
	t.Helper()
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	functions := map[string]string{}
	for _, m := range reEventFunction.FindAllStringSubmatch(string(src), -1) {
		functions[m[1]] = strings.TrimSpace(m[2])
	}
	return functions
}

// reEmptySetup is the setup of an event that only its timers drive: it makes no instance.
var reEmptySetup = regexp.MustCompile(`(?m)^function setup\([^)]*\) *\{\}`)

// runEvent starts an event with a player and runs its hooks, as the server would.
func runEvent(t *testing.T, ts *testServer, ce *channelEvents, name string, functions map[string]string, timed bool) {
	t.Helper()
	scripts := ts.data.(*NPCs).scripts
	em := ce.events.Manager(name)
	player := ce.PlayerByID(200)
	member := script.PartyMember{
		ID: 200, Name: player.Player.Name(), Level: player.Player.Level(), JobID: player.Player.JobID(),
		MapID: player.Player.MapID(), Channel: 1, Online: true, Client: player,
	}
	settle := func() {
		time.Sleep(5 * time.Millisecond)
		ce.Lock()()
	}
	// The functions without a parameter, which the script's timers call.
	timers := func() {
		for _, function := range slices.Sorted(maps.Keys(functions)) {
			if functions[function] == "" && function != "init" && function != "dispose" {
				em.ScheduleAtTimestamp(function, 0)
				settle()
			}
		}
	}
	if timed {
		timers()
		return
	}
	if _, ok := functions["getEligibleParty"]; ok {
		em.Eligible([]script.PartyMember{member})
	}
	if !em.Start(script.EventStart{Lobby: -1, Player: player}) {
		t.Errorf("%s: did not start", name)
		return
	}
	in := player.Player.(script.EventHost).EventInstance()
	if in == nil {
		// An event may register nobody in setup.
		if all := em.Instances(); len(all) > 0 {
			in = all[0]
		} else {
			return
		}
	}
	in.Register(player)
	here := player.Player.MapID()
	mob := func() script.EventMob {
		return script.EventMob{Key: new(int), OID: 1, ID: 100100, Level: 1, Map: in.Map(player.Player.MapID())}
	}
	in.ChangedMap(player, here)
	in.AfterChangedMap(player, here)
	scripts.KilledBy(in, player, 100100)
	scripts.MonsterKilled(in, mob(), true)
	scripts.FriendlyKilled(in, mob(), true)
	scripts.FriendlyDamaged(in, mob())
	scripts.FriendlyItemDrop(in, mob())
	scripts.ReviveMonster(in, mob())
	in.PlayerKilled(player)
	in.RevivePlayer(player)
	scripts.ChangedLeader(in, member)
	// The functions that the script schedules for itself.
	for _, function := range slices.Sorted(maps.Keys(functions)) {
		if functions[function] == "eim" && function != "dispose" && function != "setup" {
			in.Schedule(function, 0)
			settle()
		}
	}
	timers()
	// Each of the ways out, with the player in an event that has just started, since the
	// one above may have ended it.
	for lobby, leave := range []func(*script.EventInstance){
		func(in *script.EventInstance) { in.LeftParty(player) },
		func(in *script.EventInstance) { in.DisbandParty() },
		func(in *script.EventInstance) { in.ExitPlayer(player) },
		func(in *script.EventInstance) { in.PlayerDisconnected(player) },
		func(in *script.EventInstance) { in.ChangedMap(player, 100000000) },
	} {
		for _, other := range em.Instances() {
			other.Dispose()
		}
		if player.Player.MapID() != 100000000 { // from where the last run left the player
			player.Player.ChangeMap(100000000)
			time.Sleep(20 * time.Millisecond)
		}
		// disposing alone leaves what playerExit would reset, as 3rdJob_mount has it
		em.SetProperty("noEntry", "false")
		settle()
		// a lobby that was used is given up only after a while
		if !em.Start(script.EventStart{Lobby: int32(lobby + 1), Player: player}) {
			continue
		}
		if in = player.Player.(script.EventHost).EventInstance(); in != nil {
			leave(in)
			settle()
		}
	}
	in.Unregister(player)
	in.Dispose()
	for _, other := range em.Instances() {
		other.Dispose()
	}
	settle()
}

// knownScriptFailures are what the scripts themselves get wrong, so they fail in the
// original too, and what needs a host that npcTalk may not have yet.
func knownScriptFailures() map[string]string {
	known := map[string]string{
		// it uses a variable that no function declares
		"MahaBattle": "ReferenceError: minPlayers is not defined",
		// Character.java has no respawn of two maps
		"RockSpirit":    "respawn: no overload takes the arguments",
		"RockSpiritVIP": "respawn: no overload takes the arguments",
		// changedMap uses `player`, which it does not declare: its parameter is `chr`
		"MK_PrimeMinister2": "ReferenceError: player is not defined",
	}
	if _, ok := any((*npcTalk)(nil)).(script.Relative); !ok {
		known["AmoriaPQ"] = "getPartnerId: panic: this method is not ported yet"
	}
	if _, ok := any((*npcTalk)(nil)).(script.Guilded); !ok {
		known["GuildQuest"] = "getGuildId: panic: this method is not ported yet"
	}
	return known
}

// unexpected are the lines of a log that no known failure explains.
func unexpected(log, known string) (lines []string) {
	for line := range strings.Lines(log) {
		// an event that keeps its instance's name for a while cannot start again yet
		if strings.Contains(line, "EventInstanceInProgressException") {
			continue
		}
		if known == "" || !strings.Contains(line, known) {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestEveryRealEventRuns(t *testing.T) {
	ts, logs := realEvents(t, storeOn(100000000, nil))
	ce := ts.started(t)
	c, _ := ts.enter(t, 20, 200)
	c.send(request(opcodes.Recv_PLAYER_MAP_TRANSFER))
	go func() { _, _ = io.Copy(io.Discard, c.conn) }()
	_, scripts := tutorquestData(t)
	files, err := filepath.Glob(filepath.Join(scripts, "event", "*.js"))
	if err != nil {
		t.Fatal(err)
	}
	known := knownScriptFailures()
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".js")
		if name == "0_EXAMPLE" {
			continue
		}
		before := len(logs.String())
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		runEvent(t, ts, ce, name, eventFunctions(t, file), reEmptySetup.Match(src) || eventFunctions(t, file)["setup"] == "" && !strings.Contains(string(src), "function setup"))
		if lines := unexpected(logs.String()[before:], known[name]); len(lines) > 0 {
			t.Errorf("%s:\n%s", name, strings.Join(lines, ""))
		}
		if ts.playerCount() != 1 {
			t.Fatalf("%s: the player is gone", name)
		}
	}
}
