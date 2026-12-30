package script

import (
	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Arrange rewrites what the storage holds with arrange, which stacks and sorts it, and
// shows the client. Every tab has all the items afterwards, as in Java. Port of
// server/Storage.java arrangeItems and tools/PacketCreator.java arrangeStorage.
func (s *Storage) Arrange(c *Client, arrange func([]*character.Item) []*character.Item) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = arrange(s.items)
	for t := character.InventoryEquipped; t <= character.InventoryCanHold; t++ {
		s.tabs[t] = append([]*character.Item(nil), s.items...)
	}
	w := packet.NewOpcodeWriter(opcodes.Send_STORAGE)
	w.WriteByteInt(0x0F)
	w.WriteByteInt(int(s.slots))
	w.WriteByteInt(124)
	w.WriteBytes(make([]byte, 10))
	s.writeItems(w, s.items)
	w.WriteByteInt(0)
	c.send(w)
}
