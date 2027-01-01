package channel

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// audited is what the fake store is told of skills, pets, marriages and gifts.
type audited struct {
	mu        sync.Mutex
	calls     []string
	gifts     []*character.Item
	marriages map[int32][2]int32 // husband and wife by marriage id
	votes     map[int32]int32    // by account
}

var audits sync.Map // of *fakeStore

func auditOf(s *fakeStore) *audited {
	a, _ := audits.LoadOrStore(s, &audited{})
	return a.(*audited)
}

func (s *fakeStore) note(call ...int32) {
	a := auditOf(s)
	a.mu.Lock()
	defer a.mu.Unlock()
	line := []string{}
	for _, n := range call[1:] {
		line = append(line, le32(n))
	}
	a.calls = append(a.calls, string(rune(call[0]))+strings.Join(line, ""))
}

func (s *fakeStore) called(t *testing.T, kind byte, args ...int32) {
	t.Helper()
	want := string(rune(kind))
	for _, n := range args {
		want += le32(n)
	}
	a := auditOf(s)
	a.mu.Lock()
	defer a.mu.Unlock()
	if !slices.Contains(a.calls, want) {
		t.Errorf("no call %c%v of the store", kind, args)
	}
}

func (s *fakeStore) ForgetSkill(_ context.Context, chr, skill int32) error {
	s.note('s', chr, skill)
	return nil
}

func (s *fakeStore) CreatePet(context.Context, string) (int32, error) { return 77, nil }

func (s *fakeStore) CreateRings(_ context.Context, item, first int32, _ string, second int32, _ string) (int32, int32, error) {
	s.note('c', item, first, second)
	return 40, 41, nil
}

func (s *fakeStore) RemoveRings(_ context.Context, a, b int32) error {
	s.note('r', a, b)
	return nil
}

func (s *fakeStore) EndRelationship(_ context.Context, id int32) error {
	s.note('e', id)
	return nil
}

func (s *fakeStore) PartOffline(_ context.Context, chr int32, engaged bool) error {
	if engaged {
		s.note('g', chr)
	} else {
		s.note('m', chr)
	}
	return nil
}

func (s *fakeStore) CharacterName(context.Context, int32) (string, error) { return "Gone", nil }

func (s *fakeStore) MarriageGifts(context.Context, int32) ([]*character.Item, error) {
	return auditOf(s).gifts, nil
}

// couple is a server on which Evan (200) and Spouse (210) are on the same map.
type couple struct {
	*testServer
	store        *fakeStore
	later        *alarms
	luck         *int32
	evan, spouse *testClient
}

func newCouple(t *testing.T) couple {
	t.Helper()
	c := couple{store: newFakeStore(), later: &alarms{}, luck: new(int32)}
	game := bagGame(t, c.luck)
	equips, err := data.Parse([]byte(`{"1112803": {"info": {"cash": 0}}, "1302001": {"info": {"tuc": 7}}, "5000029": {"info": {"cash": 1}}}`), "equips")
	if err != nil {
		t.Fatal(err)
	}
	items := game.book.item
	game.book.item = func(id int32) *data.Node {
		if n := equips.ChildByPath(strconv.Itoa(int(id))); n != nil {
			return n
		}
		return items(id)
	}
	c.testServer = startServer(t, c.store, testMaps, game, func(srv *Server) { srv.after = c.later.after })
	c.evan, _ = c.enter(t, 20, 200)
	c.spouse, _ = c.enter(t, 21, 210)
	c.evan.receiveAll(quietPeriod)
	c.spouse.receiveAll(quietPeriod)
	return c
}

// act has a script that may change players act for one, on its goroutine.
func (c couple) act(t *testing.T, id int32, do func(*npcTalk)) {
	t.Helper()
	m := c.player(0, id)
	failed, err := ask(t.Context(), m.session, func(*Player) (failed any) {
		defer func() { failed = recover() }()
		nt := m.session.npcTalk()
		defer func(was bool) { nt.reacting = was }(nt.reacting)
		nt.reacting = true
		do(nt)
		return nil
	})
	if err != nil || failed != nil {
		t.Fatal(err, failed)
	}
}

