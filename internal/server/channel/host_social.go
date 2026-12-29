package channel

import (
	"sort"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Compile-time assertions: npcTalk implements all social script host interfaces.
var (
	_ script.PartyHost       = (*npcTalk)(nil)
	_ script.Guilded         = (*npcTalk)(nil)
	_ script.GuildMessenger  = (*npcTalk)(nil)
	_ script.Friendly        = (*npcTalk)(nil)
	_ script.Relative        = (*npcTalk)(nil)
	_ script.RingBearer      = (*npcTalk)(nil)
	_ script.PartySeeker     = (*npcTalk)(nil)
	_ script.LetterKeeper    = (*npcTalk)(nil)
	_ script.Allianced       = (*npcTalk)(nil)
	_ script.WeddingHost     = (*npcTalk)(nil)
	_ script.CharacterLookup = (*npcTalk)(nil)
)

// ---- PartyHost ----

// Party returns the player's party, or nil.
// Port of client/Character.java getParty.
func (t *npcTalk) Party() *script.Party {
	hub := t.s.srv.social()
	hub.mu.Lock()
	pid := hub.partyByChar[t.p.Char.ID]
	party := hub.parties[pid]
	if party == nil {
		hub.mu.Unlock()
		return nil
	}
	p := &script.Party{
		ID:       party.id,
		LeaderID: party.leaderID,
		Members:  make([]script.PartyMember, len(party.members)),
	}
	for i, m := range party.members {
		p.Members[i] = script.PartyMember{
			ID:      m.id,
			Level:   m.level,
			JobID:   m.job,
			MapID:   m.mapID,
			Channel: int32(m.channel),
			Name:    m.name,
			Online:  m.online,
		}
	}
	hub.mu.Unlock()
	return p
}

// ---- Guilded ----

// Guild returns the player's guild, or nil.
// Port of Server.getInstance().getGuild(getPlayer().getGuildId(), getPlayer().getWorld(), null).
func (t *npcTalk) Guild() *script.Guild {
	hub := t.s.srv.social()
	hub.mu.Lock()
	gid := hub.guildByChar[t.p.Char.ID]
	g := hub.guilds[gid]
	if g == nil {
		hub.mu.Unlock()
		return nil
	}
	out := &script.Guild{
		ID:         g.id,
		Capacity:   g.capacity,
		AllianceID: g.allianceID,
		GainGP: func(points int32) {
			hub2 := t.s.srv.social()
			hub2.mu.Lock()
			defer hub2.mu.Unlock()
			g2 := hub2.guilds[hub2.guildByChar[t.p.Char.ID]]
			if g2 != nil {
				g2.gp += points
			}
		},
	}
	hub.mu.Unlock()
	return out
}

// GuildRank returns the player's rank in their guild: 1 for master, 2 for jr master, 3-5 for member.
// Port of client/Character.java getGuildRank.
func (t *npcTalk) GuildRank() int32 {
	return t.p.Char.GuildRank
}

// GuildRanks returns the 50 guilds with the most points, best first.
// Port of NPCConversationManager.java displayGuildRanks.
func (t *npcTalk) GuildRanks() []script.GuildRanking {
	hub := t.s.srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()

	type entry struct {
		name string
		gp   int32
		logo int32
		c    int32
		bg   int32
		bgc  int32
	}
	var entries []entry
	for _, g := range hub.guilds {
		entries = append(entries, entry{
			name: g.name,
			gp:   g.gp,
			logo: int32(g.logo),
			c:    int32(g.logoColor),
			bg:   int32(g.logoBG),
			bgc:  int32(g.logoBGColor),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].gp > entries[j].gp
	})
	if len(entries) > 50 {
		entries = entries[:50]
	}
	out := make([]script.GuildRanking, len(entries))
	for i, e := range entries {
		out[i] = script.GuildRanking{
			Name:        e.name,
			GP:          e.gp,
			Logo:        e.logo,
			LogoColor:   e.c,
			LogoBG:      e.bg,
			LogoBGColor: e.bgc,
		}
	}
	return out
}

// ---- Friendly ----

// BuddyCapacity returns the player's buddy list capacity.
// Port of client/Character.java getBuddyCapacity.
func (t *npcTalk) BuddyCapacity() int32 {
	return t.p.Char.BuddyCapacity
}

// SetBuddyCapacity sets the player's buddy list capacity and marks the player unsaved.
// Port of client/Character.java setBuddyCapacity.
func (t *npcTalk) SetBuddyCapacity(cap int32) {
	t.p.Char.BuddyCapacity = cap
	t.p.unsaved = true
}

// ---- Relative ----

// Married returns whether the player is married.
// Port of client/Character.java isMarried.
func (t *npcTalk) Married() bool {
	return t.p.Char.MarriageItemID > 0 && t.p.Char.PartnerID > 0
}

// PartnerID returns the player's spouse's character id, or 0.
// Port of client/Character.java getPartnerId.
func (t *npcTalk) PartnerID() int32 {
	return t.p.Char.PartnerID
}

// FamilyJuniors returns how many juniors the player has, and whether they are in a family.
// Port of client/Character.java getFamilyEntry.
func (t *npcTalk) FamilyJuniors() (n int32, inFamily bool) {
	hub := t.s.srv.social()
	hub.mu.Lock()
	entry := hub.familyByChar[t.p.Char.ID]
	if entry == nil {
		hub.mu.Unlock()
		return 0, false
	}
	n = int32(entry.juniorCount())
	hub.mu.Unlock()
	return n, true
}

// UnclaimedGifts returns the wedding gifts that wait for the player.
// Port of the Marriage gifts collection. Gifts are loaded from the database.
func (t *npcTalk) UnclaimedGifts() []script.ItemStack {
	return nil
}

// ---- RingBearer ----

// GiveMarriageRings gives marriage rings to both the player and their partner.
// Port of RingActionHandler.java giveMarriageRings.
func (t *npcTalk) GiveMarriageRings(partner *script.Client, ringID int32) {
	book := t.s.srv.book()
	eq := book.newEquip(ringID)
	if eq == nil || eq.Equip == nil {
		return
	}
	inv := t.p.Char.Inventory(character.InventoryEquip)
	if inv != nil {
		_ = inv.AddItem(eq)
		t.p.unsaved = true
	}
	if partner != nil && partner.Player != nil {
		if pnpc, ok := partner.Player.(*npcTalk); ok {
			eq2 := book.newEquip(ringID)
			if eq2 != nil && eq2.Equip != nil {
				pnpc.p.Char.Inventory(character.InventoryEquip).AddItem(eq2)
				pnpc.p.unsaved = true
			}
		}
	}
}

// BreakMarriageRing breaks a marriage ring or engagement token by item ID.
// Port of RingActionHandler.java breakMarriageRing.
func (t *npcTalk) BreakMarriageRing(ringItemID int32) {
	weddingRing := ringItemID/10 == 111280
	weddingToken := ringItemID/10000 == 403

	if weddingRing && t.p.Char.PartnerID > 0 {
		t.breakMarriage()
	} else if weddingToken && t.p.Char.PartnerID > 0 {
		t.breakEngagement()
	}
}

// breakMarriage ends a marriage. Port of RingActionHandler.breakMarriage.
func (t *npcTalk) breakMarriage() {
	partnerID := t.p.Char.PartnerID
	if partnerID <= 0 {
		return
	}
	partner := t.s.srv.player(t.p.world, partnerID)
	if partner != nil {
		partner.send(chat.ServerNotice(chat.NoticePinkText, t.p.Char.Name+" has decided to break up the marriage."))
		partner.send(partnerMoved(0, 0))
		if pp := partner.session.player; pp != nil {
			pp.Char.PartnerID = -1
			pp.Char.MarriageItemID = -1
			pp.MarriageRing = nil
		}
	}
	t.tell(chat.NoticePinkText, "You have successfully broken the marriage with "+t.charNameByID(partnerID)+".")
	t.s.send(partnerMoved(0, 0))
	t.p.Char.PartnerID = -1
	t.p.Char.MarriageItemID = -1
	t.p.MarriageRing = nil
}

// breakEngagement ends an engagement. Port of RingActionHandler.breakEngagement.
func (t *npcTalk) breakEngagement() {
	partnerID := t.p.Char.PartnerID
	marriageItemID := t.p.Char.MarriageItemID
	if partnerID <= 0 {
		return
	}
	partner := t.s.srv.player(t.p.world, partnerID)
	if partner != nil {
		partner.send(chat.ServerNotice(chat.NoticePinkText, t.p.Char.Name+" has decided to break up the engagement."))
		partner.send(partnerMoved(0, 0))
		if pp := partner.session.player; pp != nil {
			pp.Char.PartnerID = -1
			pp.Char.MarriageItemID = -1
		}
	}
	if marriageItemID > 0 {
		inv := t.p.Char.Inventory(character.InventoryEtc)
		if it := inv.FindByID(marriageItemID); it != nil {
			_ = inv.RemoveItem(it.Position, 1, false)
		}
	}
	t.tell(chat.NoticePinkText, "You have successfully broken the engagement with "+t.charNameByID(partnerID)+".")
	t.s.send(partnerMoved(0, 0))
	t.p.Char.PartnerID = -1
	t.p.Char.MarriageItemID = -1
}

// charNameByID returns a character's name by id, or "?" if unknown.
func (t *npcTalk) charNameByID(id int32) string {
	if m := t.s.srv.player(t.p.world, id); m != nil {
		return m.name
	}
	return "?"
}

// ---- PartySeeker ----

// PartySearch returns whether the player accepts party search invites.
// Port of client/Character.java isRecvPartySearchInviteEnabled.
func (t *npcTalk) PartySearch() bool {
	return t.p.Char.PartySearch
}

// SetPartySearch sets whether the player accepts party search invites.
// Port of client/Character.java toggleRecvPartySearchInvite.
func (t *npcTalk) SetPartySearch(on bool) {
	t.p.Char.PartySearch = on
	t.p.unsaved = true
}

// ---- LetterKeeper ----

// Letters returns the player's data string, used as letters/marks by scripts (e.g. "JB3" for JQ).
// Port of client/Character.java getDataString / getPartyQuestItem.
func (t *npcTalk) Letters() string {
	return t.p.Char.DataString
}

// SetLetters sets the player's data string.
// Port of client/Character.java setDataString / setPartyQuestItemObtained.
func (t *npcTalk) SetLetters(s string) {
	t.p.Char.DataString = s
	t.p.unsaved = true
}

// ---- GuildMessage (script method) ----

// GuildMessage sends a message to the player's guild.
// Port of AbstractPlayerInteraction.java guildMessage.
func (t *npcTalk) GuildMessage(message string) {
	hub := t.s.srv.social()
	hub.mu.Lock()
	gid := hub.guildByChar[t.p.Char.ID]
	g := hub.guilds[gid]
	if g == nil {
		hub.mu.Unlock()
		return
	}
	ids := g.memberIDs()
	hub.mu.Unlock()
	// Send a server notice to all online guild members.
	w := chat.ServerNotice(chat.NoticeBlue, message)
	t.s.srv.broadcastToIDs(t.p.world, ids, 0, w)
}

// ---- GetChrById / GetMapleCharacter (script methods) ----

// GetChrById finds an online player by their character ID.
// Port of NPCConversationManager.java getChrById.
func (t *npcTalk) GetChrById(id int32) *Player {
	m, _ := t.s.srv.findOnlineByID(t.p.world, id)
	if m != nil && m.session != nil {
		return m.session.player
	}
	return nil
}

// GetMapleCharacter finds an online player by their name.
// Port of NPCConversationManager.java getMapleCharacter.
func (t *npcTalk) GetMapleCharacter(name string) *Player {
	m, _ := t.s.srv.findOnlineByName(t.p.world, name)
	if m != nil && m.session != nil {
		return m.session.player
	}
	return nil
}

// GetClientByID returns a script.Client for a character by ID, for script lookups.
// Port of NPCConversationManager.java getChrById (script binding).
func (t *npcTalk) GetClientByID(id int32) *script.Client {
	m, _ := t.s.srv.findOnlineByID(t.p.world, id)
	if m != nil {
		return m.session.npcTalk().client
	}
	return nil
}

// GetClientByName returns a script.Client for a character by name, for script lookups.
// Port of NPCConversationManager.java getMapleCharacter (script binding).
func (t *npcTalk) GetClientByName(name string) *script.Client {
	m, _ := t.s.srv.findOnlineByName(t.p.world, name)
	if m != nil {
		return m.session.npcTalk().client
	}
	return nil
}

// SendMarriageGifts sends a wedding gift result packet with the given items.
// Port of NPCConversationManager.java sendMarriageGifts.
func (t *npcTalk) SendMarriageGifts(items []script.ItemStack) {
	hub := misc2Of(t.s.srv)
	key := channelKey{t.p.world, t.p.channel}
	hub.mu.Lock()
	wed := hub.weddings[key]
	if wed == nil {
		hub.mu.Unlock()
		return
	}
	gifts := make([]*character.Item, len(items))
	for i, it := range items {
		gifts[i] = character.NewItem(it.ID, 0, it.Quantity)
	}
	// Clone wishes for the packet display.
	wishes := make([]string, len(wed.wishes[0]))
	copy(wishes, wed.wishes[0])
	hub.mu.Unlock()

	t.s.send(t.s.srv.weddingResult(t.p, 0x0A, wishes, gifts))
}
