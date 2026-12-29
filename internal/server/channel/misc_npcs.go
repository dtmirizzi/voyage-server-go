package channel

import (
	"slices"
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// npcKeepers knows for each map which player's client moves its NPCs: the first one there.
// Java has one for each NPC, which comes to the same, as they are all given at once. It has
// a lock of its own, as maps are shown both with and without Server.mu; that one is taken
// first.
type npcKeepers struct {
	mu sync.Mutex
	m  map[fieldKey]npcKeeper

	guests map[fieldKey][]mapNPC // those that are not in the map data
	gone   map[fieldKey][]int32  // the object ids of those of the data that scripts destroyed
}

// present returns the NPCs that are on a map: those of its data, data, that are still there,
// and those that scripts added.
func (k *npcKeepers) present(key fieldKey, data []mapNPC) []mapNPC {
	k.mu.Lock()
	defer k.mu.Unlock()
	data = slices.DeleteFunc(data, func(n mapNPC) bool { return slices.Contains(k.gone[key], n.oid) })
	return append(data, k.guests[key]...)
}

// destroy takes the NPCs of an id off a map, and returns them.
func (k *npcKeepers) destroy(key fieldKey, id int32, data []mapNPC) (destroyed []mapNPC) {
	all := k.present(key, data)
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, n := range all {
		if n.id != id {
			continue
		}
		destroyed = append(destroyed, n)
		if k.gone == nil {
			k.gone = make(map[fieldKey][]int32)
		}
		k.gone[key] = append(k.gone[key], n.oid)
		same := func(o mapNPC) bool { return o.oid == n.oid }
		k.guests[key] = slices.DeleteFunc(k.guests[key], same)
		if keeper, ok := k.m[key]; ok {
			keeper.npcs = slices.DeleteFunc(slices.Clone(keeper.npcs), same)
			k.m[key] = keeper
		}
	}
	return destroyed
}

type npcKeeper struct {
	who  *member
	npcs []mapNPC
}

// claim has a player who enters a map control its NPCs if nobody does, and reports whether
// it does now.
func (k *npcKeepers) claim(key fieldKey, m *member, npcs []mapNPC) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = make(map[fieldKey]npcKeeper)
	}
	if k.m[key].who == nil {
		k.m[key] = npcKeeper{m, npcs}
	}
	return k.m[key].who == m
}

// addNPC adds an NPC that everyone on the map has been shown, and has someone control it.
// srv.mu must be held.
func (srv *Server) addNPC(key fieldKey, n mapNPC) {
	k := &srv.npcKeepers
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.guests == nil {
		k.guests = make(map[fieldKey][]mapNPC)
	}
	k.guests[key] = append(k.guests[key], n)
	keeper := k.m[key]
	keeper.npcs = append(slices.Clip(keeper.npcs), n)
	srv.onField(key, func(o *member, _ *view) {
		if keeper.who == nil {
			keeper.who = o
		}
	})
	if keeper.who == nil {
		return
	}
	if k.m == nil {
		k.m = make(map[fieldKey]npcKeeper)
	}
	k.m[key] = keeper
	keeper.who.send(controlNPC(n))
}

func (k *npcKeepers) has(key fieldKey, m *member) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.m[key].who == m
}

// handOverNPCs gives the NPCs that a player who left a map controlled to the next one there.
// srv.mu must be held. Port of server/maps/MapleMap.java giveNpcController.
func (srv *Server) handOverNPCs(key fieldKey, m *member) {
	k := &srv.npcKeepers
	k.mu.Lock()
	defer k.mu.Unlock()
	keeper := k.m[key]
	if keeper.who != m {
		return
	}
	keeper.who = nil
	srv.onField(key, func(o *member, _ *view) {
		if keeper.who == nil {
			keeper.who = o
		}
	})
	if keeper.who == nil {
		delete(k.m, key)
		return
	}
	k.m[key] = keeper
	for _, n := range keeper.npcs {
		keeper.who.send(controlNPC(n))
	}
}

// handleNPCAction shows everyone on the map what an NPC does, as the client that controls it
// says. That client waits for it too.
// Port of net/server/channel/handlers/NPCAnimationHandler.java.
func (s *session) handleNPCAction(p *packet.Reader) {
	const talk = 6    // the length of a packet for one that talks
	const moveEnd = 9 // the key states and the box at the end of a path
	n := p.Available()
	if !s.player.mapLoaded || n < talk {
		return
	}
	oid := p.ReadInt()
	known := false
	for _, npc := range s.npcsHere() {
		known = known || npc.oid == oid
	}
	if !known || !s.srv.npcKeepers.has(s.player.field(), s.player.member) {
		return
	}
	w := ints(opcodes.Send_NPC_ACTION, oid)
	if n == talk {
		w.WriteBytes(p.ReadBytes(2))
	} else {
		w.WriteBytes(p.ReadBytes(n - 4 - moveEnd))
	}
	s.toMap(w)
}

// controlNPC has a client move an NPC. Port of tools/PacketCreator.java
// spawnNPCRequestController.
func controlNPC(n mapNPC) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_NPC_REQUEST_CONTROLLER)
	w.WriteByteInt(1)
	w.WriteInt(n.oid)
	w.WriteInt(n.id)
	w.WriteShort(n.x)
	w.WriteShort(n.cy)
	w.WriteBool(!n.facesRight)
	w.WriteShort(n.fh)
	w.WriteShort(n.rx0)
	w.WriteShort(n.rx1)
	w.WriteBool(true) // on the minimap
	return w
}
