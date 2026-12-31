package channel

// The worlds and channels, which !addworld, !addchannel, !removechannel and !removeworld
// change while the server runs, and the one port that can stand for all of them.
// Port of client/command/commands/gm6/ServerAddChannelCommand.java and its three
// siblings; whatever runs the servers does what net/server/Server.java addChannel,
// addWorld, removeChannel and removeWorld do, see cmd/voyaged.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

// The answers of Fleet.AddChannel that add nothing.
const (
	DeployFailed     = -4
	DeployNoWorld    = -3
	DeployAtCapacity = -2
)

// Fleet deploys and removes the channels and worlds.
type Fleet interface {
	// AddChannel returns the new channel's number, or one of the Deploy codes.
	AddChannel(world int) int
	// RemoveChannel removes a world's last channel, unless somebody is on it.
	RemoveChannel(world int) bool
	// AddWorld returns the new world's number, or -1.
	AddWorld() int
	// RemoveWorld removes the last world, unless somebody is in it.
	RemoveWorld() bool
}

// SetFleet gives the commands what deploys channels and worlds.
func (srv *Server) SetFleet(f Fleet) { srv.fleet.Store(&f) }

// Worlds returns the worlds being served.
func (srv *Server) Worlds() []*world.World {
	if w := srv.worlds.Load(); w != nil {
		return *w
	}
	return nil
}

// SetWorlds replaces them.
func (srv *Server) SetWorlds(worlds []*world.World) {
	worlds = slices.Clone(worlds)
	srv.worlds.Store(&worlds)
}

// Route notes the channel that a character was sent to, for a port that serves them all.
func (h *Handoff) Route(character int32, worldID, channel int) {
	if h == nil { // no login server here to hand clients over
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.routes == nil {
		h.routes = map[int32]channelKey{}
	}
	h.routes[character] = channelKey{worldID, channel}
}

func (h *Handoff) route(character int32) (channelKey, bool) {
	if h == nil {
		return channelKey{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	key, ok := h.routes[character]
	return key, ok
}

// openChannel is a channel that is served now, or nil.
func (srv *Server) openChannel(key channelKey) *world.Channel {
	srv.mu.Lock()
	open := srv.open[key]
	srv.mu.Unlock()
	worlds := srv.Worlds()
	if !open || key.world < 0 || key.world >= len(worlds) {
		return nil
	}
	return worlds[key.world].Channel(key.channel)
}

// routeTo moves a client of the shared port to the channel its character was sent to.
func (s *session) routeTo(character int32) bool {
	key, ok := s.srv.handoff.route(character)
	if !ok {
		return false
	}
	ch := s.srv.openChannel(key)
	if ch == nil {
		return false
	}
	s.ch, s.world, s.channel = ch, key.world, key.channel
	s.log = s.srv.log.With("remote", s.remoteIP, "channel", key.channel)
	return true
}

// ServeShared accepts on one port the clients of every channel, until ctx is done. The
// channels themselves are served with Serve as well. It closes ln and every connection,
// and returns once their players have left.
func (srv *Server) ServeShared(ctx context.Context, ln net.Listener) error {
	srv.log.Info("one port serves every channel", "addr", ln.Addr().String())
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	clients, disconnect := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{}, 1)
	var sessions int
	defer func() {
		srv.mu.Lock()
		var open []channelKey
		for key, is := range srv.open {
			if is {
				open = append(open, key)
			}
		}
		srv.mu.Unlock()
		for _, key := range open { // as each channel does before it disconnects
			srv.closeMerchants(key)
		}
		disconnect()
		for ; sessions > 0; sessions-- {
			<-done
		}
	}()
	for {
		conn, err := ln.Accept()
		if ctx.Err() != nil {
			if err == nil {
				_ = conn.Close()
			}
			return nil
		}
		if errors.Is(err, net.ErrClosed) {
			return fmt.Errorf("channel: the shared port: %w", err)
		}
		if err != nil { // such as too many open files: it may pass
			srv.log.Warn("accept failed", "err", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		var first *world.Channel
		for _, w := range srv.Worlds() {
			for _, ch := range w.Channels() {
				if first == nil {
					first = ch
				}
			}
		}
		if first == nil {
			_ = conn.Close()
			continue
		}
		s := newSession(srv, first, conn)
		s.routed = true
		sessions++
		go func() {
			s.run(clients)
			done <- struct{}{}
		}()
	}
}

// deploy runs a change of the fleet in its own time, as Java's ThreadManager does, and
// tells the game master what came of it, if it is still there.
func (c *cmdCall) deploy(change func(Fleet) string) {
	fleet := c.srv.fleet.Load()
	s := c.s
	go func() {
		var said string
		if fleet == nil {
			said = change(noFleet{})
		} else {
			said = change(*fleet)
		}
		s.post(func(*Player) { s.tell(chat.NoticePinkText, said) })
	}()
}

// noFleet is where nothing can be deployed.
type noFleet struct{}

func (noFleet) AddChannel(int) int     { return DeployFailed }
func (noFleet) RemoveChannel(int) bool { return false }
func (noFleet) AddWorld() int          { return -1 }
func (noFleet) RemoveWorld() bool      { return false }

func (c *cmdCall) addChannel() {
	if len(c.args) < 1 {
		c.message("Syntax: @addchannel <worldid>")
		return
	}
	id, ok := c.int(0)
	if !ok {
		return
	}
	on := strconv.Itoa(int(id))
	c.deploy(func(f Fleet) string {
		switch n := f.AddChannel(int(id)); {
		case n >= 0:
			return "NEW Channel " + strconv.Itoa(n) + " successfully deployed on world " + on + "."
		case n == DeployNoWorld:
			return "Invalid worldid detected. Channel creation aborted."
		case n == DeployAtCapacity:
			return "Reached channel limit on worldid " + on + ". Channel creation aborted."
		default:
			return "NEW Channel failed to be deployed. Check if the needed port is already in use or other limitations are taking place."
		}
	})
}

func (c *cmdCall) removeChannel() {
	if len(c.args) < 1 {
		c.message("Syntax: @removechannel <worldid>")
		return
	}
	id, ok := c.int(0)
	if !ok {
		return
	}
	on, srv := strconv.Itoa(int(id)), c.srv
	c.deploy(func(f Fleet) string {
		if f.RemoveChannel(int(id)) {
			return "Successfully removed a channel on World " + on + ". Current channel count: " +
				strconv.Itoa(srv.Worlds()[id].ChannelCount()) + "."
		}
		return "Failed to remove last Channel on world " + on + ". Check if either that world exists or there are people currently playing there."
	})
}

func (c *cmdCall) addWorld() {
	c.deploy(func(f Fleet) string {
		if n := f.AddWorld(); n >= 0 {
			return "NEW World " + strconv.Itoa(n) + " successfully deployed."
		}
		return "NEW World failed to be deployed. Check if needed ports are already in use or maximum world count has been reached."
	})
}

func (c *cmdCall) removeWorld() {
	last := len(c.srv.Worlds()) - 1
	if last <= 0 {
		c.message("Unable to remove world 0.")
		return
	}
	srv := c.srv
	c.deploy(func(f Fleet) string {
		if f.RemoveWorld() {
			return "Successfully removed a world. Current world count: " + strconv.Itoa(len(srv.Worlds())) + "."
		}
		return "Failed to remove world " + strconv.Itoa(last) + ". Check if there are people currently playing there."
	})
}
