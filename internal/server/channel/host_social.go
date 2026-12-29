package channel

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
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
	return t.s.srv.scriptParty(t.p.Char.ID, t.p.world, t.p.channel, t.s.clientOf)
}

// scriptParty is the party of a character as a script has it. The members that are on the
// channel have the client that client gives, on whose goroutine this has to be called.
// Port of net/server/world/PartyCharacter.java getPlayer.
func (srv *Server) scriptParty(charID int32, world, channel int, client func(*member) *script.Client) *script.Party {
	hub := srv.social()
	hub.mu.Lock()
	party := hub.parties[hub.partyByChar[charID]]
	if party == nil {
		hub.mu.Unlock()
		return nil
	}
	out := &script.Party{ID: party.id, LeaderID: party.leaderID, Members: make([]script.PartyMember, len(party.members))}
	for i, m := range party.members {
		out.Members[i] = script.PartyMember{ID: m.id, Level: m.level, JobID: m.job, MapID: m.mapID,
			Channel: int32(m.channel), Name: m.name, Online: m.online}
	}
	hub.mu.Unlock()
	for i := range out.Members {
		one := &out.Members[i]
		online, view := srv.findOnlineByID(world, one.ID)
		if !one.Online || online == nil {
			continue
		}
		one.MapID = view.mapID // the party hears of maps late
		if online.channel == channel {
			one.Client = client(online)
		}
	}
	return out
}

// ---- Guilded ----

// Guild returns the player's guild, or nil.
// Port of Server.getInstance().getGuild(getPlayer().getGuildId(), getPlayer().getWorld(), null).
func (t *npcTalk) Guild() *script.Guild {
	hub := t.s.srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	g := hub.guilds[hub.guildByChar[t.p.Char.ID]]
	if g == nil {
		return nil
	}
	id := g.id
	return &script.Guild{ID: id, Capacity: g.capacity, AllianceID: g.allianceID,
		GainGP: func(points int32) { t.gainGP(id, points) }}
}

// gainGP gives a guild points. Port of net/server/guild/Guild.java gainGP.
func (t *npcTalk) gainGP(guildID, points int32) {
	t.changing()
	srv := t.s.srv
	hub := srv.social()
	hub.mu.Lock()
	g := hub.guilds[guildID]
	if g == nil {
		hub.mu.Unlock()
		return
	}
	g.gp += points
	gp, members := g.gp, g.memberIDs()
	hub.mu.Unlock()
	if db := srv.socialDB(); db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		if _, err := db.sql.ExecContext(ctx, "UPDATE guilds SET GP = ? WHERE guildid = ?", gp, guildID); err != nil {
			t.s.log.Error("could not save guild points", "guild", guildID, "err", err)
		}
	}
	update := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	update.WriteByteInt(0x48)
	update.WriteInt(guildID)
	update.WriteInt(gp)
	srv.broadcastToIDs(t.p.world, members, 0, update)
	gained := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO) // getGPMessage
	gained.WriteByteInt(6)
	gained.WriteInt(points)
	srv.broadcastToIDs(t.p.world, members, 0, gained)
}

// GuildRank returns the player's rank in their guild: 1 for master, 2 for jr master, 3-5 for member.
// Port of client/Character.java getGuildRank.
func (t *npcTalk) GuildRank() int32 {
	return t.p.Char.GuildRank
}

// guildRanking reads the guilds with the most points from the database.
func (d *DB) guildRanking(ctx context.Context) (all []script.GuildRanking, err error) {
	rows, err := d.sql.QueryContext(ctx,
		"SELECT name, GP, logoBG, logoBGColor, logo, logoColor FROM guilds ORDER BY GP DESC LIMIT 50")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var g script.GuildRanking
		if err := rows.Scan(&g.Name, &g.GP, &g.LogoBG, &g.LogoBGColor, &g.Logo, &g.LogoColor); err != nil {
			return nil, err
		}
		all = append(all, g)
	}
	return all, rows.Err()
}

// GuildRanks returns the 50 guilds with the most points, best first.
// Port of net/server/guild/Guild.java displayGuildRanks. Without a database they are those
// that the server knows of.
func (t *npcTalk) GuildRanks() []script.GuildRanking {
	if db := t.s.srv.socialDB(); db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		all, err := db.guildRanking(ctx)
		if err != nil {
			panic(fmt.Sprintf("could not rank the guilds: %v", err))
		}
		return all
	}
	hub := t.s.srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	var all []script.GuildRanking
	for _, g := range hub.guilds {
		all = append(all, script.GuildRanking{Name: g.name, GP: g.gp, Logo: int32(g.logo),
			LogoColor: int32(g.logoColor), LogoBG: int32(g.logoBG), LogoBGColor: int32(g.logoBGColor)})
	}
	slices.SortFunc(all, func(a, b script.GuildRanking) int {
		return cmp.Or(cmp.Compare(b.GP, a.GP), cmp.Compare(a.Name, b.Name))
	})
	return all[:min(len(all), 50)]
}