// guildUp puts both into a guild and Evan's party.
func (c couple) guildUp(t *testing.T) {
	t.Helper()
	hub := c.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	hub.guilds[9] = &socialGuild{id: 9, name: "Nine", capacity: 10, gp: 5, members: []*guildMember{
		{id: 200, name: "Evan"}, {id: 210, name: "Spouse"}}}
	hub.guildByChar[200], hub.guildByChar[210] = 9, 9
	hub.parties[3] = &socialParty{id: 3, leaderID: 200, members: []*partyMember{
		{id: 200, name: "Evan", online: true, channel: 1}, {id: 210, name: "Spouse", online: true, channel: 1}}}
	hub.partyByChar[200], hub.partyByChar[210] = 3, 3
}

func has(t *testing.T, what, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s: no %s in%s", what, w, got)
		}
	}
}

func TestLiveChangeJob(t *testing.T) {
	t.Parallel()
	c := newCouple(t)
	c.guildUp(t)
	*c.luck = 1000 // the most that each roll can be
	var before character.Character
	c.act(t, 210, func(nt *npcTalk) {
		before = character.Character{MaxHP: nt.p.Char.MaxHP, MaxMP: nt.p.Char.MaxMP, HP: nt.p.Char.HP,
			RemainingAP: nt.p.Char.RemainingAP, RemainingSP: nt.p.Char.RemainingSP}
		nt.ChangeJob(1110)
		now := nt.p.Char
		if now.MaxHP != before.MaxHP+350 || now.MaxMP != before.MaxMP || now.HP != before.HP {
			t.Errorf("HP %d/%d MP %d, was %d/%d %d", now.HP, now.MaxHP, now.MaxMP, before.HP, before.MaxHP, before.MaxMP)
		}
		book := now.Job.SkillBook()
		if now.RemainingAP != before.RemainingAP+7 || now.RemainingSP[book] != before.RemainingSP[book]+1 {
			t.Errorf("AP %d SP %d", now.RemainingAP, now.RemainingSP[book])
		}
	})
	job := le32(1110)
	spouse := received(c.spouse)
	has(t, "own", spouse, "1e00011c", "1e00041c", // the four tabs grow by four
		"3d003c"[:0]+"4100"+"3c"+le32(9)+le32(210)+le32(30)+job) // guild
	evan := received(c.evan)
	has(t, "others", evan,
		"6b0000"+job+mapleString("> Spouse"), // guild job message
		"4100"+"3c"+le32(9)+le32(210)+le32(30)+job,
		"a100"+le32(210), "a000"+le32(210)) // removed and shown anew
	if strings.Contains(spouse, "6b00") {
		t.Errorf("the job message to the one who changed:%s", spouse)
	}
	if n := c.later.ring(jobChangeShow); n != 1 {
		t.Fatalf("%d effects", n)
	}
	has(t, "effect", received(c.evan), "c600"+le32(210)+"08")

	// A fourth job opens the master levels of its skills, but not of those it has.
	c.act(t, 210, func(nt *npcTalk) {
		nt.p.Char.Skills.Change(1121001, character.Skill{Level: 2, MasterLevel: 20, Expiration: -1})
		nt.ChangeJob(112)
		for id, want := range map[int32]int32{1120004: 10, 1121001: 20, 1121008: 10} {
			if s, _ := nt.p.Char.Skills.Get(id); s.MasterLevel != want {
				t.Errorf("skill %d has master level %d, want %d", id, s.MasterLevel, want)
			}
		}
	})
}

func TestLiveChangeSkill(t *testing.T) {
	t.Parallel()
	c := newCouple(t)
	c.act(t, 200, func(nt *npcTalk) {
		sp := nt.p.Char.RemainingSP
		nt.ChangeSkill(1001, script.Skill{Level: 1, MasterLevel: 1, Expiration: -1})
		if nt.p.Char.RemainingSP != sp {
			t.Errorf("teaching a skill spent SP: %v", nt.p.Char.RemainingSP)
		}
		nt.ChangeSkill(1001, script.Skill{Level: -1, MasterLevel: 1, Expiration: -1})
		if _, known := nt.p.Char.Skills.Get(1001); known {
			t.Error("the skill is not forgotten")
		}
	})
	has(t, "packets", received(c.evan), "2400"+"01"+"0100"+le32(1001)+le32(1), le32(1001)+le32(-1)+le32(1))
	c.store.called(t, 's', 200, 1001)
}

