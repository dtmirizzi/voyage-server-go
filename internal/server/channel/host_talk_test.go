package channel

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// roomFor gives an alliance room for n guilds, as UpgradeAlliance does one at a time.
func roomFor(srv *Server, alliance, n int32) {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	hub.alliances[alliance].capacity = n
}

// talkServer runs a server on which NPC 7 runs the script, for Evan on a map with a second
// one to go to.
func talkServer(t *testing.T, src string, change func(*Player)) (*testServer, *testClient, *fakeStore) {
	t.Helper()
	store := newFakeStore()
	store.players[200] = func() *Player {
		p := seedEvan()
		if change != nil {
			change(p)
		}
		return p
	}
	ts := npcServer(t, writeScripts(t, map[string]string{"npc/7.js": src}), store, nil)
	c, _ := ts.enter(t, 20, 200)
	return ts, c, store
}

// say sends a packet and returns what comes of it.
func say(c *testClient, w *packet.Writer) string {
	c.send(w)
	packets, _ := c.receiveAll(quietPeriod)
	var all strings.Builder
	for _, p := range packets {
		all.WriteString(hex.EncodeToString(p))
		all.WriteByte(' ')
	}
	return all.String()
}

func TestNPCScriptPaysAndTravels(t *testing.T) {
	t.Parallel()
	ts, c, _ := talkServer(t, `function start() {
		cm.dispose(); // many scripts end the talk first
		cm.gainMeso(-800);
		cm.warp(200082200, 0);
	}`, nil)
	meso := seedEvan().Char.Meso
	say(c, click(oidOf(oddball)))
	ts.change(t, 200, func(p *Player) {
		if p.Char.Meso != meso-800 || p.Map.ID() != 200082200 {
			t.Errorf("%d mesos on map %d", p.Char.Meso, p.Map.ID())
		}
	})
}

// A script that needs something the server cannot do changes nothing, even before it gets
// there.
func TestNPCScriptWithSomethingUnported(t *testing.T) {
	t.Parallel()
	ts, c, _ := talkServer(t, `var status = 0;
	function start() { cm.sendNext("hello"); }
	function action(mode, type, selection) {
		cm.gainMeso(-800);
		cm.getPlayer().flyToTheMoon();
	}`, nil)
	meso := seedEvan().Char.Meso
	say(c, click(oidOf(oddball)))
	if got := say(c, answerNPC(0, 1)); !strings.Contains(got, pinkText(cannotYet)) {
		t.Errorf("not refused: %s", got)
	}
	ts.change(t, 200, func(p *Player) {
		if p.Char.Meso != meso {
			t.Errorf("%d mesos", p.Char.Meso)
		}
	})
}

func TestNPCScriptGivesAndTakesAPet(t *testing.T) {
	t.Parallel()
	const pet = 5000100
	ts, c, _ := talkServer(t, `var status = 0;
	function start() { cm.gainItem(5000100, 1); cm.sendNext("yours"); }
	function action(mode, type, selection) { cm.gainItem(5000100, -1); cm.dispose(); }`, nil)
	book := ts.data.(*NPCs).book
	known := book.item
	item, err := data.Parse([]byte(`{"info": {}}`), "pet")
	if err != nil {
		t.Fatal(err)
	}
	book.item = func(id int32) *data.Node {
		if id == pet {
			return item
		}
		return known(id)
	}
	say(c, click(oidOf(oddball)))
	ts.change(t, 200, func(p *Player) {
		it := p.Char.Inventory(character.InventoryCash).FindByID(pet)
		if it == nil || it.PetID != 77 || p.PetData[77] == nil || p.PetData[77].Fullness != 100 {
			t.Errorf("pet item %+v, pets %v", it, p.PetData)
			return
		}
		p.PetData[77].Summoned, p.Pets[0] = true, p.PetData[77]
	})
	say(c, answerNPC(0, 1))
	ts.change(t, 200, func(p *Player) {
		if p.Pets[0] != nil || p.Char.Inventory(character.InventoryCash).FindByID(pet) != nil {
			t.Errorf("pet %v is still here", p.Pets[0])
		}
	})
}

