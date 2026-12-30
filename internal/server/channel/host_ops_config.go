package channel

import (
	"slices"

	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

var shippedGame = config.Default().Server

// game is config.yaml's server section.
func (c *Config) game() *config.ServerConfig {
	if c.Game == nil {
		return &shippedGame
	}
	return c.Game
}

// switchedOff answers a packet of something config.yaml turns off, and reports that it
// did. Port of the first lines of DueyHandler.java, InventorySortHandler.java,
// InventoryMergeHandler.java, EnterMTSHandler.java and the Family handlers.
func (s *session) switchedOff(op opcodes.RecvOpcode) bool {
	game := s.srv.cfg.game()
	switch op {
	case opcodes.Recv_DUEY_ACTION:
		if game.UseDuey {
			return false
		}
		s.enableActions()
	case opcodes.Recv_ITEM_SORT, opcodes.Recv_ITEM_SORT2:
		if game.UseItemSort {
			return false
		}
		s.enableActions()
	case opcodes.Recv_ENTER_MTS:
		if game.UseMTS {
			return false
		}
		w := packet.NewOpcodeWriter(opcodes.Send_BLOCKED_SERVER)
		w.WriteByteInt(3)
		s.send(w)
	case opcodes.Recv_OPEN_FAMILY_PEDIGREE, opcodes.Recv_OPEN_FAMILY, opcodes.Recv_ADD_FAMILY,
		opcodes.Recv_SEPARATE_FAMILY_BY_SENIOR, opcodes.Recv_SEPARATE_FAMILY_BY_JUNIOR,
		opcodes.Recv_ACCEPT_FAMILY, opcodes.Recv_USE_FAMILY, opcodes.Recv_FAMILY_SUMMON_RESPONSE:
		return !game.UseFamilySystem
	default:
		return false
	}
	return true
}

// worldsVisible is how many worlds there are. Port of net/server/Server.java
// getWorldsSize.
func (srv *Server) worldsVisible() int { return max(1, len(srv.cfg.Worlds)) }

// visibleWorldNames are the worlds' names, by id.
func (srv *Server) visibleWorldNames() []string {
	if len(srv.cfg.Worlds) == 0 {
		return []string{"Scania"}
	}
	names := make([]string, len(srv.cfg.Worlds))
	for i, w := range srv.cfg.Worlds {
		names[i] = w.Name()
	}
	return names
}

// DisconnectAccount closes the connections of an account's characters, for
// USE_CHARACTER_ACCOUNT_CHECK. Port of client/Client.java checkChar.
func (srv *Server) DisconnectAccount(accountID int32) {
	srv.mu.Lock()
	players := slices.Clone(srv.players)
	srv.mu.Unlock()
	for _, m := range players {
		if m.account != accountID {
			continue
		}
		srv.log.Warn("removing a character of an account that logs in", "character", m.name, "world", m.world)
		m.session.close()
	}
}