func TestLivePets(t *testing.T) {
	t.Parallel()
	c := newCouple(t)
	c.act(t, 200, func(nt *npcTalk) {
		cash := nt.p.Char.Inventory(character.InventoryCash)
		old := character.NewItem(5000029, 0, 1)
		old.PetID, old.Expiration = 5, nt.s.srv.now().Add(-time.Hour).UnixMilli()
		slot := cash.AddItem(old)
		pet := &Pet{ID: 5, ItemID: 5000029, Name: "Rex", Level: 15, Tameness: 900, Fullness: 80, Summoned: true}
		nt.p.PetData = map[int32]*Pet{5: pet}
		nt.p.Pets = [3]*Pet{pet}

		dried := nt.DriedPets()
		if len(dried) != 1 || dried[0].Position != slot || dried[0].Name != "Rex" {
			t.Fatalf("dried pets %+v", dried)
		}
		walking := nt.Pets()
		if walking[0] == nil || walking[0].Position != slot {
			t.Fatalf("pets %+v", walking[0])
		}
		if !nt.EvolvePet(*walking[0], 5000030, 90*24*time.Hour) {
			t.Fatal("not evolved")
		}
		var new *character.Item
		for _, it := range cash.Items() {
			if it.PetID == 5 {
				t.Error("the old pet is left")
			}
			if it.PetID == 77 {
				new = it
			}
		}
		if new == nil || new.ItemID != 5000030 || new.Expiration <= nt.s.srv.now().UnixMilli() {
			t.Fatalf("new pet item %+v", new)
		}
		if p := nt.p.PetData[77]; p.Level != 15 || p.Tameness != 900 || p.Fullness != 80 || !p.Summoned {
			t.Errorf("new pet %+v", p)
		}
	})
}

func TestLiveMountBuffAndSlots(t *testing.T) {
	t.Parallel()
	c := newCouple(t)
	c.act(t, 200, func(nt *npcTalk) {
		if level, ok := nt.MountLevel(); level != 3 || !ok {
			t.Errorf("mount %d %v", level, ok)
		}
		if got := nt.BuffSource(int64(buffMagicGuard.value)); got != -1 {
			t.Errorf("source %d of no buff", got)
		}
		nt.p.buffs = append(nt.p.buffs, &buff{source: -2022198, stats: []statup{{stat: buffMagicGuard, value: 1}}})
		if got := nt.BuffSource(int64(buffMagicGuard.value)); got != 2022198 {
			t.Errorf("source %d of an item's buff", got)
		}
		nt.p.buffs = nil
		nt.UpdateHP(-5)
		if nt.p.Char.HP != 0 {
			t.Errorf("HP %d", nt.p.Char.HP)
		}
		nt.UpdateHP(50)

		worn := nt.p.Char.Inventory(character.InventoryEquipped)
		nt.GainAndEquip(1302001, -11)
		if it := worn.Item(-11); it == nil || it.ItemID != 1302001 {
			t.Errorf("weapon %+v", it)
		}
		if used, limit := nt.Slots(character.InventoryEquip); used != int32(nt.p.Char.Inventory(character.InventoryEquip).Len()) || limit < 24 {
			t.Errorf("slots %d of %d", used, limit)
		}
		nt.RemoveFromSlot(character.InventoryEquipped, -11, 1, false)
		if worn.Item(-11) != nil {
			t.Error("the weapon is still worn")
		}
	})
}

func TestLiveSocialPackets(t *testing.T) {
	t.Parallel()
	c := newCouple(t)
	c.guildUp(t)
	c.act(t, 200, func(nt *npcTalk) {
		g := nt.Guild()
		g.GainGP(30)
		nt.GuildMessage(6, "Hello")
		nt.SetBuddyCapacity(30)
		if ranks := nt.GuildRanks(); len(ranks) != 1 || ranks[0].GP != 35 {
			t.Errorf("ranks %+v", ranks)
		}
	})
	evan, spouse := received(c.evan), received(c.spouse)
	gp := "4100" + "48" + le32(9) + le32(35)
	gained := "270006" + le32(30)
	notice := "440006" + mapleString("Hello")
	has(t, "Evan", evan, gp, gained, notice, "3f00151e")
	has(t, "Spouse", spouse, gp, gained, notice)
}

