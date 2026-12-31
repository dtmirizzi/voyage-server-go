package parity

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The optional interfaces of script/, on the corpus player: enough of a world for a script
// to go on, with the player alone on every map.

func (p *corpusPlayer) GetAreaInfo(int16) string { return "" }

func (p *corpusPlayer) Map() script.Map             { return corpusMap{p, p.mapID} }
func (p *corpusPlayer) MarketPortalID(int32) int32  { return 0 }
func (p *corpusPlayer) WarpMap(id int32) script.Map { return corpusMap{p, id} }
func (*corpusPlayer) Position() script.Point        { return script.Point{} }
func (p *corpusPlayer) client() *script.Client      { return &script.Client{Player: p, Sink: p} }

var (
	reReactorName = regexp.MustCompile(`getReactorByName\("(\w+)"\)`)
	reIntProperty = regexp.MustCompile(`getIntProperty\("(\w+)"( \+)?`)
	reFirstMap    = regexp.MustCompile(` - (\d{9})\) / `)
	reReactorID   = regexp.MustCompile(`getReactorById\((\d+)\)`)
	// reactors whose names end in a number that the script adds, as sMob1 to sMob4
	reReactorSeries = regexp.MustCompile(`getReactorByName\("(\w+)" \+`)
	// the maps that a script's NPC or portal is on, when it looks itself up by its map:
	// a taxi's list of where it is, and the rooms of a portal
	reOwnMaps = regexp.MustCompile(`var inMap = \[(\d{9})|const (?:rooms|purified) = \{\s*(\d{9}):`)
)

// setUp gives the world what the script of that source expects there: the reactors that it
// looks for by name or id, and some more.
func (p *corpusPlayer) setUp(src string) {
	// The player leads an event whose script has set up the numbers that this one reads.
	event := p.EventManager("Corpus").NewInstance("Corpus1", script.EventHooks{
		Map:    p.WarpMap,
		Invoke: func(string, *script.EventInstance, *script.Client, ...any) {},
	})
	for _, m := range reIntProperty.FindAllStringSubmatch(src, -1) {
		if m[2] == "" {
			event.SetProperty(m[1], "0")
			continue
		}
		for n := -1; n < 10; n++ { // the number of a stage or player
			event.SetProperty(m[1]+strconv.Itoa(n), "0")
		}
	}
	event.SetStageRewards([]int32{100}, []int32{100})
	if !strings.Contains(src, "getMarriageInstance()") { // which is null, or a wedding
		event.Register(p.client())
	}
	event.SetLeader(p.ID())
	event.SetGrid(p.ID(), 0)
	event.SetProperty("stg1_b1", "0") // of a book, by its object id
	for n := range 10 {
		event.SetProperty("stage6_comb"+strconv.Itoa(n), "0123012301")
	}
	// Some stages count from the map of the first one.
	if m := reFirstMap.FindStringSubmatch(src); m != nil {
		if id, err := strconv.Atoi(m[1]); err == nil {
			p.mapID = int32(id)
		}
	}
	add := func(id int, name string) {
		p.reactors = append(p.reactors, script.MapObject{OID: int32(1000 + len(p.reactors)), ID: int32(id), Name: name})
	}
	for range 25 { // puzzles pick some at random, and would look forever in an empty room
		add(9000, "statue")
	}
	for n := range 9 {
		add(9001, "lever"+strconv.Itoa(n+1))
	}
	for _, m := range reReactorName.FindAllStringSubmatch(src, -1) {
		add(0, m[1])
	}
	for _, m := range reReactorSeries.FindAllStringSubmatch(src, -1) {
		for n := range 4 {
			add(0, m[1]+strconv.Itoa(n+1))
		}
	}
	// A script that only a few maps have is run on one of them.
	if m := reOwnMaps.FindStringSubmatch(src); m != nil {
		if id, err := strconv.Atoi(m[1] + m[2]); err == nil {
			p.mapID = int32(id)
		}
	}
	for _, m := range reReactorID.FindAllStringSubmatch(src, -1) {
		if id, err := strconv.Atoi(m[1]); err == nil {
			add(id, "")
		}
	}
}

