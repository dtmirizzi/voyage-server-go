package channel

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// Guilds and alliances as they are kept between restarts. Port of net/server/guild/Guild.java (the
// constructor) and Alliance.java loadAlliance.
//
// Java reads a guild and its alliance when a member first logs in. Everything is read
// here when the server starts to serve, which this single process can do.

// socialRecords is a store that keeps guilds and alliances.
type socialRecords interface {
	LoadSocial(ctx context.Context) (socialData, error)
	// SaveRanks writes the guild and alliance ranks of characters.
	SaveRanks(ctx context.Context, members []rankRecord) error
}

type socialData struct {
	Guilds    []*socialGuild
	Alliances []*socialAlliance
}

type rankRecord struct {
	CharID                  int32
	GuildRank, AllianceRank int8
}

// LoadSocial implements socialRecords.
func (d *DB) LoadSocial(ctx context.Context) (socialData, error) {
	var out socialData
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
	return out, nil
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

// socialStore returns where guilds are kept, or nil if the store keeps none.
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

// loadSocial reads the guilds and alliances, once. family_store.go reads the families.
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
		srv.log.Error("could not load the guilds and alliances", "err", err)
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
	hub.loaded = true
	srv.log.Info("loaded guilds and alliances",
		"guilds", len(data.Guilds), "alliances", len(data.Alliances))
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
