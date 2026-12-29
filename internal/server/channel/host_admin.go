package channel

// What the admin page does with the game. Port of the parts of
// net/server/admin/AdminServer.java that reach net/server/Server.java.
//
// Its methods are called by the admin server's goroutines, which own no player: they
// read members and views under srv.mu, and ask or tell the sessions for the rest.

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/admin"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

const (
	// adminAskTimeout is how long the admin page waits for the sessions to answer. Java
	// reads the characters from its own thread and never waits.
	adminAskTimeout = 2 * time.Second
	// kickTimeout is how long a kicked client has to take what was sent before its
	// connection is closed regardless, and then how long the save is waited for.
	kickTimeout = 5 * time.Second
)

// adminRuntime is a Server as the admin page knows it.
type adminRuntime struct {
	srv       *Server
	stop      func(restart bool)
	placeName func(mapID int32) string
}

var _ admin.Runtime = adminRuntime{}

// AdminRuntime returns the server for the admin page. stop must end the process, after
// which it is started again if restart says so. placeName, which may be nil, names maps,
// see PlaceNames.
func (srv *Server) AdminRuntime(stop func(restart bool), placeName func(mapID int32) string) admin.Runtime {
	if placeName == nil {
		placeName = func(int32) string { return "" }
	}
	return adminRuntime{srv: srv, stop: stop, placeName: placeName}
}

// members returns who is in the world.
func (r adminRuntime) members() []*member {
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	return slices.Clone(r.srv.players)
}

// find returns the character of a name in any world, or nil.
// Port of AdminServer.java online.
func (r adminRuntime) find(name string) *member {
	for _, m := range r.members() {
		if strings.EqualFold(m.name, name) {
			return m
		}
	}
	return nil
}

func (r adminRuntime) IsOnline(name string) bool { return r.find(name) != nil }

// OnlineCharacters is the live part of AdminServer.java players. All sessions are asked
// before any is waited for, so that busy ones cost adminAskTimeout once.
func (r adminRuntime) OnlineCharacters() []admin.LiveCharacter {
	members := r.members()
	answers := make([]chan admin.LiveCharacter, len(members))
	for i, m := range members {
		answer := make(chan admin.LiveCharacter, 1)
		answers[i] = answer
		m.session.post(func(p *Player) {
			c := p.Char
			answer <- admin.LiveCharacter{
				ID: c.ID, Name: c.Name, Level: c.Level, Job: int32(c.Job), MapID: p.Map.ID(),
				MapName: r.placeName(p.Map.ID()), World: p.world, Channel: p.channel, GM: c.GMLevel,
			}
		})
	}
	late, cancel := context.WithTimeout(context.Background(), adminAskTimeout)
	defer cancel()
	list := make([]admin.LiveCharacter, 0, len(members))
	for i, m := range members {
		select {
		case c := <-answers[i]:
			list = append(list, c)
			continue
		case <-m.session.leaving:
			continue // it is not in the game any more
		case <-late.Done():
		}
		list = append(list, admin.LiveCharacter{
			ID: m.id, Name: m.name, MapID: m.now.Load().mapID, World: m.world, Channel: m.channel,
			GM: m.gmLevel.Load(), Busy: true,
		})
	}
	return list
}

// StatusInfo is the live part of AdminServer.java status. As there, a player in the cash
// shop counts for its world but for no channel.
func (r adminRuntime) StatusInfo() admin.StatusInfo {
	var info admin.StatusInfo
	func() {
		r.srv.mu.Lock()
		defer r.srv.mu.Unlock()
		keys := make([]channelKey, 0, len(r.srv.open))
		for k, open := range r.srv.open { // a channel that stopped stays, as not open
			if open {
				keys = append(keys, k)
			}
		}
		info.Online = len(keys) > 0
		slices.SortFunc(keys, func(a, b channelKey) int {
			if a.world != b.world {
				return a.world - b.world
			}
			return a.channel - b.channel
		})
		for _, k := range keys {
			if n := len(info.Worlds); n == 0 || info.Worlds[n-1].ID != k.world {
				info.Worlds = append(info.Worlds, admin.WorldStatus{ID: k.world})
			}
			w := &info.Worlds[len(info.Worlds)-1]
			w.Channels = append(w.Channels, admin.ChannelStatus{ID: k.channel})
		}
		for _, m := range r.srv.players {
			info.Accounts = append(info.Accounts, m.account)
			for i := range info.Worlds {
				w := &info.Worlds[i]
				if w.ID != m.world {
					continue
				}
				w.Players++
				for j := range w.Channels {
					if w.Channels[j].ID == m.channel && !m.now.Load().inCashShop {
						w.Channels[j].Players++
					}
				}
			}
		}
	}()
	info.Memory = memoryInUse()
	return info
}

