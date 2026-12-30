package channel

import (
	"context"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The cash shop's surprise.

const (
	itemCashSurprise = 5222000
	lockerLimit      = 100
)

// handleCashSurprise opens a box in the cash shop's locker and puts what it had next to it.
// Port of net/server/channel/handlers/CashShopSurpriseHandler.java and of
// openCashShopSurprise in server/CashShop.java.
func (s *session) handleCashSurprise(ctx context.Context, p *packet.Reader) error {
	me := s.player
	if !me.chat.inCashShop {
		return nil
	}
	cashID := p.ReadLong()
	hub := economyOf(s.srv)
	cat := hub.getCatalog(s.srv)
	var pool []cashCatalogEntry
	for _, e := range cat.items {
		if e.OnSale && e.ItemID/10000 != 910 { // not a package
			pool = append(pool, e)
		}
	}
	slices.SortFunc(pool, func(a, b cashCatalogEntry) int { return int(a.SN - b.SN) })
	failed := func() {
		w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_CASH_ITEM_GACHAPON_RESULT)
		w.WriteByteInt(0xE4)
		s.send(w)
	}
	var box, reward *character.Item
	var snapshot []*character.Item
	var store character.ItemStore
	var left int16
	func() {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		st := hub.cashShop[me.Char.ID]
		if st == nil || len(pool) == 0 || len(st.locker) >= lockerLimit {
			return
		}
		i := slices.IndexFunc(st.locker, func(it *character.Item) bool { return itemUniqueID(it) == cashID })
		if i < 0 || st.locker[i].ItemID != itemCashSurprise || st.locker[i].Quantity <= 0 {
			return
		}
		box = st.locker[i]
		reward = s.srv.buildCashItem(pool[s.srv.random(int32(len(pool)))], "")
		box.Quantity--
		left = box.Quantity
		if left <= 0 {
			st.locker = slices.Delete(st.locker, i, i+1)
		}
		st.locker = append(st.locker, reward)
		snapshot, store = slices.Clone(st.locker), st.store
	}()
	if reward == nil {
		failed()
		return nil
	}
	s.srv.givePetRow(ctx, reward) // out of the hub's lock
	if err := hub.store.SaveCashLocker(ctx, store, me.Char.AccountID, snapshot); err != nil {
		return err
	}
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_CASH_ITEM_GACHAPON_RESULT)
	w.WriteByteInt(0xE5)
	w.WriteLong(cashID)
	w.WriteInt(int32(left))
	addCashItemInformation(w, reward, me.Char.AccountID, nil)
	w.WriteInt(reward.ItemID)
	w.WriteByteInt(int(reward.Quantity))
	w.WriteBool(true) // jackpot
	s.send(w)
	return nil
}

// Obstacles of a map.

// maxFieldMobDamage is twice the most an obstacle does in Map/Obj, as
// getMaxObstacleMobDamageFromWz in constants/game/GameConstants.java finds it.
const maxFieldMobDamage = 2 * 1000

// moveEnvironment moves an object of a map, which makes obstacles able to hurt. Scripts do
// not call it yet. Port of server/maps/MapleMap.java moveEnvironment.
func (srv *Server) moveEnvironment(key fieldKey, name string, mode int) {
	hub := misc2Of(srv)
	hub.mu.Lock()
	if hub.environment[key] == nil {
		hub.environment[key] = map[string]int{}
	}
	hub.environment[key][name] = mode
	hub.mu.Unlock()
	w := packet.NewOpcodeWriter(opcodes.Send_FIELD_OBSTACLE_ONOFF)
	w.WriteMapleString(name)
	w.WriteInt(int32(mode))
	srv.sendField(key, w)
}

// sendField sends to everyone on a map.
func (srv *Server) sendField(key fieldKey, w *packet.Writer) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.onField(key, func(o *member, _ *view) { o.send(w) })
}

// handleFieldDamageMob hurts a monster that a moving obstacle hit.
// Port of net/server/channel/handlers/FieldDamageMobHandler.java.
func (s *session) handleFieldDamageMob(p *packet.Reader) {
	me, srv := s.player, s.srv
	oid, damage := p.ReadInt(), p.ReadInt()
	key, hub := me.field(), misc2Of(srv)
	hub.mu.Lock()
	active := len(hub.environment[key]) > 0
	hub.mu.Unlock()
	if !active || damage < 0 || damage > maxFieldMobDamage {
		s.log.Warn("tried to use an obstacle to attack", "character", me.Char.ID, "map", key.mapID, "damage", damage)
		return
	}
	var rewards []reward
	func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		f := srv.fields[key]
		if f == nil {
			return
		}
		i := slices.IndexFunc(f.mobs, func(m *mob) bool { return m.oid == oid })
		if i < 0 {
			return
		}
		w := ints(opcodes.Send_DAMAGE_MONSTER, oid)
		w.WriteByteInt(0)
		w.WriteInt(damage)
		w.WriteInt(0)
		w.WriteInt(0)
		srv.onField(key, func(o *member, _ *view) {
			if o != me.member {
				o.send(w)
			}
		})
		rewards = srv.hurtMob(f, f.mobs[i], me, damage, 0)
	}()
	for _, r := range rewards {
		r.give()
	}
}

// The coconut event: two teams knock coconuts off a tree.
// Port of server/events/gm/Coconut.java and Coconuts.java, without the clock and the end.

const coconutCount = 506

type coconut struct {
	hits     int
	hittable bool
	after    time.Time // it can't be hit before this
}

type coconutEvent struct {
	nuts                            [coconutCount]coconut
	maple, story                    int
	bombings, fallings, stoppedLeft int
}