// A party quest's records have one rank that asks for nothing, and an NPC that starts it.
func (*corpusPlayer) PartyQuestRanks(int32) []script.PartyQuestRank {
	return []script.PartyQuestRank{{Name: "F"}}
}
func (*corpusPlayer) StartNPC(int32) int32 { return 9010000 }

func (*corpusPlayer) World() int32              { return 0 }
func (*corpusPlayer) Channel() int32            { return 1 }
func (*corpusPlayer) Disconnect()               {}
func (*corpusPlayer) StoredVar(int32) int32     { return 0 }
func (*corpusPlayer) SetStoredVar(int32, int32) {}

func (*corpusPlayer) ExpRate() int32                              { return 1 }
func (*corpusPlayer) MesoRate() int32                             { return 1 }
func (*corpusPlayer) HasEmptySlot(character.InventoryType) bool   { return true }
func (p *corpusPlayer) EventInstance() *script.EventInstance      { return p.event }
func (p *corpusPlayer) SetEventInstance(in *script.EventInstance) { p.event = in }

// Every event exists, has room for the player's party, and starts.
func (*corpusPlayer) EventManager(name string) *script.EventManager {
	return &script.EventManager{
		Name:     name,
		Start:    func(script.EventStart) bool { return true },
		Eligible: func(online []script.PartyMember) []script.PartyMember { return online },
		// nobody's guild has its turn
		GuildTurn: func(*script.Client) int32 { return 0 },
	}
}

// The player leads a party that has nobody else.
func (p *corpusPlayer) Party() *script.Party {
	return &script.Party{ID: 1, LeaderID: 1, Members: []script.PartyMember{{
		ID: 1, Level: 50, JobID: 100, MapID: p.mapID, Channel: 1, Name: p.Name(), Online: true, Client: p.client(),
	}}}
}

func (*corpusPlayer) Storage() *script.Storage {
	return script.NewStorage(1, 4, 0, nil, script.StorageData{})
}

type corpusMap struct {
	p  *corpusPlayer
	id int32
}

func (m corpusMap) ID() int32 { return m.id }

func (m corpusMap) Docked() bool     { return false }
func (corpusMap) Name() string       { return "Map" }
func (corpusMap) ReturnMapID() int32 { return 100000000 }
func (m corpusMap) ReturnMap() script.Map {
	return corpusMap{m.p, 100000000}
}

func (m corpusMap) Players() []*script.Client {
	if m.id != m.p.mapID {
		return nil
	}
	return []*script.Client{m.p.client()}
}

func (corpusMap) Broadcast([]byte)   {}
func (corpusMap) WarpEveryone(int32) {}
func (corpusMap) Portal(name string) *script.MapPortal {
	return &script.MapPortal{Name: name, SetState: func(bool) {}, SetScript: func(string) {}}
}

// Objects has the NPC of the conversation, and the reactors of setUp.
func (m corpusMap) Objects(kind script.ObjectKind) []script.MapObject {
	switch kind {
	case script.NPCs:
		return []script.MapObject{{OID: script.CorpusNPCOID, ID: 9010000}}
	case script.Reactors:
		return m.p.reactors
	}
	return nil
}