func TestBlockPortalUntilUnblocked(t *testing.T) {
	t.Parallel()
	ts, c, _ := talkServer(t, `function start() { cm.dispose(); }`, nil)
	onSession(t, ts, 200, func(s *session) bool {
		n := s.npcTalk()
		n.BlockPortal("gate")
		n.BlockPortal("gate") // once is enough
		if !n.isPortalBlocked("gate") {
			t.Error("not blocked")
		}
		n.UnblockPortal("gate")
		if n.isPortalBlocked("gate") {
			t.Error("still blocked")
		}
		return true
	})
	if got := say(c, request(opcodes.Recv_PLAYER_MAP_TRANSFER)); strings.Count(got, enabled) != 1 {
		t.Errorf("enableActions once for blocking: %s", got)
	}
}

func TestPartyMemberFollowsTheMap(t *testing.T) {
	t.Parallel()
	ts, c, _ := talkServer(t, `function start() { cm.warp(200082200, 0); }`, nil)
	c.send(partyOperation(1))
	c.receiveAll(quietPeriod)
	say(c, click(oidOf(oddball)))
	hub := ts.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if party := hub.parties[hub.partyByChar[200]]; party == nil || party.memberByID(200).mapID != 200082200 {
		t.Errorf("party %+v", party)
	}
}

func partyOperation(op int) *packet.Writer {
	w := request(opcodes.Recv_PARTY_OPERATION)
	w.WriteByteInt(op)
	return w
}

// allianceKeeper is a fake store that keeps alliances.
type allianceKeeper struct {
	*fakeStore
	mu      sync.Mutex
	names   map[string]bool
	saved   map[int32]allianceRecord
	deleted []int32
}

func (k *allianceKeeper) AllianceNameTaken(_ context.Context, name string) (bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.names[name], nil
}

func (k *allianceKeeper) CreateAlliance(context.Context, string, []int32) (int32, error) {
	return 31, nil
}

func (k *allianceKeeper) SaveAlliance(_ context.Context, a allianceRecord) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.saved[a.ID] = a
	return nil
}

func (k *allianceKeeper) DeleteAlliance(_ context.Context, id int32) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.deleted = append(k.deleted, id)
	return nil
}

func TestAllianceIsKept(t *testing.T) {
	t.Parallel()
	keeper := &allianceKeeper{fakeStore: newFakeStore(), names: map[string]bool{"Taken": true}, saved: map[int32]allianceRecord{}}
	ts := npcServer(t, fixtures, keeper, nil)
	c, _ := ts.enter(t, 20, 200)
	hub := ts.social()
	hub.mu.Lock()
	hub.guilds[9] = &socialGuild{id: 9, name: "Nine", capacity: 10, members: []*guildMember{{id: 200, guildRank: 1}}}
	hub.guildByChar[200] = 9
	hub.mu.Unlock()

	onSession(t, ts, 200, func(s *session) bool {
		n := s.npcTalk()
		if n.CanBeUsedAllianceName("Taken") || !n.CanBeUsedAllianceName("Free") {
			t.Error("wrong about the names")
		}
		a := s.srv.createAlliance("Free", 9)
		if a == nil || a.id != 31 || a.capacity != 1 {
			t.Fatalf("alliance %+v", a)
		}
		n.UpgradeAlliance()
		return true
	})
	c.receiveAll(quietPeriod)
	keeper.mu.Lock()
	got := keeper.saved[31]
	keeper.mu.Unlock()
	if got.Capacity != 2 || !slices.Equal(got.Guilds, []int32{9}) {
		t.Errorf("saved %+v", got)
	}
	onSession(t, ts, 200, func(s *session) bool { s.npcTalk().DisbandAlliance(31); return true })
	keeper.mu.Lock()
	defer keeper.mu.Unlock()
	if !slices.Equal(keeper.deleted, []int32{31}) {
		t.Errorf("deleted %v", keeper.deleted)
	}
}

