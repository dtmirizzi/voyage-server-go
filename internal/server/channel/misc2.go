package channel

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The second sweep of the long tail: pets that drink and loot, storage, parcels, the guild
// BBS, party search, the Owl of Minerva, the Maker, shops of the admin, the cash shop's
// surprise, field obstacles, the coconut and snowball events, and weddings.
//
// What keeps rows in the database does nothing without one.

// misc2State is what these handlers keep of a player. Its owner's alone, like the Player.
type misc2State struct {
	storage   *script.Storage // loaded when first asked for
	team      int             // in an event
	owlSearch int32           // the item last searched with the Owl
	snowball  time.Time       // its last hit
}

// misc2Hubs has the shared state of each server, as economyHubs does.
var misc2Hubs sync.Map // map[*Server]*misc2Hub

type misc2Hub struct {
	db *sql.DB // nil without a database

	mu          sync.Mutex
	owlSearched map[int]map[int32]int // world, then item: how often
	seekers     map[int32]*partySeeker
	seeking     bool                   // a party search is scheduled
	resting     map[int32]*partySeeker // those whose search expired
	runs        int                    // of the party search
	coconuts    map[fieldKey]*coconutEvent
	snowballs   map[fieldKey]*snowballEvent
	environment map[fieldKey]map[string]int
	halls       map[int]*hallWorld // the weddings booked in each world
	recipes     map[int32]makerRecipe
}

func misc2Of(srv *Server) *misc2Hub {
	if v, ok := misc2Hubs.Load(srv); ok {
		return v.(*misc2Hub)
	}
	h := &misc2Hub{
		owlSearched: map[int]map[int32]int{},
		seekers:     map[int32]*partySeeker{},
		resting:     map[int32]*partySeeker{},
		coconuts:    map[fieldKey]*coconutEvent{},
		snowballs:   map[fieldKey]*snowballEvent{},
		environment: map[fieldKey]map[string]int{},
		halls:       map[int]*hallWorld{},
		recipes:     map[int32]makerRecipe{},
	}
	if db, ok := srv.store.(*DB); ok && db != nil {
		h.db = db.sql
	}
	v, _ := misc2Hubs.LoadOrStore(srv, h)
	return v.(*misc2Hub)
}

// handleMisc2 handles the packets of this sweep.
func (s *session) handleMisc2(ctx context.Context, op opcodes.RecvOpcode, p *packet.Reader) error {
	switch op {
	case opcodes.Recv_PET_AUTO_POT:
		s.handlePetAutoPot(p)
	case opcodes.Recv_PET_LOOT:
		s.handlePetLoot(p)
	case opcodes.Recv_STORAGE:
		s.handleStorage(p)
	case opcodes.Recv_DUEY_ACTION:
		return s.handleDuey(ctx, p)
	case opcodes.Recv_BBS_OPERATION:
		return s.handleBBS(ctx, p)
	case opcodes.Recv_PARTY_SEARCH_START:
		s.handlePartySearchStart(p)
	case opcodes.Recv_PARTY_SEARCH_UPDATE:
		s.handlePartySearchStop()
	case opcodes.Recv_OWL_ACTION:
		s.handleOwlOpen()
	case opcodes.Recv_OWL_WARP:
		return s.handleOwlWarp(p)
	case opcodes.Recv_ADMIN_SHOP:
		s.handleAdminShop(p)
	case opcodes.Recv_MAKER_SKILL:
		return s.handleMaker(ctx, p)
	case opcodes.Recv_CASHSHOP_SURPRISE:
		return s.handleCashSurprise(ctx, p)
	case opcodes.Recv_FIELD_DAMAGE_MOB:
		s.handleFieldDamageMob(p)
	case opcodes.Recv_COCONUT:
		s.handleCoconut(p)
	case opcodes.Recv_SNOWBALL:
		s.handleSnowball(p)
	case opcodes.Recv_WEDDING_ACTION:
		return s.handleWeddingAction(ctx, p)
	case opcodes.Recv_WEDDING_TALK_MORE:
		s.handleWeddingBlessing()
	}
	return nil
}

func (s *session) popup(text string) { s.tell(chat.NoticePopup, text) }

// Pets.

const (
	autopotRatio = 0.99 // PET_AUTOHP_RATIO and PET_AUTOMP_RATIO in config.yaml

	itemMesoMagnet = 1812000
	itemPouch      = 1812001
	itemPetIgnore  = 1812007
)