func (corpusMap) Areas() []script.Rect                            { return make([]script.Rect, 9) }
func (corpusMap) KillAllMonsters()                                {}
func (corpusMap) Reset(int32, bool)                               {}
func (corpusMap) SpawnAll(int32, bool)                            {}
func (corpusMap) DestroyNPC(int32)                                {}
func (corpusMap) SpawnMonster(int32, script.Point)                {}
func (corpusMap) ToggleDrops()                                    {}
func (corpusMap) ForceReactor(int32, int8)                        {}
func (corpusMap) HitReactor(int32, *script.Client, time.Duration) {}
func (corpusMap) ShuffleReactors()                                {}
func (corpusMap) TakeItem(int32)                                  {}
func (corpusMap) AllowSummonState(bool)                           {}
func (corpusMap) KillAllMonstersNotFriendly()                     {}
func (corpusMap) ClearDrops()                                     {}
func (corpusMap) ResetReactors()                                  {}
func (corpusMap) InstanceMapRespawn()                             {}
func (corpusMap) InstanceMapForceRespawn()                        {}
func (corpusMap) KillMonsters(int32, bool)                        {}
func (corpusMap) BroadcastShip(bool)                              {}
func (corpusMap) BroadcastEnemyShip(bool)                         {}

func (corpusMap) GetReactorsByIDRange(int32, int32) []script.MapObject { return nil }

func (corpusMap) ApplyMobSkill(int32, int32, int32) {}

// The interfaces of script/extras.go: a warrior of no renown, who has one pet.

func (*corpusPlayer) HP() int32                        { return 50 }
func (*corpusPlayer) Str() int32                       { return 35 }
func (*corpusPlayer) Dex() int32                       { return 25 }
func (*corpusPlayer) Int() int32                       { return 20 }
func (*corpusPlayer) Hair() int32                      { return 30000 }
func (*corpusPlayer) Face() int32                      { return 20000 }
func (*corpusPlayer) RemainingSP() int32               { return 0 }
func (*corpusPlayer) GMLevel() int32                   { return 0 }
func (*corpusPlayer) SetHair(int32)                    {}
func (*corpusPlayer) SetFace(int32)                    {}
func (*corpusPlayer) SetSkin(int32)                    {}
func (*corpusPlayer) ChangeJob(int32)                  {}
func (*corpusPlayer) ResetStats()                      {}
func (*corpusPlayer) Skill(int32) (script.Skill, bool) { return script.Skill{}, false }
func (*corpusPlayer) ChangeSkill(int32, script.Skill)  {}
func (*corpusPlayer) UseItem(int32)                    {}
func (*corpusPlayer) CancelItem(int32)                 {}
func (*corpusPlayer) OpenShop(int32) bool              { return true }
func (*corpusPlayer) Letters() string                  { return "" }
func (*corpusPlayer) SetLetters(string)                {}
func (*corpusPlayer) DriedPets() []script.Pet          { return nil }
func (*corpusPlayer) Guild() *script.Guild {
	return &script.Guild{ID: 1, Capacity: 10, GainGP: func(int32) {}}
}
func (*corpusPlayer) EvolvePet(script.Pet, int32, time.Duration) bool { return true }
func (*corpusPlayer) EvolvingPet(int32) int32                         { return -1 }
func (*corpusPlayer) LevelToEvolve(int32) int32                       { return 0 }
func (*corpusPlayer) EvolutionOf(int32) int32                         { return -1 }
func (*corpusPlayer) BeautyVisit() script.BeautyVisit                 { return nil }
func (*corpusPlayer) ClearPartyQuest()                                {}
func (*corpusPlayer) SpawnMonsterAt(int32, int32, int32)              {}
func (*corpusPlayer) UnclaimedGifts() []*character.Item               { return nil }
func (*corpusPlayer) GainAndEquip(int32, int16)                       {}
func (*corpusPlayer) AvailableMasteryBooks() []int32                  { return nil }
func (*corpusPlayer) MaxMastery()                                     {}
func (*corpusPlayer) AnswerChallenge(bool)                            {}
func (*corpusPlayer) SetChallenged(bool)                              {}
func (*corpusPlayer) HasPlayerNPC(int32) bool                         { return false }
func (*corpusPlayer) UpdateHP(int32)                                  {}
func (*corpusPlayer) PartySearch() bool                               { return true }
func (*corpusPlayer) SetPartySearch(bool)                             {}
func (*corpusPlayer) DojoPoints() int32                               { return 0 }
func (*corpusPlayer) SetDojoPoints(int32)                             {}
func (*corpusPlayer) DojoEnergy() int32                               { return 0 }
func (*corpusPlayer) SetDojoEnergy(int32)                             {}
func (*corpusPlayer) GuildRank() int32                                { return 5 }
func (*corpusPlayer) GuildRanks() []script.GuildRanking               { return nil }
func (*corpusPlayer) BuddyCapacity() int32                            { return 20 }
func (*corpusPlayer) SetBuddyCapacity(int32)                          {}
func (*corpusPlayer) Married() bool                                   { return false }
func (*corpusPlayer) PartnerID() int32                                { return 0 }
func (*corpusPlayer) FamilyJuniors() (int32, bool)                    { return 0, false }
func (*corpusPlayer) MountLevel() (int32, bool)                       { return 1, true }
func (*corpusPlayer) HasMerchant() bool                               { return false }
func (*corpusPlayer) HasMerchantItems() bool                          { return false }
func (*corpusPlayer) ShowFredrick()                                   {}
func (*corpusPlayer) Cash(int32) int32                                { return 0 }
func (*corpusPlayer) GainCash(int32, int32)                           {}
func (*corpusPlayer) PeekSavedLocation(string) int32                  { return -1 }
func (*corpusPlayer) JailTimeLeft() int64                             { return -1 }
func (*corpusPlayer) NPCCooldown() int64                              { return 0 }
func (*corpusPlayer) Team() int8                                      { return 0 }
func (*corpusPlayer) SetTeam(int8)                                    {}
func (*corpusPlayer) LeaveLobby()                                     {}
func (*corpusPlayer) InColiseum() bool                                { return false }
func (*corpusPlayer) PlayerNPC(int32) *script.PlayerNPC               { return nil }
func (*corpusPlayer) GMEvent() script.GMEvent                         { return nil }
func (*corpusPlayer) HasLevel30Character() bool                       { return false }
func (*corpusPlayer) RunMapScript(string)                             {}
func (*corpusPlayer) ItemName(int32) (string, bool)                   { return "Item", true }
func (*corpusPlayer) DefaultTalk(int32) string                        { return "(...)" }
func (*corpusPlayer) MedalItem(int16) int32                           { return 1142000 }