func TestGuardianStatesWithoutEvents(t *testing.T) {
	root, err := data.Parse([]byte(`{"0": {}, "1": {"event": {"0": {"type": 0, "state": 2}}}, "2": {}}`), "9980000.img")
	if err != nil {
		t.Fatal(err)
	}
	info := parseReactor(root, false)
	addBareStates(info, root)
	if info.kind(0) != reactorNoEvent || info.next(0, 0) != 1 || info.kind(1) != 0 ||
		info.kind(2) != reactorNoEvent || info.next(2, 0) != -1 {
		t.Errorf("states %+v", info.states)
	}
}

// TestAllianceInDatabase runs the statements of alliances, and deletes what they make.
func TestAllianceInDatabase(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	const name, guild = "zzalliance", 2000000001
	id, err := db.CreateAlliance(ctx, name, []int32{guild})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.DeleteAlliance(context.Background(), id); err != nil {
			t.Error(err)
		}
	})
	record := allianceRecord{ID: id, Capacity: 3, Notice: "hi", RankTitles: defaultAllianceRanks, Guilds: []int32{guild}}
	if err := db.SaveAlliance(ctx, record); err != nil {
		t.Fatal(err)
	}
	if taken, err := db.AllianceNameTaken(ctx, name); err != nil || !taken {
		t.Errorf("taken %v, %v", taken, err)
	}
	var capacity, guilds int
	err = db.sql.QueryRowContext(ctx, `SELECT capacity, (SELECT COUNT(*) FROM allianceguilds WHERE allianceid = alliance.id)
		FROM alliance WHERE id = ?`, id).Scan(&capacity, &guilds)
	if err != nil || capacity != 3 || guilds != 1 {
		t.Errorf("capacity %d with %d guilds, %v", capacity, guilds, err)
	}
}

// The tests below run the Java server's own scripts on its maps, and are skipped without
// them.

// realTalk puts Evan, changed, on a map and returns how to click an NPC there.
func realTalk(t *testing.T, mapID int32, change func(*Player)) (*testServer, *testClient, func(npc int32) string) {
	t.Helper()
	ts, logs := realEvents(t, storeOn(mapID, change))
	ts.started(t)
	c, packets := ts.enter(t, 20, 200)
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(logs.String())
		}
	})
	return ts, c, func(npc int32) string {
		t.Helper()
		for _, p := range packets {
			if opcodeOf(p) == opcodes.Send_SPAWN_NPC && int32(binary.LittleEndian.Uint32(p[6:])) == npc {
				return say(c, click(int32(binary.LittleEndian.Uint32(p[2:]))))
			}
		}
		t.Fatalf("NPC %d is not on map %d", npc, mapID)
		return ""
	}
}

func TestRealTaxi(t *testing.T) {
	ts, c, talk := realTalk(t, 104000000, nil)
	meso := seedEvan().Char.Meso
	talk(phil)
	say(c, answerNPC(0, 1))
	say(c, chooseNPC(4, 1, 1))
	say(c, chooseNPC(4, 1, 2))
	say(c, answerNPC(1, 1))
	ts.change(t, 200, func(p *Player) {
		if p.Map.ID() != 101000000 || p.Char.Meso != meso-800 {
			t.Errorf("%d mesos on map %d", p.Char.Meso, p.Map.ID())
		}
	})
}

