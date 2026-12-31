package channel

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Who may touch what.
//
// A Player belongs to the goroutine of its session, the one in session.run. No other one
// reads or writes it, so it needs no lock. The others have a member instead, which is
// what Server.players lists:
//
//   - what never changes while the player is in the world is in the member itself;
//   - what others look at is in a view, a copy its owner makes after each change. A view
//     never changes, so what is read from one belongs together;
//   - what others want done goes to the session's inbox, and its goroutine does it;
//   - packets go straight to the session's queue (session.send), which keeps the order in
//     which Java sends them.
//
// Server.mu guards the list, and what the sessions share that is no player's. Nothing waits
// while holding it, and posting to an inbox does not wait either.
//
// In Java every thread uses every Character, with a lock for each few fields.

// inboxSize is how much may wait for a session that is busy with the database.
const inboxSize = 1024

// member is a player in the world as the other sessions know it.
type member struct {
	// Set before the member is listed, and only read after that.
	id, account    int32
	since          time.Time // when it came into the world
	name           string
	world, channel int
	session        *session // for send, close and post

	now atomic.Pointer[view] // stored by the owner only

	gmLevel atomic.Int32 // of the character; stored by the owner only

	shown bool // someone has seen it, see look; guarded by Server.mu

	// saving is held while the character's row is written, which happens outside the
	// owner's goroutine for an autosave. It keeps the writes in order, and guards no state.
	saving sync.Mutex

	mobs int // how many monsters it controls; guarded by Server.mu

	hp atomic.Uint64 // the HP and most HP its party sees, see hpBar; stored by the owner only

	// The boss whose HP bar it was last sent, and when. Guarded by Server.mu.
	boss   *mob
	bossAt time.Time

	// party is the id of its party, 0 or less for none, see partydrops.go.
	party atomic.Int32

	// The scrolling message is away, for so many runs of the task that brings it back.
	// Guarded by Server.mu.
	quiet    bool
	quietFor int
}

// view is what others see of a player at one moment. Nothing in it is changed once it is
// published.
type view struct {
	mapID      int32
	level      int32
	instance   int32 // of the event whose maps it is on, 0 for the channel's own
	position   packet.Point
	stance     int8
	foothold   int16
	partnerID  int32
	hitNumbers int32
	buddies    map[int32]bool
	hidden     bool
	inCashShop bool
	dead       bool
	looks      *looks
	summons    []shownSummon
	dragon     shownDragon
}

// newMember lists nothing yet: it is for a player that is loaded and on its map.
func newMember(p *Player) *member {
	m := &member{
		id:      p.Char.ID,
		account: p.Char.AccountID,
		name:    p.Char.Name,
		world:   p.world,
		channel: p.channel,
		session: p.session,
		since:   time.Now(),
	}
	m.gmLevel.Store(p.Char.GMLevel)
	return m
}

// publish shows the others the player as it is now. The owner calls it after a change to
// anything in a view or a look. It may read game data, so not while holding srv.mu.
func (srv *Server) publish(p *Player) { p.member.now.Store(srv.viewOf(p)) }

// viewOf makes the view that publish shows.
func (srv *Server) viewOf(p *Player) *view {
	v := &view{
		hitNumbers: p.shownHitNumbers(),
		partnerID:  p.Char.PartnerID,
		buddies:    make(map[int32]bool, len(p.Buddies)),
		hidden:     p.chat.hidden,
		inCashShop: p.chat.inCashShop,
		looks:      srv.newLooks(p),
	}
	for _, c := range p.misc.summons {
		v.summons = append(v.summons, c.shown())
	}
	for _, b := range p.Buddies {
		v.buddies[b.ID] = true
	}
	p.place(v)
	return v
}

// publishPosition is publish after nothing but a move.
func (p *Player) publishPosition() {
	v := *p.member.now.Load()
	p.place(&v)
	p.member.now.Store(&v)
}

