package channel

// How events come by the maps of their channel, see liveMap in host_maps.go, and the clock
// that the maps of an instance show.

import (
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// liveMap returns the map of a field, or nil if there is no such map.
func (ce *channelEvents) liveMap(key fieldKey) script.Map {
	if where := ce.srv.liveMap(nil, key); where != nil {
		return where
	}
	return nil
}

// ChannelMap is the channel's own map of that id.
func (ce *channelEvents) ChannelMap(mapID int32) script.Map {
	return ce.liveMap(fieldKey{ce.ch.WorldID(), ce.ch.ID(), mapID, 0})
}

// InstanceMap is an instance's copy of a map. The first time it is asked for, its monsters
// appear.
// Port of scripting/event/EventInstanceManager.java getMapInstance.
func (ce *channelEvents) InstanceMap(in *script.EventInstance, mapID int32, shuffle bool) script.Map {
	number := ce.srv.instanceNumber(in)
	if number == 0 { // it has ended
		return ce.ChannelMap(mapID)
	}
	key := fieldKey{ce.ch.WorldID(), ce.ch.ID(), mapID, number}
	ce.srv.mu.Lock()
	known := ce.srv.fields[key] != nil
	ce.srv.mu.Unlock()
	where := ce.srv.liveMap(nil, key)
	if where == nil {
		return nil
	}
	ce.srv.attachInstance(key)
	if shuffle && !known {
		where.ShuffleReactors()
	}
	return where
}

// clockShown is the port of tools/PacketCreator.java getClock.
func clockShown(seconds int32) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_CLOCK)
	w.WriteByteInt(2)
	w.WriteInt(seconds)
	return w
}
