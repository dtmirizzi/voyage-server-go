package login

import (
	"context"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// viewAllLimit is the most characters the client can show without crashing.
const viewAllLimit = 60

// worldCharacters are one world's characters on the "view all characters" screen.
type worldCharacters struct {
	world int
	chars []database.Character
}

// Port of net/server/handlers/login/ViewAllCharHandler.java. Java lists the characters it
// keeps in memory; here they are read from the database.
func (s *session) handleViewAllChar(ctx context.Context, _ *packet.Reader) error {
	// the client breaks if the list comes too soon after the server list
	if !s.serverListAt.IsZero() && time.Since(s.serverListAt) <= s.srv.timing.viewAllWait {
		s.send(viewAllCount(0, 0))
		return nil
	}

	var worlds []worldCharacters
	total := 0
	for world := range min(s.visibleWorlds, len(s.srv.cfg.worlds())) {
		chars, err := s.srv.store.Characters(ctx, s.accountID, world)
		if err != nil {
			return err
		}
		if len(chars) == 0 {
			continue
		}
		slices.SortFunc(chars, func(a, b database.Character) int { return int(a.ID - b.ID) })
		// Java cuts the world that goes over the limit and counts it, even when none of
		// its characters fit.
		over := total+len(chars) > viewAllLimit
		if over {
			chars = chars[:viewAllLimit-total]
		}
		total += len(chars)
		worlds = append(worlds, worldCharacters{world, chars})
		if over {
			break
		}
	}

	// The client does not show a last row that is short once the list scrolls, so the
	// last character is repeated to fill it.
	for total > 9 && total%3 != 0 {
		last := &worlds[len(worlds)-1]
		last.chars = append(last.chars, last.chars[len(last.chars)-1])
		total++
	}

	s.send(viewAllCount(len(worlds), total))
	usePIC := s.picRequired()
	for _, w := range worlds {
		s.send(viewAllWorld(w.world, w.chars, usePIC))
	}
	return nil
}

// Port of net/server/handlers/login/ViewAllCharSelectedHandler.java.
func (s *session) handlePickAllChar(ctx context.Context, p *packet.Reader) error {
	characterID := p.ReadInt()
	p.ReadInt() // the world, which the client does not get to choose
	if !s.readMachine(ctx, p) || !s.mayPlay(ctx, characterID) || !s.pickChannel(characterID) {
		return nil
	}
	return s.enterChannel(ctx, characterID)
}

// Port of net/server/handlers/login/ViewAllCharSelectedWithPicHandler.java.
func (s *session) handleViewAllWithPIC(ctx context.Context, p *packet.Reader) error {
	pic := p.ReadLengthPrefixedString()
	characterID := p.ReadInt()
	p.ReadInt() // the world
	if !s.readMachine(ctx, p) || !s.mayPlay(ctx, characterID) || !s.pickChannel(characterID) {
		return nil
	}
	if !s.checkPIC(pic) {
		s.send(wrongPIC())
		return nil
	}
	return s.enterChannel(ctx, characterID)
}

// handleViewAllPICRegister stores the PIC even over an existing one, which
// handleRegisterPIC refuses to do. Java has the same difference.
// Port of net/server/handlers/login/ViewAllCharRegisterPicHandler.java.
func (s *session) handleViewAllPICRegister(ctx context.Context, p *packet.Reader) error {
	p.ReadSignedByte()
	characterID := p.ReadInt()
	p.ReadInt() // the world
	if !s.readMachine(ctx, p) || !s.mayPlay(ctx, characterID) || !s.pickChannel(characterID) {
		return nil
	}
	s.pic = p.ReadLengthPrefixedString()
	if err := s.srv.store.SetPIC(ctx, s.accountID, s.pic); err != nil {
		s.log.Error("could not store the PIC", "account", s.accountID, "err", err)
	}
	return s.enterChannel(ctx, characterID)
}

// pickChannel takes a random channel of the character's world, as this screen has no
// channel to choose. It answers and returns false when the world is full.
func (s *session) pickChannel(characterID int32) bool {
	s.world = int(s.characterWorlds[characterID])
	w := s.srv.cfg.world(s.world)
	if w == nil || s.srv.cfg.worldStatus(s.world) == 2 {
		s.send(afterLoginError(10))
		return false
	}
	s.channel = 1 + rand.IntN(max(1, w.Channels))
	return true
}
