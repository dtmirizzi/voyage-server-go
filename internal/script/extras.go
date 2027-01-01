package script

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The interfaces below are more that a Player can have. The methods that need one which it
// has not are not ported.

// Sheet is a player's stats and looks.
type Sheet interface {
	HP() int32
	Str() int32
	Dex() int32
	Int() int32
	Hair() int32
	Face() int32
	// RemainingSP is getRemainingSp, of the job the player has now.
	RemainingSP() int32
	GMLevel() int32
}

// Stylist changes a player's looks, and shows them to all on the map: setHair, setFace and
// setSkin of NPCConversationManager.java.
type Stylist interface {
	SetHair(id int32)
	SetFace(id int32)
	SetSkin(id int32)
}

// JobChanger changes a player's job: client/Character.java changeJob and resetStats.
type JobChanger interface {
	ChangeJob(id int32)
	ResetStats()
}

// Skill is what a player has learned of a skill.
type Skill struct {
	Level       int8
	MasterLevel int32
	Expiration  int64 // -1 for never
}

// Skiller has skills.
type Skiller interface {
	Skill(id int32) (skill Skill, known bool)
	// ChangeSkill is client/Character.java changeSkillLevel: level -1 forgets the skill.
	ChangeSkill(id int32, skill Skill)
}

// ItemUser gets the effects of items without having them: StatEffect.applyTo and
// cancelEffect.
type ItemUser interface {
	UseItem(id int32)
	CancelItem(id int32)
}

// DungeonStarter can take one of the channel's mini-dungeons, and reports false if it is
// taken. Port of AbstractPlayerInteraction.java startDungeonInstance.
type DungeonStarter interface {
	StartDungeonInstance(mapID int32) bool
}

// Shopper can be shown a shop. OpenShop returns false if there is none of that id.
type Shopper interface {
	OpenShop(id int32) bool
}

// LetterKeeper has client/Character.java dataString, where scripts keep marks such as "JB3".
type LetterKeeper interface {
	Letters() string
	SetLetters(string)
}

// Pet is what scripts see of client/inventory/Pet.java.
type Pet struct {
	ItemID, Tameness, Fullness int32
	Level                      int8
	Position                   int16 // in the cash inventory
	Name                       string
}

// PetOwner has pets.
type PetOwner interface {
	// Pets are those that walk with the player, or nil, by slot.
	Pets() [3]*Pet
	// DriedPets are those in the inventory whose life is over.
	DriedPets() []Pet
	// EvolvePet gives the player a new pet that is like the old one but for its kind, for
	// that long. It returns false, and still takes the old one, if there is no room.
	EvolvePet(old Pet, id int32, life time.Duration) bool
	// EvolvingPet is the place of the pet out that the quest is about and can evolve, or -1.
	EvolvingPet(quest int32) int32
	LevelToEvolve(slot int32) int32
	// EvolutionOf is what that pet turns into this time, or -1.
	EvolutionOf(slot int32) int32
}

// TamenessGainer can make its summoned pets tamer.
type TamenessGainer interface {
	GainTameness(tameness int32)
}

// EquipSlotRemover can lose what it wears in a slot.
type EquipSlotRemover interface {
	RemoveEquipFromSlot(slot int16)
}

// Guild is what scripts see of net/server/guild/Guild.java.
type Guild struct {
	ID, Capacity, AllianceID int32
	GainGP                   func(points int32)
}

// Alliance is what scripts see of net/server/guild/Alliance.java.
type Alliance struct {
	ID       int32
	Name     string
	Capacity int32
}

// Allianced can be in an alliance and has NPC conversation methods for alliances.
type Allianced interface {
	Alliance() *Alliance // or nil
	// CanBeUsedAllianceName checks whether a name is available for an alliance.
	// Port of NPCConversationManager.java canBeUsedAllianceName.
	CanBeUsedAllianceName(name string) bool
	// CreateAlliance creates an alliance from the player's party guild masters.
	// Port of NPCConversationManager.java createAlliance.
	CreateAlliance(name string) *Alliance
	// DisbandAlliance disbands an alliance by id.
	// Port of NPCConversationManager.java disbandAlliance.
	DisbandAlliance(allianceID int32)
	// UpgradeAlliance increases alliance capacity by 1 and broadcasts updates.
	// Port of NPCConversationManager.java upgradeAlliance.
	UpgradeAlliance()
}

// GuildRanking is a guild in the list of the best.
type GuildRanking struct {
	Name                                     string
	GP, Logo, LogoColor, LogoBG, LogoBGColor int32
}

// Guilded can be in a guild.
type Guilded interface {
	Guild() *Guild // or nil
	// GuildRank is 1 for the master and 2 for a junior master.
	GuildRank() int32
	// GuildRanks are the 50 guilds with the most points, best first.
	GuildRanks() []GuildRanking
}

