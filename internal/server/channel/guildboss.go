package channel

import (
	"time"

	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// The healer over the guild quest's boss and the pulley that draws it up. While the boss
// lives the healer sinks to the bottom, and heals the boss as long as it hangs there; a hit
// on the pulley draws it up to the top again, from where it sinks once more.
//
// Port of server/maps/GuildBoss.java and
// net/server/channel/handlers/GuildBossPulleyHandler.java.

var _ script.GuildBossMap = (*liveMap)(nil)

const (
	guildBossStep = 200 * time.Millisecond  // between two moves
	guildBossHeal = 3300 * time.Millisecond // between two heals
)

// guildBoss is the state of a map's healer. Server.mu guards it.
type guildBoss struct {
	rules  gamemap.Healer
	y      int
	pulled bool
	healed time.Time
	boss   *mob // nil when it does not move
	timer  *time.Timer
}

// HasGuildBoss tells whether the map has a healer.
func (l *liveMap) HasGuildBoss() bool {
	d := mapData(l.m)
	return d != nil && d.Healer != nil
}

// StartGuildBoss is GuildBoss.java start.
func (l *liveMap) StartGuildBoss(oid int32) {
	srv := l.srv
	d := mapData(l.m)
	if d == nil || d.Healer == nil {
		return
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f := srv.fields[l.key]
	if f == nil {
		return
	}
	if f.boss == nil {
		f.boss = &guildBoss{rules: *d.Healer, y: d.Healer.Top}
	}
	g := f.boss
	g.stop()
	if g.boss = f.mob(oid); g.boss != nil {
		g.timer = srv.after(guildBossStep, func() { srv.moveGuildBoss(f, g) })
	}
}

func (g *guildBoss) stop() {
	if g.timer != nil {
		g.timer.Stop()
		g.timer = nil
	}
	g.boss = nil
}

// moveGuildBoss is GuildBoss.java move.
func (srv *Server) moveGuildBoss(f *field, g *guildBoss) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	boss := g.boss
	if boss == nil {
		return
	}
	if srv.fields[f.key] != f || boss.hp <= 0 || f.mob(boss.oid) != boss {
		g.stop()
		return
	}
	switch {
	case g.pulled:
		g.y = max(g.rules.Top, g.y-g.rules.Rise)
		srv.toField(f, healerMoved(g.y))
		if g.y == g.rules.Top {
			g.pulled = false
			srv.toField(f, pulleyState(false))
		}
	case g.y < g.rules.Bottom:
		g.y = min(g.rules.Bottom, g.y+g.rules.Fall)
		srv.toField(f, healerMoved(g.y))
		g.healed = srv.now()
	case srv.now().Sub(g.healed) >= guildBossHeal:
		g.healed = srv.now()
		amount := g.rules.HealMin + int(srv.random(int32(g.rules.HealMax-g.rules.HealMin)+1))
		srv.healMob(f, boss, int32(amount), 0)
	}
	g.timer = srv.after(guildBossStep, func() { srv.moveGuildBoss(f, g) })
}

// pull is GuildBoss.java pull: someone hit the pulley. srv.mu must be held.
func (srv *Server) pull(f *field) {
	if g := f.boss; g != nil && g.boss != nil && !g.pulled && g.y > g.rules.Top {
		g.pulled = true
		srv.toField(f, pulleyState(true))
	}
}

// handlePulleyHit is GuildBossPulleyHandler.java.
func (s *session) handlePulleyHit() {
	if s.player.Char.HP <= 0 {
		return
	}
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	if f := s.srv.fields[s.player.field()]; f != nil {
		s.srv.pull(f)
	}
}

// showGuildBoss is GuildBoss.java sendTo, for one who comes in. srv.mu must be held.
func (s *session) showGuildBoss() {
	f := s.srv.fields[s.player.field()]
	if f == nil || f.boss == nil || f.boss.y == f.boss.rules.Top {
		return
	}
	s.send(healerMoved(f.boss.y))
	s.send(pulleyState(f.boss.pulled))
}

func healerMoved(y int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_BOSS_HEALER_MOVE)
	w.WriteShort(y)
	return w
}

func pulleyState(pulled bool) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_GUILD_BOSS_PULLEY_STATE_CHANGE)
	w.WriteBool(pulled)
	return w
}
