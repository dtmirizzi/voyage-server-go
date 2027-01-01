package channel

import (
	"context"
	"fmt"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/gamemap"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The commands that the client itself knows, such as /h.
const (
	adminSummonBag  = 0x00
	adminDropItem   = 0x01
	adminExp        = 0x02
	adminBan        = 0x03
	adminBlock      = 0x04
	adminHide       = 0x10
	adminWho        = 0x11
	adminSend       = 0x12
	adminKill       = 0x15
	adminQuestReset = 0x16
	adminSummon     = 0x17
	adminMobHP      = 0x18
	adminWarn       = 0x1E
	adminRanking    = 0x24
	adminTest       = 0x77
)

// maxSummoned bounds how many monsters one command brings. Java has no limit, and goes on
// for as long as the client asks for.
const maxSummoned = 500

// Port of tools/PacketCreator.java getGMEffect.
func adminResult(kind, result int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_ADMIN_RESULT)
	w.WriteByteInt(kind)
	w.WriteByteInt(result)
	return w
}

// handleAdminCommand is for the commands that the client has for game masters. Those that
// begin with ! or @ come as general chat, and go to package chat from there.
// Port of net/server/channel/handlers/AdminCommandHandler.java.
func (s *session) handleAdminCommand(ctx context.Context, p *packet.Reader) error {
	me := s.player
	if !me.Char.IsGM() {
		return nil
	}
	switch mode := p.ReadSignedByte(); mode {
	case adminSummonBag:
		s.openSummonBag(p.ReadInt())
		s.send(chat.EnableActions())
	case adminDropItem: // only the first slot, whatever Java meant to do
		if inv := me.Char.Inventory(character.InventoryType(p.ReadSignedByte())); inv != nil {
			if it := inv.Item(1); it != nil {
				s.useUp(it, it.Quantity)
			}
		}
	case adminExp:
		me.Char.Exp = p.ReadInt()
	case adminBan:
		s.send(chat.YellowTip("Please use !ban <IGN> <Reason>"))
	case adminBlock:
		return s.block(ctx, p)
	case adminHide:
		s.hide(p.ReadSignedByte() == 1)
	case adminWho:
		if p.ReadSignedByte() == 0 {
			s.tell(chat.NoticePinkText, s.whoIsHere())
		}
	case adminSend:
		name, to := p.ReadLengthPrefixedString(), p.ReadInt()
		if o := s.srv.memberNamed(s.world, s.channel, name); o != nil {
			o.session.post(func(o *Player) {
				if err := o.session.changeMap(to, func(m *gamemap.Map) *gamemap.Portal { return m.PortalByID(0) }); err != nil {
					s.log.Warn("could not send a player to a map", "character", o.Char.ID, "map", to, "err", err)
				}
			})
		}
	case adminKill:
		s.killSome(p.ReadInt(), int(p.ReadInt()))
	case adminQuestReset:
		if t := s.npcTalk(); t.game() != nil {
			t.updateQuest(t.newQuest(p.ReadShort(), 0, 0))
		}
	case adminSummon:
		id, n := p.ReadInt(), int(p.ReadInt())
		return s.summonMobs(id, min(max(n, 0), maxSummoned))
	case adminMobHP:
		s.showMobHPs(p.ReadInt())
	case adminWarn:
		name, text := p.ReadLengthPrefixedString(), p.ReadLengthPrefixedString()
		o := s.srv.memberNamed(s.world, s.channel, name)
		if o == nil {
			s.send(adminResult(adminWarn, 0))
			return nil
		}
		o.send(chat.ServerNotice(chat.NoticePopup, text))
		s.send(adminResult(adminWarn, 1))
	case adminRanking, adminTest:
	default:
		s.log.Info("an unknown command of a game master", "character", me.Char.ID, "mode", mode)
	}
	return nil
}

func (s *session) whoIsHere() string {
	text := "USERS ON THIS MAP: "
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.onMap(s.player, func(o *member, _ *view) { text += o.name + " " })
	return text
}

// blockWarning is how long someone has to read that they are blocked.
const blockWarning = 6 * time.Second