// GuildMessenger can send a message to its guild.
type GuildMessenger interface {
	// GuildMessage is AbstractPlayerInteraction.java guildMessage, a server notice of that
	// type to the player's guild.
	GuildMessage(kind int32, message string)
}

// Friendly has a buddy list. SetBuddyCapacity also tells the client.
type Friendly interface {
	BuddyCapacity() int32
	SetBuddyCapacity(int32)
}

// Relative has a spouse, or a family.
type Relative interface {
	Married() bool
	PartnerID() int32 // or 0
	// FamilyJuniors is how many juniors the player has, if they are in a family.
	FamilyJuniors() (n int32, inFamily bool)
	// UnclaimedGifts are the wedding gifts that wait for the player.
	UnclaimedGifts() []*character.Item
}

// Rider has a mount.
type Rider interface {
	MountLevel() (level int32, ok bool)
}

// EquipGiver can be dressed: scripting/AbstractPlayerInteraction.java gainAndEquip.
type EquipGiver interface {
	GainAndEquip(itemID int32, slot int16)
}

// MasteryStudent has the mastery methods of scripting/npc/NPCConversationManager.java.
type MasteryStudent interface {
	// AvailableMasteryBooks is server/ItemInformationProvider.java usableMasteryBooks.
	AvailableMasteryBooks() []int32
	MaxMastery()
}

// Patient can be healed or hurt: client/Character.java updateHp.
type Patient interface {
	UpdateHP(hp int32)
}

// PartySeeker can be found by the party search.
type PartySeeker interface {
	PartySearch() bool
	SetPartySearch(on bool)
}

// DojoFighter collects points in the Mu Lung dojo.
type DojoFighter interface {
	DojoPoints() int32
	SetDojoPoints(int32)
	DojoEnergy() int32
	SetDojoEnergy(int32)
}

// MerchantOwner knows whether its hired merchant is open.
type MerchantOwner interface {
	HasMerchant() bool
}

// Merchant can have a hired merchant.
type Merchant interface {
	HasMerchant() bool
	// HasMerchantItems tells whether Fredrick keeps items or mesos of the player.
	HasMerchantItems() bool
	ShowFredrick()
}

// giftRef is one of the wedding gifts that scripts have in a list.
type giftRef struct{ *character.Item }

// gifts are the wedding gifts of a list that a script has.
func gifts(all list) []*character.Item {
	items := make([]*character.Item, len(all))
	for i, one := range all {
		h, ok := one.(handle)
		gift, isGift := h.host.(giftRef)
		if !ok || !isGift {
			panic("these are not wedding gifts")
		}
		items[i] = gift.Item
	}
	return items
}

// WeddingHost is a player in a marriage ceremony and can do wedding wishlist operations.
type WeddingHost interface {
	// SendMarriageWishlist sends the wishlist for the groom or bride.
	// Port of NPCConversationManager.java sendMarriageWishlist.
	SendMarriageWishlist(groom bool)
	// CreateMarriageWishlist opens the wishlist input dialog.
	// Port of NPCConversationManager.java createMarriageWishlist.
	CreateMarriageWishlist() bool
	// SendMarriageGifts sends a wedding gift result packet with the given gifts.
	// Port of NPCConversationManager.java sendMarriageGifts.
	SendMarriageGifts(items []*character.Item)
}

// CharacterLookup can find characters by ID or name.
// Port of NPCConversationManager.java getChrById / getMapleCharacter.
type CharacterLookup interface {
	GetClientByID(id int32) *Client
	GetClientByName(name string) *Client
}

// LeafLogger can log a maple leaf prize redemption.
type LeafLogger interface {
	// LogLeaf logs a leaf prize. Port of MapleLeafLogger.log.
	LogLeaf(prize string)
}

// CashHolder has cash. The kinds are 1 for NX credit, 2 for maple points and 4 for NX prepaid.
type CashHolder interface {
	Cash(kind int32) int32
	GainCash(kind, amount int32)
}

// GachaponPlayer is a player who can use the gachapon machines.
type GachaponPlayer interface {
	// RollGachapon picks what the machine of an NPC gives, and its tier: 0 is common.
	RollGachapon(npc int32) (itemID, tier int32, ok bool)
	// AnnounceGachapon tells the world of a win.
	AnnounceGachapon(npc, itemID, quantity int32)
}

// Traveler has more of the places and times that the player remembers.
type Traveler interface {
	PeekSavedLocation(kind string) int32 // or -1
}

// Jailed knows the end of its jail sentence.
type Jailed interface {
	JailTimeLeft() int64 // milliseconds, and negative when free
}

// NPCTimer knows when it last talked to an NPC.
type NPCTimer interface {
	NPCCooldown() int64 // milliseconds since 1970
}

