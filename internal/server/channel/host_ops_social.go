package channel

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Guilds, alliances and families as they are kept between restarts, and what a player
// entering the world is told of them. Port of net/server/guild/Guild.java (the
// constructor), Alliance.java loadAlliance, client/Family.java loadAllFamilies, and of
// the guild, alliance and family parts of PlayerLoggedinHandler.java.
//
// Java reads a guild and its alliance when a member first logs in. Everything is read
// here when the server starts to serve, which this single process can do.

// socialRecords is a store that keeps guilds, alliances and families.
type socialRecords interface {
	LoadSocial(ctx context.Context) (socialData, error)
	// SaveFamilyEntries writes members' places in their families; a familyID of 0 takes
	// the member out of any.
	SaveFamilyEntries(ctx context.Context, entries []familyRecord) error
	// SaveRanks writes the guild and alliance ranks of characters.
	SaveRanks(ctx context.Context, members []rankRecord) error
}

type socialData struct {
	Guilds    []*socialGuild
	Alliances []*socialAlliance
	Families  []*socialFamily
}

type familyRecord struct {
	CharID, FamilyID, SeniorID     int32
	Reputation, TodayRep, TotalRep int32
	RepsToSenior                   int32
	Precepts                       *string // only of a family's leader
	Used                           [11]bool
}

type rankRecord struct {
	CharID                  int32
	GuildRank, AllianceRank int8
}

