package script

import (
	"encoding/hex"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// rich is a player who has everything, unlike game.
type rich struct {
	*game
	hair, dex, gm   int32
	letters         string
	skills          map[int32]Skill
	pets            [3]*Pet
	guild           *Guild
	rank            int32
	juniors         int32
	mount, coliseum bool
	npc             *PlayerNPC
	gmEvent         *fakeGMEvent
	shops           []int32
	cooldown        int64
	search          bool
	dojo            int32
}

type fakeGMEvent struct{ limit int32 }

func (*fakeGMEvent) MapID() int32        { return 109080000 }
func (e *fakeGMEvent) Limit() int32      { return e.limit }
func (e *fakeGMEvent) AddLimit(by int32) { e.limit += by }

func (r *rich) HP() int32                    { return 50 }
func (r *rich) Str() int32                   { return 4 }
func (r *rich) Dex() int32                   { return r.dex }
func (r *rich) Int() int32                   { return 4 }
func (r *rich) Hair() int32                  { return r.hair }
func (r *rich) Face() int32                  { return 20000 }
func (r *rich) RemainingSP() int32           { return 3 }
func (r *rich) GMLevel() int32               { return r.gm }
func (r *rich) SetHair(id int32)             { r.note("hair %d", id) }
func (r *rich) SetFace(id int32)             { r.note("face %d", id) }
func (r *rich) SetSkin(id int32)             { r.note("skin %d", id) }
func (r *rich) ChangeJob(id int32)           { r.note("job %d", id) }
func (r *rich) GainTameness(n int32)         { r.note("tameness %d", n) }
func (r *rich) ResetStats()                  { r.note("reset stats") }
func (r *rich) Skill(id int32) (Skill, bool) { s, ok := r.skills[id]; return s, ok }
func (r *rich) ChangeSkill(id int32, s Skill) {
	r.note("skill %d %d/%d until %d", id, s.Level, s.MasterLevel, s.Expiration)
}
func (r *rich) UseItem(id int32)               { r.note("use %d", id) }
func (r *rich) CancelItem(id int32)            { r.note("cancel %d", id) }
func (r *rich) OpenShop(id int32) bool         { r.note("shop %d", id); return slices.Contains(r.shops, id) }
func (r *rich) Letters() string                { return r.letters }
func (r *rich) SetLetters(s string)            { r.letters = s }
func (r *rich) Pets() [3]*Pet                  { return r.pets }
func (r *rich) DriedPets() []Pet               { return []Pet{{ItemID: 5000001, Position: 4, Name: "Dry"}} }
func (r *rich) Guild() *Guild                  { return r.guild }
func (r *rich) GuildRank() int32               { return r.rank }
func (r *rich) GuildRanks() []GuildRanking     { return []GuildRanking{{"Best", 1, 2, 3, 4, 5}} }
func (r *rich) BuddyCapacity() int32           { return 20 }
func (r *rich) SetBuddyCapacity(n int32)       { r.note("buddies %d", n) }
func (r *rich) Married() bool                  { return true }
func (r *rich) PartnerID() int32               { return 8 }
func (r *rich) FamilyJuniors() (int32, bool)   { return r.juniors, r.juniors >= 0 }
func (r *rich) MountLevel() (int32, bool)      { return 6, r.mount }
func (r *rich) HasMerchant() bool              { return false }
func (r *rich) HasMerchantItems() bool         { return true }
func (r *rich) ShowFredrick()                  { r.note("fredrick") }
func (r *rich) Cash(kind int32) int32          { return kind * 100 }
func (r *rich) GainCash(kind, n int32)         { r.note("cash %d %d", kind, n) }
func (r *rich) PeekSavedLocation(string) int32 { return -1 }
func (r *rich) JailTimeLeft() int64            { return -5 }
func (r *rich) NPCCooldown() int64             { return r.cooldown }
func (r *rich) Team() int8                     { return -1 }
func (r *rich) LeaveLobby()                    { r.note("leave lobby") }
func (r *rich) InColiseum() bool               { return r.coliseum }
func (r *rich) PlayerNPC(int32) *PlayerNPC     { return r.npc }
func (r *rich) HasLevel30Character() bool      { return true }
func (r *rich) RunMapScript(path string)       { r.note("run %s", path) }
func (r *rich) GMEvent() GMEvent {
	if r.gmEvent == nil {
		return nil
	}
	return r.gmEvent
}

func (r *rich) EvolvePet(old Pet, id int32, life time.Duration) bool {
	r.note("evolve %s to %d for %v", old.Name, id, life)
	return !r.full
}
func (r *rich) EvolvingPet(quest int32) int32  { return quest - 4650 }
func (r *rich) LevelToEvolve(slot int32) int32 { return 15 + slot }
func (r *rich) EvolutionOf(slot int32) int32   { return 5000030 + slot }
func (r *rich) UnclaimedGifts() []*character.Item {
	return []*character.Item{character.NewItem(2000000, 0, 3)}
}
func (r *rich) AnswerChallenge(yes bool)   { r.note("answer %v", yes) }
func (r *rich) SetChallenged(on bool)      { r.note("challenged %v", on) }
func (r *rich) HasPlayerNPC(id int32) bool { return id == 5 }
func (r *rich) UpdateHP(hp int32)          { r.note("hp %d", hp) }
func (r *rich) PartySearch() bool          { return r.search }
func (r *rich) SetPartySearch(on bool)     { r.search = on }
func (r *rich) DojoPoints() int32          { return r.dojo }
func (r *rich) SetDojoPoints(n int32)      { r.dojo = n }
func (r *rich) DojoEnergy() int32          { return 0 }
func (r *rich) SetDojoEnergy(n int32)      { r.note("dojoEnergy %d", n) }
func (r *rich) SetTeam(n int8)             { r.note("team %d", n) }

// ItemName knows three looks and a medal.
func (r *rich) ItemName(id int32) (string, bool) {
	return "Thing", slices.Contains([]int32{30000, 30023, 20001, 1142000}, id)
}
func (r *rich) DefaultTalk(int32) string { return "(...)" }
func (r *rich) MedalItem(quest int16) int32 {
	if quest == 29900 {
		return 1142000
	}
	return -1
}

func (f *fakeMap) ApplyMobSkill(oid, skill, level int32) {
	f.g.note("mob %d gets %d of level %d", oid, skill, level)
}

func richGame(t *testing.T) *rich {
	r := &rich{game: newGame(t, Loader{}), hair: 30000, dex: 25, juniors: -1, skills: map[int32]Skill{}}
	r.c.Player = r
	r.m.quests = r
	return r
}

func TestExtraQueries(t *testing.T) {
	r := richGame(t)
	r.items[4000000], r.equipped[1000000] = 2, 1
	r.pets[1] = &Pet{ItemID: 5000029, Tameness: 7, Fullness: 9, Level: 15, Position: 3, Name: "Rex"}
	const p = `cm.getPlayer()`
	r.checks(
		p+`.getHp() === 50 && `+p+`.isAlive() && `+p+`.getHair() === 30000 && `+p+`.getRemainingSp() === 3`,
		`!`+p+`.isGM() && `+p+`.gmLevel() === 0 && `+p+`.isMale() === false && !`+p+`.isCygnus()`,
		p+`.countItem(4000000) === 2 && `+p+`.haveItem(4000000) && !`+p+`.haveItem(4000001)`,
		p+`.haveItem(1000000) && `+p+`.haveItemEquipped(1000000) && !`+p+`.haveItemEquipped(4000000)`,
		p+`.canHold(4000000) && `+p+`.canHold(4000000, 3) && `+p+`.getQuestStatus(1) === 0`,
		p+`.getPet(0) === null && `+p+`.getPet(1).getLevel() === 15 && `+p+`.getNoPets() === 1`,
		`cm.evolvingPet(4659) === 9 && cm.levelToEvolve(1) === 16 && cm.evolutionOf(1) === 5000031`,
		`cm.getDriedPets().get(0).getPosition() === 4`,
		p+`.getGuild() === null && cm.getGuild() === null && `+p+`.getGuildId() === 0 && !cm.isGuildLeader()`,
		p+`.getBuddylist().getCapacity() === 20 && `+p+`.getPartnerId() === 8 && `+p+`.isMarried()`,
		p+`.getFamilyEntry() === null && `+p+`.getMount() === null && `+p+`.getAriantColiseum() === null`,
		p+`.getCashShop().getCash(4) === 400 && `+p+`.peekSavedLocation("X") === -1 && `+p+`.getTeam() === -1`,
		`cm.getJailTimeLeft() < 0 && !cm.hasMerchant() && cm.hasMerchantItems()`,
		`cm.getEvent() === null && cm.getPlayerNPCByScriptid(1) === null`,
		`!cm.isUsingOldPqNpcStyle() && cm.partyMembersInMap() === 0`,
		`cm.isCosmeticEquipped(30000) && cm.isCosmeticEquipped(20000) && !cm.isCosmeticEquipped(30001)`,
		`cm.itemExists(30000) && !cm.itemExists(30001)`,
		`cm.getCosmeticItem(30023) === 30023 && cm.getCosmeticItem(30007) === 30000`,
		`cm.getCosmeticItem(20301) === 20001 && cm.getCosmeticItem(31000) === -1`,
		`cm.canGetFirstJob(3) && !cm.canGetFirstJob(1) && !cm.canGetFirstJob(2) && cm.canGetFirstJob(5)`,
		p+`.gotPartyQuestItem("") && !`+p+`.gotPartyQuestItem("JB3")`,
		`(function (p) { p.setPartyQuestItemObtained("AB"); p.setPartyQuestItemObtained("AB"); p.setPartyQuestItemObtained("C");
			p.removePartyQuestItem("B"); return p.gotPartyQuestItem("AC") && !p.gotPartyQuestItem("B"); })(`+p+`)`,
		`cm.getJobName(210) === "Fp_wizard"`,
	)
	if r.letters != "AC" {
		t.Errorf("letters %q", r.letters)
	}

	r.gm, r.rank, r.juniors, r.mount, r.coliseum, r.full = 2, 2, 0, true, true, true
	r.guild = &Guild{ID: 5, Capacity: 10, AllianceID: 3, GainGP: func(n int32) { r.note("gp %d", n) }}
	r.gmEvent = &fakeGMEvent{4}
	r.npc = &PlayerNPC{"Star", 112, 1, 2, 3, 4}
	r.party = &Party{ID: 1}
	r.m.Settings = Settings{AutoAssignStartersAP: true, OldPartyQuestNPCs: true}
	r.where(r.mapID).players = []*Client{r.c, r.c}
	r.checks(
		p+`.isGM() && cm.isGuildLeader() && cm.getGuild().getCapacity() === 10 && `+p+`.getGuildId() === 5`,
		p+`.getFamilyEntry().getJuniorCount() === 0 && `+p+`.getMount().getLevel() === 6 && `+p+`.getAriantColiseum() !== null`,
		`cm.isUsingOldPqNpcStyle() && cm.partyMembersInMap() === 2 && cm.canGetFirstJob(1)`,
		`(function (e) { e.minusLimit(); e.minusLimit(); e.addLimit(); return e.getLimit(); })(cm.getEvent()) === 3`,
		`(function (n) { return n.getName() + n.getJob() + n.getWorldRank() + n.getWorldJobRank() + n.getOverallRank() + n.getOverallJobRank(); })(cm.getPlayerNPCByScriptid(1)) === "Star1121234"`,
	)
	r.rank = 3
	r.checks(`!cm.isGuildLeader()`)
}

func TestJobStyle(t *testing.T) {
	for job, want := range map[int32]int32{0: 0, 112: 100, 1100: 100, 2100: 100, 230: 200, 2210: 200, 310: 300, 321: 320, 1300: 300, 1410: 400, 900: 0} {
		if got := jobStyle(job, false); got != want {
			t.Errorf("%d: %d, want %d", job, got, want)
		}
	}
	if jobStyle(1500, true) != 510 || jobStyle(500, false) != 520 {
		t.Error("pirates")
	}
}

func TestExtraChanges(t *testing.T) {
	useItem := "270007" + le32(2022458)
	for src, want := range map[string][]string{
		`cm.setHair(1); cm.setFace(2); cm.setSkin(3)`: {"hair 1", "face 2", "skin 3"},
		`cm.changeJobById(110); cm.resetStats()`:      {"job 110", "reset stats"},
		`cm.useItem(2022458); cm.cancelItem(2022458)`: {"use 2022458", useItem, "cancel 2022458"},
		`cm.openShopNPC(5)`:                           {"shop 5"},
		`cm.openShopNPC(6)`:                           {"shop 6", "shop 11000"},
		`cm.showFredrick()`:                           {"fredrick"},
		`cm.sendDefault()`:                            {say(1, "(...)")},
		`cm.displayGuildRanks()`: {"410049" + le32(1) + le32(1) + str("Best") +
			le32(1) + le32(2) + le32(3) + le32(4) + le32(5)},
		`cm.getGuild().gainGP(15)`:                     {"gp 15"},
		`cm.getPlayer().setBuddyCapacity(25)`:          {"buddies 25"},
		`cm.getPlayer().getCashShop().gainCash(1, 50)`: {"cash 1 50"},
		`cm.getPlayer().genericGuildMessage(17)`:       {"410011"},
		`cm.getPlayer().updateHp(25)`:                  {"hp 25"},
		`cm.getPlayer().setChallenged(true)`:           {"challenged true"},
		`cm.answerCPQChallenge(true)`:                  {"answer true"},
		`cm.cancelCPQLobby()`:                          {"leave lobby"},
		`cm.getPlayer().changeMap(cm.getMap(5))`:       {"warp 5 0"},

		// Of 5/10 until 100: levels are not taken away, unless forced.
		`cm.teachSkill(1, 3, 20, 50)`:        {"skill 1 5/20 until 100"},
		`cm.teachSkill(1, 6, 0, -1)`:         {"skill 1 6/10 until -1"},
		`cm.teachSkill(1, 3, 0, 50, true)`:   {"skill 1 3/0 until 50"},
		`cm.teachSkill(1, -1, 0, -1)`:        {"skill 1 -1/0 until -1"},
		`cm.teachSkill(2, 1, 1, -1)`:         {"skill 2 1/1 until -1"},
		`cm.teachSkill(21000002, 0, 20, -1)`: nil, // set below

		`cm.weakenAreaBoss(100, "weak")`: {"mob 4 gets 157 of level 1", "mob 4 gets 155 of level 2", "map 104000000 " + notice("06", "weak") + le32(0)},
		`cm.weakenAreaBoss(101, "weak")`: {},
	} {
		t.Run(src, func(t *testing.T) {
			r := richGame(t)
			if want == nil {
				w := showInfo("Effect/BasicEff.img/AranGetSkill")
				want = []string{hex.EncodeToString(w.Bytes()), "skill 21000002 0/20 until -1"}
			}
			r.shops = []int32{5, 11000}
			r.guild = &Guild{GainGP: func(n int32) { r.note("gp %d", n) }}
			r.party = &Party{ID: 1, Members: []PartyMember{{ID: 7, Client: r.c}, {ID: 9}}}
			r.skills[1] = Skill{5, 10, 100}
			r.where(r.mapID).objects[Monsters] = []MapObject{{OID: 3, ID: 99}, {OID: 4, ID: 100}, {OID: 5, ID: 100}}
			r.m.loader = inline(t, map[string]string{"npc/1.js": "function start() { " + src + "; }"})
			if !r.m.StartNPC(r.c, 1, -1, "") {
				t.Fatal(r.log.String())
			}
			r.expect(want...)
		})
	}
}

func TestDojoPoints(t *testing.T) {
	r := richGame(t)
	r.checks(`cm.getPlayer().addDojoPointsByMap(925020700) === 3 && cm.getPlayer().getDojoPoints() === 3`)
	r.mapID = 925030700
	r.checks(`cm.getPlayer().addDojoPointsByMap(925030700) === 2 && cm.getPlayer().getDojoPoints() === 5`)
	r.dojo = 17000
	r.checks(`cm.getPlayer().addDojoPointsByMap(925030700) === 0 && cm.getPlayer().getDojoPoints() === 17000`)
}

func TestMorePlayerState(t *testing.T) {
	r := richGame(t)
	r.checks(
		`cm.getPlayer().toggleRecvPartySearchInvite() && cm.getPlayer().isRecvPartySearchInviteEnabled()`,
		`!cm.getPlayer().toggleRecvPartySearchInvite()`,
		`cm.getPlayer().getMarriageInstance() === null && cm.getUnclaimedMarriageGifts().get(0).getQuantity() === 3`,
		`!cm.canSpawnPlayerNpc(4)`, // level 30
	)
	r.level = 200
	r.checks(`!cm.canSpawnPlayerNpc(4)`) // they stand by themselves
	r.m.Settings.PlayerNPCAutoDeploy = false
	r.checks(`cm.canSpawnPlayerNpc(4) && !cm.canSpawnPlayerNpc(5)`)
	r.m.Settings.PlayerNPCAutoDeploy = true
	r.checks(`!cm.canSpawnPlayerNpc(4)`)
}

func TestEvolvePet(t *testing.T) {
	const src = `function start() { cm.evolvePet(0, 5000030); }`
	full := notice("01", "Your inventory is full. Please remove an item from your CASH inventory.")
	for _, tt := range []struct {
		pet  *Pet
		full bool
		want []string
	}{
		{nil, false, []string{notice("05", "Pet could not be evolved...")}},
		{&Pet{Name: "Rex"}, false, []string{"evolve Rex to 5000030 for 2160h0m0s", itemGain(5000030, 1)}},
		{&Pet{Name: "Rex"}, true, []string{"evolve Rex to 5000030 for 2160h0m0s", full}},
	} {
		r := richGame(t)
		r.pets[0], r.full = tt.pet, tt.full
		r.m.loader = inline(t, map[string]string{"npc/1.js": src})
		r.m.StartNPC(r.c, 1, -1, "")
		r.expect(tt.want...)
	}
}

func TestPortalExtras(t *testing.T) {
	r := richGame(t)
	r.m.loader = inline(t, map[string]string{"portal/p.js": `function enter(pi) { pi.runMapScript(); return pi.hasLevel30Character(); }`})
	if !r.m.EnterPortal(r.c, Portal{ScriptName: "p"}) {
		t.Error(r.log.String())
	}
	r.expect("run onUserEnter/p")
}

func TestMedalName(t *testing.T) {
	r := richGame(t)
	for quest, want := range map[int16]any{29900: "Thing", 29901: nil} {
		over := newQuestConversation(r.m, r.c, quest, 1, true).methods()["getMedalName"][0].(func() *string)()
		if (over == nil) != (want == nil) || over != nil && *over != want {
			t.Errorf("%d: %v", quest, over)
		}
	}
}

// dressed is a rich player who can also be dressed and taught.
type dressed struct {
	*rich
	done []string
}

func (d *dressed) GainAndEquip(id int32, slot int16) {
	d.done = append(d.done, fmt.Sprintf("gainAndEquip %d %d", id, slot))
}
func (d *dressed) AvailableMasteryBooks() []int32 { return []int32{2290000} }
func (d *dressed) MaxMastery()                    { d.done = append(d.done, "maxMastery") }

// The mastery methods and gainAndEquip reach the player, and removeHPQItems takes the
// seeds and rice cakes.
func TestMasteryAndEquipMethods(t *testing.T) {
	r := &dressed{rich: richGame(t)}
	r.c.Player = r
	r.items[4001095], r.items[4001101] = 1, 1
	r.checks(
		`cm.getAvailableMasteryBooks().length === 1 && cm.getAvailableMasteryBooks()[0] === 2290000`,
		`(function () { cm.maxMastery(); cm.gainAndEquip(1302000, -11); cm.removeHPQItems(); return true; })()`,
		`!cm.haveItem(4001095) && !cm.haveItem(4001101)`)
	for _, want := range []string{"maxMastery", "gainAndEquip 1302000 -11"} {
		if !slices.Contains(r.done, want) {
			t.Errorf("no %q in %q", want, r.done)
		}
	}
}
