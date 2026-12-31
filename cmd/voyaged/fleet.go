package main

// The channels that are served, and what the game masters' !addchannel, !addworld,
// !removechannel and !removeworld do to them.
// Port of net/server/Server.java addChannel, addWorld, removeChannel and removeWorld.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"sync"

	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/server/channel"
	"github.com/dtmirizzi/voyage-go/internal/server/login"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

var _ channel.Fleet = (*fleet)(nil)

type fleet struct {
	srv  *channel.Server
	game *config.Config // for new worlds; nil adds none
	base int            // the port of channel 1 of world 0
	one  bool           // that port serves every channel

	mu      sync.Mutex
	addr    net.Addr // of the one port
	worlds  []*world.World
	running map[*world.Channel]served // nil unless it is serving
	failed  chan error
}

type served struct {
	stop func()
	done chan error
}

// port is where a channel listens.
func (f *fleet) port(ch *world.Channel) string {
	return ":" + strconv.Itoa(f.base+ch.Port()-world.BaseChannelPort)
}

// listen opens a channel's port, or none where one port serves them all.
func (f *fleet) listen(ch *world.Channel) (net.Listener, error) {
	if f.one {
		return &idleListener{addr: f.addr, closed: make(chan struct{})}, nil
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", f.port(ch))
	if err != nil {
		return nil, fmt.Errorf("world %d channel %d: %w", ch.WorldID(), ch.ID(), err)
	}
	return ln, nil
}

// start serves a channel until it is stopped. f.mu must be held.
func (f *fleet) start(ch *world.Channel, ln net.Listener) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	f.running[ch] = served{cancel, done}
	go func() {
		err := f.srv.Serve(ctx, ch, ln)
		if ctx.Err() == nil { // nobody stopped it
			f.fail(err)
		}
		done <- err
	}()
}

func (f *fleet) fail(err error) {
	select {
	case f.failed <- err:
	default:
	}
}

// serve serves every channel until ctx is done or one of them fails, which ends all.
func (f *fleet) serve(ctx context.Context) error {
	var front net.Listener
	type opening struct {
		ch *world.Channel
		ln net.Listener
	}
	var all []opening
	closeAll := func() {
		for _, o := range all {
			_ = o.ln.Close()
		}
		if front != nil {
			_ = front.Close()
		}
	}
	f.mu.Lock()
	// all the ports are taken before any channel opens
	if f.one {
		var err error
		if front, err = (&net.ListenConfig{}).Listen(ctx, "tcp", ":"+strconv.Itoa(f.base)); err != nil {
			f.mu.Unlock()
			return err
		}
		f.addr = front.Addr()
	}
	for _, w := range f.worlds {
		for _, ch := range w.Channels() {
			ln, err := f.listen(ch)
			if err != nil {
				closeAll()
				f.mu.Unlock()
				return err
			}
			all = append(all, opening{ch, ln})
		}
	}
	if len(all) == 0 {
		closeAll()
		f.mu.Unlock()
		return errors.New("voyaged: config names no channel to serve")
	}
	f.running, f.failed = map[*world.Channel]served{}, make(chan error, 1)
	for _, o := range all {
		f.start(o.ch, o.ln)
	}
	f.mu.Unlock()
	f.srv.SetFleet(f)

	frontCtx, stopFront := context.WithCancel(ctx)
	defer stopFront()
	frontDone := make(chan struct{})
	go func() {
		defer close(frontDone)
		if front == nil {
			return
		}
		if err := f.srv.ServeShared(frontCtx, front); err != nil {
			f.fail(err)
		}
	}()

	var errs []error
	select {
	case <-ctx.Done():
	case err := <-f.failed:
		errs = append(errs, err)
	}
	// its players leave before their channels end
	stopFront()
	<-frontDone
	f.mu.Lock()
	running := f.running
	f.running = nil
	f.mu.Unlock()
	for _, s := range running {
		s.stop()
	}
	for _, s := range running {
		errs = append(errs, <-s.done)
	}
	return errors.Join(errs...)
}

// deploy listens for a new channel and serves it. f.mu must be held.
func (f *fleet) deploy(ch *world.Channel) bool {
	ln, err := f.listen(ch)
	if err != nil {
		return false
	}
	f.start(ch, ln)
	return true
}

// retire stops a channel. f.mu must be held.
func (f *fleet) retire(ch *world.Channel) {
	if s, ok := f.running[ch]; ok {
		delete(f.running, ch)
		s.stop()
		if err := <-s.done; err != nil {
			slog.Warn("a removed channel did not end well", "world", ch.WorldID(), "channel", ch.ID(), "err", err)
		}
	}
}

// AddChannel implements channel.Fleet.
func (f *fleet) AddChannel(worldID int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if worldID < 0 || worldID >= len(f.worlds) {
		return channel.DeployNoWorld
	}
	if f.running == nil {
		return channel.DeployFailed
	}
	w := f.worlds[worldID]
	ch := w.AddChannel()
	if ch == nil {
		return channel.DeployAtCapacity
	}
	// as Java has it: a new channel's banner is what recommends its world
	ch.SetServerMessage(w.RecommendedMessage())
	if !f.deploy(ch) {
		w.RemoveChannel()
		return channel.DeployFailed
	}
	return ch.ID()
}

// RemoveChannel implements channel.Fleet.
func (f *fleet) RemoveChannel(worldID int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if worldID < 0 || worldID >= len(f.worlds) || f.running == nil {
		return false
	}
	w := f.worlds[worldID]
	ch := w.Channel(w.ChannelCount())
	if ch == nil || w.RemoveChannel() < 0 { // somebody is on it
		return false
	}
	f.retire(ch)
	return true
}

// AddWorld implements channel.Fleet.
func (f *fleet) AddWorld() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := len(f.worlds)
	if f.running == nil || f.game == nil || id >= len(f.game.Worlds) || id >= world.MaxWorlds ||
		f.game.Server.WorldListSize > 0 && id >= f.game.Server.WorldListSize {
		return -1
	}
	w := world.New(id, f.game.Worlds[id], f.game.Server)
	var opened []*world.Channel
	for _, ch := range w.Channels() {
		if !f.deploy(ch) {
			for _, o := range opened {
				f.retire(o)
			}
			return -1
		}
		opened = append(opened, ch)
	}
	f.worlds = append(slices.Clone(f.worlds), w)
	f.srv.SetWorlds(f.worlds)
	return id
}

// RemoveWorld implements channel.Fleet.
func (f *fleet) RemoveWorld() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	last := len(f.worlds) - 1
	if last < 0 || f.running == nil || !f.worlds[last].CanUninstall() {
		return false
	}
	w := f.worlds[last]
	f.worlds = slices.Clone(f.worlds[:last])
	f.srv.SetWorlds(f.worlds)
	for _, ch := range w.Channels() {
		f.retire(ch)
	}
	return true
}

// idleListener accepts nothing: what a channel has whose clients come by the one port.
type idleListener struct {
	addr   net.Addr
	closed chan struct{}
	once   sync.Once
}

func (l *idleListener) Accept() (net.Conn, error) {
	<-l.closed
	return nil, net.ErrClosed
}

func (l *idleListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *idleListener) Addr() net.Addr { return l.addr }

// loginWorlds are the worlds as the login server lists them.
func loginWorlds(worlds []*world.World) []login.World {
	out := make([]login.World, len(worlds))
	for i, w := range worlds {
		out[i] = login.World{Flag: int(w.Flag()), EventMessage: w.EventMessage(),
			Recommended: w.RecommendedMessage(), Channels: w.ChannelCount()}
	}
	return out
}