// LoadSocial implements socialRecords.
func (d *DB) LoadSocial(ctx context.Context) (socialData, error) {
	var out socialData
	// FamilyDailyResetTask.java, which the Java server also runs when a world starts.
	if err := d.resetFamilyDay(ctx, time.Now()); err != nil {
		return out, err
	}
	guilds := make(map[int32]*socialGuild)
	err := d.opsRows(ctx, "SELECT guildid, leader, name, GP, COALESCE(logo, 0), logoColor, COALESCE(logoBG, 0), logoBGColor, "+
		"capacity, rank1title, rank2title, rank3title, rank4title, rank5title, COALESCE(notice, ''), signature, allianceId "+
		"FROM guilds", func(rows *sql.Rows) error {
		g := &socialGuild{}
		if err := rows.Scan(&g.id, &g.leaderID, &g.name, &g.gp, &g.logo, &g.logoColor, &g.logoBG, &g.logoBGColor,
			&g.capacity, &g.rankTitles[0], &g.rankTitles[1], &g.rankTitles[2], &g.rankTitles[3], &g.rankTitles[4],
			&g.notice, &g.signature, &g.allianceID); err != nil {
			return err
		}
		guilds[g.id] = g
		out.Guilds = append(out.Guilds, g)
		return nil
	})
	if err != nil {
		return out, err
	}
	err = d.opsRows(ctx, "SELECT guildid, id, name, level, job, guildrank, allianceRank, world FROM characters "+
		"WHERE guildid > 0 ORDER BY guildrank ASC, name ASC", func(rows *sql.Rows) error {
		var guild int32
		var world int
		m := &guildMember{}
		if err := rows.Scan(&guild, &m.id, &m.name, &m.level, &m.job, &m.guildRank, &m.allianceRank, &world); err != nil {
			return err
		}
		if g := guilds[guild]; g != nil {
			g.world = world // a guild's world is that of its members
			g.members = append(g.members, m)
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	alliances := make(map[int32]*socialAlliance)
	err = d.opsRows(ctx, "SELECT id, name, capacity, notice, rank1, rank2, rank3, rank4, rank5 FROM alliance",
		func(rows *sql.Rows) error {
			a := &socialAlliance{}
			if err := rows.Scan(&a.id, &a.name, &a.capacity, &a.notice, &a.rankTitles[0], &a.rankTitles[1],
				&a.rankTitles[2], &a.rankTitles[3], &a.rankTitles[4]); err != nil {
				return err
			}
			alliances[a.id] = a
			out.Alliances = append(out.Alliances, a)
			return nil
		})
	if err != nil {
		return out, err
	}
	err = d.opsRows(ctx, "SELECT allianceid, guildid FROM allianceguilds ORDER BY id", func(rows *sql.Rows) error {
		var alliance, guild int32
		if err := rows.Scan(&alliance, &guild); err != nil {
			return err
		}
		if a := alliances[alliance]; a != nil && guilds[guild] != nil {
			a.guilds = append(a.guilds, guild)
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	// PlayerLoggedinHandler.java: a guild whose alliance is gone is in none.
	for _, g := range out.Guilds {
		if g.allianceID > 0 && alliances[g.allianceID] == nil {
			g.allianceID = 0
		}
	}
	out.Families, err = d.loadFamilies(ctx)
	return out, err
}

// opsRows calls scan for every row of a query.
func (d *DB) opsRows(ctx context.Context, query string, scan func(*sql.Rows) error, args ...any) (err error) {
	rows, err := d.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// loadFamilies is client/Family.java loadAllFamilies.
func (d *DB) loadFamilies(ctx context.Context) ([]*socialFamily, error) {
	var list []*socialFamily
	families := make(map[int32]*socialFamily)
	entries := make(map[int32]*socialFamilyEntry)
	err := d.opsRows(ctx, "SELECT f.cid, f.familyid, f.seniorid, f.reputation, f.todaysrep, f.totalreputation, f.reptosenior, "+
		"COALESCE(f.precepts, ''), c.world, c.name, c.level, c.job "+
		"FROM family_character AS f JOIN characters AS c ON c.id = f.cid ORDER BY f.cid", func(rows *sql.Rows) error {
		e := &socialFamilyEntry{}
		var precepts string
		var world int
		if err := rows.Scan(&e.charID, &e.familyID, &e.seniorID, &e.reputation, &e.todayRep, &e.totalRep, &e.repsToSenior,
			&precepts, &world, &e.name, &e.level, &e.job); err != nil {
			return err
		}
		f := families[e.familyID]
		if f == nil {
			f = &socialFamily{id: e.familyID, world: world, entries: make(map[int32]*socialFamilyEntry)}
			families[f.id] = f
			list = append(list, f)
		}
		if e.seniorID <= 0 {
			f.leaderID, f.name, f.message = e.charID, e.name, precepts
		}
		f.entries[e.charID], entries[e.charID] = e, e
		return nil
	})
	if err != nil {
		return nil, err
	}
	// The juniors are linked once every entry is read; a senior may come after its junior.
	for _, f := range list {
		ids := f.memberIDs()
		slices.Sort(ids)
		for _, id := range ids {
			if senior := f.entries[f.entries[id].seniorID]; senior != nil {
				senior.addJunior(id)
			}
		}
	}
	err = d.opsRows(ctx, "SELECT charid, entitlementid FROM family_entitlement", func(rows *sql.Rows) error {
		var char, used int
		if err := rows.Scan(&char, &used); err != nil {
			return err
		}
		if e := entries[int32(char)]; e != nil && used >= 0 && used < len(e.used) {
			e.used[used] = true
		}
		return nil
	})
	return list, err
}

// resetFamilyDay is net/server/task/FamilyDailyResetTask.java resetEntitlementUsage.
func (d *DB) resetFamilyDay(ctx context.Context, now time.Time) error {
	now = now.Add(time.Minute) // as Java, to be sure of the new day at midnight
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).UnixMilli()
	if _, err := d.sql.ExecContext(ctx,
		"UPDATE family_character SET todaysrep = 0, reptosenior = 0 WHERE lastresettime <= ?", day); err != nil {
		return err
	}
	_, err := d.sql.ExecContext(ctx, "DELETE FROM family_entitlement WHERE timestamp <= ?", day)
	return err
}

// SaveFamilyEntries implements socialRecords.
func (d *DB) SaveFamilyEntries(ctx context.Context, entries []familyRecord) error {
	return inTx(ctx, d.sql, func(tx *sql.Tx) error {
		for _, e := range entries {
			if e.FamilyID <= 0 {
				for _, q := range []string{
					"DELETE FROM family_character WHERE cid = ?",
					"DELETE FROM family_entitlement WHERE charid = ?",
					"UPDATE characters SET familyid = -1 WHERE id = ?",
				} {
					if _, err := tx.ExecContext(ctx, q, e.CharID); err != nil {
						return err
					}
				}
				continue
			}
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO family_character (cid, familyid, seniorid, reputation, todaysrep, totalreputation, reptosenior) "+
					"VALUES (?, ?, ?, ?, ?, ?, ?) ON DUPLICATE KEY UPDATE familyid = VALUES(familyid), seniorid = VALUES(seniorid), "+
					"reputation = VALUES(reputation), todaysrep = VALUES(todaysrep), totalreputation = VALUES(totalreputation), "+
					"reptosenior = VALUES(reptosenior)",
				e.CharID, e.FamilyID, e.SeniorID, e.Reputation, e.TodayRep, e.TotalRep, e.RepsToSenior); err != nil {
				return err
			}
			if e.Precepts != nil {
				if _, err := tx.ExecContext(ctx, "UPDATE family_character SET precepts = ? WHERE cid = ?", *e.Precepts, e.CharID); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE characters SET familyid = ? WHERE id = ?", e.FamilyID, e.CharID); err != nil {
				return err
			}
			for id, used := range e.Used {
				var err error
				if used { // FamilyEntry.java useEntitlement
					_, err = tx.ExecContext(ctx,
						"INSERT INTO family_entitlement (entitlementid, charid, timestamp) SELECT ?, ?, ? FROM DUAL "+
							"WHERE NOT EXISTS (SELECT 1 FROM family_entitlement WHERE entitlementid = ? AND charid = ?)",
						id, e.CharID, time.Now().UnixMilli(), id, e.CharID)
				} else { // refundEntitlement
					_, err = tx.ExecContext(ctx, "DELETE FROM family_entitlement WHERE entitlementid = ? AND charid = ?", id, e.CharID)
				}
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// SaveRanks implements socialRecords. It is client/Character.java saveGuildStatus.
func (d *DB) SaveRanks(ctx context.Context, members []rankRecord) error {
	return inTx(ctx, d.sql, func(tx *sql.Tx) error {
		for _, m := range members {
			if _, err := tx.ExecContext(ctx, "UPDATE characters SET guildrank = ?, allianceRank = ? WHERE id = ?",
				m.GuildRank, m.AllianceRank, m.CharID); err != nil {
				return err
			}
		}
		return nil
	})
}

// socialStore returns where guilds and families are kept, or nil if the store keeps none.
func (srv *Server) socialStore() socialRecords {
	if db, ok := srv.store.(*DB); ok {
		if db == nil || db.sql == nil {
			return nil
		}
		return db
	}
	records, _ := srv.store.(socialRecords)
	return records
}

// loadSocial reads the guilds, alliances and families, once.
func (srv *Server) loadSocial() {
	records := srv.socialStore()
	if records == nil {
		return
	}
	hub := srv.social()
	hub.load.Lock()
	defer hub.load.Unlock()
	if hub.loaded {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	data, err := records.LoadSocial(ctx)
	if err != nil {
		srv.log.Error("could not load the guilds, alliances and families", "err", err)
		return
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for _, g := range data.Guilds {
		hub.guilds[g.id] = g
		hub.guildByName[strings.ToLower(g.name)] = g.id
		for _, m := range g.members {
			hub.guildByChar[m.id] = g.id
		}
		hub.nextGuildID = max(hub.nextGuildID, g.id)
	}
	for _, a := range data.Alliances {
		hub.alliances[a.id] = a
		hub.nextAllianceID = max(hub.nextAllianceID, a.id)
	}
	for _, f := range data.Families {
		hub.families[f.id] = f
		for id, e := range f.entries {
			hub.familyByChar[id] = e
		}
		hub.nextFamilyID = max(hub.nextFamilyID, f.id)
	}
	hub.loaded = true
	srv.log.Info("loaded guilds, alliances and families",
		"guilds", len(data.Guilds), "alliances", len(data.Alliances), "families", len(data.Families))
}

// familyRecordLocked is what is kept of a member of a family. hub.mu must be held.
func familyRecordLocked(f *socialFamily, e *socialFamilyEntry) familyRecord {
	r := familyRecord{CharID: e.charID, FamilyID: e.familyID, SeniorID: e.seniorID, Reputation: e.reputation,
		TodayRep: e.todayRep, TotalRep: e.totalRep, RepsToSenior: e.repsToSenior, Used: e.used}
	if f != nil && f.leaderID == e.charID {
		message := f.message
		r.Precepts = &message
	}
	return r
}

// saveFamily writes members of families as they are now: one that is in none is taken out
// of the tables. Their sessions learn the family's id, which the character's save writes.
func (srv *Server) saveFamily(ids ...int32) {
	hub := srv.social()
	records := make([]familyRecord, 0, len(ids))
	hub.mu.Lock()
	for _, id := range ids {
		r := familyRecord{CharID: id}
		if e := hub.familyByChar[id]; e != nil {
			r = familyRecordLocked(hub.families[e.familyID], e)
		}
		records = append(records, r)
	}
	hub.mu.Unlock()

	srv.mu.Lock()
	for _, r := range records {
		for _, m := range srv.players {
			if m.id != r.CharID {
				continue
			}
			family := r.FamilyID
			if family <= 0 {
				family = -1
			}
			m.session.post(func(p *Player) { p.Char.FamilyID = family })
		}
	}
	srv.mu.Unlock()

	if store := srv.socialStore(); store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		if err := store.SaveFamilyEntries(ctx, records); err != nil {
			srv.log.Error("could not save a family", "err", err)
		}
	}
}

// saveRanks writes the ranks the members of guilds have now, and tells their sessions,
// whose saves would otherwise write the old ones.
func (srv *Server) saveRanks(guilds ...int32) {
	hub := srv.social()
	var records []rankRecord
	hub.mu.Lock()
	for _, id := range guilds {
		if g := hub.guilds[id]; g != nil {
			for _, m := range g.members {
				records = append(records, rankRecord{m.id, m.guildRank, m.allianceRank})
			}
		}
	}
	hub.mu.Unlock()

	srv.mu.Lock()
	for _, r := range records {
		for _, m := range srv.players {
			if m.id == r.CharID {
				m.session.post(func(p *Player) {
					p.Char.GuildRank, p.Char.AllianceRank = int32(r.GuildRank), int32(r.AllianceRank)
				})
			}
		}
	}
	srv.mu.Unlock()

	if store := srv.socialStore(); store != nil && len(records) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		if err := store.SaveRanks(ctx, records); err != nil {
			srv.log.Error("could not save guild ranks", "err", err)
		}
	}
}

// allianceGuildsOf lists the guilds of the alliance a guild is in, with the guild.
func (srv *Server) allianceGuildsOf(guild int32) []int32 {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	out := []int32{guild}
	if g := hub.guilds[guild]; g != nil {
		if a := hub.alliances[g.allianceID]; a != nil {
			out = append(out, a.guilds...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// socialGroups tells a player entering the world about its family and guild. Its methods
// are called with srv.mu held, by the player's session.
type socialGroups struct{ srv *Server }

// FamilyInfo implements Groups.
func (s socialGroups) FamilyInfo(p *Player) *packet.Writer {
	hub := s.srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	e := hub.familyByChar[p.Char.ID]
	if e == nil || hub.families[e.familyID] == nil {
		p.Char.FamilyID = -1
		return nil
	}
	f := hub.families[e.familyID]
	p.Char.FamilyID = f.id
	e.name, e.level, e.job = p.Char.Name, p.Char.Level, int16(p.Char.Job)
	// PlayerLoggedinHandler.java: the senior, and the senior's, hear of the login.
	senior := f.entries[e.seniorID]
	for n := 0; n < 2 && senior != nil; n++ {
		if m := s.srv.player(p.world, senior.charID); m != nil {
			m.send(familyLoginNotice(p.Char.Name, true))
		}
		senior = f.entries[senior.seniorID]
	}
	return familyInfoPacket(f, e)
}

// GuildInfo implements Groups. It also marks the member online and tells the guild and,
// as for one who was not just changing channel, the alliance.
func (s socialGroups) GuildInfo(p *Player) []*packet.Writer {
	hub := s.srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	c := p.Char
	g := hub.guilds[hub.guildByChar[c.ID]]
	var m *guildMember
	if g != nil {
		m = g.memberByID(c.ID)
	}
	if m == nil {
		// Character.java deleteGuild: the guild is gone, or has put the member out.
		if c.GuildID > 0 {
			c.GuildID, c.GuildRank = 0, 5
			p.unsaved = true
		}
		return nil
	}
	c.GuildID, c.GuildRank, c.AllianceRank = g.id, int32(m.guildRank), int32(m.allianceRank)
	// Guild.java setOnline: one who was online, changing channel, is not announced again.
	newcomer := !m.online
	m.online, m.name, m.level, m.job = true, c.Name, c.Level, int32(c.Job)
	if newcomer {
		s.sendOthers(g, p, guildMemberOnline(g.id, c.ID, true))
	}
	out := []*packet.Writer{showGuildInfoPacket(g)}
	a := hub.alliances[g.allianceID]
	if a == nil {
		return out
	}
	asnap, gsnaps, _ := hub.allianceSnapshotLocked(a)
	out = append(out, updateAllianceInfoPacket(asnap, gsnaps), allianceNoticePacket(a.id, a.notice))
	if newcomer {
		for _, gid := range a.guilds {
			if other := hub.guilds[gid]; other != nil {
				s.sendOthers(other, p, allianceMemberOnline(a.id, g.id, c.ID, true))
			}
		}
	}
	return out
}

// sendOthers sends to the members of a guild who are in the world, but not to p.
func (s socialGroups) sendOthers(g *socialGuild, p *Player, w *packet.Writer) {
	for _, m := range g.members {
		if m.id == p.Char.ID {
			continue
		}
		if o := s.srv.player(p.world, m.id); o != nil {
			o.send(w)
		}
	}
}

// PartyOnline implements Groups. Parties are not kept between restarts, as in Java, and
// their members are not told of logins here.
func (s socialGroups) PartyOnline(p *Player, online bool) {
	if online {
		return
	}
	hub := s.srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if g := hub.guilds[hub.guildByChar[p.Char.ID]]; g != nil {
		if m := g.memberByID(p.Char.ID); m != nil {
			// Guild.java setOnline, at logout.
			m.online, m.level, m.job = false, p.Char.Level, int32(p.Char.Job)
			s.sendOthers(g, p, guildMemberOnline(g.id, m.id, false))
			if a := hub.alliances[g.allianceID]; a != nil {
				for _, gid := range a.guilds {
					if other := hub.guilds[gid]; other != nil {
						s.sendOthers(other, p, allianceMemberOnline(a.id, g.id, m.id, false))
					}
				}
			}
		}
	}
}

// Port of net/server/guild/GuildPackets.java guildMemberOnline.
func guildMemberOnline(guild, char int32, online bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_OPERATION)
	w.WriteByteInt(0x3d)
	w.WriteInt(guild)
	w.WriteInt(char)
	w.WriteBool(online)
	return w
}

// Port of net/server/guild/GuildPackets.java allianceMemberOnline.
func allianceMemberOnline(alliance, guild, char int32, online bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ALLIANCE_OPERATION)
	w.WriteByteInt(0x0E)
	w.WriteInt(alliance)
	w.WriteInt(guild)
	w.WriteInt(char)
	w.WriteBool(online)
	return w
}

// Port of tools/PacketCreator.java sendFamilyLoginNotice.
func familyLoginNotice(name string, loggedIn bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FAMILY_NOTIFY_LOGIN_OR_LOGOUT)
	w.WriteBool(loggedIn)
	w.WriteMapleString(name)
	return w
}