// WorldRater provides the world's travel rate for transportation time.
type WorldRater interface {
	TransportationTime(travelTime int32) int32
}

// Contender can be in a monster carnival or an Ariant coliseum.
type Contender interface {
	Team() int8 // -1 for none
	SetTeam(int8)
	// LeaveLobby stops the timer that throws the player out of the carnival's lobby.
	LeaveLobby()
	InColiseum() bool
	// SetChallenged tells whether another party asks the player's for a match.
	SetChallenged(bool)
	// AnswerChallenge is MatchCheckerCoordinator.java answerMatchConfirmation.
	AnswerChallenge(accept bool)
}

// PlayerNPC is what scripts see of server/life/PlayerNPC.java: a player who became an NPC.
type PlayerNPC struct {
	Name                                                        string
	JobID, WorldRank, WorldJobRank, OverallRank, OverallJobRank int32
}

// GMEvent is an event that a game master opened to that many players, on a map.
// Port of server/events/gm/Event.java.
type GMEvent interface {
	MapID() int32
	Limit() int32
	AddLimit(by int32)
}

// Guest is where the scripts of one of the server's oddities find it.
type Guest interface {
	// PlayerNPC returns the one on the player's map with that script id, or nil.
	PlayerNPC(scriptID int32) *PlayerNPC
	// HasPlayerNPC tells whether the player has become an NPC on that map.
	HasPlayerNPC(mapID int32) bool
	GMEvent() GMEvent // or nil
	// HasLevel30Character is PortalPlayerInteraction.java hasLevel30Character.
	HasLevel30Character() bool
	// RunMapScript runs a script of the map folder, such as "onUserEnter/highposition".
	RunMapScript(path string)
}

// MobWeakener is a Map whose monsters can get the effect of a monster's skill, from
// server/life/MobSkillType.java.
type MobWeakener interface {
	ApplyMobSkill(oid, skill, level int32)
}

// GameNames is QuestData that knows more texts. Without it getCosmeticItem, sendDefault and
// getMedalName are not ported.
type GameNames interface {
	ItemName(id int32) (name string, exists bool)
	// DefaultTalk is server/life/LifeFactory.java getNPCDefaultTalk.
	DefaultTalk(npc int32) string
	// MedalItem is server/quest/Quest.java getMedalRequirement: the item, or -1.
	MedalItem(quest int16) int32
}

// Settings is the part of config.yaml that scripts depend on.
type Settings struct {
	AutoAssignStartersAP bool // USE_AUTOASSIGN_STARTERS_AP
	OldPartyQuestNPCs    bool // USE_OLD_GMS_STYLED_PQ_NPCS
	PlayerNPCAutoDeploy  bool // PLAYERNPC_AUTODEPLOY

	UseCPQ               bool  // USE_CPQ
	SoloExpeditions      bool  // USE_ENABLE_SOLO_EXPEDITIONS
	FastDojoUpgrade      bool  // USE_FAST_DOJO_UPGRADE
	FullAranSkillset     bool  // USE_FULL_ARAN_SKILLSET
	WeddingBlessExp      int32 // WEDDING_BLESS_EXP
	WeddingBlesserShowFX bool  // WEDDING_BLESSER_SHOWFX
	// WeddingInterval is WEDDING_RESERVATION_INTERVAL, the minutes between two weddings.
	WeddingInterval int32
	// The cost of more room in a guild: EXPAND_GUILD_BASE_COST, TIER_COST and MAX_COST.
	GuildExpandBase, GuildExpandTier, GuildExpandMax int32
	// DeveloperRoom is net/server/Server.java availableDeveloperRoom.
	DeveloperRoom bool
}

// defaultSettings is what config.yaml of the Java server has.
func defaultSettings() Settings {
	return Settings{
		UseCPQ: true, PlayerNPCAutoDeploy: true, WeddingBlessExp: 30000, WeddingBlesserShowFX: true, WeddingInterval: 60,
		GuildExpandBase: 500000, GuildExpandTier: 1000000, GuildExpandMax: 5000000,
	}
}

// defaultShop is what openShopNPC opens in place of a shop that does not exist.
const defaultShop = 11000

// The monster skills of weakenAreaBoss.
const (
	mobSkillEvasion = 155
	mobSkillSeal    = 157
)

// aranSkills is constants/game/GameConstants.java isAranSkills.
var aranSkills = map[int32]bool{
	21110002: true, 21120002: true, 21120006: true, 21110004: true, 21100005: true,
	21110007: true, 21110008: true, 21120009: true, 21120010: true,
	21100004: true, 21000002: true, 21100001: true,
}