func coconutHit(id, delay, kind int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_COCONUT_HIT)
	w.WriteShort(id)
	w.WriteShort(delay)
	w.WriteByteInt(kind)
	return w
}

// startCoconut begins the event on a map. Only game masters' commands start it in Java, and
// there is none here yet.
func (srv *Server) startCoconut(key fieldKey) {
	e := &coconutEvent{bombings: 80, fallings: 401, stoppedLeft: 20}
	for i := range e.nuts {
		e.nuts[i] = coconut{hittable: true}
	}
	hub := misc2Of(srv)
	hub.mu.Lock()
	hub.coconuts[key] = e
	hub.mu.Unlock()
	srv.sendField(key, coconutHit(-1, 5000, 0))
}

// Port of net/server/channel/handlers/CoconutHandler.java. chance says how likely a random
// thing is, in percent.
func (s *session) handleCoconut(p *packet.Reader) {
	me, hub := s.player, misc2Of(s.srv)
	id := int(p.ReadShort())
	chance := func(percent int32) bool { return s.random(100) < percent }
	var send []*packet.Writer
	func() {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		e := hub.coconuts[me.field()]
		if e == nil || id < 0 || id >= coconutCount {
			return
		}
		nut, now := &e.nuts[id], s.srv.now()
		if !nut.hittable || now.Before(nut.after) {
			return
		}
		if nut.hits <= 2 || !chance(40) {
			nut.after, nut.hits = now.Add(750*time.Millisecond), nut.hits+1
			send = append(send, coconutHit(id, 1000, 1))
			return
		}
		nut.hittable = false
		if chance(1) && e.stoppedLeft > 0 {
			e.stoppedLeft--
			send = append(send, coconutHit(id, 1000, 1))
			return
		}
		nut.hits = 0
		switch {
		case chance(5) && e.bombings > 0:
			e.bombings--
			send = append(send, coconutHit(id, 1000, 2))
		case e.fallings > 0:
			e.fallings--
			team := "Maple"
			if me.misc2.team == 0 {
				e.maple++
			} else {
				e.story++
				team = "Story"
			}
			score := packet.NewOpcodeWriter(opcodes.Send_COCONUT_SCORE)
			score.WriteShort(e.maple)
			score.WriteShort(e.story)
			send = append(send, coconutHit(id, 1000, 3),
				chat.ServerNotice(chat.NoticePinkText, me.Char.Name+" of Team "+team+" knocks down a coconut."), score)
		}
	}()
	for _, w := range send {
		s.toMap(w)
	}
}

// The snowball event: each team rolls its snowball, and can stall the other's snowman.
// Port of server/events/gm/Snowball.java, without the clock and the end.

const snowmanHP = 1000

type snowball struct {
	position, hits, hp int
}

type snowballEvent struct{ balls [2]snowball }

// rollSnowball is the port of tools/PacketCreator.java rollSnowBall, not for entering.
func (e *snowballEvent) roll(state int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SNOWBALL_STATE)
	w.WriteByteInt(state)
	w.WriteInt(int32(e.balls[0].hp / 75))
	w.WriteInt(int32(e.balls[1].hp / 75))
	for _, b := range e.balls {
		w.WriteShort(b.position)
		w.WriteByteInt(-1)
	}
	return w
}

// startSnowball begins the event on a map. Like the coconut one, nothing does yet.
func (srv *Server) startSnowball(key fieldKey) {
	e := &snowballEvent{}
	for i := range e.balls {
		e.balls[i] = snowball{hits: 3, hp: snowmanHP}
	}
	hub := misc2Of(srv)
	hub.mu.Lock()
	hub.snowballs[key] = e
	w := e.roll(1)
	hub.mu.Unlock()
	srv.sendField(key, w)
}

// Port of net/server/channel/handlers/SnowballHandler.java and Snowball.hit. what is 0 or 1
// for a hit at a snowman, 2 or 3 at a snowball; its last bit is the team.
func (s *session) handleSnowball(p *packet.Reader) {
	me, hub, key := s.player, misc2Of(s.srv), s.player.field()
	what, team := int(p.ReadSignedByte()), me.misc2.team&1
	now := s.srv.now()
	var send []*packet.Writer
	func() {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		e := hub.snowballs[key]
		if e == nil || what < 0 || what > 3 || what%2 != team {
			return
		}
		ball, other := &e.balls[team], &e.balls[1-team]
		if ball.hp == 0 || now.Sub(me.misc2.snowball) < 500*time.Millisecond {
			return
		}
		me.misc2.snowball = now
		damage := 0
		switch {
		case what < 2 && other.hp > 0:
			damage = 10
		case what >= 2 && s.random(100) < 3:
			damage = 45
		case what >= 2:
			damage = 15
		}
		// Java counts every hit with damage below 2 against the three that move the ball,
		// and takes HP only for those without.
		if what < 2 {
			if damage > 0 {
				ball.hits--
			} else {
				send = append(send, e.roll(1))
			}
		}
		if ball.hits == 0 {
			ball.position++
			ball.hits = 3
			send = append(send, e.roll(0), e.roll(1))
			if stage := slices.Index([]int{45, 290, 560}, ball.position); stage >= 0 {
				m := packet.NewOpcodeWriter(opcodes.Send_SNOWBALL_MESSAGE)
				m.WriteByteInt(1 - team)
				m.WriteByteInt(stage + 1)
				send = append(send, m)
			}
		}
		hit := packet.NewOpcodeWriter(opcodes.Send_HIT_SNOWBALL)
		hit.WriteByteInt(what)
		hit.WriteShort(damage)
		hit.WriteShort(0)
		send = append(send, hit)
	}()
	for _, w := range send {
		s.toMap(w)
	}
}
