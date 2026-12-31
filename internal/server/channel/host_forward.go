package channel

import (
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// remoteTalk is what a script can ask of the player of another session, as otherPlayer and
// eventPlayer have it. Each method is carried out by the npcTalk of that player, on its
// goroutine. What changes the player says so, for the sake of the script that asks.
type remoteTalk struct {
	run func(changes bool, f func(*npcTalk))
}

// run carries f out on the other player's goroutine and waits for it.
func (o *otherPlayer) run(changes bool, f func(*npcTalk)) {
	if changes {
		o.changing()
	}
	get(o, func(t *npcTalk) struct{} { f(t); return struct{}{} })
}

var (
	_ script.Stylist          = remoteTalk{}
	_ script.Sheet            = remoteTalk{}
	_ script.JobChanger       = remoteTalk{}
	_ script.Skiller          = remoteTalk{}
	_ script.PetOwner         = remoteTalk{}
	_ script.TamenessGainer   = remoteTalk{}
	_ script.EquipSlotRemover = remoteTalk{}
	_ script.Rider            = remoteTalk{}
	_ script.Patient          = remoteTalk{}
	_ script.BuffHost         = remoteTalk{}
	_ script.SlotRemover      = remoteTalk{}
	_ script.InventoryHost    = remoteTalk{}
	_ script.EquipGiver       = remoteTalk{}
	_ script.MasteryStudent   = remoteTalk{}
	_ script.ItemUser         = remoteTalk{}
	_ script.Shopper          = remoteTalk{}
	_ script.LeafLogger       = remoteTalk{}
	_ script.CashHolder       = remoteTalk{}
	_ script.Merchant         = remoteTalk{}
	_ script.MerchantOwner    = remoteTalk{}
	_ script.Jailed           = remoteTalk{}
	_ script.NPCTimer         = remoteTalk{}
	_ script.Guilded          = remoteTalk{}
	_ script.GuildMessenger   = remoteTalk{}
	_ script.Friendly         = remoteTalk{}
	_ script.Relative         = remoteTalk{}
	_ script.RingBearer       = remoteTalk{}
	_ script.PartySeeker      = remoteTalk{}
	_ script.LetterKeeper     = remoteTalk{}
	_ script.Allianced        = remoteTalk{}
	_ script.WeddingHost      = remoteTalk{}

	_ script.PartyHost       = (*otherPlayer)(nil)
	_ script.CharacterLookup = (*otherPlayer)(nil)
	_ script.JobChanger      = (*otherPlayer)(nil)
	_ script.Skiller         = (*otherPlayer)(nil)
	_ script.PartyHost       = (*eventPlayer)(nil)
	_ script.CharacterLookup = (*eventPlayer)(nil)
	_ script.Guilded         = (*eventPlayer)(nil)
	_ script.Relative        = (*eventPlayer)(nil)
	_ script.Friendly        = (*eventPlayer)(nil)
	_ script.JobChanger      = (*eventPlayer)(nil)
)

// ask is for what only reads, and change for what changes the player.
func (r remoteTalk) ask(f func(*npcTalk))    { r.run(false, f) }
func (r remoteTalk) change(f func(*npcTalk)) { r.run(true, f) }

// ---- looks and sheet ----

func (r remoteTalk) SetHair(id int32) { r.change(func(t *npcTalk) { t.SetHair(id) }) }
func (r remoteTalk) SetFace(id int32) { r.change(func(t *npcTalk) { t.SetFace(id) }) }
func (r remoteTalk) SetSkin(id int32) { r.change(func(t *npcTalk) { t.SetSkin(id) }) }

func (r remoteTalk) read(f func(*npcTalk) int32) (v int32) {
	r.ask(func(t *npcTalk) { v = f(t) })
	return v
}

func (r remoteTalk) HP() int32          { return r.read((*npcTalk).HP) }
func (r remoteTalk) Str() int32         { return r.read((*npcTalk).Str) }
func (r remoteTalk) Dex() int32         { return r.read((*npcTalk).Dex) }
func (r remoteTalk) Int() int32         { return r.read((*npcTalk).Int) }
func (r remoteTalk) Hair() int32        { return r.read((*npcTalk).Hair) }
func (r remoteTalk) Face() int32        { return r.read((*npcTalk).Face) }
func (r remoteTalk) RemainingSP() int32 { return r.read((*npcTalk).RemainingSP) }
func (r remoteTalk) GMLevel() int32     { return r.read((*npcTalk).GMLevel) }

// ---- character ----

func (r remoteTalk) ChangeJob(id int32) { r.change(func(t *npcTalk) { t.ChangeJob(id) }) }
func (r remoteTalk) ResetStats()        { r.change((*npcTalk).ResetStats) }

func (r remoteTalk) Skill(id int32) (skill script.Skill, known bool) {
	r.ask(func(t *npcTalk) { skill, known = t.Skill(id) })
	return skill, known
}

func (r remoteTalk) ChangeSkill(id int32, skill script.Skill) {
	r.change(func(t *npcTalk) { t.ChangeSkill(id, skill) })
}

func (r remoteTalk) Pets() (pets [3]*script.Pet) {
	r.ask(func(t *npcTalk) { pets = t.Pets() })
	return pets
}

func (r remoteTalk) EvolvingPet(quest int32) (slot int32) {
	r.ask(func(t *npcTalk) { slot = t.EvolvingPet(quest) })
	return slot
}

func (r remoteTalk) LevelToEvolve(slot int32) (level int32) {
	r.ask(func(t *npcTalk) { level = t.LevelToEvolve(slot) })
	return level
}

func (r remoteTalk) EvolutionOf(slot int32) (id int32) {
	r.ask(func(t *npcTalk) { id = t.EvolutionOf(slot) })
	return id
}

func (r remoteTalk) DriedPets() (pets []script.Pet) {
	r.ask(func(t *npcTalk) { pets = t.DriedPets() })
	return pets
}

func (r remoteTalk) EvolvePet(old script.Pet, id int32, life time.Duration) (ok bool) {
	r.change(func(t *npcTalk) { ok = t.EvolvePet(old, id, life) })
	return ok
}

func (r remoteTalk) GainTameness(n int32) { r.change(func(t *npcTalk) { t.GainTameness(n) }) }

func (r remoteTalk) RemoveEquipFromSlot(slot int16) {
	r.change(func(t *npcTalk) { t.RemoveEquipFromSlot(slot) })
}

func (r remoteTalk) MountLevel() (level int32, ok bool) {
	r.ask(func(t *npcTalk) { level, ok = t.MountLevel() })
	return level, ok
}

func (r remoteTalk) UpdateHP(hp int32) { r.change(func(t *npcTalk) { t.UpdateHP(hp) }) }

func (r remoteTalk) BuffSource(stat int64) (source int32) {
	r.ask(func(t *npcTalk) { source = t.BuffSource(stat) })
	return source
}

func (r remoteTalk) RemoveFromSlot(kind character.InventoryType, slot, quantity int16, fromDrop bool) {
	r.change(func(t *npcTalk) { t.RemoveFromSlot(kind, slot, quantity, fromDrop) })
}

func (r remoteTalk) Slots(kind character.InventoryType) (used, limit int32) {
	r.ask(func(t *npcTalk) { used, limit = t.Slots(kind) })
	return used, limit
}

func (r remoteTalk) GainAndEquip(itemID int32, slot int16) {
	r.change(func(t *npcTalk) { t.GainAndEquip(itemID, slot) })
}

func (r remoteTalk) AvailableMasteryBooks() (books []int32) {
	r.ask(func(t *npcTalk) { books = t.AvailableMasteryBooks() })
	return books
}

func (r remoteTalk) MaxMastery()         { r.change((*npcTalk).MaxMastery) }
func (r remoteTalk) UseItem(id int32)    { r.change(func(t *npcTalk) { t.UseItem(id) }) }
func (r remoteTalk) CancelItem(id int32) { r.change(func(t *npcTalk) { t.CancelItem(id) }) }

// ---- economy ----

func (r remoteTalk) OpenShop(id int32) (ok bool) {
	r.ask(func(t *npcTalk) { ok = t.OpenShop(id) })
	return ok
}

func (r remoteTalk) LogLeaf(prize string) { r.ask(func(t *npcTalk) { t.LogLeaf(prize) }) }

func (r remoteTalk) Cash(kind int32) (v int32) {
	r.ask(func(t *npcTalk) { v = t.Cash(kind) })
	return v
}

func (r remoteTalk) GainCash(kind, amount int32) {
	r.change(func(t *npcTalk) { t.GainCash(kind, amount) })
}

func (r remoteTalk) HasMerchant() (ok bool) {
	r.ask(func(t *npcTalk) { ok = t.HasMerchant() })
	return ok
}

func (r remoteTalk) HasMerchantItems() (ok bool) {
	r.ask(func(t *npcTalk) { ok = t.HasMerchantItems() })
	return ok
}

func (r remoteTalk) ShowFredrick() { r.ask((*npcTalk).ShowFredrick) }

func (r remoteTalk) JailTimeLeft() (ms int64) {
	r.ask(func(t *npcTalk) { ms = t.JailTimeLeft() })
	return ms
}

func (r remoteTalk) NPCCooldown() (ms int64) {
	r.ask(func(t *npcTalk) { ms = t.NPCCooldown() })
	return ms
}

// ---- social ----

func (r remoteTalk) Guild() (g *script.Guild) {
	r.ask(func(t *npcTalk) { g = t.Guild() })
	if g != nil {
		gain := g.GainGP // it belongs to the player too
		g.GainGP = func(points int32) { r.change(func(*npcTalk) { gain(points) }) }
	}
	return g
}

func (r remoteTalk) GuildRank() int32 { return r.read((*npcTalk).GuildRank) }

func (r remoteTalk) GuildRanks() (all []script.GuildRanking) {
	r.ask(func(t *npcTalk) { all = t.GuildRanks() })
	return all
}

func (r remoteTalk) GuildMessage(kind int32, message string) {
	r.ask(func(t *npcTalk) { t.GuildMessage(kind, message) })
}

func (r remoteTalk) BuddyCapacity() int32 { return r.read((*npcTalk).BuddyCapacity) }

func (r remoteTalk) SetBuddyCapacity(n int32) {
	r.change(func(t *npcTalk) { t.SetBuddyCapacity(n) })
}

func (r remoteTalk) Married() (ok bool) {
	r.ask(func(t *npcTalk) { ok = t.Married() })
	return ok
}

func (r remoteTalk) PartnerID() int32 { return r.read((*npcTalk).PartnerID) }

func (r remoteTalk) FamilyJuniors() (n int32, inFamily bool) {
	r.ask(func(t *npcTalk) { n, inFamily = t.FamilyJuniors() })
	return n, inFamily
}

func (r remoteTalk) UnclaimedGifts() (gifts []*character.Item) {
	r.ask(func(t *npcTalk) { gifts = t.UnclaimedGifts() })
	return gifts
}

func (r remoteTalk) GiveMarriageRings(partner *script.Client, ringID int32) {
	r.change(func(t *npcTalk) { t.GiveMarriageRings(partner, ringID) })
}

func (r remoteTalk) BreakMarriageRing(itemID int32) {
	r.change(func(t *npcTalk) { t.BreakMarriageRing(itemID) })
}

func (r remoteTalk) PartySearch() (on bool) {
	r.ask(func(t *npcTalk) { on = t.PartySearch() })
	return on
}

func (r remoteTalk) SetPartySearch(on bool) { r.change(func(t *npcTalk) { t.SetPartySearch(on) }) }

func (r remoteTalk) Letters() (s string) {
	r.ask(func(t *npcTalk) { s = t.Letters() })
	return s
}

func (r remoteTalk) SetLetters(s string) { r.change(func(t *npcTalk) { t.SetLetters(s) }) }

func (r remoteTalk) Alliance() (a *script.Alliance) {
	r.ask(func(t *npcTalk) { a = t.Alliance() })
	return a
}

func (r remoteTalk) CanBeUsedAllianceName(name string) (ok bool) {
	r.ask(func(t *npcTalk) { ok = t.CanBeUsedAllianceName(name) })
	return ok
}

func (r remoteTalk) CreateAlliance(name string) (a *script.Alliance) {
	r.change(func(t *npcTalk) { a = t.CreateAlliance(name) })
	return a
}

func (r remoteTalk) DisbandAlliance(id int32) {
	r.change(func(t *npcTalk) { t.DisbandAlliance(id) })
}

func (r remoteTalk) UpgradeAlliance() { r.change((*npcTalk).UpgradeAlliance) }

func (r remoteTalk) SendMarriageWishlist(groom bool) {
	r.ask(func(t *npcTalk) { t.SendMarriageWishlist(groom) })
}

func (r remoteTalk) CreateMarriageWishlist() (ok bool) {
	r.change(func(t *npcTalk) { ok = t.CreateMarriageWishlist() })
	return ok
}

func (r remoteTalk) SendMarriageGifts(gifts []*character.Item) {
	r.ask(func(t *npcTalk) { t.SendMarriageGifts(gifts) })
}

// ---- the last of the script API ----

func (r remoteTalk) CanHoldAllAfterRemoving(add, remove []script.ItemStack) (ok bool) {
	r.ask(func(t *npcTalk) { ok = t.CanHoldAllAfterRemoving(add, remove) })
	return ok
}

func (r remoteTalk) RecordQuest(quest int32) { r.change(func(t *npcTalk) { t.RecordQuest(quest) }) }

func (r remoteTalk) QuestCustomData(quest int32) (data *string) {
	r.ask(func(t *npcTalk) { data = t.QuestCustomData(quest) })
	return data
}

func (r remoteTalk) SetQuestCustomData(quest int32, data *string) {
	r.change(func(t *npcTalk) { t.SetQuestCustomData(quest, data) })
}

func (r remoteTalk) HasItemEffect(item int32) (ok bool) {
	r.ask(func(t *npcTalk) { ok = t.HasItemEffect(item) })
	return ok
}

func (r remoteTalk) ApplyItemEffect(item int32) (ok bool) {
	r.change(func(t *npcTalk) { ok = t.ApplyItemEffect(item) })
	return ok
}

func (r remoteTalk) ApplySkillEffect(skill, level int32) {
	r.change(func(t *npcTalk) { t.ApplySkillEffect(skill, level) })
}