// extraMethods are methods of AbstractPlayerInteraction.java that need more than a Player.
func (i *interaction) extraMethods() methods {
	h := methods{"getMonsterLifeFactory": {monsterHandle}}
	p := i.player()
	if host, ok := p.(Sheet); ok {
		h["canGetFirstJob"] = []any{func(jobType int32) bool { return i.canGetFirstJob(host, jobType) }}
	}
	if host, ok := p.(Skiller); ok {
		teach := func(id int32, level, master int8, expiration int64, force bool) {
			i.teachSkill(host, id, Skill{level, int32(master), expiration}, force)
		}
		h["teachSkill"] = []any{func(id int32, level, master int8, expiration int64) {
			teach(id, level, master, expiration, false)
		}, teach}
	}
	if host, ok := p.(ItemUser); ok {
		h["cancelItem"] = []any{host.CancelItem}
		h["useItem"] = []any{func(id int32) {
			host.UseItem(id)
			w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO)
			w.WriteByteInt(7)
			w.WriteInt(id)
			i.send(w)
		}}
	}
	if host, ok := p.(Relative); ok {
		h["getUnclaimedMarriageGifts"] = []any{func() list {
			var all list
			for _, gift := range host.UnclaimedGifts() {
				all = append(all, handle{giftRef{gift}, methods{
					"getItemId":   {func() int32 { return gift.ItemID }},
					"getQuantity": {func() int16 { return gift.Quantity }},
				}})
			}
			return all
		}}
	}
	if host, ok := p.(PetOwner); ok {
		h["evolvePet"] = []any{func(slot int8, id int32) { i.evolvePet(host, slot, id) }}
		h["evolvingPet"] = []any{host.EvolvingPet}
		h["levelToEvolve"] = []any{host.LevelToEvolve}
		h["evolutionOf"] = []any{host.EvolutionOf}
		h["getDriedPets"] = []any{func() list {
			var all list
			for _, pet := range host.DriedPets() {
				all = append(all, petMethods(&pet))
			}
			return all
		}}
	}
	if host, ok := p.(Guilded); ok {
		h["getGuild"] = []any{func() methods { return host.Guild().methods() }}
		h["isGuildLeader"] = []any{func() bool { return host.Guild() != nil && host.GuildRank() < 3 }}
	}
	if host, ok := p.(Jailed); ok {
		h["getJailTimeLeft"] = []any{host.JailTimeLeft}
	}
	if host, ok := p.(EquipGiver); ok {
		h["gainAndEquip"] = []any{host.GainAndEquip}
	}
	if host, ok := p.(DungeonStarter); ok {
		h["startDungeonInstance"] = []any{host.StartDungeonInstance}
	}
	if host, ok := p.(MapHost); ok {
		h["getMarketPortalId"] = []any{host.MarketPortalID}
		if _, ok := host.Map().(MobWeakener); ok {
			h["weakenAreaBoss"] = []any{func(mob int32, message string) { weakenAreaBoss(host.Map(), mob, message) }}
		}
	}
	if host, ok := p.(DojoFighter); ok {
		h["dojoEnergy"] = []any{func() {
			w := packet.NewOpcodeWriter(opcodes.Send_SESSION_VALUE)
			w.WriteMapleString("energy")
			w.WriteMapleString(strconv.Itoa(int(host.DojoEnergy())))
			i.send(w)
		}}
		h["resetDojoEnergy"] = []any{func() { host.SetDojoEnergy(0) }}
		h["resetPartyDojoEnergy"] = []any{func() {
			// Port of AbstractPlayerInteraction.java resetPartyDojoEnergy:
			// Java's getPartyMembersOnSameMap returns party members on the same map,
			// or just the player if there is no party or no members on the same map.
			myMapID := i.player().MapID()
			reset := false
			if ph, ok := p.(PartyHost); ok {
				if party := ph.Party(); party != nil {
					for _, member := range party.Members {
						if member.Client != nil && member.MapID == myMapID {
							if m, ok := member.Client.Player.(DojoFighter); ok {
								m.SetDojoEnergy(0)
								reset = true
							}
						}
					}
				}
			}
			if !reset {
				host.SetDojoEnergy(0)
			}
		}}
	}
	if host, ok := p.(EquipSlotRemover); ok {
		h["removeEquipFromSlot"] = []any{host.RemoveEquipFromSlot}
	}
	return h
}

// Port of AbstractPlayerInteraction.java evolvePet, whose result is always null.
func (i *interaction) evolvePet(host PetOwner, slot int8, id int32) {
	old := host.Pets()[slot]
	if old == nil {
		i.send(serverNotice(5, "Pet could not be evolved..."))
		return
	}
	if host.EvolvePet(*old, id, 90*24*time.Hour) {
		i.send(showItemGain(id, 1))
	} else {
		i.send(serverNotice(1, "Your inventory is full. Please remove an item from your "+inventoryTypeName(id)+" inventory."))
	}
}