// The members of a party that a script has can be acted on. Before, they had no player.
func TestLivePartyScript(t *testing.T) {
	t.Parallel()
	g := newScriptedMaps(t, `{"0": {"event": {"0": {"type": 0, "state": 1}}},
		"1": {"event": {"0": {"type": 0, "state": 1}}}}`, map[string]string{"reactor/7001.js": `
		function hit() {}
		function act() {
			var all = rm.getMap().getCharacters(), party = rm.getParty();
			rm.givePartyExp(10, all);
			rm.givePartyItems(4000000, 2, all);
			rm.removeFromParty(4000000, all);
			var names = [];
			var members = party.getMembers();
			for (var i = 0; i < members.size(); i++) {
				var m = members.get(i);
				names.push(m.getPlayer().getName() + ":" + m.isLeader() + ":" + m.getMapId());
			}
			rm.playerMessage(5, names.join());
			rm.warpParty(2);
		}`})
	couple{testServer: g.testServer}.guildUp(t)
	var oid int32
	g.fieldOf(t, 1, func(f *field) { oid = f.reactors[0].oid })
	g.evan.send(hitRequest(oid, 0, 0))
	got := received(g.evan)
	has(t, "Evan", got, pinkText("Evan:true:1,Spouse:false:1"))
	waitFor(t, func() bool { return g.mapOf(t, 200) == 2 && g.mapOf(t, 210) == 2 })
	// SHOW_ITEM_GAIN_INCHAT for two items, and for losing them
	has(t, "Spouse", received(g.spouse), "ce0003"+"01"+le32(4000000)+le32(2), "ce0003"+"01"+le32(4000000)+le32(-2))
}

// The player of an event answers for the social and character methods too.
func TestEventPlayerForwards(t *testing.T) {
	t.Parallel()
	c := newCouple(t)
	c.guildUp(t)
	m := c.player(0, 200)
	e := m.session.eventClient(m).Player
	if g := e.(script.Guilded).Guild(); g == nil || g.ID != 9 {
		t.Fatalf("guild %+v", g)
	} else {
		g.GainGP(1)
	}
	has(t, "GP", received(c.spouse), "4100"+"48"+le32(9)+le32(6))
	if !e.(script.Relative).Married() || e.(script.Relative).PartnerID() != 210 {
		t.Error("not married")
	}
	if e.(script.Friendly).BuddyCapacity() != 25 {
		t.Error("buddies")
	}
	party := e.(script.PartyHost).Party()
	if party == nil || len(party.Members) != 2 || party.Members[1].Client != c.player(0, 210).session.eventClient(c.player(0, 210)) {
		t.Fatalf("party %+v", party)
	}
	if e.(script.CharacterLookup).GetClientByName("Spouse") != party.Members[1].Client {
		t.Error("lookup")
	}
	if level, ok := e.(script.Rider).MountLevel(); level != 3 || !ok {
		t.Error("mount")
	}
	e.(script.JobChanger).ChangeJob(2212)
	if e.JobID() != 2212 {
		t.Errorf("job %d", e.JobID())
	}
}

