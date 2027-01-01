package channel

import (
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// --- MiniGame (Omok & MatchCard). Port of server/maps/MiniGame.java ---

const (
	omokCells    = 250
	tiePause     = 5 * time.Minute
	noRetreat    = -1
	ownerSide    = 0
	visitorSide  = 1
	resultOwner  = 1
	resultGuest  = 2
	resultDraw   = 3
	forfeitLimit = 4
)

// miniGameCall is one thing a session does to its room. It works with the hub's mu held, and
// what is to be sent is kept until that is released.
type miniGameCall struct {
	s     *session
	hub   *economyHub
	g     *miniGame
	after []func()
}

func (c *miniGameCall) done() {
	c.hub.mu.Unlock()
	for _, f := range c.after {
		f()
	}
}

func (c *miniGameCall) later(f func()) { c.after = append(c.after, f) }

func (c *miniGameCall) toOwner(w *packet.Writer) {
	m := c.g.ownerMember
	c.later(func() { m.send(w) })
}

func (c *miniGameCall) toVisitor(w *packet.Writer) {
	if m := c.g.visitorMember; m != nil {
		c.later(func() { m.send(w) })
	}
}

func (c *miniGameCall) broadcast(w *packet.Writer) {
	c.toOwner(w)
	c.toVisitor(w)
}

func (c *miniGameCall) toOther(side int, w *packet.Writer) {
	if side == ownerSide {
		c.toVisitor(w)
	} else {
		c.toOwner(w)
	}
}

func (c *miniGameCall) box(amount int, playing bool) {
	w := miniGameBoxPacket(c.g, amount, playing)
	c.later(func() { c.s.broadcastOnMap(w) })
}

// keep has a player's own record changed. This session's player is changed at once, as it may
// be on its way out.
func (c *miniGameCall) keep(charID int32, m *member, change func(*character.MiniGameRecord)) {
	omok := c.g.isOmok
	apply := func(p *Player) {
		if omok {
			change(&p.Char.Omok)
		} else {
			change(&p.Char.MatchCard)
		}
		p.unsaved = true
	}
	if charID == c.s.player.Char.ID {
		apply(c.s.player)
		return
	}
	c.later(func() { m.session.later(apply) })
}

// finish ends the match under way, if there is one, with its records and scores. forfeit is a
// player giving up or leaving. It is minigameMatchOwnerWins, minigameMatchVisitorWins and
// minigameMatchDraw.
func (c *miniGameCall) finish(result int, forfeit bool) {
	g := c.g
	if g.progress == 0 {
		return
	}
	g.progress = 0
	switch result {
	case resultOwner:
		g.ownerRecord.Wins++
		g.visitorRecord.Losses++
		c.keep(g.ownerID, g.ownerMember, func(r *character.MiniGameRecord) { r.Wins++ })
		c.keep(g.visitorID, g.visitorMember, func(r *character.MiniGameRecord) { r.Losses++ })
		if g.visitorForfeits < forfeitLimit || !forfeit {
			g.ownerScore += 50
		}
		if forfeit {
			g.visitorScore -= 15
			g.visitorForfeits++
		} else {
			g.visitorScore += 15
		}
	case resultGuest:
		g.visitorRecord.Wins++
		g.ownerRecord.Losses++
		c.keep(g.visitorID, g.visitorMember, func(r *character.MiniGameRecord) { r.Wins++ })
		c.keep(g.ownerID, g.ownerMember, func(r *character.MiniGameRecord) { r.Losses++ })
		if g.ownerForfeits < forfeitLimit || !forfeit {
			g.visitorScore += 50
		}
		if forfeit {
			g.ownerScore -= 15
			g.ownerForfeits++
		} else {
			g.ownerScore += 15
		}
	default:
		g.ownerRecord.Ties++
		g.visitorRecord.Ties++
		c.keep(g.ownerID, g.ownerMember, func(r *character.MiniGameRecord) { r.Ties++ })
		c.keep(g.visitorID, g.visitorMember, func(r *character.MiniGameRecord) { r.Ties++ })
		if now := c.s.srv.now(); !now.Before(g.nextTie) {
			g.visitorScore += 10
			g.ownerScore += 10
			g.nextTie = now.Add(tiePause)
		}
	}
	tie, fault := 0, 0
	if result == resultDraw {
		tie = 1
	} else if forfeit {
		fault = 1
	}
	c.broadcast(miniGameResultPacket(g, tie, result, fault))

	// minigameMatchFinished
	amount := 1
	if g.visitorMember != nil {
		amount = 2
	}
	c.box(amount, false)
	switch {
	case g.ownerQuit:
		c.closeRoom(true)
	case g.visitorQuit:
		c.removeVisitor(true)
	}
}

// closeRoom is MiniGame.closeRoom: the owner leaves, and the room goes.
func (c *miniGameCall) closeRoom(force bool) {
	g := c.g
	if c.hub.miniGames[g.objID] != g {
		return
	}
	delete(c.hub.miniGames, g.objID)
	delete(c.hub.miniGameByChar, g.ownerID)
	box := removePlayerShopBoxPacket(g.ownerID)
	c.later(func() { c.s.broadcastOnMap(box) })
	if force {
		c.toOwner(miniGameClosePacket(false, 4))
	}
	c.toVisitor(miniGameClosePacket(true, 3))
	if g.visitorMember != nil {
		delete(c.hub.miniGameByChar, g.visitorID)
		g.visitorID, g.visitorMember = 0, nil
	}
}

// removeVisitor is MiniGame.removeVisitor: a visitor who leaves a match under way loses it.
func (c *miniGameCall) removeVisitor(force bool) {
	g := c.g
	if g.visitorMember == nil {
		return
	}
	g.visitorQuit = false // finish must not come back here
	c.finish(resultOwner, true)
	if g.visitorMember == nil { // the owner asked to leave after the game
		return
	}
	if force {
		c.toVisitor(miniGameClosePacket(true, 4))
	}
	delete(c.hub.miniGameByChar, g.visitorID)
	g.visitorID, g.visitorName, g.visitorMember, g.visitorLook = 0, "", nil, nil
	c.toOwner(miniGameRemoveVisitorPacket())
	c.box(1, false)
}

// leaveMiniGame is Character.closeMiniGame. It is called with the hub's mu held and releases
// it.
func (s *session) leaveMiniGame(hub *economyHub, g *miniGame, force bool) {
	c := &miniGameCall{s: s, hub: hub, g: g}
	defer c.done()
	if g.ownerID == s.player.Char.ID {
		c.closeRoom(force)
		return
	}
	c.removeVisitor(force)
}

// visitMiniGame is the visit of a mini game in PlayerInteractionHandler.java and
// MiniGame.addVisitor. It is called with the hub's mu held and releases it.
func (s *session) visitMiniGame(hub *economyHub, g *miniGame, r *packet.Reader) {
	p := s.player
	if r.Available() > 0 {
		r.Skip(1)
	}
	pass := ""
	if r.Available() > 1 {
		pass = r.ReadLengthPrefixedString()
	}
	refuse := func(code byte) {
		hub.mu.Unlock()
		s.send(miniRoomErrorPacket(code))
	}
	if g.password != "" && !strings.EqualFold(pass, g.password) {
		refuse(22)
		return
	}
	if g.visitorMember != nil {
		refuse(2)
		return
	}
	if g.lastVisitor != p.Char.ID { // the scores are of this pair
		g.ownerScore, g.ownerForfeits, g.visitorScore, g.visitorForfeits = 0, 0, 0, 0
		g.lastVisitor = p.Char.ID
	}
	g.visitorID, g.visitorName, g.visitorMember, g.visitorLook = p.Char.ID, p.Char.Name, p.member, charLookBytes(p)
	g.visitorRecord = p.Char.MatchCard
	if g.isOmok {
		g.visitorRecord = p.Char.Omok
	}
	hub.miniGameByChar[p.Char.ID] = g
	c := &miniGameCall{s: s, hub: hub, g: g}
	c.toOwner(miniGameNewVisitorPacket(g))
	c.box(2, false)
	room := miniGameRoomPacket(g, false)
	c.later(func() { s.send(room) })
	c.done()
}

func (s *session) piHandleMiniGame(hub *economyHub, action byte, r *packet.Reader) error {
	p := s.player
	hub.mu.Lock()
	g := hub.miniGameByChar[p.Char.ID]
	if g == nil {
		hub.mu.Unlock()
		return nil
	}
	c := &miniGameCall{s: s, hub: hub, g: g}
	defer c.done()
	side := visitorSide
	if g.ownerID == p.Char.ID {
		side = ownerSide
	}
	playing := g.progress != 0

	switch action {
	case piReady:
		c.broadcast(miniGameReadyPacket(true))
	case piUnReady:
		c.broadcast(miniGameReadyPacket(false))
	case piStart:
		if side == ownerSide && g.visitorMember != nil {
			g.start(s.srv)
			if g.isOmok {
				c.broadcast(miniGameStartOmokPacket(g.loser))
			} else {
				c.broadcast(miniGameStartMatchCardPacket(g))
			}
			c.box(2, true)
		}
	case piGiveUp:
		if side == ownerSide {
			c.finish(resultGuest, true)
		} else {
			c.finish(resultOwner, true)
		}
	case piRequestTie:
		if bit := 2 - side; (g.progress>>bit)%2 != 1 { // isTieDenied
			c.toOther(side, miniGameSimplePacket(piRequestTie))
		}
	case piAnswerTie:
		if r.ReadUnsignedByte() != 0 {
			c.finish(resultDraw, false)
		} else {
			g.progress |= 1 << (side + 1) // denyTie
			c.toOther(side, miniGameSimplePacket(piAnswerTie))
		}
	case piRequestRetreat:
		if g.mayRetreat(side) {
			g.retreatFrom = side
			c.toOther(side, miniGameSimplePacket(piRequestRetreat))
		}
	case piAnswerRetreat:
		if g.retreatFrom == noRetreat || g.retreatFrom == side {
			return nil
		}
		if r.ReadUnsignedByte() != 0 {
			count, asker := g.acceptRetreat()
			c.broadcast(miniGameRetreatResultPacket(true, count, asker))
		} else {
			asker := g.retreatFrom
			g.retreatFrom = noRetreat
			w := miniGameRetreatResultPacket(false, 0, 0)
			if asker == ownerSide {
				c.toOwner(w)
			} else {
				c.toVisitor(w)
			}
		}
	case piSkip:
		c.broadcast(miniGameSkipPacket(side == ownerSide))
	case piMoveOmok:
		x, y := r.ReadInt(), r.ReadInt()
		piece := r.ReadUnsignedByte()
		c.setPiece(int(x), int(y), piece, side, playing)
	case piSelectCard:
		turn := int(r.ReadUnsignedByte())
		slot := int(r.ReadUnsignedByte())
		c.selectCard(turn, slot, side)
	case piExpel:
		if side == ownerSide && g.visitorMember != nil {
			visitor := g.visitorMember
			c.removeVisitor(false)
			c.later(func() { visitor.send(miniGameClosePacket(true, 5)) })
		}
	case piExitAfterGame, piCancelExitAfterGame:
		quit := action == piExitAfterGame
		if side == ownerSide {
			g.ownerQuit = quit
		} else {
			g.visitorQuit = quit
		}
	}
	return nil
}

// start is minigameMatchStarted, with shuffleList for the cards.
func (g *miniGame) start(srv *Server) {
	g.progress = 1
	g.ownerQuit, g.visitorQuit = false, false
	g.piece = [omokCells]byte{}
	g.moves = nil
	g.retreatFrom, g.retreatUsed = noRetreat, 0
	if g.isOmok {
		return
	}
	g.cards = make([]int32, 2*g.pairs())
	for i := range g.cards {
		g.cards[i] = int32(i / 2)
	}
	for i := len(g.cards) - 1; i > 0; i-- {
		j := srv.random(int32(i + 1))
		g.cards[i], g.cards[j] = g.cards[j], g.cards[i]
	}
}

// pairs is how many matches the card set asks for.
func (g *miniGame) pairs() int {
	switch g.pieceType {
	case 1:
		return 10
	case 2:
		return 15
	}
	return 6
}

func (g *miniGame) mayRetreat(side int) bool {
	if !g.isOmok || g.progress == 0 || g.retreatFrom != noRetreat || g.retreatUsed&(1<<side) != 0 {
		return false
	}
	for _, m := range g.moves {
		if m[1] == side {
			return true
		}
	}
	return false
}

// acceptRetreat takes back the stones to and including the asker's last one.
func (g *miniGame) acceptRetreat() (count, side int) {
	side = g.retreatFrom
	for len(g.moves) > 0 {
		last := g.moves[len(g.moves)-1]
		g.moves = g.moves[:len(g.moves)-1]
		g.piece[last[0]] = 0
		count++
		if last[1] == side {
			break
		}
	}
	g.retreatUsed |= 1 << side
	g.retreatFrom = noRetreat
	return count, side
}

// setPiece puts a stone down and looks for five in a row.
func (c *miniGameCall) setPiece(x, y int, piece byte, side int, playing bool) {
	g := c.g
	// the board is kept while no match runs too, as Java does, but not beyond its edges
	if !g.isOmok || x < 0 || x >= 15 || y < 0 || y >= 15 || piece == 0 {
		return
	}
	slot := y*15 + x + 1
	if g.piece[slot] != 0 {
		return
	}
	g.piece[slot] = piece
	g.moves = append(g.moves, [2]int{slot, side})
	g.retreatFrom = noRetreat
	c.broadcast(miniGameMoveOmokPacket(x, y, piece))
	if !g.fiveInRow(piece) {
		return
	}
	g.piece = [omokCells]byte{}
	if side == ownerSide {
		if playing {
			c.finish(resultOwner, false)
		}
		g.loser = 0
	} else {
		if playing {
			c.finish(resultGuest, false)
		}
		g.loser = 1
	}
}

// fiveInRow looks at the whole board. Java's searchCombo does not look for columns in the
// four rightmost files; this does.
func (g *miniGame) fiveInRow(piece byte) bool {
	at := func(x, y int) bool { return x >= 0 && x < 15 && y >= 0 && y < 15 && g.piece[y*15+x+1] == piece }
	for y := range 15 {
		for x := range 15 {
			for _, d := range [4][2]int{{1, 0}, {0, 1}, {1, 1}, {-1, 1}} {
				n := 0
				for n < 5 && at(x+d[0]*n, y+d[1]*n) {
					n++
				}
				if n == 5 {
					return true
				}
			}
		}
	}
	return false
}

// selectCard turns a card up: the first of two is shown to the other, the second tells
// whether they match.
func (c *miniGameCall) selectCard(turn, slot, side int) {
	g := c.g
	if g.isOmok || slot >= len(g.cards) || g.firstCard >= len(g.cards) {
		return
	}
	first := g.firstCard
	if turn == 1 {
		g.firstCard = slot
		c.toOther(side, matchCardSelectPacket(turn, slot, first, turn))
		return
	}
	if g.cards[first] != g.cards[slot] {
		c.broadcast(matchCardSelectPacket(turn, slot, first, side))
		return
	}
	c.broadcast(matchCardSelectPacket(turn, slot, first, 2+side))
	if side == ownerSide {
		g.ownerPoints++
	} else {
		g.visitorPoints++
	}
	if g.ownerPoints+g.visitorPoints != g.pairs() {
		return
	}
	result := resultDraw
	if g.ownerPoints > g.visitorPoints {
		result = resultOwner
	} else if g.visitorPoints > g.ownerPoints {
		result = resultGuest
	}
	g.ownerPoints, g.visitorPoints = 0, 0
	c.finish(result, false)
}