// Port of AbstractPlayerInteraction.java canGetFirstJob.
func (i *interaction) canGetFirstJob(s Sheet, jobType int32) bool {
	if i.manager.Settings.AutoAssignStartersAP {
		return true
	}
	switch jobType {
	case 1:
		return s.Str() >= 35
	case 2:
		return s.Int() >= 20
	case 3, 4:
		return s.Dex() >= 25
	case 5:
		return s.Dex() >= 20
	}
	return true
}

// teachSkill never takes levels away, unless forced or if the skill is to be forgotten.
// Port of AbstractPlayerInteraction.java teachSkill.
func (i *interaction) teachSkill(host Skiller, id int32, skill Skill, force bool) {
	old, known := host.Skill(id)
	switch {
	case known && !force && skill.Level > -1:
		skill.Level = max(skill.Level, old.Level)
		skill.MasterLevel = max(skill.MasterLevel, old.MasterLevel)
		if skill.Expiration != -1 {
			skill.Expiration = max(skill.Expiration, old.Expiration)
		}
	case !known && aranSkills[id]:
		i.send(showInfo("Effect/BasicEff.img/AranGetSkill"))
	}
	host.ChangeSkill(id, skill)
}

// Port of AbstractPlayerInteraction.java weakenAreaBoss.
func weakenAreaBoss(where Map, mob int32, message string) {
	for _, o := range where.Objects(Monsters) {
		if o.ID == mob {
			where.(MobWeakener).ApplyMobSkill(o.OID, mobSkillSeal, 1)
			where.(MobWeakener).ApplyMobSkill(o.OID, mobSkillEvasion, 2)
			where.Broadcast(serverNotice(6, message).Bytes())
			return
		}
	}
}

func (g *Guild) methods() methods {
	if g == nil {
		return nil
	}
	return methods{
		"getId":         {func() int32 { return g.ID }},
		"getCapacity":   {func() int32 { return g.Capacity }},
		"getAllianceId": {func() int32 { return g.AllianceID }},
		"gainGP":        {g.GainGP},
	}
}

func petMethods(p *Pet) methods {
	if p == nil {
		return nil
	}
	return methods{
		"getItemId":   {func() int32 { return p.ItemID }},
		"getName":     {func() string { return p.Name }},
		"getLevel":    {func() int8 { return p.Level }},
		"getTameness": {func() int32 { return p.Tameness }},
		"getFullness": {func() int32 { return p.Fullness }},
		"getPosition": {func() int16 { return p.Position }},
	}
}

