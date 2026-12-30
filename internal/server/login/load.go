package login

import "math"

// players is how many are on a channel.
func (c *Config) players(world, channel int) int {
	if c.ChannelPlayers == nil {
		return 0
	}
	return c.ChannelPlayers(world, channel)
}

// channelCapacity is what the server list shows of a channel's load, of 800.
// Port of net/server/channel/Channel.java getChannelCapacity.
func (c *Config) channelCapacity(world, channel int) int {
	if c.ChannelLoad <= 0 {
		return 0
	}
	return int(math.Ceil(float64(float32(c.players(world, channel)) / float32(c.ChannelLoad) * 800)))
}

// worldStatus is the capacity status of a world. Port of net/server/world/World.java
// getWorldCapacityStatus.
func (c *Config) worldStatus(id int) int {
	w := c.world(id)
	if w == nil {
		return 2
	}
	players := 0
	for ch := 1; ch <= w.Channels; ch++ {
		players += c.players(id, ch)
	}
	return w.capacityStatus(c.ChannelLoad, players)
}
