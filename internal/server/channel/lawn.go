package channel

// Map ownership, of USE_MAP_OWNERSHIP_SYSTEM: @mylawn leases a map, on which only the owner
// and its party then harm monsters. Port of client/command/commands/gm0/MapOwnerClaimCommand.java,
// the ownership parts of server/maps/MapleMap.java, net/server/task/MapOwnershipTask.java and
// client/Character.java showMapOwnershipInfo.

import (
	"context"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
)

const (
	lawnCheckEvery = 20 * time.Second // MapOwnershipTask
	lawnIdle       = time.Minute
	roaringTiger   = 5390006 // ItemId.ROARING_TIGER_MESSENGER
	lawnFree       = "This lawn is now free real estate."
)

// claimLawn is MapOwnerClaimCommand.
func (c *cmdCall) claimLawn() {
	srv, me := c.srv, c.p
	if !srv.cfg.game().UseMapOwnership {
		c.message("Feature unavailable.")
		return
	}
	if c.s.eventInstance() != nil {
		c.message("This lawn cannot be leased.")
		return
	}
	id := me.Char.ID
	srv.mu.Lock()
	f := srv.fields[me.field()]
	var answer []string
	switch {
	case f == nil:
	case f.bosses() > 0:
		answer = []string{"This lawn is currently under a boss siege."}
	default:
		freed := false
		for _, owned := range srv.fields { // the one it has, wherever that is
			if owned.lawnOwner == id {
				owned.lawnOwner = 0
				freed = owned == f
			}
		}
		switch {
		case freed:
			answer = []string{lawnFree}
		case f.lawnOwner == 0:
			f.lawnOwner, f.lawnSeen = id, srv.now()
			answer = []string{"You have leased this lawn for a while, until you leave here or after 1 minute of inactivity."}
		default:
			answer = []string{"This lawn has already been leased by a player."}
		}
	}
	srv.mu.Unlock()
	for _, a := range answer {
		c.message(a)
	}
}

func (f *field) bosses() (n int) {
	for _, m := range f.mobs {
		if m.info.Boss {
			n++
		}
	}
	return n
}

// seizeLawn ends a lease when a boss appears. srv.mu must be held.
// Port of the end of server/maps/MapleMap.java updateBossSpawn.
func (srv *Server) seizeLawn(f *field, m *mob) {
	if f.lawnOwner == 0 || !m.info.Boss {
		return
	}
	f.lawnOwner = 0
	if game, ok := srv.data.(*NPCs); ok {
		if name := strings.TrimSpace(game.mobName(m.id)); name != "" {
			srv.toField(f, chat.ServerNotice(chat.NoticePinkText,
				"This lawn has been taken siege by "+name+"'s forces and will be kept hold until their defeat."))
		}
	}
}

// expireLawns frees the maps whose owners have done nothing for a minute.
func (srv *Server) expireLawns(context.Context) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, f := range srv.fields {
		if f.lawnOwner != 0 && srv.now().Sub(f.lawnSeen) > lawnIdle {
			f.lawnOwner = 0
			srv.toField(f, chat.ServerNotice(chat.NoticePinkText, lawnFree))
		}
	}
}

// lawnRestricted reports whether the player is on another's lawn, and warns it, once a
// minute. An owner or one of its party renews the lease instead.
// Port of isOwnershipRestricted.
func (s *session) lawnRestricted() bool {
	srv, me := s.srv, s.player
	if !srv.cfg.game().UseMapOwnership {
		return false
	}
	srv.mu.Lock()
	f := srv.fields[me.field()]
	owner := int32(0)
	if f != nil {
		owner = f.lawnOwner
	}
	srv.mu.Unlock()
	if owner == 0 {
		return false
	}
	party := srv.partyOf(me.Char.ID)
	if owner == me.Char.ID || party != 0 && srv.partyOf(owner) == party {
		srv.mu.Lock()
		f.lawnSeen = srv.now()
		srv.mu.Unlock()
		return false
	}
	now := srv.now()
	if now.Before(me.lawnWarning) {
		return true
	}
	srv.mu.Lock()
	m := srv.player(me.world, owner)
	srv.mu.Unlock()
	if m == nil {
		return true
	}
	me.lawnWarning = now.Add(time.Minute)
	m.session.post(func(o *Player) {
		lines := []string{"", "", "", ""}
		at := 1
		if o.session.ch.ServerMessage() == "" {
			at = 0
		}
		lines[at] = "Get off my lawn!!"
		w := o.session.avatarMega(roaringTiger, lines, true)
		me.member.send(w)
	})
	return true
}