// extraPlayerMethods are methods of client/Character.java. The first need no more than a
// Player.
func (i *interaction) extraPlayerMethods() methods {
	p := i.player()
	h := methods{
		"isMale":         {func() bool { return p.Gender() == 0 }},
		"isCygnus":       {func() bool { return character.Job(p.JobID()).IsCygnus() }},
		"countItem":      {func(id int32) int32 { return p.ItemQuantity(id, false) }},
		"haveItem":       {func(id int32) bool { return p.ItemQuantity(id, id < 2000000 && id != 0) > 0 }},
		"haveItemWithId": {p.HaveItemWithID},
		"haveItemEquipped": {func(id int32) bool {
			return p.ItemQuantity(id, true) > p.ItemQuantity(id, false)
		}},
		"canHold": {func(id int32) bool { return i.canHold(id, 1) }, i.canHold},
		"gainExp": {p.GainExp},
		"genericGuildMessage": {func(code int32) {
			w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
			w.WriteByteInt(int(code))
			i.send(w)
		}},
		// The status itself, unlike cm.getQuestStatus.
		"getQuestStatus": {func(id int32) int8 { return int8(p.QuestStatus(id)) }},
	}
	if host, ok := p.(Sheet); ok {
		h.extend(methods{
			"getHp":          {host.HP},
			"isAlive":        {func() bool { return host.HP() > 0 }},
			"getHair":        {host.Hair},
			"getFace":        {host.Face},
			"getRemainingSp": {host.RemainingSP},
			"gmLevel":        {host.GMLevel},
			"isGM":           {func() bool { return host.GMLevel() > 1 }},
			"getJobStyle":    {func() handle { return jobHandle(jobStyle(p.JobID(), host.Str() > host.Dex())) }},
		})
	}
	if host, ok := p.(Patient); ok {
		h["updateHp"] = []any{host.UpdateHP}
	}
	if host, ok := p.(PartySeeker); ok {
		h["isRecvPartySearchInviteEnabled"] = []any{host.PartySearch}
		h["toggleRecvPartySearchInvite"] = []any{func() bool {
			on := !host.PartySearch()
			host.SetPartySearch(on)
			return on
		}}
	}
	if host, ok := p.(DojoFighter); ok {
		h["getDojoPoints"], h["setDojoPoints"] = []any{host.DojoPoints}, []any{host.SetDojoPoints}
		h["addDojoPointsByMap"] = []any{func(mapID int32) int32 { return addDojoPoints(host, mapID, p.MapID()) }}
	}
	if host, ok := p.(TamenessGainer); ok {
		h["gainTameness"] = []any{host.GainTameness}
	}
	if host, ok := p.(JobChanger); ok {
		h["resetStats"] = []any{host.ResetStats}
	}
	if host, ok := p.(Skiller); ok {
		h["getSkillLevel"] = []any{func(id int32) int32 {
			skill, _ := host.Skill(id)
			return int32(skill.Level)
		}}
	}
	if host, ok := p.(LetterKeeper); ok {
		h.extend(methods{
			"gotPartyQuestItem": {func(mark string) bool { return strings.Contains(host.Letters(), mark) }},
			"setPartyQuestItemObtained": {func(mark string) {
				if letters := host.Letters(); !strings.Contains(letters, mark) {
					host.SetLetters(letters + mark)
				}
			}},
			"removePartyQuestItem": {func(mark string) { host.SetLetters(strings.Replace(host.Letters(), mark, "", 1)) }},
		})
	}
	if host, ok := p.(PetOwner); ok {
		h["getPet"] = []any{func(slot int32) methods {
			if slot < 0 {
				return nil
			}
			return petMethods(host.Pets()[slot])
		}}
		h["getNoPets"] = []any{func() int32 {
			n := int32(0)
			for _, pet := range host.Pets() {
				if pet != nil {
					n++
				}
			}
			return n
		}}
	}
	if host, ok := p.(Guilded); ok {
		h["getGuild"] = []any{func() methods { return host.Guild().methods() }}
		h["getGuildRank"] = []any{host.GuildRank}
		h["getGuildId"] = []any{func() int32 {
			if g := host.Guild(); g != nil {
				return g.ID
			}
			return 0
		}}
		// guildMessage sends a notice to the player's guild.
		// Port of AbstractPlayerInteraction.java guildMessage.
		if messenger, ok := p.(GuildMessenger); ok {
			h["guildMessage"] = []any{messenger.GuildMessage}
		}
	}
	if host, ok := p.(Friendly); ok {
		h["getBuddylist"] = []any{func() methods { return methods{"getCapacity": {host.BuddyCapacity}} }}
		h["setBuddyCapacity"] = []any{host.SetBuddyCapacity}
	}
	if host, ok := p.(Relative); ok {
		h["isMarried"], h["getPartnerId"] = []any{host.Married}, []any{host.PartnerID}
		h["getFamilyEntry"] = []any{func() methods {
			juniors, ok := host.FamilyJuniors()
			if !ok {
				return nil
			}
			return methods{"getJuniorCount": {func() int32 { return juniors }}}
		}}
	}
	if host, ok := p.(Rider); ok {
		h["getMount"] = []any{func() methods {
			level, ok := host.MountLevel()
			if !ok {
				return nil
			}
			return methods{"getLevel": {func() int32 { return level }}}
		}}
	}
	if host, ok := p.(CashHolder); ok {
		h["getCashShop"] = []any{func() methods {
			return methods{"getCash": {host.Cash}, "gainCash": {host.GainCash}}
		}}
	}
	if host, ok := p.(Traveler); ok {
		h["peekSavedLocation"] = []any{host.PeekSavedLocation}
	}
	if host, ok := p.(NPCTimer); ok {
		h["getNpcCooldown"] = []any{host.NPCCooldown}
		h["setNpcCooldown"] = []any{func(at int64) { p.SetNPCCooldown(time.UnixMilli(at)) }}
	}
	if host, ok := p.(Contender); ok {
		h["getTeam"], h["setChallenged"] = []any{host.Team}, []any{host.SetChallenged}
		// An ArenaFighter has the match itself, see pqPlayerMethods, which comes after.
		h["getAriantColiseum"] = []any{func() methods {
			if !host.InColiseum() {
				return nil
			}
			return notPorted([]string{"clearAriantRewardTier", "clearAriantScore", "getAriantRewardTier", "getAriantScore"})
		}}
	}
	return h
}

// addDojoPoints rewards the player, who is on the map where, for that dojo map.
// Port of client/Character.java addDojoPointsByMap.
func addDojoPoints(host DojoFighter, mapID, where int32) int32 {
	points := host.DojoPoints()
	if points >= 17000 {
		return 0
	}
	won := 1 + (mapID-1)/100%100/6
	if where < 925030100 || where > 925033804 { // not in a party
		won++
	}
	host.SetDojoPoints(points + won)
	return won
}

// jobStyle is client/Character.java getJobStyle: a pirate with more STR than DEX is a brawler.
func jobStyle(job int32, strong bool) int32 {
	opt := character.StyleDex
	if strong {
		opt = character.StyleStr
	}
	return int32(character.Job(job).Style(opt))
}

