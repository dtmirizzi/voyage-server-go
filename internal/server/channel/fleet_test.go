package channel

import (
	"context"
	"net"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

// One port takes each client to the channel its character was sent to.
func TestServeShared(t *testing.T) {
	ts := startServer(t, storeOn(1, nil), lawnMaps(), fakeData{}, nil)
	second := world.FromConfig(config.Default())[0].Channel(2)
	worlds := world.FromConfig(config.Default())
	worlds[0] = second.World()
	ts.SetWorlds(worlds)
	idle, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 2)
	go func() { done <- ts.Serve(ctx, second, idle) }()
	go func() { done <- ts.ServeShared(ctx, ln) }()
	defer func() {
		cancel()
		for range 2 {
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
	}()
	waitFor(t, func() bool { return ts.openChannel(channelKey{0, 2}) != nil })
	ts.handoff.Route(200, 0, 2)
	shared := &testServer{ts.Server, ts.ch, ln.Addr().String(), ts.stop}
	shared.enter(t, 20, 200)
	if got := onSession(t, ts, 200, func(s *session) int { return s.channel }); got != 2 {
		t.Errorf("on channel %d", got)
	}
	// who was sent nowhere is hung up on
	shared.arrive(t, 21)
	c := dial(t, shared.addr)
	c.send(loggedInRequest(210))
	if _, closed := c.receiveAll(quietPeriod); !closed {
		t.Error("a client of no channel stays")
	}
}

// !addchannel and the others ask the fleet, and say what Java's commands say.
func TestDeployCommands(t *testing.T) {
	g := newCommandGame(t)
	// where nothing can be deployed
	has(t, "no fleet", g.say("!addchannel 0"), pinkText("NEW Channel failed to be deployed. Check if the needed port is already in use or other limitations are taking place."))
	has(t, "no fleet", g.say("!addworld"), pinkText("NEW World failed to be deployed. Check if needed ports are already in use or maximum world count has been reached."))
	g.SetFleet(&madeFleet{})
	for _, c := range []struct{ typed, says string }{
		{"!addchannel", "Syntax: @addchannel <worldid>"},
		{"!addchannel 0", "NEW Channel 4 successfully deployed on world 0."},
		{"!addchannel 7", "Invalid worldid detected. Channel creation aborted."},
		{"!removechannel 7", "Failed to remove last Channel on world 7. Check if either that world exists or there are people currently playing there."},
		{"!addworld", "NEW World 1 successfully deployed."},
		{"!removeworld", "Unable to remove world 0."},
	} {
		has(t, c.typed, g.say(c.typed), pinkText(c.says))
	}
}

type madeFleet struct{}

func (madeFleet) AddChannel(worldID int) int {
	if worldID != 0 {
		return DeployNoWorld
	}
	return 4
}
func (madeFleet) RemoveChannel(int) bool { return false }
func (madeFleet) AddWorld() int          { return 1 }
func (madeFleet) RemoveWorld() bool      { return false }
