// Package channel is the channel server: the TCP listeners, the per-connection session,
// the migration of a client from the login server, and what a character is sent when it
// enters the world. Ported from net/netty and
// net/server/channel/handlers/PlayerLoggedinHandler.java.
package channel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/server/coordinator"
	"github.com/dtmirizzi/voyage-go/internal/world"
)

// Config holds the settings the channel servers read. The names in the comments are
// config.yaml's. USE_IP_VALIDATION and USE_AUTOHIDE_GM are not supported and are off, as
// in the shipped file.
type Config struct {
	AuthenticatedClient bool          // AUTHENTICATED_CLIENT
	ClientKey           string        // CLIENT_KEY
	ScriptedNPCs        []ScriptedNPC // NPCS_SCRIPTABLE; nil is USE_NPCS_SCRIPTABLE off
	Autosave            time.Duration // between autosaves; 0 is USE_AUTOSAVE off

	// ChannelAddr returns where a client at an address reaches another channel. Without it
	// nobody can change channels.
	ChannelAddr func(remoteIP string, world, channel int) (net.IP, int, error)

	// Game holds the other switches of config.yaml; nil is the shipped file.
	Game *config.ServerConfig
	// Worlds are the worlds being served; none is one world.
	Worlds []*world.World
	// Coordinator holds DETERRED_MULTICLIENT and USE_IP_VALIDATION; the login server
	// shares it. nil is both off.
	Coordinator *coordinator.Coordinator
}

// DefaultConfig returns the values of the Java server's config.yaml.
func DefaultConfig() Config {
	return Config{ScriptedNPCs: []ScriptedNPC{{ID: 9001105, Name: "Rescue Gaga!"}}, Autosave: defaultAutosave}
}

// timing holds the connection's timeouts, which tests shorten.
type timing struct {
	keyWait  time.Duration // ClientKeyHandler.java WAIT_SECONDS
	idle     time.Duration // ServerChannelInitializer.java IDLE_TIME_SECONDS
	pongWait time.Duration // Client.java checkIfIdle
	respawn  time.Duration // between respawns of monsters
}

// Server runs channels. Players on all of them know of each other, so there should be one
// Server for all channels of a world.
//
// Port of net/netty/ChannelServer.java and ChannelServerInitializer.java, and of the
// player storages of net/server/world/World.java and net/server/channel/Channel.java.
type Server struct {
	tvOn map[int]bool // the worlds whose Maple TV is on; mu guards it
	// what !addworld and !removeworld change, see fleet.go
	worlds atomic.Pointer[[]*world.World]
	fleet  atomic.Pointer[Fleet]

	cfg     Config
	store   Store
	maps    Maps
	data    GameData
	handoff *Handoff
	log     *slog.Logger
	timing  timing
	now     func() time.Time
	after   func(time.Duration, func()) *time.Timer // time.AfterFunc
	seeds   func() [3]int32                         // for the client's damage calculation

	commands *chat.Dispatcher // only read
	cmds     cmdState
	started  time.Time

	mu          sync.Mutex     // guards what follows; nothing waits while holding it, see actor.go
	players     []*member      // in the world, in the order they came
	mutedMaps   map[int32]bool // where only game masters may talk
	fields      map[fieldKey]*field
	doors       []*door
	upkeep      upkeep                 // coupons, pet hunger and mount tiredness
	keptBuffs   map[buffKey][]keptBuff // of those on their way to another channel
	expeditions expeditions
	open        map[channelKey]bool // the channels being served

	pq         partyQuests
	npcKeepers npcKeepers
	playerNPCs playerNPCs
	gmEvents   map[channelKey]*gmEvent
	events     eventState
	dungeons   map[fieldKey]*miniDungeon

	loot  lootTables
	shops shopCache

	tasks   scheduler
	ranking rankingList
	expLog  expLog
	fishers fishers
	recalls recalls

	attempting sync.Map // ids of accounts whose login state is being checked
}

// New returns a server that is not listening yet. handoff must be the one the login
// server's clients are added to: nobody else can enter.
func New(cfg Config, store Store, maps Maps, data GameData, handoff *Handoff, log *slog.Logger) *Server {
	srv := &Server{
		cfg:     cfg,
		store:   store,
		maps:    maps,
		data:    data,
		handoff: handoff,
		log:     log,
		timing:  timing{keyWait: 5 * time.Second, idle: 30 * time.Second, pongWait: 15 * time.Second, respawn: respawnInterval},
		now:     time.Now,
		after:   time.AfterFunc,
		seeds:   func() [3]int32 { return [3]int32{rand.Int32(), rand.Int32(), rand.Int32()} },

		commands:  chat.NewDefaultDispatcher(),
		mutedMaps: make(map[int32]bool),
		fields:    make(map[fieldKey]*field),
		open:      make(map[channelKey]bool),
	}
	srv.started = srv.now()
	srv.SetWorlds(cfg.Worlds)
	if ms := cfg.game().RespawnInterval; ms > 0 {
		srv.timing.respawn = time.Duration(ms) * time.Millisecond
	}
	cfg.applyScriptSettings(data)
	srv.registerCommands()
	if book := srv.book(); book != nil {
		book.canName = srv.scriptCanName
	}
	return srv
}

