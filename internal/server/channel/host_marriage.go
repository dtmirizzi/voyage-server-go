package channel

import (
	"context"
	"database/sql"
	"errors"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The wedding rings of scripts, and the end of marriages and engagements. Port of
// net/server/channel/handlers/RingActionHandler.java and client/Ring.java.

// marriageStore keeps rings and who is married to whom.
type marriageStore interface {
	// CreateRings makes the two rows of a pair of rings and returns their ids.
	CreateRings(ctx context.Context, itemID, first int32, firstName string, second int32, secondName string) (int32, int32, error)
	// CreateRelationship makes a row of marriages and returns its id.
	CreateRelationship(ctx context.Context, groomID, brideID int32) (int32, error)
	// RemoveRings deletes a pair of rings.
	RemoveRings(ctx context.Context, ringID, partnerRingID int32) error
	// EndRelationship deletes a row of marriages.
	EndRelationship(ctx context.Context, id int32) error
	// PartOffline ends the marriage or engagement of a character that is not logged in. An
	// engaged one also loses its engagement item.
	PartOffline(ctx context.Context, characterID int32, engaged bool) error
	// MarriageOf is the row of marriages of a character, -1 if there is none.
	MarriageOf(ctx context.Context, characterID int32) (int32, error)
	// Couple is the husband and wife of a row of marriages, zeros if there is none.
	Couple(ctx context.Context, marriageID int32) (groom, bride int32, err error)
	// CharacterName is the name of a character, "" if there is none.
	CharacterName(ctx context.Context, characterID int32) (string, error)
}

// CreateRings is client/Ring.java createRing.
func (d *DB) CreateRings(ctx context.Context, itemID, first int32, firstName string, second int32, secondName string) (a, b int32, err error) {
	err = inTx(ctx, d.sql, func(tx *sql.Tx) error {
		ids, err := freeCashIDs(ctx, tx, 2)
		if err != nil {
			return err
		}
		a, b = ids[0], ids[1]
		const insert = "INSERT INTO rings (id, itemid, partnerRingId, partnerChrId, partnername) VALUES (?, ?, ?, ?, ?)"
		if _, err := tx.ExecContext(ctx, insert, a, itemID, b, second, secondName); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, insert, b, itemID, a, first, firstName)
		return err
	})
	return a, b, err
}

// freeCashIDs are the lowest ids that no ring and no pet has, as
// client/inventory/manipulator/CashIdGenerator.java gives them out.
func freeCashIDs(ctx context.Context, tx *sql.Tx, n int) (free []int32, err error) {
	rows, err := tx.QueryContext(ctx, "SELECT id FROM rings UNION SELECT petid FROM pets ORDER BY 1")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	next := int32(1)
	for len(free) < n && rows.Next() {
		var used int32
		if err := rows.Scan(&used); err != nil {
			return nil, err
		}
		for ; next < used && len(free) < n; next++ {
			free = append(free, next)
		}
		next = max(next, used+1)
	}
	for ; len(free) < n; next++ {
		free = append(free, next)
	}
	return free, rows.Err()
}

// CreateRelationship is net/server/world/World.java addRelationshipToDb.
func (d *DB) CreateRelationship(ctx context.Context, groomID, brideID int32) (int32, error) {
	res, err := d.sql.ExecContext(ctx, "INSERT INTO marriages (husbandid, wifeid) VALUES (?, ?)", groomID, brideID)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	return int32(id), err
}

// RemoveRings is client/Ring.java removeRing.
func (d *DB) RemoveRings(ctx context.Context, ringID, partnerRingID int32) error {
	return inTx(ctx, d.sql, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM rings WHERE id IN (?, ?)", ringID, partnerRingID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE inventoryequipment SET ringid = -1 WHERE ringid IN (?, ?)", ringID, partnerRingID)
		return err
	})
}

// EndRelationship is net/server/world/World.java deleteRelationshipFromDb.
func (d *DB) EndRelationship(ctx context.Context, id int32) error {
	_, err := d.sql.ExecContext(ctx, "DELETE FROM marriages WHERE marriageid = ?", id)
	return err
}

