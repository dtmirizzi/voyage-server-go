package channel

import (
	"context"
	"slices"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// What the scripts that marry, level up, rename and run guilds change of a player.

var (
	_ script.Newlywed       = (*npcTalk)(nil)
	_ script.Newlywed       = remoteTalk{}
	_ script.LevelUpper     = (*npcTalk)(nil)
	_ script.Renamer        = (*npcTalk)(nil)
	_ script.Chalker        = (*npcTalk)(nil)
	_ script.AllianceMember = (*npcTalk)(nil)
	_ script.GuildMaster    = (*npcTalk)(nil)
	_ script.PartyQuester   = (*npcTalk)(nil)
	_ script.VoteHolder     = (*npcTalk)(nil)
	_ script.ItemLocator    = (*npcTalk)(nil)
	_ script.InventoryHost  = (*npcTalk)(nil)
)

// ---- Newlywed ----

// IsMarried is client/Character.java isMarried.
func (t *npcTalk) IsMarried() bool { return t.p.married() }

// MarriageRing is client/Character.java getMarriageRing.
func (t *npcTalk) MarriageRing() (itemID int32, equipped, ok bool) {
	r := t.p.MarriageRing
	if t.p.Char.PartnerID <= 0 || r == nil {
		return 0, false, false
	}
	return r.ItemID, r.Worn, true
}

// SetMarriageItemID is client/Character.java setMarriageItemId.
func (t *npcTalk) SetMarriageItemID(itemID int32) {
	t.changing()
	t.p.Char.MarriageItemID = itemID
	t.p.unsaved = true
}

func (r remoteTalk) IsMarried() (married bool) {
	r.ask(func(t *npcTalk) { married = t.IsMarried() })
	return married
}

func (r remoteTalk) MarriageRing() (itemID int32, equipped, ok bool) {
	r.ask(func(t *npcTalk) { itemID, equipped, ok = t.MarriageRing() })
	return itemID, equipped, ok
}

func (r remoteTalk) SetMarriageItemID(itemID int32) {
	r.change(func(t *npcTalk) { t.SetMarriageItemID(itemID) })
}

// ---- inventory ----

// NextFreeSlot is client/inventory/Inventory.java getNextFreeSlot.
func (t *npcTalk) NextFreeSlot(kind character.InventoryType) int16 {
	inv := t.p.Char.Inventory(kind)
	if inv == nil {
		return -1
	}
	for slot := int16(1); slot <= int16(inv.SlotLimit()); slot++ {
		if inv.Item(slot) == nil {
			return slot
		}
	}
	return -1
}

func (r remoteTalk) NextFreeSlot(kind character.InventoryType) (slot int16) {
	r.ask(func(t *npcTalk) { slot = t.NextFreeSlot(kind) })
	return slot
}

// ItemInSlot is client/inventory/Inventory.java getItem.
func (t *npcTalk) ItemInSlot(kind character.InventoryType, slot int16) *character.Item {
	if inv := t.p.Char.Inventory(kind); inv != nil {
		return inv.Item(slot)
	}
	return nil
}

// ForceUpdateItem is client/Character.java forceUpdateItem.
func (t *npcTalk) ForceUpdateItem(it *character.Item) {
	t.changing()
	t.p.unsaved = true
	t.s.refresh(it)
}

// ---- LevelUpper, Renamer, Chalker, PartyQuester ----

// LevelUp is client/Character.java levelUp.
func (t *npcTalk) LevelUp(takeExp bool) {
	t.changing()
	t.levelUpTaking(takeExp)
}

// SetName is client/Character.java setName. As in Java the name is not saved: the player
// has the old one again after the next login.
func (t *npcTalk) SetName(name string) {
	t.changing()
	t.p.Char.Name = name
}

// SetChalkboard is client/Character.java setChalkboard, which tells nobody.
func (t *npcTalk) SetChalkboard(text string) {
	t.changing()
	t.p.chat.chalkboard = text
	t.s.srv.publish(t.p)
}

// ClearPartyQuest is client/Character.java setPartyQuest(null).
func (t *npcTalk) ClearPartyQuest() {
	t.changing()
	t.pyramid = nil
}

// ---- VoteHolder ----

// voteStore keeps the vote points of accounts.
type voteStore interface {
	VotePoints(ctx context.Context, accountID int32) (int32, error)
	SetVotePoints(ctx context.Context, accountID, points int32) error
}

// VotePoints is accounts.votepoints.
func (d *DB) VotePoints(ctx context.Context, accountID int32) (points int32, err error) {
	err = d.sql.QueryRowContext(ctx, "SELECT votepoints FROM accounts WHERE id = ?", accountID).Scan(&points)
	return points, err
}

// SetVotePoints saves the vote points of an account.
func (d *DB) SetVotePoints(ctx context.Context, accountID, points int32) error {
	_, err := d.sql.ExecContext(ctx, "UPDATE accounts SET votepoints = ? WHERE id = ?", points, accountID)
	return err
}

// VotePoints is client/Client.java getVotePoints, which reads them anew.
func (t *npcTalk) VotePoints() int32 {
	store, ok := t.s.srv.store.(voteStore)
	if !ok {
		panic("there is nowhere that vote points are kept")
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	points, err := store.VotePoints(ctx, t.p.Char.AccountID)
	if err != nil {
		t.s.log.Error("could not read vote points", "account", t.p.Char.AccountID, "err", err)
		points = 0
	}
	t.votePoints = points
	return points
}

// UseVotePoints is client/Client.java useVotePoints. It spends only what getVotePoints has
// read, so a script that never asked can spend none, as in Java.
func (t *npcTalk) UseVotePoints(points int32) {
	t.changing()
	if points > t.votePoints {
		return
	}
	t.votePoints -= points
	if store, ok := t.s.srv.store.(voteStore); ok {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		if err := store.SetVotePoints(ctx, t.p.Char.AccountID, t.votePoints); err != nil {
			t.s.log.Error("could not save vote points", "account", t.p.Char.AccountID, "err", err)
		}
	}
	t.s.srv.log.Info("leaf", "character", t.p.Char.ID, "votepoints", points)
}

// ---- guilds ----

// AllianceRank is getMGC().getAllianceRank().
func (t *npcTalk) AllianceRank() (rank int32, inGuild bool) {
	hub := t.s.srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	g := hub.guilds[hub.guildByChar[t.p.Char.ID]]
	if g == nil {
		return 0, false
	}
	m := g.memberByID(t.p.Char.ID)
	if m == nil {
		return 0, false
	}
	return int32(m.allianceRank), true
}

// leaveUnion takes the guild of a master who disbands it out of its alliance, which goes
// with it if it is the leader's. Port of the alliance part of net/server/guild/Guild.java
// disbandGuild, and Alliance.java removeGuildFromAlliance.
func (t *npcTalk) leaveUnion(guildID int32) {
	srv := t.s.srv
	hub := srv.social()
	hub.mu.Lock()
	g := hub.guilds[guildID]
	var a *socialAlliance
	if g != nil {
		a = hub.alliances[g.allianceID]
	}
	if a == nil {
		hub.mu.Unlock()
		return
	}
	leads := slices.ContainsFunc(g.members, func(m *guildMember) bool { return m.allianceRank == 1 })
	if leads {
		hub.mu.Unlock()
		t.DisbandAlliance(a.id)
		return
	}
	left, ids := g.clone(), g.memberIDs()
	a.guilds = slices.DeleteFunc(a.guilds, func(id int32) bool { return id == guildID })
	g.allianceID = 0
	for _, m := range g.members {
		m.allianceRank = 5
	}
	asnap, gsnaps, others := hub.allianceSnapshotLocked(a)
	hub.mu.Unlock()
	srv.saveAlliance(asnap.id)
	srv.broadcastToIDs(t.p.world, append(slices.Clone(others), ids...), 0, removeGuildFromAlliancePacket(asnap, left, false))
	srv.broadcastToIDs(t.p.world, others, 0, getGuildAlliancesPacket(gsnaps))
	srv.broadcastToIDs(t.p.world, others, 0, allianceNoticePacket(asnap.id, asnap.notice))
	srv.broadcastToIDs(t.p.world, ids, 0, disbandAlliancePacket(asnap.id))
	srv.broadcastToIDs(t.p.world, others, 0, chat.ServerNotice(chat.NoticePinkText, "["+left.name+"] guild has left the union."))
}

// DisbandGuild is client/Character.java disbandGuild, which only a master can do.
func (t *npcTalk) DisbandGuild() {
	t.changing()
	srv, me := t.s.srv, t.p
	hub := srv.social()
	hub.mu.Lock()
	g := hub.guilds[hub.guildByChar[me.Char.ID]]
	hub.mu.Unlock()
	if g == nil || me.Char.GuildRank != 1 {
		return
	}
	t.leaveUnion(g.id)

	hub.mu.Lock()
	gid, ids := g.id, g.memberIDs()
	for _, id := range ids {
		delete(hub.guildByChar, id)
	}
	delete(hub.guildByName, strings.ToLower(g.name))
	delete(hub.guilds, gid)
	hub.mu.Unlock()
	if db := srv.socialDB(); db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		for _, q := range []string{"UPDATE characters SET guildid = 0, guildrank = 5 WHERE guildid = ?", "DELETE FROM guilds WHERE guildid = ?"} {
			if _, err := db.sql.ExecContext(ctx, q, gid); err != nil {
				t.s.log.Error("could not disband a guild", "guild", gid, "err", err)
			}
		}
	}
	leave := func(p *Player) {
		p.Char.GuildID, p.Char.GuildRank = 0, 5
		p.session.srv.broadcastToMap(p, guildNameChangedPacket(p.Char.ID, ""))
	}
	for _, m := range srv.onlineMembersByIDs(me.world, ids) {
		m.send(guildDisbandPacket(gid))
		if m != me.member {
			m.session.later(leave)
		}
	}
	leave(me)
}

// IncreaseGuildCapacity is client/Character.java increaseGuildCapacity and
// net/server/guild/Guild.java increaseCapacity.
func (t *npcTalk) IncreaseGuildCapacity() {
	t.changing()
	srv := t.s.srv
	hub := srv.social()
	hub.mu.Lock()
	g := hub.guilds[hub.guildByChar[t.p.Char.ID]]
	if g == nil {
		hub.mu.Unlock()
		panic("NullPointerException: the player has no guild")
	}
	gid, capacity := g.id, g.capacity
	hub.mu.Unlock()
	cost := t.game().scripts.Settings.IncreaseGuildCost(capacity)
	if t.p.Char.Meso < cost {
		t.s.popup("You don't have enough mesos.")
		return
	}
	hub.mu.Lock()
	full := g.capacity > 99
	if !full {
		g.capacity += 5
	}
	capacity, ids := g.capacity, g.memberIDs()
	hub.mu.Unlock()
	if full {
		t.s.popup("Your guild already reached the maximum capacity of players.")
		return
	}
	if db := srv.socialDB(); db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		if _, err := db.sql.ExecContext(ctx, "UPDATE guilds SET capacity = ? WHERE guildid = ?", capacity, gid); err != nil {
			t.s.log.Error("could not save a guild's capacity", "guild", gid, "err", err)
		}
	}
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x3A)
	w.WriteInt(gid)
	w.WriteByteInt(int(capacity))
	srv.broadcastToIDs(t.p.world, ids, 0, w)
	t.gainMeso(-cost)
}