func TestRealShopExchange(t *testing.T) {
	const arwen, moonRock = 1032100, 4011007
	ts, c, talk := realTalk(t, 101000000, func(p *Player) {
		for id := int32(4011000); id < moonRock; id++ {
			p.Char.Inventory(character.InventoryEtc).AddItem(character.NewItem(id, 0, 1))
		}
	})
	meso := seedEvan().Char.Meso
	talk(arwen)
	say(c, answerNPC(0, 1))
	say(c, chooseNPC(4, 1, 0))
	say(c, answerNPC(1, 1))
	ts.change(t, 200, func(p *Player) {
		etc := p.Char.Inventory(character.InventoryEtc)
		if etc.CountByID(moonRock) != 1 || etc.CountByID(4011000) != 0 || p.Char.Meso != meso-10000 {
			t.Errorf("%d moon rocks, %d plates, %d mesos", etc.CountByID(moonRock), etc.CountByID(4011000), p.Char.Meso)
		}
	})
}

func TestRealFirstJob(t *testing.T) {
	const balrog, sword = 1022000, 1302077
	// The script also offers player NPCs, and can't change anyone until those are ported.
	if _, ok := any((*npcTalk)(nil)).(script.PlayerNPCSpawner); !ok {
		t.Skip("player NPCs are not ported")
	}
	ts, c, talk := realTalk(t, 102000003, func(p *Player) {
		p.Char.Job, p.Char.Level, p.Char.Str = 0, 10, 35
	})
	talk(balrog)
	for range 3 {
		say(c, answerNPC(0, 1))
	}
	ts.change(t, 200, func(p *Player) {
		if p.Char.Job != 100 || p.Char.Inventory(character.InventoryEquip).FindByID(sword) == nil {
			t.Errorf("job %d", p.Char.Job)
		}
	})
}

func TestRealDojoEntrance(t *testing.T) {
	const soGong = 2091005
	ts, c, talk := realTalk(t, 925020001, nil)
	talk(soGong)
	say(c, chooseNPC(4, 1, 0)) // alone
	say(c, answerNPC(1, 1))    // past the first time's challenge
	ts.change(t, 200, func(p *Player) {
		if id := p.Map.ID(); !isDojo(id) || id == 925020001 {
			t.Errorf("on map %d", id)
		}
	})
}

// Four players in a party get into the party quest of Kerning City.
func TestRealPartyQuestEntrance(t *testing.T) {
	const lakelis, kerning, inside = 9020000, 103000000, 103000800
	store := newFakeStore()
	for i := range int32(4) {
		load := newSocialChar(601+i, 101+i, fmt.Sprintf("Member%d", i), 25, 0, kerning)
		store.players[601+i] = func() *Player {
			p := load()
			p.Char.HP, p.Char.MaxHP = 50, 50
			return p
		}
	}
	ts, logs := realEvents(t, store)
	ts.started(t)
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(logs.String())
		}
	})
	var clients []*testClient
	var oid int32
	for i := range int32(4) {
		c, packets := ts.enter(t, 101+i, 601+i)
		for _, p := range packets {
			if opcodeOf(p) == opcodes.Send_SPAWN_NPC && int32(binary.LittleEndian.Uint32(p[6:])) == lakelis {
				oid = int32(binary.LittleEndian.Uint32(p[2:]))
			}
		}
		clients = append(clients, c)
	}
	leader := clients[0]
	leader.send(partyOperation(1))
	leader.receiveAll(quietPeriod)
	for i := 1; i < 4; i++ {
		invite := partyOperation(4)
		invite.WriteMapleString(fmt.Sprintf("Member%d", i))
		leader.send(invite)
		leader.receiveAll(quietPeriod)
		id := onSession(t, ts, 601, func(s *session) int32 { return s.srv.partyOf(601) })
		join := partyOperation(3)
		join.WriteInt(id)
		clients[i].send(join)
		clients[i].receiveAll(quietPeriod)
	}
	say(leader, click(oid))
	for i := range int32(4) {
		waitFor(t, func() bool {
			return onSession(t, ts, 601+i, func(s *session) int32 { return s.player.Map.ID() }) == inside
		})
	}
}
