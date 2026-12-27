package channel

import (
	"errors"

	"github.com/dtmirizzi/voyage-go/movement"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
	"github.com/dtmirizzi/voyage-go/net/packet"
)

// handleMovePlayer moves the player along a path and shows it to the others on the map.
//
// Java takes the client's word for where it is: there is no check of the path's start or
// of the foothold against what the server has. A path that is empty or cannot be read to
// its end is not shown to anyone, but the player keeps what the commands before the bad
// one did, and the connection stays open.
//
// Not ported: a hidden game master's moves go to game masters only, once there is hiding,
// and MapleMap.java movePlayer brings NPCs, monsters and so on into view, once maps have
// any.
//
// Port of net/server/channel/handlers/MovePlayerHandler.java handlePacket and
// AbstractMovementPacketHandler.java updatePosition.
func (s *session) handleMovePlayer(p *packet.Reader) error {
	p.Skip(5) // the field key, the crc
	start := p.ReadPos()
	from := p.Position()
	cmds, err := movement.Parse(p)
	var path []byte
	if err == nil {
		length := p.Position() - from
		p.Seek(from)
		path = p.ReadBytes(length)
	}

	me := s.player
	at := movement.Apply(movement.Position{
		X: me.Position.X, Y: me.Position.Y, Stance: me.Stance, Foothold: me.Foothold,
	}, cmds)
	me.Position = packet.Point{X: at.X, Y: at.Y}
	me.Stance, me.Foothold = at.Stance, at.Foothold
	// before the others are sent the path: one who enters after that must see where it ends
	me.publishPosition()
	if errors.Is(err, movement.ErrEmpty) {
		return nil // Java says nothing about these
	}
	if err != nil {
		return err
	}
	w := movePlayer(me.Char.ID, start, path)
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.othersOnMap(me, func(o *member, _ *view) { o.send(w) })
	return nil
}

// movePlayer shows a player's path, which starts at start and is passed on as its client
// sent it. Port of tools/PacketCreator.java movePlayer and rebroadcastMovementList.
func movePlayer(characterID int32, start packet.Point, path []byte) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_MOVE_PLAYER)
	w.WriteInt(characterID)
	w.WritePos(start)
	w.WriteBytes(path)
	return w
}

// logChangeMap notes that the client wants to go through a portal, which does not work
// yet. Moving never changes the map by itself: the client asks for it with this packet.
// It reads the start of net/server/channel/handlers/ChangeMapHandler.java handlePacket.
func (s *session) logChangeMap(p *packet.Reader) {
	if p.Available() == 0 {
		s.log.Info("map change is not supported yet", "character", s.player.Char.ID, "from", "cash shop")
		return
	}
	p.Skip(1) // 1 after dying
	target := p.ReadInt()
	portal := p.ReadLengthPrefixedString()
	s.log.Info("map change is not supported yet", "character", s.player.Char.ID,
		"map", s.player.Map.ID(), "target", target, "portal", portal)
}
