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
		s.addBuddy(ctx, addName, group)

	case 2: // accept pending buddy request
		otherCID := p.ReadInt()
		if !me.buddyListFull() {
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
				me.putBuddy(Buddy{ID: otherCID, Name: otherName, Group: defaultBuddyGroup, Channel: otherCh})
				s.srv.publish(me)
				s.send(buddyList(me.Buddies))
				s.saveBuddiesDB(ctx, me)
				if other != nil {
					myID, myName, myCh := me.Char.ID, me.Char.Name, me.channel
					other.session.post(func(op *Player) {
						other.session.buddyAdded(op, myID, myName, myCh)
					})
				}
			}
		}
		s.nextBuddyRequest()

	case 3: // delete buddy
		s.deleteBuddy(ctx, p.ReadInt())
	}
	return nil
}

const defaultBuddyGroup = "Default Group"

// buddyListFull is BuddyList.java isFull, which counts those who have only asked.
func (p *Player) buddyListFull() bool {
	return len(p.Buddies)+len(p.askedBuddies) >= int(p.Char.BuddyCapacity)
}

// putBuddy is BuddyList.java put of an entry that shows.
func (p *Player) putBuddy(b Buddy) {
	delete(p.askedBuddies, b.ID)
	if old := p.buddy(b.ID); old != nil {
		*old = b
		return
	}
	p.Buddies = append(p.Buddies, &b)
}

// addBuddy is the mode 1 of BuddylistModifyHandler.java.
func (s *session) addBuddy(ctx context.Context, addName, group string) {
	me := s.player
	popup := func(text string) { s.send(chat.ServerNotice(chat.NoticePopup, text)) }
	for _, b := range me.Buddies {
		if strings.EqualFold(b.Name, addName) {
			b.Group = group
			s.send(buddyList(me.Buddies))
			s.saveBuddiesDB(ctx, me)
			return
		}
	}
	// someone who has asked is on the list already, without showing
	for _, b := range me.askedBuddies {
		if strings.EqualFold(b.Name, addName) {
			if b.Group == group {
				popup("You already have \"" + b.Name + "\" on your Buddylist")
				return
			}
			b.Group = group
			s.send(buddyList(me.Buddies))
			return
		}
	}
	if me.buddyListFull() {
		popup("Your buddylist is already full")
		return
	}

	other, _ := s.srv.findOnlineByName(me.world, addName)
	if other == nil {
		s.addAbsentBuddy(ctx, addName, group)
		return
	}
	if other.id == me.Char.ID {
		return
	}
	myID, myName, myCh := me.Char.ID, me.Char.Name, me.channel
	saving := context.WithoutCancel(ctx)
	// what the other's list says is asked of the other, who answers when it can
	other.session.post(func(op *Player) {
		them := other.session
		channel := -1
		switch {
		case op.buddyListFull():
			s.later(func(*Player) { popup("\"" + addName + "\"'s Buddylist is full") })
			return
		case op.buddy(myID) != nil: // already on their list: both see each other
			channel = other.channel
			them.buddyAdded(op, myID, myName, myCh)
		case op.askedBuddies[myID] == nil:
			if op.askedBuddies == nil {
				op.askedBuddies = map[int32]*Buddy{}
			}
			op.askedBuddies[myID] = &Buddy{ID: myID, Name: myName, Group: defaultBuddyGroup, Channel: myCh}
			// shown at once if none waits, else after the ones that do
			if req := (BuddyRequest{ID: myID, Name: myName}); len(op.BuddyRequests) == 0 {
				them.send(buddyRequest(req, myCh))
			} else {
				op.BuddyRequests = append(op.BuddyRequests, req)
			}
		}
		s.later(func(p *Player) {
			p.putBuddy(Buddy{ID: other.id, Name: other.name, Group: group, Channel: channel})
			s.srv.publish(p)
			s.send(buddyList(p.Buddies))
			s.saveBuddiesDB(saving, p)
		})
	})
}

