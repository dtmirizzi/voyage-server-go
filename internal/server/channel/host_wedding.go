package channel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/script"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

// The reservations of weddings. Port of the wedding parts of
// net/server/channel/Channel.java and net/server/world/World.java, and of
// net/server/task/WeddingReservationTask.java.

// weddingInterval is WEDDING_RESERVATION_INTERVAL.
func (srv *Server) weddingInterval() time.Duration {
	return time.Duration(srv.cfg.game().WeddingReservationInterval) * time.Minute
}

// The two places to marry, as indexes.
const (
	chapel = iota
	cathedral
)

func venueOf(isCathedral bool) int {
	if isCathedral {
		return cathedral
	}
	return chapel
}

var venueNames = [2]string{chapel: "Chapel", cathedral: "Cathedral"}

// queuedMarriage is a wedding that is booked, and who is invited to it.
type queuedMarriage struct {
	cathedral, premium bool
	groom, bride       int32
	guests             map[int32]bool
}

// ongoingWedding is the wedding that a place holds now. One with id 0 is none.
type ongoingWedding struct {
	id      int32
	premium bool
	guests  map[int32]bool
	// timeout closes it if the couple does not show up; nil once they have.
	timeout *time.Timer
}

// hallChannel is a channel's two places to marry. In a queue, 0 is an empty slot.
type hallChannel struct {
	queue   [2][]int32
	ongoing [2]ongoingWedding
	start   time.Time // when the last wedding started
}

// hallWorld is a world's weddings.
type hallWorld struct {
	queued   map[int32]*queuedMarriage // by marriage id
	channels map[int]*hallChannel
	task     *time.Timer
}

// hallOf returns the weddings of a world. hub.mu must be held.
func (h *misc2Hub) hallOf(worldID int) *hallWorld {
	w := h.halls[worldID]
	if w == nil {
		w = &hallWorld{queued: map[int32]*queuedMarriage{}, channels: map[int]*hallChannel{}}
		h.halls[worldID] = w
	}
	return w
}

// channelHall returns a channel's places. hub.mu must be held.
func (h *misc2Hub) channelHall(srv *Server, key channelKey) *hallChannel {
	w := h.hallOf(key.world)
	c := w.channels[key.channel]
	if c == nil {
		// a placeholder for the first wedding reservation ever, as Channel's constructor has
		c = &hallChannel{start: srv.now().Add(10 * time.Second)}
		w.channels[key.channel] = c
	}
	return c
}