func (*corpusPlayer) Pets() [3]*script.Pet {
	return [3]*script.Pet{{ItemID: 5000029, Level: 15, Name: "Pet"}}
}

// The interfaces of script/javaclasses.go: an empty inventory, and no buffs.

func (*corpusPlayer) Slots(character.InventoryType) (used, limit int32)          { return 0, 24 }
func (*corpusPlayer) NextFreeSlot(character.InventoryType) int16                 { return 1 }
func (*corpusPlayer) BuffSource(int64) int32                                     { return -1 }
func (*corpusPlayer) RemoveFromSlot(character.InventoryType, int16, int16, bool) {}
func (*corpusPlayer) GiveMarriageRings(*script.Client, int32)                    {}
func (*corpusPlayer) BreakMarriageRing(int32)                                    {}
func (*corpusPlayer) SpawnPlayerNPC(int32) bool                                  { return false }
func (*corpusPlayer) CanCreateName(string) bool                                  { return true }
func (*corpusPlayer) QuestConsumable(int32) (exp, grade int32, ok bool)          { return 1, 1, true }
func (*corpusPlayer) GachaponLoot() []string                                     { return make([]string, 14) }
func (*corpusPlayer) GMCommands() []script.CommandLevel {
	return make([]script.CommandLevel, 7)
}

// No expedition has been started, the party is in no dojo, and NPCs can be put anywhere.

