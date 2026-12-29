package channel

import (
	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	npcRPS         = 9000019
	rpsCost        = 1000
	rpsRounds      = 10
	rpsCertificate = 4031332 // for no win, followed by those for each number of them
)

// The kinds of RPS_GAME.
const (
	rpsPoor    = 6
	rpsStart   = 9 // and 14 for another try, which is what the client asked for plus this
	rpsTimeOut = 0x0A
	rpsAnswer  = 0x0B
	rpsNext    = 0x0C
	rpsEnd     = 0x0D
)

// rpsGame is a game of rock, paper, scissors. Port of the fields of
// server/minigame/RockPaperScissor.java.
type rpsGame struct {
	round     int
	answering bool // the player is to choose
	won       bool // this round
}

func rpsPacket(kind int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_RPS_GAME)
	w.WriteByteInt(kind)
	return w
}

// handleRPS plays rock, paper, scissors, for certificates.
// Port of net/server/channel/handlers/RPSActionHandler.java and of
// server/minigame/RockPaperScissor.java.
func (s *session) handleRPS(p *packet.Reader) {
	me := s.player
	g := me.misc.rps
	if p.Available() == 0 || !s.npcTalk().MapContainsNPC(npcRPS) {
		if g != nil {
			s.endRPS()
		}
		return
	}
	switch mode := p.ReadSignedByte(); mode {
	case 0, 5: // start, or try again
		s.rewardRPS()
		if me.Char.Meso < rpsCost {
			s.send(rpsPacket(rpsPoor))
			return
		}
		me.misc.rps = &rpsGame{answering: true}
		s.send(rpsPacket(rpsStart + int(mode)))
		if mode == 0 {
			me.Char.Meso -= rpsCost
			s.send(statChanged(me, true, statValue{character.StatMeso, me.Char.Meso}))
			s.send(showGain(5, -rpsCost))
		}
	case 1:
		if answer := int32(p.ReadSignedByte()); g != nil && g.answering && answer >= 0 && answer <= 2 {
			s.answerRPS(g, answer)
			return
		}
		s.endRPS()
	case 2: // too slow
		if g != nil && g.answering {
			g.answering = false
			s.send(rpsPacket(rpsTimeOut))
			return
		}
		s.endRPS()
	case 3: // go on
		if g != nil && g.won {
			if g.round++; g.round < rpsRounds {
				g.won, g.answering = false, true
				s.send(rpsPacket(rpsNext))
				return
			}
		}
		s.endRPS()
	case 4: // leave
		s.endRPS()
	}
}

func (s *session) answerRPS(g *rpsGame, answer int32) {
	response, round := s.random(3), g.round
	switch response {
	case answer: // a draw, so the player chooses again
	case (answer + 2) % 3:
		round++
		g.answering, g.won = false, true
	default:
		round = -1
		g.answering = false
	}
	w := rpsPacket(rpsAnswer)
	w.WriteByteInt(int(response))
	w.WriteByteInt(round)
	s.send(w)
}

// endRPS ends the game, if there is one, and closes its window.
func (s *session) endRPS() {
	s.rewardRPS()
	s.send(rpsPacket(rpsEnd))
}

// rewardRPS ends the game with a certificate for the rounds won, if the last one was.
func (s *session) rewardRPS() {
	g, t := s.player.misc.rps, s.npcTalk()
	s.player.misc.rps = nil
	if g == nil || !g.won || t.game() == nil {
		return
	}
	id := int32(rpsCertificate + g.round)
	if t.addStack(t.game().book, character.NewItem(id, 0, 1), false) {
		w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO)
		w.WriteShort(0)
		w.WriteInt(id)
		w.WriteInt(1)
		s.send(w)
	}
}
