package channel

import (
	"context"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Hit numbers made in Voyage-Editor: items of the Cash tab, 5600000 to 5600999. Using one
// puts its numbers on what one hits, for everyone to see; using it again takes them off.
// Which one is on is kept with the character, and counts only while the item is there and
// hasn't run out.
//
// Port of client/HitNumbers.java, and of openQuests of tools/PacketCreator.java.

func isHitNumbers(item int32) bool { return item >= 5600000 && item <= 5600999 }

// Port of tools/PacketCreator.java hitNumbers.
func hitNumbersPacket(character, item int32) *packet.Writer {
	return ints(opcodes.Send_HIT_NUMBERS, character, item)
}

// openQuests has quests open whatever their dates in the game's data.
// Port of tools/PacketCreator.java openQuests.
func openQuests(quests ...int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SET_QUEST_TIME)
	w.WriteByteInt(len(quests))
	for _, id := range quests {
		w.WriteInt(id)
		w.WriteLong(zeroTime)
		w.WriteLong(defaultTime)
	}
	return w
}

// holidayQuests is Quest.java HOLIDAY_PQ.
var holidayQuests = []int32{28002, 28003, 28004}

func (p *Player) shownHitNumbers() int32 {
	if on := p.hitNumbers; on != 0 && p.hasHitNumbers(on, time.Now().UnixMilli()) {
		return on
	}
	return 0
}

// hasHitNumbers reports whether the player has the item, and it hasn't run out.
func (p *Player) hasHitNumbers(item int32, now int64) bool {
	return slices.ContainsFunc(p.Char.Inventory(character.InventoryCash).ListByID(item), func(it *character.Item) bool {
		return it.Expiration == -1 || it.Expiration > now
	})
}

// shownHitNumbers is Character.java getHitNumbers: the item whose numbers show, or 0.
func (s *session) shownHitNumbers() int32 { return s.player.shownHitNumbers() }

// useHitNumbers puts one on, or takes it off when it is on.
func (s *session) useHitNumbers(slot int16, item int32) {
	it := s.player.Char.Inventory(character.InventoryCash).Item(slot)
	if it != nil && it.ItemID == item && s.player.hasHitNumbers(item, s.srv.now().UnixMilli()) && s.player.Char.HP > 0 {
		if s.shownHitNumbers() == item {
			item = 0
		}
		s.putHitNumbers(item)
	}
	s.enableActions()
}

func (s *session) putHitNumbers(item int32) {
	me := s.player
	me.hitNumbers = item
	s.saveHitNumbers()
	s.srv.publish(me)
	w := hitNumbersPacket(me.Char.ID, item)
	s.send(w)
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.witnesses(me, func(o *member, _ *view) { o.send(w) })
}

// hitNumbersGone takes them off again when the item that was on is gone.
func (s *session) hitNumbersGone(item int32) {
	if isHitNumbers(item) && s.player.hitNumbers == item && !s.player.hasHitNumbers(item, s.srv.now().UnixMilli()) {
		s.putHitNumbers(0)
	}
}

func (s *session) saveHitNumbers() {
	db := s.srv.sqlDB()
	if db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if _, err := db.ExecContext(ctx, "UPDATE characters SET hitnumbers = ? WHERE id = ?",
		s.player.hitNumbers, s.player.Char.ID); err != nil {
		s.log.Error("could not keep the hit numbers", "err", err)
	}
}

// loadHitNumbers reads what a character that comes in had on. One whose item was put away,
// or has run out, since is off for good. Port of HitNumbers.java check.
func (s *session) loadHitNumbers(ctx context.Context) {
	if db := s.srv.sqlDB(); db != nil {
		if err := db.QueryRowContext(ctx, "SELECT hitnumbers FROM characters WHERE id = ?",
			s.player.Char.ID).Scan(&s.player.hitNumbers); err != nil {
			s.log.Error("could not load the hit numbers", "err", err)
		}
	}
	if s.player.hitNumbers != 0 && s.shownHitNumbers() == 0 {
		s.player.hitNumbers = 0
		s.saveHitNumbers()
	}
}