// ---- GuildMessenger ----

// GuildMessage sends a notice to the player's guild.
// Port of scripting/AbstractPlayerInteraction.java guildMessage.
func (t *npcTalk) GuildMessage(kind int32, message string) {
	hub := t.s.srv.social()
	hub.mu.Lock()
	g := hub.guilds[hub.guildByChar[t.p.Char.ID]]
	if g == nil {
		hub.mu.Unlock()
		return
	}
	ids := g.memberIDs()
	hub.mu.Unlock()
	t.s.srv.broadcastToIDs(t.p.world, ids, 0, chat.ServerNotice(chat.NoticeType(kind), message))
}

// ---- Friendly ----

// BuddyCapacity returns the player's buddy list capacity.
// Port of client/Character.java getBuddyCapacity.
func (t *npcTalk) BuddyCapacity() int32 {
	return t.p.Char.BuddyCapacity
}

// SetBuddyCapacity sets the player's buddy list capacity and tells the client.
// Port of client/Character.java setBuddyCapacity and PacketCreator.java
// updateBuddyCapacity.
func (t *npcTalk) SetBuddyCapacity(capacity int32) {
	t.changing()
	t.p.Char.BuddyCapacity = capacity
	t.p.unsaved = true
	w := packet.NewOpcodeWriter(opcodes.Send_BUDDYLIST)
	w.WriteByteInt(0x15)
	w.WriteByteInt(int(capacity))
	t.s.send(w)
}

// ---- Relative ----

// Married returns whether the player is married.
// Port of client/Character.java isMarried.
func (t *npcTalk) Married() bool {
	return t.p.MarriageRing != nil && t.p.Char.PartnerID > 0
}

// PartnerID returns the character id of the player's spouse or fiancee, or -1.
// Port of client/Character.java getPartnerId.
func (t *npcTalk) PartnerID() int32 {
	return t.p.Char.PartnerID
}

// FamilyJuniors returns how many juniors the player has, and whether they are in a family.
// Port of client/Character.java getFamilyEntry.
func (t *npcTalk) FamilyJuniors() (n int32, inFamily bool) {
	hub := t.s.srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	entry := hub.familyByChar[t.p.Char.ID]
	if entry == nil {
		return 0, false
	}
	return int32(entry.juniorCount()), true
}

// giftKeeper has the wedding gifts that characters have not collected.
type giftKeeper interface {
	MarriageGifts(ctx context.Context, characterID int32) ([]*character.Item, error)
}

// MarriageGifts is server/life/Marriage.java loadGiftItemsFromDb.
func (d *DB) MarriageGifts(ctx context.Context, characterID int32) ([]*character.Item, error) {
	return loadStoreItems(ctx, d.sql, character.StoreMarriageGifts, characterID)
}

// UnclaimedGifts returns the wedding gifts that wait for the player.
// Port of scripting/AbstractPlayerInteraction.java getUnclaimedMarriageGifts.
func (t *npcTalk) UnclaimedGifts() []*character.Item {
	store, ok := t.s.srv.store.(giftKeeper)
	if !ok {
		panic("there is nowhere that wedding gifts are kept")
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	gifts, err := store.MarriageGifts(ctx, t.p.Char.ID)
	if err != nil {
		panic(fmt.Sprintf("could not load the wedding gifts of %d: %v", t.p.Char.ID, err))
	}
	return gifts
}

// SendMarriageGifts shows the player wedding gifts.
// Port of NPCConversationManager.java sendMarriageGifts.
func (t *npcTalk) SendMarriageGifts(gifts []*character.Item) {
	t.s.send(t.s.srv.weddingResult(t.p, giftsOfWishlist, nil, gifts))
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
// Port of client/Character.java getDataString.
func (t *npcTalk) Letters() string {
	return t.p.Char.DataString
}

// SetLetters sets the player's data string.
// Port of client/Character.java setDataString.
func (t *npcTalk) SetLetters(s string) {
	t.changing()
	t.p.Char.DataString = s
	t.p.unsaved = true
}

// ---- CharacterLookup ----

// onChannel is a player of the script player's channel, as the script has it, or nil.
func (t *npcTalk) onChannel(m *member) *script.Client {
	if m == nil || m.channel != t.p.channel {
		return nil
	}
	return t.s.clientOf(m)
}

// GetClientByID returns the character of the channel with that id, or nil.
// Port of NPCConversationManager.java getChrById.
func (t *npcTalk) GetClientByID(id int32) *script.Client {
	m, _ := t.s.srv.findOnlineByID(t.p.world, id)
	return t.onChannel(m)
}

// GetClientByName returns the character of the channel with that name, or nil.
// Port of NPCConversationManager.java getMapleCharacter.
func (t *npcTalk) GetClientByName(name string) *script.Client {
	m, _ := t.s.srv.findOnlineByName(t.p.world, name)
	return t.onChannel(m)
}
