package channel

// The autoban, of USE_AUTOBAN and USE_AUTOBAN_LOG: what a client that plays fairly cannot do
// is told to the game masters, and enough of it bans the account. With USE_AUTOBAN off
// nobody is told, banned or disconnected, and with USE_AUTOBAN_LOG off nothing is logged.
// Port of client/autoban/AutobanFactory.java and AutobanManager.java, and of
// client/Character.java autoban.
//
// sendPolice of AutobanManager.resetMisses is not ported: what it counts never goes up.

import (
	"context"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// offense is one of AutobanFactory: how many points ban, and how long until half of them
// are forgiven, -1 for never.
type offense struct {
	name    string
	maximum int
	expire  time.Duration
}

var (
	abMobCount      = &offense{"MOB_COUNT", 1, -1}
	abGeneral       = &offense{"GENERAL", 1, -1}
	abFixDamage     = &offense{"FIX_DAMAGE", 1, -1}
	abDamageHack    = &offense{"DAMAGE_HACK", 15, time.Minute}
	abDistanceHack  = &offense{"DISTANCE_HACK", 10, 2 * time.Minute}
	abPacketEdit    = &offense{"PACKET_EDIT", 1, -1}
	abHighHPHealing = &offense{"HIGH_HP_HEALING", 1, -1}
	abFastHPHealing = &offense{"FAST_HP_HEALING", 15, -1}
	abFastMPHealing = &offense{"FAST_MP_HEALING", 20, 30 * time.Second}
	abGachaExp      = &offense{"GACHA_EXP", 1, -1}
	abFastAttack    = &offense{"FAST_ATTACK", 10, 30 * time.Second}
	abMPCon         = &offense{"MPCON", 25, 30 * time.Second}
)

// The types of setTimestamp.
const (
	stampPetFood     = 1
	stampMerge       = 2
	stampSort        = 3
	stampSpecialMove = 4
	stampCatch       = 5
	stampChannel     = 6
	stampHP          = 8
	stampMP          = 9
)

const policeDisconnect = 5 * time.Second

// autobanState is what AutobanManager keeps of a player.
type autobanState struct {
	points  map[*offense]int
	last    map[*offense]time.Time
	stamps  [10]int64
	repeats [10]int8
	banned  bool
}

type accountBanner interface {
	SetBanned(ctx context.Context, account int32, reason string) error
}

var _ accountBanner = (*DB)(nil)

// SetBanned bans an account. Port of client/Character.java ban(String).
func (d *DB) SetBanned(ctx context.Context, account int32, reason string) error {
	_, err := d.sql.ExecContext(ctx, "UPDATE accounts SET banned = 1, banreason = ? WHERE id = ?", reason, account)
	return err
}

// serverStamp is net/server/Server.java getCurrentTimestamp and getCurrentTime: the time,
// which moves on every UPDATE_INTERVAL milliseconds.
func (srv *Server) serverStamp() int64 {
	step := max(srv.cfg.game().UpdateInterval, 1)
	now := srv.now().UnixMilli()
	return now - now%step
}

// watching reports whether the autoban does anything at all.
func (srv *Server) watching() bool {
	game := srv.cfg.game()
	return game.UseAutoban || game.UseAutobanLog
}

// autobanAlert tells the game masters. Port of AutobanFactory.alert.
func (s *session) autobanAlert(o *offense, reason string) {
	c, game := s.player.Char, s.srv.cfg.game()
	name := chat.MakeMapleReadable(c.Name)
	if game.UseAutoban {
		s.srv.cmds.mu.Lock()
		_, ignored := s.srv.cmds.ignored[c.ID]
		s.srv.cmds.mu.Unlock()
		if ignored {
			return
		}
		s.warnGMs(chat.YellowTip(name + " caused " + o.name + " " + reason))
	}
	if game.UseAutobanLog {
		s.log.Info("Autoban alert - chr " + name + " caused " + o.name + "-" + reason)
	}
}

// autobanPoint counts an offense against the player. Port of AutobanManager.addPoint.
func (s *session) autobanPoint(o *offense, reason string) {
	me, game := s.player, s.srv.cfg.game()
	if game.UseAutoban {
		if me.Char.IsGM() || me.autoban.banned {
			return
		}
		a := &me.autoban
		if a.points == nil {
			a.points, a.last = map[*offense]int{}, map[*offense]time.Time{}
		}
		now := time.UnixMilli(s.srv.serverStamp())
		if last, ok := a.last[o]; ok && last.Before(now.Add(-o.expire)) {
			a.points[o] /= 2 // so the points are not completely gone
		}
		if o.expire != -1 {
			a.last[o] = now
		}
		a.points[o]++
		if a.points[o] >= o.maximum {
			s.ban(reason)
		}
	}
	if game.UseAutobanLog {
		s.log.Info("Autoban - chr " + chat.MakeMapleReadable(me.Char.Name) + " caused " + o.name + " " + reason)
	}
}

// autobanNow bans at once. Port of AutobanFactory.autoban.
func (s *session) autobanNow(o *offense, value string) {
	if s.srv.cfg.game().UseAutoban {
		s.ban("Autobanned for (" + o.name + ": " + value + ")")
	}
}

// ban is Character.autoban.
func (s *session) ban(reason string) {
	me := s.player
	if me.Char.IsGM() || me.autoban.banned {
		return
	}
	me.autoban.banned = true
	if store, ok := s.srv.store.(accountBanner); ok {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		if err := store.SetBanned(ctx, me.Char.AccountID, reason); err != nil {
			s.log.Error("could not ban", "account", me.Char.AccountID, "err", err)
		}
	}
	w := packet.NewOpcodeWriter(opcodes.Send_DATA_CRC_CHECK_FAILED)
	w.WriteMapleString("You have been blocked by the#b Voyage-Server Police for HACK reason.#k")
	s.send(w)
	s.srv.after(policeDisconnect, s.close)
	s.warnGMs(chat.ServerNotice(chat.NoticeLightBlue, chat.MakeMapleReadable(me.Char.Name)+" was autobanned for "+reason))
}

func (s *session) warnGMs(w *packet.Writer) {
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.broadcastGM(s.world, w)
}

// setTimestamp disconnects a client that sends packets of one type that all say the same
// time. Port of AutobanManager.setTimestamp. It reports whether it did.
func (s *session) setTimestamp(kind int, times int8) bool {
	a, stamp := &s.player.autoban, s.srv.serverStamp()
	if a.stamps[kind] != stamp {
		a.stamps[kind], a.repeats[kind] = stamp, 0
		return false
	}
	a.repeats[kind]++
	if a.repeats[kind] < times {
		return false
	}
	s.log.Info("Autoban - caught spamming and has been disconnected", "character", s.player.Char.ID, "type", kind)
	if !s.srv.cfg.game().UseAutoban {
		return false
	}
	s.close()
	return true
}
