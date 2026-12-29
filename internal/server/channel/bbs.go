package channel

import (
	"context"
	"database/sql"
	"errors"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The guild's bulletin board.

type bbsThread struct {
	id, localID, poster, icon, replies int32
	at                                 int64
	title, text                        string
}

// guildOf returns the player's guild, 0 for none, and its rank in it.
func (s *session) guildOf() (guild, rank int32) {
	hub, id := s.srv.social(), s.player.Char.ID
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if g := hub.guilds[hub.guildByChar[id]]; g != nil {
		if m := g.memberByID(id); m != nil {
			return g.id, int32(m.guildRank)
		}
	}
	return s.player.Char.GuildID, s.player.Char.GuildRank
}

const bbsColumns = "threadid, localthreadid, postercid, icon, replycount, timestamp, name, startpost"

func scanThread(row character.Row) (t bbsThread, err error) {
	err = row.Scan(&t.id, &t.localID, &t.poster, &t.icon, &t.replies, &t.at, &t.title, &t.text)
	return t, err
}

// thread returns a guild's thread, by the number the client knows it by, or nil.
func (h *misc2Hub) thread(ctx context.Context, guild, localID int32) (*bbsThread, error) {
	t, err := scanThread(h.db.QueryRowContext(ctx, "SELECT "+bbsColumns+" FROM bbs_threads WHERE guildid = ? AND localthreadid = ?", guild, localID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// threadList is the port of BBSThreadList in net/server/guild/GuildPackets.java. Thread 0
// is the notice.
func (h *misc2Hub) threadList(ctx context.Context, guild, start int32) (*packet.Writer, error) {
	rows, err := h.db.QueryContext(ctx, "SELECT "+bbsColumns+" FROM bbs_threads WHERE guildid = ? ORDER BY localthreadid DESC", guild)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var all []bbsThread
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_BBS_PACKET)
	w.WriteByteInt(0x06)
	if len(all) == 0 {
		w.WriteByteInt(0)
		w.WriteInt(0)
		w.WriteInt(0)
		return w, nil
	}
	add := func(t bbsThread) {
		w.WriteInt(t.localID)
		w.WriteInt(t.poster)
		w.WriteMapleString(t.title)
		w.WriteLong(fileTime(t.at))
		w.WriteInt(t.icon)
		w.WriteInt(t.replies)
	}
	count := len(all)
	if notice := all[count-1]; notice.localID == 0 {
		w.WriteByteInt(1)
		add(notice)
		count--
	} else {
		w.WriteByteInt(0)
	}
	first := int(start)
	if first < 0 || first >= len(all) {
		first = 0
	}
	n := max(min(10, count-first), 0)
	w.WriteInt(int32(count))
	w.WriteInt(int32(n))
	for _, t := range all[first : first+n] {
		add(t)
	}
	return w, nil
}

// showThread is the port of displayThread in BBSOperationHandler.java and showThread in
// GuildPackets.java.
func (s *session) showThread(ctx context.Context, hub *misc2Hub, guild, localID int32) error {
	t, err := hub.thread(ctx, guild, localID)
	if err != nil || t == nil {
		return err
	}
	rows, err := hub.db.QueryContext(ctx, "SELECT replyid, postercid, timestamp, content FROM bbs_replies WHERE threadid = ? ORDER BY replyid", t.id)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	replies := packet.NewWriter()
	n := int32(0)
	for rows.Next() {
		var id, poster int32
		var at int64
		var text string
		if err := rows.Scan(&id, &poster, &at, &text); err != nil {
			return err
		}
		replies.WriteInt(id)
		replies.WriteInt(poster)
		replies.WriteLong(fileTime(at))
		replies.WriteMapleString(text)
		n++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_BBS_PACKET)
	w.WriteByteInt(0x07)
	w.WriteInt(t.localID)
	w.WriteInt(t.poster)
	w.WriteLong(fileTime(t.at))
	w.WriteMapleString(t.title)
	w.WriteMapleString(t.text)
	w.WriteInt(t.icon)
	w.WriteInt(n)
	w.WriteBytes(replies.Bytes())
	s.send(w)
	return nil
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// handleBBS lists, shows, writes and deletes what is on the guild's board. Those of rank 1
// and 2 may change what others wrote.
//
// Java answers the deletion of a reply with the thread of the reply's thread row, which
// this does too, and lets members delete replies of other guilds; this does not.
//
// Port of net/server/channel/handlers/BBSOperationHandler.java.
func (s *session) handleBBS(ctx context.Context, p *packet.Reader) error {
	me, hub := s.player, misc2Of(s.srv)
	guild, rank := s.guildOf()
	if guild < 1 || hub.db == nil {
		return nil
	}
	boss := rank < 3
	now := s.srv.now().UnixMilli()
	switch p.ReadSignedByte() {
	case 0: // a new thread, or a changed one
		edit, id := p.ReadSignedByte() == 1, int32(0)
		if edit {
			id = p.ReadInt()
		}
		notice := p.ReadSignedByte() == 1
		title, text := cut(p.ReadLengthPrefixedString(), 25), cut(p.ReadLengthPrefixedString(), 600)
		icon := p.ReadInt()
		if icon >= 0x64 && icon <= 0x6a {
			if me.Char.Inventory(character.InventoryCash).FindByID(5290000+icon-0x64) == nil {
				return nil
			}
		} else if icon < 0 || icon > 3 {
			return nil
		}
		if edit {
			if _, err := hub.db.ExecContext(ctx, "UPDATE bbs_threads SET name = ?, timestamp = ?, icon = ?, startpost = ? "+
				"WHERE guildid = ? AND localthreadid = ? AND (postercid = ? OR ?)", title, now, icon, text, guild, id, me.Char.ID, boss); err != nil {
				return err
			}
			return s.showThread(ctx, hub, guild, id)
		}
		if !notice {
			if err := hub.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(localthreadid), 0) + 1 FROM bbs_threads WHERE guildid = ?", guild).Scan(&id); err != nil {
				return err
			}
		}
		if _, err := hub.db.ExecContext(ctx, "INSERT INTO bbs_threads (postercid, name, timestamp, icon, replycount, startpost, guildid, localthreadid) "+
			"VALUES (?, ?, ?, ?, 0, ?, ?, ?)", me.Char.ID, title, now, icon, text, guild, id); err != nil {
			return err
		}
		return s.showThread(ctx, hub, guild, id)
	case 1: // delete a thread
		t, err := hub.thread(ctx, guild, p.ReadInt())
		if err != nil || t == nil || t.poster != me.Char.ID && !boss {
			return err
		}
		return inTx(ctx, hub.db, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "DELETE FROM bbs_replies WHERE threadid = ?", t.id); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "DELETE FROM bbs_threads WHERE threadid = ?", t.id)
			return err
		})
	case 2: // list
		w, err := hub.threadList(ctx, guild, p.ReadInt()*10)
		if err != nil {
			return err
		}
		s.send(w)
	case 3:
		return s.showThread(ctx, hub, guild, p.ReadInt())
	case 4: // reply
		id := p.ReadInt()
		text := cut(p.ReadLengthPrefixedString(), 25)
		t, err := hub.thread(ctx, guild, id)
		if err != nil || t == nil {
			return err
		}
		if err := inTx(ctx, hub.db, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "INSERT INTO bbs_replies (threadid, postercid, timestamp, content) VALUES (?, ?, ?, ?)",
				t.id, me.Char.ID, now, text); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "UPDATE bbs_threads SET replycount = replycount + 1 WHERE threadid = ?", t.id)
			return err
		}); err != nil {
			return err
		}
		return s.showThread(ctx, hub, guild, id)
	case 5: // delete a reply
		p.Skip(4)
		reply := p.ReadInt()
		var poster, thread, local int32
		err := hub.db.QueryRowContext(ctx, "SELECT r.postercid, r.threadid, t.localthreadid FROM bbs_replies r JOIN bbs_threads t USING(threadid) "+
			"WHERE r.replyid = ? AND t.guildid = ?", reply, guild).Scan(&poster, &thread, &local)
		if errors.Is(err, sql.ErrNoRows) || err == nil && poster != me.Char.ID && !boss {
			return nil
		}
		if err != nil {
			return err
		}
		if err := inTx(ctx, hub.db, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "DELETE FROM bbs_replies WHERE replyid = ?", reply); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "UPDATE bbs_threads SET replycount = replycount - 1 WHERE threadid = ?", thread)
			return err
		}); err != nil {
			return err
		}
		return s.showThread(ctx, hub, guild, local)
	}
	return nil
}