// block bans the account of a character, for some days or for good.
func (s *session) block(ctx context.Context, p *packet.Reader) error {
	name, kind, days, text := p.ReadLengthPrefixedString(), p.ReadSignedByte(), p.ReadInt(), p.ReadLengthPrefixedString()
	reason := s.player.Char.Name + " used /ban to ban"
	target := s.srv.memberNamed(s.world, s.channel, name)
	done := target != nil
	var err error
	switch {
	case target == nil:
		done, err = s.srv.store.Ban(ctx, name, reason)
	case days == -1:
		reason += fmt.Sprintf("%s (IP: %s)", target.name, target.session.remoteIP)
		_, err = s.srv.store.Ban(ctx, target.name, text+" "+reason)
	default:
		reason += fmt.Sprintf("%s (IP: %s)", target.name, target.session.remoteIP)
		if err = s.srv.store.Block(ctx, target.account, int32(kind), text, s.srv.now().AddDate(0, 0, int(days))); err != nil {
			break
		}
		// Port of client/Character.java sendPolice.
		w := packet.NewOpcodeWriter(opcodes.Send_DATA_CRC_CHECK_FAILED)
		w.WriteMapleString("You have been blocked by the#b Voyage-Server Police for " + reason + ".#k")
		target.send(w)
		time.AfterFunc(blockWarning, target.session.close)
	}
	if err != nil {
		return err
	}
	if done {
		s.send(adminResult(4, 0))
	} else {
		s.send(adminResult(6, 1))
	}
	return nil
}

// darkSight is the buff that others see a hidden game master in.
const darkSight = int64(1) << 42 // DARKSIGHT in client/BuffStat.java

// showDarkSight shows the other game masters on the map that one is hidden. srv.mu must be
// held. Port of tools/PacketCreator.java giveForeignBuff.
func (srv *Server) showDarkSight(p *Player) {
	w := ints(opcodes.Send_GIVE_FOREIGN_BUFF, p.Char.ID)
	w.WriteLong(0)
	w.WriteLong(darkSight)
	w.WriteShort(0)
	w.WriteInt(0)
	w.WriteShort(0)
	srv.othersOnMap(p, func(o *member, _ *view) {
		if o.gmLevel.Load() > 1 {
			o.send(w)
		}
	})
}

// hide hides a game master from the players, or shows it again. A hidden one controls no
// monsters. Port of client/Character.java Hide.
func (s *session) hide(on bool) {
	me, srv := s.player, s.srv
	if on == me.chat.hidden {
		return
	}
	me.chat.hidden = on
	srv.publish(me)
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if on {
		s.send(adminResult(adminHide, 1))
		srv.othersOnMap(me, func(o *member, _ *view) {
			if o.gmLevel.Load() <= 1 {
				o.send(removePlayer(me.Char.ID))
			}
		})
		srv.showDarkSight(me)
		if f := srv.fields[me.field()]; f != nil {
			for _, m := range f.mobs {
				if m.controller == me.member {
					m.release()
					srv.giveMob(f, m)
				}
			}
		}
	} else {
		s.send(adminResult(adminHide, 0))
		w := ints(opcodes.Send_CANCEL_FOREIGN_BUFF, me.Char.ID)
		w.WriteLong(0)
		w.WriteLong(darkSight)
		now := me.member.now.Load()
		srv.othersOnMap(me, func(o *member, v *view) {
			if o.gmLevel.Load() > 1 {
				o.send(w)
			}
			o.send(spawnPlayer(v, me.member, now, me.member.look(now), false))
		})
		if f := srv.fields[me.field()]; f != nil {
			for _, m := range f.mobs {
				srv.giveMob(f, m)
			}
		}
	}
	s.send(chat.EnableActions())
}

// killSome kills those of a kind among the first n monsters of the map.
func (s *session) killSome(id int32, n int) {
	var rewards []reward
	s.srv.mu.Lock()
	if f := s.srv.fields[s.player.field()]; f != nil {
		for _, m := range append([]*mob(nil), f.mobs[:min(max(n, 0), len(f.mobs))]...) {
			if m.id == id {
				rewards = append(rewards, s.srv.killMobBy(f, m, s.player, 1, 0)...)
			}
		}
	}
	s.srv.mu.Unlock()
	for _, r := range rewards {
		r.give()
	}
}

func (s *session) showMobHPs(id int32) {
	name := "MISSINGNO"
	if game := s.npcTalk().game(); game != nil {
		name = game.mobName(id)
	}
	s.tell(chat.NoticeBlue, "Monsters HP")
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	if f := s.srv.fields[s.player.field()]; f != nil {
		for _, m := range f.mobs {
			if m.id == id {
				s.tell(chat.NoticeBlue, fmt.Sprintf("%s: %d", name, m.hp))
			}
		}
	}
}