// openHall starts a channel's weddings, and the world's task that starts them one after
// another. The returned function ends them.
func (srv *Server) openHall(ch *world.Channel) (stop func()) {
	key := channelKey{ch.WorldID(), ch.ID()}
	hub := misc2Of(srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	hub.channelHall(srv, key)
	if w := hub.hallOf(key.world); w.task == nil {
		w.task = srv.after(srv.weddingInterval(), func() { srv.weddingTick(key.world) })
	}
	return func() {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		w := hub.hallOf(key.world)
		if c := w.channels[key.channel]; c != nil {
			for _, o := range c.ongoing {
				if o.timeout != nil {
					o.timeout.Stop()
				}
			}
			delete(w.channels, key.channel)
		}
		if len(w.channels) == 0 && w.task != nil {
			w.task.Stop()
			w.task = nil
		}
	}
}

// weddingTick starts the next wedding of each place of a world.
// Port of WeddingReservationTask.java run.
func (srv *Server) weddingTick(worldID int) {
	hub := misc2Of(srv)
	hub.mu.Lock()
	w := hub.hallOf(worldID)
	if w.task == nil { // the channels have closed
		hub.mu.Unlock()
		return
	}
	w.task.Stop() // when it is not what brought us here
	w.task = srv.after(srv.weddingInterval(), func() { srv.weddingTick(worldID) })
	ids := slices.Sorted(maps.Keys(w.channels))
	hub.mu.Unlock()
	for _, channel := range ids {
		key := channelKey{worldID, channel}
		for _, venue := range []int{cathedral, chapel} {
			srv.startNextWedding(key, venue)
		}
	}
}

// startNextWedding takes the next slot of a place. Port of getNextWeddingReservation and
// setOngoingWedding.
func (srv *Server) startNextWedding(key channelKey, venue int) {
	hub := misc2Of(srv)
	hub.mu.Lock()
	c := hub.channelHall(srv, key)
	var next ongoingWedding
	var couple [2]int32
	if queue := c.queue[venue]; len(queue) > 0 {
		id := queue[0]
		c.queue[venue] = queue[1:]
		w := hub.hallOf(key.world)
		if q := w.queued[id]; q != nil {
			next = ongoingWedding{id: id, premium: q.premium, guests: q.guests}
			couple = [2]int32{q.groom, q.bride}
			delete(w.queued, id)
		}
	}
	c.start = srv.now()
	if next.id != 0 {
		var mine *time.Timer
		mine = srv.after(time.Duration(srv.cfg.game().WeddingReservationTimeout)*time.Minute, func() {
			hub.mu.Lock()
			defer hub.mu.Unlock()
			// not if the couple came, or another wedding has the place
			if o := c.ongoing[venue]; o.timeout == mine {
				c.ongoing[venue] = ongoingWedding{}
			}
		})
		next.timeout = mine
	}
	if old := c.ongoing[venue].timeout; old != nil {
		old.Stop()
	}
	c.ongoing[venue] = next
	hub.mu.Unlock()
	if next.id != 0 {
		text := srv.characterName(couple[0]) + " and " + srv.characterName(couple[1]) + "'s wedding is going to be started at " +
			venueNames[venue] + " on Channel " + strconv.Itoa(key.channel) + "."
		srv.toWorld(key.world, chat.ServerNotice(chat.NoticePinkText, text))
	}
}

// characterName is client/Character.java getNameById, "" if there is none.
func (srv *Server) characterName(id int32) string {
	store, ok := srv.store.(marriageStore)
	if !ok {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	name, err := store.CharacterName(ctx, id)
	if err != nil {
		srv.log.Error("could not read a name", "character", id, "err", err)
	}
	return name
}

// closeOngoingWedding is Channel.java closeOngoingWedding.
func (srv *Server) closeOngoingWedding(key channelKey, isCathedral bool) {
	hub := misc2Of(srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	c, venue := hub.channelHall(srv, key), venueOf(isCathedral)
	if old := c.ongoing[venue].timeout; old != nil {
		old.Stop()
	}
	c.ongoing[venue] = ongoingWedding{}
}

// CloseOngoingWedding is em.getChannelServer().closeOngoingWedding of the wedding events.
func (ce *channelEvents) CloseOngoingWedding(isCathedral bool) {
	ce.srv.closeOngoingWedding(channelKey{ce.ch.WorldID(), ce.ch.ID()}, isCathedral)
}

// reservationStatus is getWeddingReservationStatus: 0 if the wedding is under way, its
// place in the queue from 1, or -1. hub.mu must be held.
func (c *hallChannel) reservationStatus(id int32, venue int) int32 {
	if c.ongoing[venue].id == id && id != 0 {
		return 0
	}
	if i := slices.Index(c.queue[venue], id); i >= 0 && id != 0 {
		return int32(i + 1)
	}
	return -1
}

// weddingTimeLeft is Channel.java getTimeLeft, which has no words for a time that is over.
func weddingTimeLeft(left time.Duration) string {
	if left < 0 {
		return "null"
	}
	out := ""
	if left >= time.Hour {
		out += fmt.Sprintf("%d hours, ", int(left/time.Hour))
	}
	if left >= time.Minute {
		out += fmt.Sprintf("%d minutes, ", int(left/time.Minute)%60)
	}
	return out + fmt.Sprintf("%d seconds", int(left/time.Second)%60)
}

// marriages reads the rows of who is married to whom. It panics if there are none to
// read, which ends a script.
func (srv *Server) marriages(read func(context.Context, marriageStore) error) {
	store, ok := srv.store.(marriageStore)
	if !ok {
		panic("there is nowhere that marriages are kept")
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := read(ctx, store); err != nil {
		panic(fmt.Sprintf("could not read the marriages: %v", err))
	}
}

// MarriageOf is net/server/world/World.java getRelationshipId: the row of marriages of a
// character, or -1.
func (d *DB) MarriageOf(ctx context.Context, characterID int32) (id int32, err error) {
	err = d.sql.QueryRowContext(ctx, "SELECT marriageid FROM marriages WHERE husbandid = ? OR wifeid = ?",
		characterID, characterID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return -1, nil
	}
	return id, err
}

// Couple is the husband and wife of a row of marriages, zeros if there is none.
func (d *DB) Couple(ctx context.Context, marriageID int32) (groom, bride int32, err error) {
	err = d.sql.QueryRowContext(ctx, "SELECT husbandid, wifeid FROM marriages WHERE marriageid = ?", marriageID).
		Scan(&groom, &bride)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	return groom, bride, err
}

// queuedWedding returns whether a marriage has a booked wedding, and where.
func (srv *Server) queuedWedding(worldID int, id int32) (isCathedral, ok bool) {
	hub := misc2Of(srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	q := hub.hallOf(worldID).queued[id]
	if q == nil {
		return false, false
	}
	return q.cathedral, true
}

// addWeddingGuest is World.java addMarriageGuest: false if there is no such wedding or the
// guest is invited already.
func (srv *Server) addWeddingGuest(worldID int, id, guest int32) bool {
	hub := misc2Of(srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	q := hub.hallOf(worldID).queued[id]
	if q == nil || q.guests[guest] {
		return false
	}
	q.guests[guest] = true
	return true
}

// coupleForGuest is World.java getWeddingCoupleForGuest: who marries at the wedding that a
// guest is invited to, the one that comes soonest.
func (srv *Server) coupleForGuest(worldID int, guest int32, isCathedral bool) (groom, bride int32, ok bool) {
	hub := misc2Of(srv)
	venue := venueOf(isCathedral)
	hub.mu.Lock()
	w := hub.hallOf(worldID)
	ids := slices.Sorted(maps.Keys(w.channels))
	for _, channel := range ids {
		if o := w.channels[channel].ongoing[venue]; o.guests[guest] {
			hub.mu.Unlock()
			srv.marriages(func(ctx context.Context, store marriageStore) (err error) {
				groom, bride, err = store.Couple(ctx, o.id)
				return err
			})
			return groom, bride, groom != 0
		}
	}
	defer hub.mu.Unlock()
	var possible []int32
	for _, id := range slices.Sorted(maps.Keys(w.queued)) {
		if q := w.queued[id]; q.guests[guest] && q.cathedral == isCathedral {
			possible = append(possible, id)
		}
	}
	if len(possible) == 0 {
		return 0, 0, false
	}
	chosen := possible[0]
	if len(possible) > 1 {
		chosen = 0
		soonest := int32(1<<31 - 1)
		for _, id := range possible {
			for _, channel := range ids {
				if pos := w.channels[channel].reservationStatus(id, venue); pos != -1 && pos < soonest {
					chosen, soonest = id, pos
					break
				}
			}
		}
	}
	q := w.queued[chosen]
	if q == nil {
		return 0, 0, false
	}
	return q.groom, q.bride, true
}

// ---- WeddingHall ----

var (
	_ script.WeddingHall   = (*npcTalk)(nil)
	_ script.WeddingCloser = (*channelEvents)(nil)
)

// RelationshipID is World.getRelationshipId.
func (t *npcTalk) RelationshipID(characterID int32) (id int32) {
	t.s.srv.marriages(func(ctx context.Context, store marriageStore) (err error) {
		id, err = store.MarriageOf(ctx, characterID)
		return err
	})
	return id
}

// WorldPlayer is getWorldServer().getPlayerStorage().getCharacterById.
func (t *npcTalk) WorldPlayer(characterID int32) *script.Client {
	m, _ := t.s.srv.findOnlineByID(t.p.world, characterID)
	if m == nil {
		return nil
	}
	return t.s.clientOf(m)
}

// ChannelPlayer is getChannelServer().getPlayerStorage().getCharacterById.
func (t *npcTalk) ChannelPlayer(characterID int32) *script.Client {
	m, _ := t.s.srv.findOnlineByID(t.p.world, characterID)
	if m == nil || m.channel != t.p.channel {
		return nil
	}
	return t.s.clientOf(m)
}

// hall runs f on the places of the player's channel, under the lock.
func (t *npcTalk) hall(f func(w *hallWorld, c *hallChannel)) {
	hub := misc2Of(t.s.srv)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	key := channelKey{t.p.world, t.p.channel}
	f(hub.hallOf(key.world), hub.channelHall(t.s.srv, key))
}

func (w *hallWorld) reserved(c *hallChannel, id int32) bool {
	return w.queued[id] != nil || id != 0 && (c.ongoing[cathedral].id == id || c.ongoing[chapel].id == id)
}

// IsWeddingReserved is Channel.java isWeddingReserved.
func (t *npcTalk) IsWeddingReserved(weddingID int32) (reserved bool) {
	t.hall(func(w *hallWorld, c *hallChannel) { reserved = w.reserved(c, weddingID) })
	return reserved
}

// WeddingReservationTimeLeft is Channel.java getWeddingReservationTimeLeft.
func (t *npcTalk) WeddingReservationTimeLeft(weddingID int32) (left *string) {
	t.hall(func(_ *hallWorld, c *hallChannel) {
		venue := cathedral
		status := c.reservationStatus(weddingID, venue)
		if status < 0 {
			venue = chapel
			status = c.reservationStatus(weddingID, venue)
		}
		if status < 0 {
			return
		}
		text := venueNames[venue] + " - RIGHT NOW"
		if status > 0 {
			at := c.start.Add(time.Duration(status) * t.s.srv.weddingInterval())
			text = venueNames[venue] + " - " + weddingTimeLeft(at.Sub(t.s.srv.now())) + " from now"
		}
		left = &text
	})
	return left
}

// OngoingWedding is Channel.java getOngoingWedding.
func (t *npcTalk) OngoingWedding(isCathedral bool) (id *int32) {
	t.hall(func(_ *hallWorld, c *hallChannel) {
		if o := c.ongoing[venueOf(isCathedral)]; o.id != 0 {
			id = &o.id
		}
	})
	return id
}

// OngoingWeddingType is Channel.java getOngoingWeddingType: whether it is premium.
func (t *npcTalk) OngoingWeddingType(isCathedral bool) (premium bool) {
	t.hall(func(_ *hallWorld, c *hallChannel) { premium = c.ongoing[venueOf(isCathedral)].premium })
	return premium
}

// AcceptOngoingWedding is Channel.java acceptOngoingWedding: the couple showed up.
func (t *npcTalk) AcceptOngoingWedding(isCathedral bool) (ok bool) {
	t.changing()
	t.hall(func(_ *hallWorld, c *hallChannel) {
		o := &c.ongoing[venueOf(isCathedral)]
		if o.timeout != nil {
			o.timeout.Stop()
			o.timeout, ok = nil, true
		}
	})
	return ok
}

// IsOngoingWeddingGuest is Channel.java isOngoingWeddingGuest.
func (t *npcTalk) IsOngoingWeddingGuest(isCathedral bool, characterID int32) (guest bool) {
	t.hall(func(_ *hallWorld, c *hallChannel) { guest = c.ongoing[venueOf(isCathedral)].guests[characterID] })
	return guest
}

// PushWeddingReservation books a wedding, and returns its place in the queue, or -1.
// Port of Channel.java pushWeddingReservation.
func (t *npcTalk) PushWeddingReservation(weddingID int32, isCathedral, premium bool, groom, bride int32) (place int32) {
	t.changing()
	place = -1
	t.hall(func(w *hallWorld, c *hallChannel) {
		if w.reserved(c, weddingID) {
			return
		}
		w.queued[weddingID] = &queuedMarriage{cathedral: isCathedral, premium: premium, groom: groom, bride: bride, guests: map[int32]bool{}}
		venue := venueOf(isCathedral)
		for range t.s.srv.cfg.game().WeddingReservationDelay - 1 - len(c.queue[venue]) {
			c.queue[venue] = append(c.queue[venue], 0) // empty slots to fill the waiting time
		}
		c.queue[venue] = append(c.queue[venue], weddingID)
		place = int32(len(c.queue[venue]))
	})
	return place
}

// WeddingReservationStatus is Channel.java getWeddingReservationStatus.
func (t *npcTalk) WeddingReservationStatus(weddingID int32, isCathedral bool) (status int32) {
	t.hall(func(_ *hallWorld, c *hallChannel) { status = c.reservationStatus(weddingID, venueOf(isCathedral)) })
	return status
}