// extraMethods are methods of NPCConversationManager.java that need more than a Player.
func (cm *Conversation) extraMethods() methods {
	p, m := cm.player(), cm.manager
	h := methods{}
	if host, ok := p.(PartyHost); ok {
		h["isUsingOldPqNpcStyle"] = []any{func() bool { return m.Settings.OldPartyQuestNPCs && host.Party() != nil }}
		h["partyMembersInMap"] = []any{func() int32 { return cm.partyMembersInMap(host) }}
		h["cancelCPQLobby"] = []any{func() {
			for _, one := range host.Party().Members { // fails without a party, as in Java
				if one.Client == nil {
					continue
				}
				if member, ok := one.Client.Player.(Contender); ok {
					member.LeaveLobby()
				}
			}
		}}
	}
	if host, ok := p.(TamenessGainer); ok {
		h["gainTameness"] = []any{host.GainTameness} // NPCConversationManager has it
	}
	if host, ok := p.(Contender); ok {
		h["answerCPQChallenge"] = []any{host.AnswerChallenge}
	}
	if host, ok := p.(Sheet); ok {
		h["isCosmeticEquipped"] = []any{func(id int32) bool {
			if id < 30000 {
				return host.Face() == id
			}
			return host.Hair() == id
		}}
	}
	if host, ok := p.(Stylist); ok {
		h["setHair"] = []any{host.SetHair}
		h["setFace"] = []any{host.SetFace}
		h["setSkin"] = []any{host.SetSkin}
	}
	if host, ok := p.(JobChanger); ok {
		h["changeJobById"] = []any{host.ChangeJob}
		h["resetStats"] = []any{host.ResetStats}
		h["changeJob"] = []any{func(job jobRef) { host.ChangeJob(int32(*job.Job)) }}
	}
	if host, ok := p.(Shopper); ok {
		h["openShopNPC"] = []any{func(id int32) {
			if !host.OpenShop(id) && !host.OpenShop(defaultShop) {
				panic("there is no shop to open")
			}
		}}
	}
	if host, ok := p.(Guilded); ok {
		h["displayGuildRanks"] = []any{func() { cm.send(guildRanks(cm.npc, host.GuildRanks())) }}
	}
	if host, ok := p.(MasteryStudent); ok {
		h["getAvailableMasteryBooks"] = []any{func() array {
			var all array
			for _, id := range host.AvailableMasteryBooks() {
				all = append(all, id)
			}
			return all
		}}
		h["maxMastery"] = []any{host.MaxMastery}
	}
	if host, ok := p.(Merchant); ok {
		h["hasMerchant"], h["hasMerchantItems"] = []any{host.HasMerchant}, []any{host.HasMerchantItems}
		h["showFredrick"] = []any{host.ShowFredrick}
	}
	if host, ok := p.(MerchantOwner); ok {
		h["hasMerchant"] = []any{host.HasMerchant}
	}
	if host, ok := p.(LeafLogger); ok {
		h["logLeaf"] = []any{host.LogLeaf}
	}
	if host, ok := p.(Allianced); ok {
		h["canBeUsedAllianceName"] = []any{host.CanBeUsedAllianceName}
		h["createAlliance"] = []any{func(name string) any {
			a := host.CreateAlliance(name)
			if a == nil {
				return nil
			}
			return handle{nil, methods{
				"getId":       {func() int32 { return a.ID }},
				"getName":     {func() string { return a.Name }},
				"getCapacity": {func() int32 { return a.Capacity }},
			}}
		}}
		h["disbandAlliance"] = []any{func(_ any, allianceID int32) { host.DisbandAlliance(allianceID) } /* Java takes the client too */}
		h["getAllianceCapacity"] = []any{func() int32 {
			if a := host.Alliance(); a != nil {
				return a.Capacity
			}
			return 0
		}}
		h["upgradeAlliance"] = []any{host.UpgradeAlliance}
	}
	if host, ok := p.(WeddingHost); ok {
		h["sendMarriageWishlist"] = []any{host.SendMarriageWishlist}
		h["createMarriageWishlist"] = []any{host.CreateMarriageWishlist}
		h["sendMarriageGifts"] = []any{func(all list) { host.SendMarriageGifts(gifts(all)) }}
	}
	if host, ok := p.(CharacterLookup); ok {
		h["getChrById"] = []any{func(id int32) handle {
			c := host.GetClientByID(id)
			return cm.manager.character(c)
		}}
		h["getMapleCharacter"] = []any{func(name string) handle {
			c := host.GetClientByName(name)
			return cm.manager.character(c)
		}}
	}
	if host, ok := p.(Guest); ok {
		h["getPlayerNPCByScriptid"] = []any{func(id int32) methods { return host.PlayerNPC(id).methods() }}
		if sheet, ok := p.(Sheet); ok {
			h["canSpawnPlayerNpc"] = []any{func(mapID int32) bool {
				top := int32(200)
				if character.Job(p.JobID()).IsCygnus() {
					top = 120
				}
				return !m.Settings.PlayerNPCAutoDeploy && p.Level() >= top && sheet.GMLevel() <= 1 && !host.HasPlayerNPC(mapID)
			}}
		}
		h["getEvent"] = []any{func() methods {
			event := host.GMEvent()
			if event == nil {
				return nil
			}
			return methods{
				"getMapId": {event.MapID}, "getLimit": {event.Limit},
				"addLimit":   {func() { event.AddLimit(1) }},
				"minusLimit": {func() { event.AddLimit(-1) }},
			}
		}}
	}
	if host, ok := p.(GachaponPlayer); ok {
		h["doGachapon"] = []any{func() {
			itemID, tier, ok := host.RollGachapon(cm.npc)
			if !ok {
				panic("no gachapon at this NPC")
			}
			quantity := int16(1)
			if itemID/10000 == 200 { // ordinary potions come by the hundred
				quantity = 100
			}
			cm.gainItem(itemID, quantity, true, true, -1)
			cm.send(npcTalk(cm.npc, talkSay, fmt.Sprintf("You have obtained a #b#t%d##k.", itemID), buttonsNext, 0))
			if tier > 0 {
				host.AnnounceGachapon(cm.npc, itemID, int32(quantity))
			}
		}}
	}
	h.extend(cm.pqMethods())
	h.extend(cm.lastMethods())
	if names, ok := m.quests.(GameNames); ok {
		h["itemExists"] = []any{func(id int32) bool { return itemExists(names, id) }}
		h["getCosmeticItem"] = []any{func(id int32) int32 {
			if eyes, ok := p.(interface{ EyesOf(int32) int32 }); ok && !itemExists(names, id) {
				if own := eyes.EyesOf(id); own != 0 {
					return own
				}
			}
			return cosmeticItem(names, id)
		}}
		h["sendDefault"] = []any{func() {
			cm.send(npcTalk(cm.npc, talkSay, names.DefaultTalk(cm.npc), buttonsOk, 0))
		}}
	}
	if host, ok := p.(Guest); ok {
		h["divideTeams"] = []any{func() {
			if event := host.GMEvent(); event != nil {
				if contender, ok := p.(Contender); ok {
					contender.SetTeam(int8(event.Limit() % 2))
				}
			}
		}}
	}
	return h
}