func (p *Player) place(v *view) {
	v.mapID, v.position, v.stance, v.foothold = p.Map.ID(), p.Position, p.Stance, p.Foothold
	v.instance = p.instance
	if p.chat.inCashShop {
		v.instance = awayInstance
	}
	v.level = p.Char.Level
	v.dead = p.Char.HP <= 0
	v.dragon = p.dragonNow()
}

func (m *member) send(w *packet.Writer) { m.session.send(w) }

// look returns what the next one to see the player sees. srv.mu must be held.
//
// The first look leaves out the equipment the character may not wear, and later ones do
// not: canWearEquipment in Java's ItemInformationProvider.java checks once per character
// and returns everything after that. That someone has looked is known to the sessions
// together, not to the owner, so it is not in the Player.
func (m *member) look(v *view) []byte {
	if m.shown {
		return v.looks.later
	}
	m.shown = true
	return v.looks.first
}

// post hands the owner something to do with its player, after what it was handed before.
// It does not wait, and reports false if the inbox is full. If the player leaves first it
// is never done.
func (s *session) post(do func(*Player)) bool {
	select {
	case s.inbox <- do:
		return true
	default:
		return false
	}
}

var errLeaving = errors.New("channel: the player is leaving")

// ask has the owner make something of its player and waits for it.
func ask[T any](ctx context.Context, s *session, get func(*Player) T) (T, error) {
	var none T
	answer := make(chan T, 1) // the owner does not wait for someone who gave up
	if !s.post(func(p *Player) { answer <- get(p) }) {
		return none, errors.New("channel: the player's inbox is full")
	}
	select {
	case v := <-answer:
		return v, nil
	case <-s.leaving:
		return none, errLeaving
	case <-ctx.Done():
		return none, ctx.Err()
	}
}

// looks is the part of SPAWN_PLAYER that is the same wherever the player stands, but for
// the ring of a couple, which depends on who sees it.
type looks struct {
	head         []byte // up to the guild
	first, later []byte // from the guild up to the position
	pets         []byte // from after the foothold up to the room sign
	rest         []byte // from after the room sign up to the marriage ring
	ring         *Ring  // the marriage ring if it is worn
	char         []byte // the look alone, as on Maple TV
	end          []byte
}

func (srv *Server) newLooks(p *Player) *looks {
	l := new(looks)
	checked, all := srv.wornEquips(p)
	l.head = spawnHead(p)
	l.char = charLookBytes(p)
	l.first = spawnStart(p, checked)
	l.later = spawnStart(p, all)
	l.pets = spawnPets(p)
	l.rest = spawnRest(p)
	if r := p.MarriageRing; p.Char.PartnerID > 0 && r != nil && r.Worn {
		ring := *r
		l.ring = &ring
	}
	l.end = spawnEnd(p)
	return l
}

// wornEquips returns the equipment whose requirements the character meets, counting all
// equipment's stats, and all of it. A game master may wear anything.
// Port of server/ItemInformationProvider.java canWearEquipment(Character, Collection).
func (srv *Server) wornEquips(p *Player) (checked, all []*character.Item) {
	c := p.Char
	all = c.Inventory(character.InventoryEquipped).Items()
	if c.Job.IsGM() {
		return all, all
	}
	str, dex, int_, luk := c.Str, c.Dex, c.Int, c.Luk
	for _, it := range all {
		if e := it.Equip; e != nil {
			str += int32(e.Str)
			dex += int32(e.Dex)
			int_ += int32(e.Int)
			luk += int32(e.Luk)
		}
	}
	for _, it := range all {
		r := srv.data.Equip(it.ItemID)
		if r.ReqLevel > c.Level || r.ReqDex > dex || r.ReqStr > str || r.ReqLuk > luk || r.ReqInt > int_ ||
			r.ReqFame > 0 && r.ReqFame > c.Fame {
			continue
		}
		if it.Equip != nil {
			it.Equip.Wearing = true
		}
		checked = append(checked, it)
	}
	return checked, all
}