// PartOffline is RingActionHandler.java eraseEngagementOffline and breakEngagementOffline.
func (d *DB) PartOffline(ctx context.Context, characterID int32, engaged bool) error {
	return inTx(ctx, d.sql, func(tx *sql.Tx) error {
		if engaged {
			if _, err := tx.ExecContext(ctx, "UPDATE inventoryitems i JOIN characters c ON c.id = i.characterid "+
				"SET i.expiration = 0 WHERE c.id = ? AND c.marriageItemId > 0 AND i.itemid = c.marriageItemId", characterID); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "UPDATE characters SET marriageItemId = -1, partnerId = -1 WHERE id = ?", characterID)
		return err
	})
}

// CharacterName is client/Character.java getNameById.
func (d *DB) CharacterName(ctx context.Context, characterID int32) (name string, err error) {
	err = d.sql.QueryRowContext(ctx, "SELECT name FROM characters WHERE id = ?", characterID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}

// stored runs a change of the marriage rows, if the store has them, and logs a failure.
func (s *session) stored(do func(context.Context, marriageStore) error) {
	store, ok := s.srv.store.(marriageStore)
	if !ok {
		s.log.Error("there is nowhere that marriages are kept", "character", s.player.Char.ID)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := do(ctx, store); err != nil {
		s.log.Error("could not save a marriage", "character", s.player.Char.ID, "err", err)
	}
}

// Port of tools/PacketCreator.java marriageMessage: 0 is for the guild, 1 for the family.
func marriageMessage(kind int, name string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_NOTIFY_MARRIAGE)
	w.WriteByteInt(kind)
	w.WriteMapleString("> " + name)
	return w
}

// announceMarriage is client/Character.java broadcastMarriageMessage.
func (s *session) announceMarriage() {
	srv, me := s.srv, s.player
	hub := srv.social()
	var guild, family []int32
	hub.mu.Lock()
	if g := hub.guilds[hub.guildByChar[me.Char.ID]]; g != nil {
		guild = g.memberIDs()
	}
	if mine := hub.familyByChar[me.Char.ID]; mine != nil {
		for id, e := range hub.familyByChar {
			if e.familyID == mine.familyID {
				family = append(family, id)
			}
		}
	}
	hub.mu.Unlock()
	srv.broadcastToIDs(me.world, guild, 0, marriageMessage(0, me.Char.Name))
	srv.broadcastToIDs(me.world, family, 0, marriageMessage(1, me.Char.Name))
}

// wearWeddingRing gives the player its ring of a pair. It belongs to the player.
func (s *session) wearWeddingRing(r Ring) {
	it := s.srv.book().newEquip(r.ItemID)
	it.Equip.RingID = r.ID
	s.player.addRing(r)
	s.addFromDrop(it)
	s.player.unsaved = true
	s.announceMarriage()
}

// GiveMarriageRings makes a pair of wedding rings and gives one to the player and one to
// the partner. Port of RingActionHandler.java giveMarriageRings.
func (t *npcTalk) GiveMarriageRings(partner *script.Client, ringID int32) {
	t.changing()
	other := sessionOf(partner)
	book := t.s.srv.book()
	store, ok := t.s.srv.store.(marriageStore)
	if other == nil || other == t.s || !ok || book == nil || !book.itemInfo(ringID).known {
		panic("cannot give wedding rings")
	}
	me, them := t.p.member, other.player.member
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	mine, theirs, err := store.CreateRings(ctx, ringID, me.id, me.name, them.id, them.name)
	if err != nil {
		t.s.log.Error("could not make wedding rings", "err", err)
		return
	}
	t.s.wearWeddingRing(Ring{ID: mine, PartnerRingID: theirs, PartnerID: them.id, ItemID: ringID, PartnerName: them.name})
	other.later(func(*Player) {
		other.wearWeddingRing(Ring{ID: theirs, PartnerRingID: mine, PartnerID: me.id, ItemID: ringID, PartnerName: me.name})
	})
}

// BreakMarriageRing ends a marriage or engagement over a ring or token that the player has.
func (t *npcTalk) BreakMarriageRing(ringItemID int32) {
	t.changing()
	breakMarriageRing(t.s, ringItemID)
}

// breakMarriageRing handles breaking a ring or engagement token.
// Port of RingActionHandler.java breakMarriageRing.
func breakMarriageRing(s *session, itemID int32) {
	me := s.player
	kind := character.InventoryType(itemID / 1000000)
	inv := me.Char.Inventory(kind)
	if inv == nil {
		return
	}
	item := inv.FindByID(itemID)
	ring := item != nil && itemID/10 == 111280
	token := item != nil && kind == character.InventoryEtc && itemID/10000 == 403
	if !ring && !token {
		return
	}
	shown := *item // ending an engagement takes it
	if me.Char.PartnerID > 0 {
		if ring {
			breakMarriage(s)
		} else {
			breakEngagement(s)
		}
	}
	s.throw(&drop{item: &shown, id: shown.ItemID}, true) // disappearingItemDrop: only a show
}

// partnerOf returns the partner's member, or nil, and its name.
func (s *session) partnerOf(partnerID int32) (partner *member, name string) {
	if partner, _ = s.srv.findOnlineByID(s.world, partnerID); partner != nil {
		return partner, partner.name
	}
	s.stored(func(ctx context.Context, store marriageStore) (err error) {
		name, err = store.CharacterName(ctx, partnerID)
		return err
	})
	return nil, name
}

// part ends what is between the player and its partner. It belongs to the player.
func (s *session) part() {
	me := s.player
	s.send(partnerMoved(0, 0))
	me.Char.PartnerID, me.Char.MarriageItemID, me.RelationshipID = -1, -1, -1
	me.unsaved = true
}

// forgetWeddingRing is RingActionHandler.java resetRingId and addMarriageRing(null).
func (p *Player) forgetWeddingRing() {
	if p.MarriageRing == nil {
		return
	}
	for _, kind := range []character.InventoryType{character.InventoryEquip, character.InventoryEquipped} {
		if it := p.Char.Inventory(kind).FindByID(p.MarriageRing.ItemID); it != nil && it.Equip != nil {
			it.Equip.RingID = -1
			break
		}
	}
	p.MarriageRing = nil
}

// endRelationship deletes the player's row of marriages.
func (s *session) endRelationship() {
	if id := s.player.RelationshipID; id > 0 {
		s.stored(func(ctx context.Context, store marriageStore) error { return store.EndRelationship(ctx, id) })
	}
}

// breakMarriage ends a marriage. Port of RingActionHandler.java breakMarriage.
func breakMarriage(s *session) {
	me := s.player
	partnerID := me.Char.PartnerID
	if partnerID <= 0 {
		return
	}
	s.endRelationship()
	if r := me.MarriageRing; r != nil {
		s.stored(func(ctx context.Context, store marriageStore) error {
			return store.RemoveRings(ctx, r.ID, r.PartnerRingID)
		})
	}
	partner, name := s.partnerOf(partnerID)
	if partner == nil {
		s.stored(func(ctx context.Context, store marriageStore) error { return store.PartOffline(ctx, partnerID, false) })
	} else {
		other, myName := partner.session, me.Char.Name
		other.later(func(p *Player) {
			other.tell(chat.NoticePinkText, myName+" has decided to break up the marriage.")
			p.forgetWeddingRing()
			other.part()
			other.srv.publish(p)
		})
	}
	s.tell(chat.NoticePinkText, "You have successfully break the marriage with "+name+".")
	me.forgetWeddingRing()
	s.part()
	s.srv.publish(me)
}

// takeOne takes one of an item out of the etc inventory, if the player has it.
func (s *session) takeOne(itemID int32) {
	inv := s.player.Char.Inventory(character.InventoryEtc)
	if it := inv.FindByID(itemID); it != nil {
		s.take(inv, it, 1, false)
	}
}

// breakEngagement ends an engagement. Port of RingActionHandler.java breakEngagement.
func breakEngagement(s *session) {
	me := s.player
	partnerID, itemID := me.Char.PartnerID, me.Char.MarriageItemID
	s.endRelationship()
	partner, name := s.partnerOf(partnerID)
	if partner == nil {
		s.stored(func(ctx context.Context, store marriageStore) error { return store.PartOffline(ctx, partnerID, true) })
	} else {
		other, myName := partner.session, me.Char.Name
		theirItem := itemID - 1
		if me.Char.Gender == 0 {
			theirItem = itemID + 1
		}
		other.later(func(p *Player) {
			other.tell(chat.NoticePinkText, myName+" has decided to break up the engagement.")
			other.takeOne(theirItem)
			other.part()
			other.srv.publish(p)
		})
	}
	s.takeOne(itemID)
	s.tell(chat.NoticePinkText, "You have successfully break the engagement with "+name+".")
	s.part()
	s.srv.publish(me)
}
