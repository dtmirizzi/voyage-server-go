package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// --- MiniGame (Omok & MatchCard) Skeleton State Machine ---

func (s *session) piHandleMiniGame(hub *economyHub, action byte, r *packet.Reader) error {
	p := s.player
	hub.mu.Lock()
	g := hub.miniGameByChar[p.Char.ID]
	if g == nil {
		hub.mu.Unlock()
		return nil
	}
	isOwner := g.ownerID == p.Char.ID
	owner, vis := g.ownerMember, g.visitorMember

	switch action {
	case piReady:
		if !isOwner {
			g.visitorReady = true
			pkt := miniGameReadyPacket(true)
			hub.mu.Unlock()
			owner.send(pkt)
			if vis != nil {
				vis.send(pkt)
			}
			return nil
		}
	case piUnReady:
		if !isOwner {
			g.visitorReady = false
			pkt := miniGameReadyPacket(false)
			hub.mu.Unlock()
			owner.send(pkt)
			if vis != nil {
				vis.send(pkt)
			}
			return nil
		}
	case piStart:
		if isOwner && vis != nil && g.visitorReady {
			g.started = true
			g.turn = g.loser
			g.board = [15][15]byte{}
			g.moves = nil
			var pkt *packet.Writer
			if g.isOmok {
				pkt = miniGameStartOmokPacket(g.loser)
			} else {
				var pairs int
				switch g.pieceType {
				case 1:
					pairs = 10
				case 2:
					pairs = 15
				default:
					pairs = 6
				}
				g.matchesLeft = pairs
				g.ownerPairs, g.visitPairs = 0, 0
				g.firstCard = -1
				g.cards = make([]int32, pairs*2)
				for i := 0; i < pairs; i++ {
					g.cards[2*i] = int32(i)
					g.cards[2*i+1] = int32(i)
				}
				pkt = miniGameStartMatchCardPacket(g)
			}
			hub.mu.Unlock()
			owner.send(pkt)
			vis.send(pkt)
			return nil
		}
	case piSkip:
		if g.started {
			g.turn = 1 - g.turn
			pkt := miniGameSkipPacket(isOwner)
			hub.mu.Unlock()
			owner.send(pkt)
			if vis != nil {
				vis.send(pkt)
			}
			return nil
		}
	case piMoveOmok:
		if g.isOmok && g.started && vis != nil {
			x := int(r.ReadInt())
			y := int(r.ReadInt())
			piece := r.ReadUnsignedByte()
			side := 0
			if !isOwner {
				side = 1
			}
			if x >= 0 && x < 15 && y >= 0 && y < 15 && g.board[x][y] == 0 && g.turn == side {
				stone := byte(side + 1)
				g.board[x][y] = stone
				g.moves = append(g.moves, [3]int{x, y, side})
				movePkt := miniGameMoveOmokPacket(x, y, piece)
				won := checkOmokWin(&g.board, x, y, stone)
				var winPkt *packet.Writer
				if won {
					g.started = false
					if isOwner {
						g.ownerRecord.Wins++
						g.visitorRecord.Losses++
						g.loser = 1
						winPkt = miniGameResultPacket(g, 0, 1, 0)
					} else {
						g.ownerRecord.Losses++
						g.visitorRecord.Wins++
						g.loser = 0
						winPkt = miniGameResultPacket(g, 0, 2, 0)
					}
				} else {
					g.turn = 1 - g.turn
				}
				hub.mu.Unlock()
				owner.send(movePkt)
				vis.send(movePkt)
				if winPkt != nil {
					owner.send(winPkt)
					vis.send(winPkt)
				}
				return nil
			}
		}
	case piSelectCard:
		if !g.isOmok && g.started && vis != nil {
			turn := int(r.ReadUnsignedByte())
			slot := int(r.ReadUnsignedByte())
			if slot >= 0 && slot < len(g.cards) {
				if turn == 1 {
					g.firstCard = slot
					pkt := matchCardSelectPacket(1, slot, 0, 0)
					hub.mu.Unlock()
					owner.send(pkt)
					vis.send(pkt)
					return nil
				}
				first := g.firstCard
				g.firstCard = -1
				if first >= 0 && first < len(g.cards) && first != slot {
					matched := g.cards[first] == g.cards[slot]
					var typ int
					if matched {
						if isOwner {
							typ = 2
							g.ownerPairs++
						} else {
							typ = 3
							g.visitPairs++
						}
						g.matchesLeft--
					} else {
						if isOwner {
							typ = 0
						} else {
							typ = 1
						}
						g.turn = 1 - g.turn
					}
					pkt := matchCardSelectPacket(0, slot, first, typ)
					var resPkt *packet.Writer
					if g.matchesLeft <= 0 {
						g.started = false
						if g.ownerPairs > g.visitPairs {
							g.ownerRecord.Wins++
							g.visitorRecord.Losses++
							resPkt = miniGameResultPacket(g, 0, 1, 0)
						} else if g.visitPairs > g.ownerPairs {
							g.ownerRecord.Losses++
							g.visitorRecord.Wins++
							resPkt = miniGameResultPacket(g, 0, 2, 0)
						} else {
							g.ownerRecord.Ties++
							g.visitorRecord.Ties++
							resPkt = miniGameResultPacket(g, 1, 3, 0)
						}
					}
					hub.mu.Unlock()
					owner.send(pkt)
					vis.send(pkt)
					if resPkt != nil {
						owner.send(resPkt)
						vis.send(resPkt)
					}
					return nil
				}
			}
		}
	case piRequestTie:
		if g.started && vis != nil {
			target := vis
			if !isOwner {
				target = owner
			}
			hub.mu.Unlock()
			target.send(miniGameSimplePacket(piRequestTie))
			return nil
		}
	case piAnswerTie:
		if g.started && vis != nil {
			accepted := r.ReadUnsignedByte() != 0
			if accepted {
				g.started = false
				g.ownerRecord.Ties++
				g.visitorRecord.Ties++
				resPkt := miniGameResultPacket(g, 1, 3, 0)
				hub.mu.Unlock()
				owner.send(resPkt)
				vis.send(resPkt)
				return nil
			}
			target := vis
			if !isOwner {
				target = owner
			}
			hub.mu.Unlock()
			target.send(miniGameSimplePacket(piAnswerTie))
			return nil
		}
	case piGiveUp:
		if g.started && vis != nil {
			g.started = false
			var resPkt *packet.Writer
			if isOwner {
				g.ownerRecord.Losses++
				g.visitorRecord.Wins++
				resPkt = miniGameResultPacket(g, 0, 2, 1)
			} else {
				g.ownerRecord.Wins++
				g.visitorRecord.Losses++
				resPkt = miniGameResultPacket(g, 0, 1, 1)
			}
			hub.mu.Unlock()
			owner.send(resPkt)
			vis.send(resPkt)
			return nil
		}
	case piRequestRetreat:
		if g.isOmok && g.started && vis != nil {
			target := vis
			if !isOwner {
				target = owner
			}
			hub.mu.Unlock()
			target.send(miniGameSimplePacket(piRequestRetreat))
			return nil
		}
	case piAnswerRetreat:
		if g.isOmok && g.started && vis != nil {
			accepted := r.ReadUnsignedByte() != 0
			count := 0
			if accepted && len(g.moves) > 0 {
				last := g.moves[len(g.moves)-1]
				g.board[last[0]][last[1]] = 0
				g.moves = g.moves[:len(g.moves)-1]
				g.turn = last[2]
				count = 1
			}
			pkt := miniGameRetreatResultPacket(accepted, count, g.turn)
			hub.mu.Unlock()
			owner.send(pkt)
			vis.send(pkt)
			return nil
		}
	case piExpel:
		if isOwner && vis != nil && !g.started {
			delete(hub.miniGameByChar, g.visitorID)
			g.visitorID = 0
			g.visitorName = ""
			g.visitorMember = nil
			g.visitorLook = nil
			g.visitorReady = false
			boxPkt := miniGameBoxPacket(g, 1)
			hub.mu.Unlock()
			vis.send(miniGameClosePacket(true, 5))
			owner.send(miniGameRemoveVisitorPacket())
			s.broadcastOnMap(boxPkt)
			return nil
		}
	}
	hub.mu.Unlock()
	return nil
}

func checkOmokWin(board *[15][15]byte, x, y int, stone byte) bool {
	dirs := [4][2]int{{1, 0}, {0, 1}, {1, 1}, {1, -1}}
	for _, d := range dirs {
		count := 1
		for _, sign := range [2]int{1, -1} {
			nx, ny := x+d[0]*sign, y+d[1]*sign
			for nx >= 0 && nx < 15 && ny >= 0 && ny < 15 && board[nx][ny] == stone {
				count++
				nx += d[0] * sign
				ny += d[1] * sign
			}
		}
		if count >= 5 {
			return true
		}
	}
	return false
}