// ListenAndServe runs a channel until ctx is done. Port 0 is the channel's own port, the
// one the login server sends clients to.
// Port of net/netty/ChannelServer.java start.
func (srv *Server) ListenAndServe(ctx context.Context, ch *world.Channel, port int) error {
	if port == 0 {
		port = ch.Port()
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return fmt.Errorf("channel %d: %w", ch.ID(), err)
	}
	return srv.Serve(ctx, ch, ln)
}

// Serve accepts the channel's connections on ln until ctx is done. Then it closes ln and
// every connection, and returns once their players have left.
// Port of net/netty/ChannelServer.java start and stop.
func (srv *Server) Serve(ctx context.Context, ch *world.Channel, ln net.Listener) error {
	srv.log.Info("channel server listening", "world", ch.WorldID(), "channel", ch.ID(), "addr", ln.Addr().String())
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	// the events end when the players have left
	defer srv.startEvents(ch)()
	defer srv.openHall(ch)()
	defer srv.startTasks()()
	var sessions sync.WaitGroup
	defer sessions.Wait()
	srv.loadPlayerNPCs()
	srv.loadSocial()
	srv.loadFamilies()
	srv.setOpen(ch, true)
	defer srv.setOpen(ch, false)
	// the connections end after the merchants have closed
	clients, disconnect := context.WithCancel(context.WithoutCancel(ctx))
	defer disconnect()
	shutdown := func() {
		srv.closeMerchants(channelKey{ch.WorldID(), ch.ID()})
		disconnect()
	}
	timers, stopTimers := context.WithCancel(ctx) // to end them when Serve fails
	defer stopTimers()
	sessions.Go(func() { srv.autosave(timers, ch) })
	sessions.Go(func() { srv.respawnLoop(timers, ch) })
	for {
		conn, err := ln.Accept()
		if ctx.Err() != nil {
			if err == nil {
				_ = conn.Close()
			}
			shutdown()
			return nil
		}
		if errors.Is(err, net.ErrClosed) {
			return fmt.Errorf("channel %d: %w", ch.ID(), err)
		}
		if err != nil { // such as too many open files: it may pass
			srv.log.Warn("accept failed", "err", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		sessions.Go(func() { newSession(srv, ch, conn).run(clients) })
	}
}

// player returns a player in a world, or nil. srv.mu must be held.
// Port of net/server/PlayerStorage.java getCharacterById.
func (srv *Server) player(world int, id int32) *member {
	for _, m := range srv.players {
		if m.world == world && m.id == id {
			return m
		}
	}
	return nil
}

// onMap calls f for every player on p's map, p as well, with what it looks like now.
// srv.mu must be held, by p's owner.
func (srv *Server) onMap(p *Player, f func(*member, *view)) { srv.on(p, p.Map.ID(), f) }

// on is onMap for another map of p's channel.
func (srv *Server) on(p *Player, mapID int32, f func(*member, *view)) {
	srv.onField(fieldKey{p.world, p.channel, mapID, p.instance}, f)
}

// onField calls f for every player on a map of a channel. srv.mu must be held.
func (srv *Server) onField(key fieldKey, f func(*member, *view)) {
	for _, m := range srv.players {
		if m.world != key.world || m.channel != key.channel {
			continue
		}
		if v := m.now.Load(); v.mapID == key.mapID && v.instance == key.instance {
			f(m, v)
		}
	}
}

// othersOnMap is onMap without p.
func (srv *Server) othersOnMap(p *Player, f func(*member, *view)) { srv.othersOn(p, p.Map.ID(), f) }

// othersOn is othersOnMap for another map of p's channel.
func (srv *Server) othersOn(p *Player, mapID int32, f func(*member, *view)) {
	srv.on(p, mapID, func(m *member, v *view) {
		if m != p.member {
			f(m, v)
		}
	})
}

// broadcastGM sends to the game masters of a world. srv.mu must be held.
// Port of net/server/Server.java broadcastGMMessage.
func (srv *Server) broadcastGM(world int, w *packet.Writer) {
	for _, m := range srv.players {
		if m.world == world && m.gmLevel.Load() > 1 {
			m.send(w)
		}
	}
}