// Port of NPCConversationManager.java partyMembersInMap. Without a party, it counts those
// who have none either.
func (cm *Conversation) partyMembersInMap(host PartyHost) int32 {
	where, ok := cm.player().(MapHost)
	if !ok {
		panic("this method is not ported yet")
	}
	partyID := func(p *Party) int32 {
		if p == nil {
			return -1
		}
		return p.ID
	}
	mine, n := partyID(host.Party()), int32(0)
	for _, c := range where.Map().Players() {
		if other, ok := c.Player.(PartyHost); ok && partyID(other.Party()) == mine {
			n++
		}
	}
	return n
}

func (n *PlayerNPC) methods() methods {
	if n == nil {
		return nil
	}
	return methods{
		"getName":           {func() string { return n.Name }},
		"getJob":            {func() int32 { return n.JobID }},
		"getWorldRank":      {func() int32 { return n.WorldRank }},
		"getWorldJobRank":   {func() int32 { return n.WorldJobRank }},
		"getOverallRank":    {func() int32 { return n.OverallRank }},
		"getOverallJobRank": {func() int32 { return n.OverallJobRank }},
	}
}

func itemExists(names GameNames, id int32) bool {
	_, exists := names.ItemName(id)
	return exists
}

// cosmeticItem returns a face or hair, or the one it is a color of, or -1 if neither exists.
// Port of NPCConversationManager.java getCosmeticItem.
func cosmeticItem(names GameNames, id int32) int32 {
	if itemExists(names, id) {
		return id
	}
	base := id / 10 * 10
	if id < 30000 {
		base = id/1000*1000 + id%100
	}
	if id != base && itemExists(names, base) {
		return base
	}
	return -1
}

// Port of net/server/guild/GuildPackets.java showGuildRanks.
func guildRanks(npc int32, guilds []GuildRanking) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x49)
	w.WriteInt(npc)
	w.WriteInt(int32(len(guilds)))
	for _, g := range guilds {
		w.WriteMapleString(g.Name)
		for _, n := range []int32{g.GP, g.Logo, g.LogoColor, g.LogoBG, g.LogoBGColor} {
			w.WriteInt(n)
		}
	}
	return w
}
