package channel

import (
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/movement"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// noMap fills the unused teleport rock slots. Port of constants/id/MapId.java NONE.
const noMap = 999999999

// Player is a character with everything else that is loaded for a channel server.
//
// It belongs to its session's goroutine: nobody else may read or write it. See actor.go for
// what the others have.
//
// Port of the fields client/Character.java loadCharFromDB fills with channelserver true,
// as far as something uses them yet.
type Player struct {
	mapDamageRuns int // on a map that drains HP

	Char *character.Character

	LinkedName  string // the account's highest other character, "" for none
	LinkedLevel int32

	PetData    map[int32]*Pet // every pet it has, by pet id
	Pets       [3]*Pet        // the summoned ones
	Exclusions []PetExclusion

	CrushRings, FriendshipRings []Ring // sorted by id
	MarriageRing                *Ring
	RelationshipID              int32
	PartnerName                 string

	TeleportMaps    [5]int32
	VIPTeleportMaps [10]int32
	Areas           []AreaInfo
	Cards           []MonsterCard
	Quests          []*Quest
	Cooldowns       []Cooldown
	diseases        []*ailment
	NewYearCards    []NewYearCard
	Buddies         []*Buddy
	BuddyRequests   []BuddyRequest
	giftNotes       int              // gifts received that may still be answered with a note
	askedBuddies    map[int32]*Buddy // who has asked and does not show yet; not saved
	Keys            map[int32]KeyBinding
	Quickslots      [8]byte

	Map      MapHandle
	instance int32 // of the event whose maps the player is on
	Position packet.Point
	dragon   movement.Position // an Evan's, see dragonNow
	// dragonOnMap is true once a change of map has put the dragon among what the map
	// shows: at login Java makes it after addPlayer (PlayerLoggedinHandler.java).
	dragonOnMap bool
	Stance      int8  // as its last move left it
	Foothold    int16 // the one it stands on, 0 in the air or before its first move

	session *session
	member  *member // what the others have; nil until it enters the world
	world   int
	channel int // the one it is on
	chat    chatState
	misc    miscState
	misc2   misc2State

	mapLoaded bool // the client has loaded its map, so it may leave it
	chasing   bool // the next map change is to Position and not to the portal

	lastItemMove, lastPetFood, lastCatch, lastCashItem time.Time

	nextWarning time.Time // of exp it can't get, see showUnderleveledInfo
	safetyCharm bool      // it has used one since it came, see death.go

	shop *Shop // the one it is in, or nil

	buffs []*buff // those in effect, the newest last
	gear  gearState

	// unsaved is set for good once the items, skills, quests, areas or settings (keys,
	// macros and so on) have changed. Until then saves leave their rows alone.
	unsaved bool

	hitNumbers int32       // the item whose numbers are on, see host_hitnumbers.go
	adminShop  *adminVisit // the NPC shop of the customs folder it was last at, or nil

	savedLocations map[string]savedLocation // by the name of its kind, see host_locations.go

	fitness, ola    *eventRun // the clocks of the GM events it takes part in
	awaySince       time.Time // when it went to the Cash Shop or the MTS
	cashShopBlocked bool      // while a Vega's Spell shows
	mesosTraded     int64     // received in trades, below level 15, since it entered
	expGained       int64     // of the gain that goes to the exp log
	lawnWarning     time.Time // no warning about another's lawn before this
	autoban         autobanState
}

// Pet is a row of the pets table. Port of the stored fields of client/inventory/Pet.java.
type Pet struct {
	ID        int32
	ItemID    int32
	Name      string
	Level     int8
	Tameness  int32
	Fullness  int32
	Summoned  bool
	Attribute int32
	Position  packet.Point // where it stands, once on a map
}

// PetExclusion is the items a pet does not pick up.
type PetExclusion struct {
	PetID int32
	Items []int32
}

// Ring is one of a pair of rings. Port of client/Ring.java.
type Ring struct {
	ID, PartnerRingID, PartnerID, ItemID int32
	PartnerName                          string
	Worn                                 bool
}

// AreaInfo is progress the client keeps for an area.
type AreaInfo struct {
	Area int16
	Info string
}

// MonsterCard is a card of the monster book.
type MonsterCard struct{ ID, Level int32 }

// The states of a quest. Port of client/QuestStatus.java Status.
const (
	questStarted   = 1
	questCompleted = 2
)

// Quest is a quest's state. Port of client/QuestStatus.java.
type Quest struct {
	ID          int16
	Status      int32
	CompletedAt int64 // Unix milliseconds
	ExpiresAt   int64 // Unix milliseconds, 0 for never
	progress    []questProgress

	Forfeited, Completed int32   // how often
	MedalMaps            []int32 // visited for a medal
	NPC                  int32   // where it was started or completed, 0 if unknown; not stored
	custom               *string // the custom data that scripts write; not stored
}

type questProgress struct {
	id   int32
	text string
}

// SetProgress sets a part of the progress. Port of client/QuestStatus.java setProgress.
func (q *Quest) SetProgress(id int32, text string) {
	for i := range q.progress {
		if q.progress[i].id == id {
			q.progress[i].text = text
			return
		}
	}
	q.progress = append(q.progress, questProgress{id, text})
}

// ResetAllProgress clears all progress entries. Port of client/QuestStatus.java resetAllProgress.
func (q *Quest) ResetAllProgress() {
	q.progress = nil
}

// ResetProgress clears a specific progress entry. Port of client/QuestStatus.java resetProgress.
func (q *Quest) ResetProgress(infoNumber int32) {
	for i := range q.progress {
		if q.progress[i].id == infoNumber {
			q.progress = append(q.progress[:i], q.progress[i+1:]...)
			return
		}
	}
}

// ProgressData returns all parts in a row. Port of client/QuestStatus.java getProgressData.
func (q *Quest) ProgressData() string {
	s := ""
	for _, p := range q.progress {
		s += p.text
	}
	return s
}

func (p *Player) quest(id int16) *Quest {
	for _, q := range p.Quests {
		if q.ID == id {
			return q
		}
	}
	return nil
}

// Cooldown is a skill that can't be used until Start+Length, in Unix milliseconds.
type Cooldown struct {
	SkillID       int32
	Start, Length int64
}

// NewYearCard is a sent new year card. Port of client/newyear/NewYearCardRecord.java.
type NewYearCard struct {
	ID, SenderID, ReceiverID           int32
	SenderName, ReceiverName, Message  string
	SenderDiscarded, ReceiverDiscarded bool
	Received                           bool
	SentAt, ReceivedAt                 int64 // Unix milliseconds, 0 for not yet
}

// Buddy is an accepted entry of the buddy list. Port of client/BuddylistEntry.java.
type Buddy struct {
	ID          int32
	Name, Group string
	Channel     int // -1 when offline
}

// BuddyRequest is someone asking to be a buddy.
type BuddyRequest struct {
	ID   int32
	Name string
}

func (p *Player) buddy(id int32) *Buddy {
	for _, b := range p.Buddies {
		if b.ID == id {
			return b
		}
	}
	return nil
}

// KeyBinding is what a key does. Port of client/keybind/KeyBinding.java.
type KeyBinding struct{ Type, Action int32 }

// defaultQuickslots is what the client uses without being told.
// Port of client/keybind/QuickslotBinding.java DEFAULT_QUICKSLOTS.
var defaultQuickslots = [8]byte{0x2A, 0x52, 0x47, 0x49, 0x1D, 0x53, 0x4F, 0x51}

// NewPlayer returns a player with the defaults of a character that has none of the rest.
func NewPlayer(c *character.Character) *Player {
	p := &Player{
		Char:           c,
		PetData:        make(map[int32]*Pet),
		RelationshipID: -1,
		Keys:           make(map[int32]KeyBinding),
		Quickslots:     defaultQuickslots,
	}
	for i := range p.TeleportMaps {
		p.TeleportMaps[i] = noMap
	}
	for i := range p.VIPTeleportMaps {
		p.VIPTeleportMaps[i] = noMap
	}
	return p
}

// addPet summons a pet that was out at the last logout.
// Port of client/Character.java addPet.
func (p *Player) addPet(pet *Pet) {
	for i := range p.Pets {
		if p.Pets[i] == nil {
			p.Pets[i] = pet
			return
		}
	}
}

// petIndex returns the slot of a summoned pet, or -1.
// Port of client/Character.java getPetIndex.
func (p *Player) petIndex(petID int32) int {
	return slices.IndexFunc(p.Pets[:], func(pet *Pet) bool { return pet != nil && pet.ID == petID })
}

// weddingRings are the rings of a married couple. Port of constants/id/ItemId.java
// isWeddingRing.
var weddingRings = []int32{weddingRingMoonstone, 1112806, 1112807, 1112809}

const (
	weddingRingMoonstone = 1112803
	lastCrushRing        = 1112012
)

// addRing files a ring by its kind. Port of client/Character.java addPlayerRing and the
// sorting in getCrushRings and getFriendshipRings.
func (p *Player) addRing(r Ring) {
	byID := func(a, b Ring) int { return int(a.ID) - int(b.ID) }
	switch {
	case slices.Contains(weddingRings, r.ItemID):
		p.MarriageRing = &r
	case r.ItemID > lastCrushRing:
		p.FriendshipRings = append(p.FriendshipRings, r)
		slices.SortStableFunc(p.FriendshipRings, byID)
	default:
		p.CrushRings = append(p.CrushRings, r)
		slices.SortStableFunc(p.CrushRings, byID)
	}
}

// clampPools brings HP and MP within what the character and its equipment allow.
// Port of what is left of client/Character.java reapplyLocalStats without buffs, and of
// changeHpMp, which passes both on as shorts and ignores the lowest one.
func (p *Player) clampPools() {
	maxHP, maxMP := p.maxPools()
	clamp := func(v *int32, limit int32) {
		if n := int16(*v); n != -1<<15 {
			*v = min(max(int32(n), 0), limit)
		}
	}
	clamp(&p.Char.HP, maxHP)
	clamp(&p.Char.MP, maxMP)
}

// maxPool is the most HP or MP anyone can have.
const maxPool = 30000

// maxPools returns the most HP and MP that the character and its equipment allow.
func (p *Player) maxPools() (hp, mp int32) {
	hp, mp = p.Char.MaxHP, p.Char.MaxMP
	for _, it := range p.Char.Inventory(character.InventoryEquipped).Items() {
		if it.Equip != nil {
			hp += int32(it.Equip.HP)
			mp += int32(it.Equip.MP)
		}
	}
	hp, mp = min(maxPool, hp), min(maxPool, mp)
	// Hyper Body. Port of client/Character.java reapplyLocalStats.
	if v, ok := p.buffValue(buffHyperbodyhp); ok {
		hp += int32(float64(v) / 100 * float64(hp))
	}
	if v, ok := p.buffValue(buffHyperbodymp); ok {
		mp += int32(float64(v) / 100 * float64(mp))
	}
	return min(maxPool, hp), min(maxPool, mp)
}

// send sends to the player's client. It never blocks.
func (p *Player) send(w *packet.Writer) { p.session.send(w) }
