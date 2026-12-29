package channel

import (
	"context"
	"slices"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// ============================================================================
// 4. BUDDYLIST (Recv_BUDDYLIST_MODIFY 0x82)
// ============================================================================

// handleBuddylistModify ports net/server/channel/handlers/BuddylistModifyHandler.java.
func (s *session) handleBuddylistModify(ctx context.Context, p *packet.Reader) error {
	mode := p.ReadUnsignedByte()
	me := s.player

	switch mode {
	case 0: // refresh
		s.send(buddyList(me.Buddies))

	case 1: // add buddy or change group
		addName := p.ReadLengthPrefixedString()
		group := p.ReadLengthPrefixedString()
		if len(group) > 16 || len(addName) < 4 || len(addName) > 13 {
			return nil
		}
		var existing *Buddy
		for _, b := range me.Buddies {
			if strings.EqualFold(b.Name, addName) {
				existing = b
				break
			}
		}
		if existing != nil {
			existing.Group = group
			s.send(buddyList(me.Buddies))
			s.saveBuddiesDB(ctx, me)
			return nil
		}
		if len(me.Buddies) >= int(me.Char.BuddyCapacity) {
			s.send(chat.ServerNotice(chat.NoticePopup, "Your buddylist is already full"))
			return nil
		}

		other, otherView := s.srv.findOnlineByName(me.world, addName)
		if other == nil {
			// Offline lookup via MySQL if backed by *DB.
			var otherID int32
			var resolvedName string
			if db := s.srv.socialDB(); db != nil {
				ok, err := db.one(ctx, []any{&otherID, &resolvedName},
					"SELECT id, name FROM characters WHERE name LIKE ?", addName)
				if err != nil || !ok {
					s.send(chat.ServerNotice(chat.NoticePopup, "A character called \""+addName+"\" does not exist"))
					return nil
				}
				_, _ = db.sql.ExecContext(ctx,
					"INSERT INTO buddies (characterid, `buddyid`, `pending`) VALUES (?, ?, 1)",
					otherID, me.Char.ID)
				me.Buddies = append(me.Buddies, &Buddy{ID: otherID, Name: resolvedName, Group: group, Channel: -1})
				s.srv.publish(me)
				s.send(buddyList(me.Buddies))
				s.saveBuddiesDB(ctx, me)
				return nil
			}
			s.send(chat.ServerNotice(chat.NoticePopup, "A character called \""+addName+"\" does not exist"))
			return nil
		}

		if other.id == me.Char.ID {
			return nil
		}
		mutual := otherView != nil && otherView.buddies[me.Char.ID]
		displayChannel := -1
		if mutual {
			displayChannel = other.channel
		}
		me.Buddies = append(me.Buddies, &Buddy{
			ID:      other.id,
			Name:    other.name,
			Group:   group,
			Channel: displayChannel,
		})
		s.srv.publish(me)
		s.send(buddyList(me.Buddies))
		s.saveBuddiesDB(ctx, me)

		if mutual {
			myID, myCh := me.Char.ID, me.channel
			other.session.post(func(op *Player) {
				if b := op.buddy(myID); b != nil {
					b.Channel = myCh
				}
			})
			other.send(buddyChannel(myID, myCh-1))
		} else {
			req := BuddyRequest{ID: me.Char.ID, Name: me.Char.Name}
			myCh := me.channel
			other.session.post(func(op *Player) {
				op.BuddyRequests = append(op.BuddyRequests, req)
			})
			other.send(buddyRequest(req, myCh))
		}

	case 2: // accept pending buddy request
		otherCID := p.ReadInt()
		// Remove matching pending request from BuddyRequests.
		me.BuddyRequests = slices.DeleteFunc(me.BuddyRequests, func(r BuddyRequest) bool { return r.ID == otherCID })

		if len(me.Buddies) < int(me.Char.BuddyCapacity) {
			other, _ := s.srv.findOnlineByID(me.world, otherCID)
			otherName := ""
			otherCh := -1
			if other != nil {
				otherName = other.name
				otherCh = other.channel
			} else if db := s.srv.socialDB(); db != nil {
				_, _ = db.one(ctx, []any{&otherName}, "SELECT name FROM characters WHERE id = ?", otherCID)
			}
			if otherName != "" {
				if b := me.buddy(otherCID); b != nil {
					b.Channel = otherCh
				} else {
					me.Buddies = append(me.Buddies, &Buddy{
						ID:      otherCID,
						Name:    otherName,
						Group:   "Default Group",
						Channel: otherCh,
					})
				}
				s.srv.publish(me)
				s.send(buddyList(me.Buddies))
				s.saveBuddiesDB(ctx, me)
				if other != nil {
					myID, myCh := me.Char.ID, me.channel
					other.session.post(func(op *Player) {
						if b := op.buddy(myID); b != nil {
							b.Channel = myCh
						}
					})
					other.send(buddyChannel(myID, myCh-1))
				}
			}
		}
		if n := len(me.BuddyRequests); n > 0 {
			next := me.BuddyRequests[n-1]
			me.BuddyRequests = me.BuddyRequests[:n-1]
			ch := -1
			if om, _ := s.srv.findOnlineByID(me.world, next.ID); om != nil {
				ch = om.channel
			}
			s.send(buddyRequest(next, ch))
		}

	case 3: // delete buddy
		otherCID := p.ReadInt()
		me.Buddies = slices.DeleteFunc(me.Buddies, func(b *Buddy) bool { return b.ID == otherCID })
		s.srv.publish(me)
		s.send(buddyList(me.Buddies))
		s.saveBuddiesDB(ctx, me)

		if other, otherView := s.srv.findOnlineByID(me.world, otherCID); other != nil && otherView != nil && otherView.buddies[me.Char.ID] {
			myID := me.Char.ID
			other.session.post(func(op *Player) {
				if b := op.buddy(myID); b != nil {
					b.Channel = -1
				}
			})
			other.send(buddyChannel(myID, -1))
		}
	}
	return nil
}

func (s *session) saveBuddiesDB(ctx context.Context, p *Player) {
	db := s.srv.socialDB()
	if db == nil {
		return
	}
	_, _ = db.sql.ExecContext(ctx, "DELETE FROM buddies WHERE characterid = ? AND pending = 0", p.Char.ID)
	for _, b := range p.Buddies {
		_, _ = db.sql.ExecContext(ctx,
			"INSERT INTO buddies (characterid, `buddyid`, `pending`, `group`) VALUES (?, ?, 0, ?)",
			p.Char.ID, b.ID, b.Group)
	}
}