func (*corpusPlayer) Expedition(string) *script.Expedition              { return nil }
func (*corpusPlayer) CreateExpedition(string, bool, int32, int32) int32 { return 0 }
func (*corpusPlayer) EndExpedition(*script.Expedition)                  {}
func (*corpusPlayer) LookupPartyDojo(int32) int32                       { return -1 }
func (corpusMap) SpawnNPC(int32, script.Point)                          {}
func (*corpusPlayer) IngressDojo(bool, *script.Party, int32) int32      { return 0 }
func (*corpusPlayer) ResetDojoMap(int32)                                {}
func (*corpusPlayer) FreeDojoSectionIfEmpty(int32)                      {}
func (*corpusPlayer) SetDojoStage(int32)                                {}

// StartMapEffect is script.Map's map-effect broadcast; the corpus host has nothing to
// show it on.
func (m corpusMap) StartMapEffect(string, int32, int64) {}

func (p *corpusPlayer) RaiseQuestMobCount(int32) {}

// The party quests: no dojo has been entered, no carnival field is taken, and the player is
// in no arena and in no pyramid.

func (*corpusPlayer) ResetDojo(int32)                          {}
func (*corpusPlayer) DismissDojoSchedule(int32, *script.Party) {}
func (*corpusPlayer) SetDojoProgress(int32) bool               { return true }
func (*corpusPlayer) DojoStage() int32                         { return 0 }
func (*corpusPlayer) VanquisherStage() int32                   { return 0 }
func (*corpusPlayer) SetVanquisherStage(int32)                 {}
func (*corpusPlayer) VanquisherKills() int32                   { return 0 }
func (*corpusPlayer) SetVanquisherKills(int32)                 {}
func (*corpusPlayer) FinishedDojoTutorial() bool               { return false }
func (*corpusPlayer) SetFinishedDojoTutorial()                 {}
func (*corpusPlayer) ShowDojoClock()                           {}
func (*corpusPlayer) EnteredScript(string, int32)              {}
func (*corpusPlayer) HasEntered(string) bool                   { return false }
func (*corpusPlayer) HasEnteredMap(string, int32) bool         { return false }
func (*corpusPlayer) ResetEnteredScript()                      {}
func (*corpusPlayer) CPQFields(bool) string                    { return "" }
func (*corpusPlayer) CPQWaitingParty(bool, int32) ([]script.PartyMember, bool) {
	return nil, false
}
func (*corpusPlayer) WhyNotCPQ(bool) string             { return "" }
func (*corpusPlayer) WhyNotCPQField(bool, int32) string { return "" }
func (*corpusPlayer) EnterCPQLobby(bool, int32) string  { return "" }
func (*corpusPlayer) ChallengeCPQ(bool, int32) string   { return "" }
func (*corpusPlayer) StartCPQ(*script.Client, bool)     {}
func (*corpusPlayer) CancelCPQLobby()                   {}
func (*corpusPlayer) InMonsterCarnival() bool           { return false }
func (*corpusPlayer) FestivalPoints() int32             { return 0 }
func (*corpusPlayer) SetFestivalPoints(int32)           {}
func (*corpusPlayer) FestivalSeconds() int32            { return 0 }
func (*corpusPlayer) SetFestivalSeconds(int32)          {}
func (*corpusPlayer) AddHP(int32)                       {}
func (*corpusPlayer) CancelBuffStats(int64)             {}
func (*corpusPlayer) RecordQuest(int32)                 {}
func (*corpusPlayer) QuestCustomData(int32) *string     { return nil }
func (*corpusPlayer) SetQuestCustomData(int32, *string) {}
func (*corpusPlayer) StartPyramid(int32, bool) string   { return "" }
func (*corpusPlayer) EnterPharaohsTomb(int32) bool      { return true }
func (*corpusPlayer) Pyramid() script.Pyramid           { return nil }
func (*corpusPlayer) StartAriantBattle(string, *script.Expedition, int32) string {
	return ""
}
func (*corpusPlayer) AriantPoints() int32              { return 0 }
func (*corpusPlayer) GainAriantPoints(int32)           {}
func (*corpusPlayer) Arena() script.Arena              { return nil }
func (*corpusPlayer) StartAriantBattleWhenFull(string) {}