func TestLiveMarriage(t *testing.T) {
	t.Parallel()
	c := newCouple(t)
	c.act(t, 210, func(nt *npcTalk) {
		worn, bag := nt.p.Char.Inventory(character.InventoryEquipped), nt.p.Char.Inventory(character.InventoryEquip)
		ring := worn.Item(-12)
		nt.BreakMarriageRing(1112803) // Java only looks for it among what is not worn
		if nt.p.Char.PartnerID != 200 {
			t.Fatal("ended over a ring that is worn")
		}
		worn.RemoveSlot(-12)
		nt.p.wearRing(ring, false)
		bag.AddItem(ring)
		nt.BreakMarriageRing(1112803)
		if nt.p.Char.PartnerID != -1 || nt.p.Char.MarriageItemID != -1 || nt.p.MarriageRing != nil || ring.Equip.RingID != -1 {
			t.Errorf("still married: %d %d %d", nt.p.Char.PartnerID, nt.p.Char.MarriageItemID, ring.Equip.RingID)
		}
	})
	has(t, "Spouse", received(c.spouse), pinkText("You have successfully break the marriage with Evan."))
	has(t, "Evan", received(c.evan), pinkText("Spouse has decided to break up the marriage."))
	c.act(t, 200, func(nt *npcTalk) {
		if nt.p.Char.PartnerID != -1 || nt.p.RelationshipID != -1 {
			t.Errorf("Evan is still married to %d", nt.p.Char.PartnerID)
		}
	})
	c.store.called(t, 'e', 5)
	c.store.called(t, 'r', 11, 10)

	// New rings for both.
	spouse := c.player(0, 210)
	c.act(t, 200, func(nt *npcTalk) {
		nt.GiveMarriageRings(nt.s.clientOf(spouse), 1112803)
		if nt.p.MarriageRing == nil || nt.p.MarriageRing.ID != 40 {
			t.Errorf("ring %+v", nt.p.MarriageRing)
		}
	})
	waitFor(t, func() (got bool) {
		c.act(t, 210, func(nt *npcTalk) {
			got = nt.p.MarriageRing != nil && nt.p.MarriageRing.ID == 41 && nt.p.MarriageRing.PartnerID == 200
		})
		return got
	})
	c.store.called(t, 'c', 1112803, 200, 210)

	// An engagement with someone who is not there.
	c.act(t, 200, func(nt *npcTalk) {
		nt.p.Char.PartnerID, nt.p.Char.MarriageItemID = 999, 4031360
		etc := nt.p.Char.Inventory(character.InventoryEtc)
		etc.AddItem(character.NewItem(4031360, 0, 1))
		nt.BreakMarriageRing(4031360)
		if etc.FindByID(4031360) != nil || nt.p.Char.PartnerID != -1 {
			t.Error("still engaged")
		}
	})
	has(t, "Evan", received(c.evan), pinkText("You have successfully break the engagement with Gone."))
	c.store.called(t, 'g', 999)
}

// A script hands the gifts that wait for the player back to it.
func TestLiveWeddingGifts(t *testing.T) {
	t.Parallel()
	g := newScriptedMaps(t, `{}`, map[string]string{"npc/9000000.js": steps(
		`var gifts = cm.getUnclaimedMarriageGifts(); see(gifts.isEmpty()); see(gifts.get(0).getItemId()); cm.sendMarriageGifts(gifts);`)})
	store := g.testServer.store.(*shopStore).fakeStore
	auditOf(store).gifts = []*character.Item{character.NewItem(4000000, 0, 3)}
	g.evan.send(click(firstObjectID))
	got := received(g.evan)
	// WEDDING_GIFT_RESULT, mode 0xA, long 32, one item, of the etc tab, three of it
	has(t, "gifts", got, "4a00"[:0]+"0a2000000000000000"+"01"+"02"+le32(4000000), sayNext(keeperNPC, "false 4000000"))
}