// memoryInUse is the heap in use, of GOMEMLIMIT or, without one, of what the process has
// from the system. Java shows its heap in use of the most its heap may grow to.
func memoryInUse() map[string]int64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	most := debug.SetMemoryLimit(-1) // reads it
	if most == math.MaxInt64 {
		most = int64(m.Sys)
	}
	return map[string]int64{"used": int64(m.HeapAlloc), "max": most}
}

// Kick tells a character why, saves it and ends its connection, and returns once that
// is done. Port of AdminServer.java kick and dropConnection.
func (r adminRuntime) Kick(name, reason string) bool {
	m := r.find(name)
	if m == nil {
		return false
	}
	s := m.session
	s.send(police(reason))
	s.closeAfterSend()
	select {
	case <-s.gone:
		return true
	case <-time.After(kickTimeout):
	}
	s.close() // it is not reading
	select {
	case <-s.gone:
	case <-time.After(kickTimeout):
		s.log.Warn("a kicked player is still being saved", "character", m.name)
	}
	return true
}

// closeAfterSend ends the connection once what has been sent is written.
func (s *session) closeAfterSend() {
	select {
	case s.out <- nil:
	default:
		s.close()
	}
}

// police is the client's notice for being cut off.
// Port of tools/PacketCreator.java sendPolice.
func police(text string) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_DATA_CRC_CHECK_FAILED)
	w.WriteMapleString(text)
	return w
}

// Notice sends a light blue notice to every player on a channel; those in the cash shop
// are on none. Port of AdminServer.java notice and Server.broadcastMessage.
func (r adminRuntime) Notice(text string) int {
	w := chat.ServerNotice(chat.NoticeLightBlue, text)
	r.srv.mu.Lock()
	defer r.srv.mu.Unlock()
	n := 0
	for _, m := range r.srv.players {
		if !m.now.Load().inCashShop {
			m.send(w)
			n++
		}
	}
	return n
}

// SetGMLevel is the live part of AdminServer.java gmLevel.
func (r adminRuntime) SetGMLevel(name string, level int) (bool, error) {
	m := r.find(name)
	if m == nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), adminAskTimeout)
	defer cancel()
	_, err := ask(ctx, m.session, func(p *Player) struct{} {
		p.Char.SetGMLevel(int32(level))
		p.member.gmLevel.Store(p.Char.GMLevel)
		text := "You are no longer a GM."
		if level > 0 {
			text = "You are now a level " + strconv.Itoa(level) + " GM. See @commands for a list of available commands."
		}
		p.send(chat.ServerNotice(chat.NoticeBlue, text))
		return struct{}{}
	})
	if errors.Is(err, errLeaving) {
		// Its last save would undo a row written before it.
		select {
		case <-m.session.gone:
			return false, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	return err == nil, err
}

// Shutdown is AdminServer.java control. The players leave, and are saved, when the
// channel's context ends, which stop sees to.
func (r adminRuntime) Shutdown(restart bool) { r.stop(restart) }

// PlaceNames returns the names of maps from String/Map.img of the assets, which it reads
// when first asked; a map without one has "".
// Port of server/maps/MapFactory.java loadPlaceName.
func PlaceNames(assetsDir string, log *slog.Logger) func(mapID int32) string {
	names := sync.OnceValue(func() *data.Node {
		strs, err := data.NewProvider(filepath.Join(assetsDir, "String"))
		if err == nil {
			var n *data.Node
			if n, err = strs.GetData("Map.img"); err == nil {
				return n
			}
		}
		log.Error("could not read the map names", "err", err)
		return nil
	})
	return func(mapID int32) string {
		return data.GetStringPathDefault(placeRegion(mapID)+"/"+strconv.Itoa(int(mapID))+"/mapName", names(), "")
	}
}

// placeRegion is the folder of String/Map.img that names a map.
// Port of server/maps/MapFactory.java getMapStringName, with the numbers of
// constants/id/MapId.java.
func placeRegion(id int32) string {
	const orbis, ellinForest, singapore, newLeafCity, mushroomShrine = 200000000, 300000000, 540000000, 600000000, 800000000
	switch {
	case id < 100000000:
		return "maple"
	case id < orbis:
		return "victoria"
	case id < ellinForest:
		return "ossyria"
	case id < 400000000:
		return "elin"
	case id >= singapore && id < 560000000:
		return "singapore"
	case id >= newLeafCity && id < 620000000:
		return "MasteriaGL"
	case id >= 677000000 && id < 677100000:
		return "Episode1GL"
	case id >= 670000000 && id < 682000000:
		if id >= 674030000 && id < 674040000 || id >= 680100000 && id < 680200000 {
			return "etc"
		}
		return "weddingGL"
	case id >= 682000000 && id < 683000000:
		return "HalloweenGL"
	case id >= 683000000 && id < 684000000:
		return "event"
	case id >= mushroomShrine && id < 900000000:
		if id >= 889100000 && id < 889200000 {
			return "etc"
		}
		return "jp"
	default:
		return "etc"
	}
}