// addAbsentBuddy asks someone who is not on, whose list is in the database.
func (s *session) addAbsentBuddy(ctx context.Context, addName, group string) {
	me := s.player
	popup := func(text string) { s.send(chat.ServerNotice(chat.NoticePopup, text)) }
	missing := "A character called \"" + addName + "\" does not exist"
	db := s.srv.socialDB()
	if db == nil {
		popup(missing)
		return
	}
	var otherID, capacity, count, pending int32
	var name string
	if ok, err := db.one(ctx, []any{&otherID, &name, &capacity},
		"SELECT id, name, buddyCapacity FROM characters WHERE name LIKE ?", addName); err != nil || !ok {
		popup(missing)
		return
	}
	full := false
	if ok, err := db.one(ctx, []any{&count},
		"SELECT COUNT(*) FROM buddies WHERE characterid = ? AND pending = 0", otherID); err != nil || !ok {
		return
	}
	full = count >= capacity
	listed, err := db.one(ctx, []any{&pending},
		"SELECT pending FROM buddies WHERE characterid = ? AND buddyid = ?", otherID, me.Char.ID)
	if err != nil {
		return
	}
	switch {
	case listed: // on their list already, which comes before its being full
	case full:
		popup("\"" + addName + "\"'s Buddylist is full")
		return
	default:
		_, _ = db.sql.ExecContext(ctx,
			"INSERT INTO buddies (characterid, `buddyid`, `pending`) VALUES (?, ?, 1)", otherID, me.Char.ID)
	}
	me.putBuddy(Buddy{ID: otherID, Name: name, Group: group, Channel: -1})
	s.srv.publish(me)
	s.send(buddyList(me.Buddies))
	s.saveBuddiesDB(ctx, me)
}

// buddyAdded is World.java buddyChanged with ADDED, on the goroutine of the one told: someone
// on its list, asked or not, now shows.
func (s *session) buddyAdded(p *Player, id int32, name string, channel int) {
	if p.buddy(id) == nil && p.askedBuddies[id] == nil {
		return
	}
	p.putBuddy(Buddy{ID: id, Name: name, Group: defaultBuddyGroup, Channel: channel})
	s.srv.publish(p)
	s.send(buddyChannel(id, channel-1))
}

// deleteBuddy is Character.java deleteBuddy.
func (s *session) deleteBuddy(ctx context.Context, otherCID int32) {
	me := s.player
	if me.buddy(otherCID) != nil {
		if other, _ := s.srv.findOnlineByID(me.world, otherCID); other != nil {
			myID, myName := me.Char.ID, me.Char.Name
			other.session.post(func(op *Player) {
				shows := op.buddy(myID)
				asked := op.askedBuddies[myID]
				if shows == nil && asked == nil {
					return
				}
				if shows != nil {
					*shows = Buddy{ID: myID, Name: myName, Group: defaultBuddyGroup, Channel: -1}
				}
				other.session.send(buddyChannel(myID, -1))
			})
		}
	}
	me.Buddies = slices.DeleteFunc(me.Buddies, func(b *Buddy) bool { return b.ID == otherCID })
	delete(me.askedBuddies, otherCID)
	s.srv.publish(me)
	s.send(buddyList(me.Buddies))
	s.saveBuddiesDB(ctx, me)
	s.nextBuddyRequest()
}

// nextBuddyRequest shows the request that has waited longest (nextPendingRequest).
func (s *session) nextBuddyRequest() {
	me := s.player
	if len(me.BuddyRequests) == 0 {
		return
	}
	next := me.BuddyRequests[0]
	me.BuddyRequests = me.BuddyRequests[1:]
	channel := -1
	if other, _ := s.srv.findOnlineByName(me.world, next.Name); other != nil {
		channel = other.channel
	}
	s.send(buddyRequest(next, channel))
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