func TestGameNames(t *testing.T) {
	t.Parallel()
	node := func(src string) *data.Node {
		n, err := data.Parse([]byte(src), "x.img")
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	files := map[string]*data.Node{
		"Consume.img": node(`{"2000000": {"name": "Red Potion"}}`),
		"Etc.img":     node(`{"Etc": {"4000000": {"name": "Shell"}}}`),
		"Pet.img":     node(`{"5000030": {"name": "Dragon"}}`),
		"Npc.img":     node(`{"9000000": {"d0": "Hm."}}`),
	}
	b := &questBook{
		text: func(name string) *data.Node { return files[name] },
		item: func(id int32) *data.Node {
			return map[int32]*data.Node{
				1: node(`{"info": {"uiData": {}, "exp": 5, "grade": 2}}`),
				2: node(`{"info": {"exp": 5}}`),
			}[id]
		},
	}
	for id, want := range map[int32]string{2000000: "Red Potion", 4000000: "Shell", 5000030: "Dragon", 4000001: "", 1302000: ""} {
		if name, ok := b.ItemName(id); name != want || ok != (want != "") {
			t.Errorf("name of %d is %q", id, name)
		}
	}
	if got, other := b.DefaultTalk(9000000), b.DefaultTalk(1); got != "Hm." || other != "(...)" {
		t.Errorf("talk %q %q", got, other)
	}
	if exp, grade, ok := b.QuestConsumable(1); exp != 5 || grade != 2 || !ok {
		t.Errorf("consumable %d %d %v", exp, grade, ok)
	}
	if _, _, ok := b.QuestConsumable(2); ok {
		t.Error("an item without uiData is not a quest consumable")
	}

	// The names that scripts may give are those a new character may have.
	game := bagGame(t, new(int32))
	startServer(t, newFakeStore(), testMaps, game, nil)
	for name, want := range map[string]bool{"Newname1": true, "Evan": false, "ab": false, "admin1": false, "not ok": false} {
		if got := game.book.CanCreateName(name); got != want {
			t.Errorf("CanCreateName(%q) = %v", name, got)
		}
	}
}

// Every method that is forwarded to another session's player answers as that player does.
func TestForwardedMethods(t *testing.T) {
	t.Parallel()
	c := newCouple(t)
	c.guildUp(t)
	c.act(t, 200, func(nt *npcTalk) {
		o := nt.s.clientOf(c.player(0, 210)).Player.(*otherPlayer)
		if o.HP() != 50 || o.Str() != 12 || o.Dex() != 5 || o.Int() != 4 {
			t.Error("stats")
		}
		if o.Hair() != 31000 || o.Face() != 21000 || o.GMLevel() != 0 || o.RemainingSP() != 61 {
			t.Error("looks")
		}
		o.SetHair(31010)
		o.SetFace(21001)
		o.SetSkin(2)
		if o.Hair() != 31010 || o.Face() != 21001 {
			t.Error("new looks")
		}
		o.ChangeSkill(1001, script.Skill{Level: 1, MasterLevel: 1, Expiration: -1})
		if s, ok := o.Skill(1001); !ok || s.Level != 1 {
			t.Error("skill")
		}
		if o.Pets() != [3]*script.Pet{} || len(o.DriedPets()) != 0 || o.BuffSource(int64(buffMagicGuard.value)) != -1 {
			t.Error("pets and buffs")
		}
		if level, ok := o.MountLevel(); !ok || level != 1 {
			t.Error("mount", level)
		}
		o.UpdateHP(20)
		o.GainTameness(1)
		o.ResetStats()
		o.ChangeJob(1110)
		o.GainAndEquip(1302001, -11)
		o.RemoveEquipFromSlot(-11)
		o.RemoveFromSlot(character.InventoryEtc, 1, 1, false)
		if used, limit := o.Slots(character.InventoryEtc); used != 0 || limit != 28 {
			t.Error("slots", used, limit)
		}
		if len(o.AvailableMasteryBooks()) != 0 {
			t.Error("books")
		}
		o.MaxMastery()
		o.UseItem(2000000)
		o.CancelItem(2000000)
		if o.OpenShop(1) || o.HasMerchant() || o.HasMerchantItems() {
			t.Error("shops")
		}
		o.ShowFredrick()
		o.LogLeaf("prize")
		o.GainCash(cashNXCredit, 7)
		if o.Cash(cashNXCredit) != 7 || o.JailTimeLeft() >= 0 || o.NPCCooldown() != 0 {
			t.Error("cash and times")
		}
		if o.GuildRank() != 0 || len(o.GuildRanks()) != 1 || o.Guild().ID != 9 {
			t.Error("guild")
		}
		o.GuildMessage(6, "hi")
		o.SetBuddyCapacity(26)
		o.SetPartySearch(true)
		o.SetLetters("JB")
		if o.BuddyCapacity() != 26 || !o.PartySearch() || o.Letters() != "JB" || !o.Married() || o.PartnerID() != 200 {
			t.Error("social")
		}
		if n, family := o.FamilyJuniors(); n != 0 || family {
			t.Error("family")
		}
		if o.Alliance() != nil || !o.CanBeUsedAllianceName("Union") || o.CreateAlliance("Union") != nil {
			t.Error("alliance")
		}
		o.UpgradeAlliance()
		o.DisbandAlliance(1)
		o.SendMarriageWishlist(true)
		o.SendMarriageGifts(nil)
		if o.CreateMarriageWishlist() || len(o.UnclaimedGifts()) != 0 {
			t.Error("wedding")
		}
		o.BreakMarriageRing(4031000) // it has none
		if o.GetClientByID(200) != nt.client || o.GetClientByName("Spouse") == nil {
			t.Error("lookups")
		}
		if party := o.Party(); party == nil || party.Members[0].Client != nt.client || o.IsPartyLeader() {
			t.Error("party")
		}
	})
}

func (s *fakeStore) CreateRelationship(_ context.Context, _, _ int32) (int32, error) { return 77, nil }
