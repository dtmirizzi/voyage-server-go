package channel

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The cash items that others see: Maple TV, avatar megaphones, kites and weather.
// Port of the 507 (type 5), 539, 508 and 512 of UseCashItemHandler.java.

const (
	avatarMegaphoneTime = 10 * time.Second
	kiteTime            = time.Hour // KITE_EXPIRE_TIME
	weatherTime         = 30 * time.Second
	tvMessageLimit      = 15 // of the fifth line
)

// toWorldLocked sends a packet to everyone in a world. srv.mu must be held.
func (srv *Server) toWorldLocked(world int, w *packet.Writer) {
	for _, m := range srv.players {
		if m.world == world {
			m.send(w)
		}
	}
}

// mapleTV puts the player on the screens of the world, if nobody else is there.
// Port of server/maps/MapleTVEffect.java and of PacketCreator.java enableTV, sendTV and
// removeTV.
func (s *session) mapleTV(id int32, name string, p *packet.Reader) bool {
	kind := id % 10
	megassenger, ear := false, false
	victim := ""
	if kind != 1 {
		if kind >= 3 {
			megassenger = true
			if kind == 3 {
				p.ReadSignedByte()
			}
			ear = p.ReadSignedByte() == 1
		} else if kind != 2 {
			p.ReadSignedByte()
		}
		if kind != 4 {
			victim = p.ReadLengthPrefixedString()
		}
	}
	var lines []string
	var shout strings.Builder
	for range 5 {
		line := p.ReadLengthPrefixedString()
		if megassenger {
			shout.WriteString(" " + line)
		}
		lines = append(lines, line)
	}

	me, world := s.player, s.world
	mine := charLookBytes(me)
	var partner *member
	if victim != "" {
		partner = s.srv.memberNamed(world, s.channel, victim)
	}
	shown := kind
	if shown > 2 {
		shown -= 3
	}
	w := packet.NewOpcodeWriter(opcodes.Send_SEND_TV)
	if partner != nil {
		w.WriteByteInt(3)
	} else {
		w.WriteByteInt(1)
	}
	w.WriteByteInt(int(shown))
	w.WriteBytes(mine)
	w.WriteMapleString(me.Char.Name)
	if partner != nil {
		w.WriteMapleString(partner.name)
	} else {
		w.WriteShort(0)
	}
	for i, line := range lines {
		if i == 4 && len(line) > tvMessageLimit {
			line = line[:tvMessageLimit]
		}
		w.WriteMapleString(line)
	}
	w.WriteInt(1337)
	if partner != nil {
		w.WriteBytes(partner.now.Load().looks.char)
	}

	long := 15 * time.Second
	switch kind {
	case 4:
		long = 30 * time.Second
	case 5:
		long = 60 * time.Second
	}
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	if s.srv.tvOn[world] {
		s.popup("MapleTV is already in use.")
		return false
	}
	if s.srv.tvOn == nil {
		s.srv.tvOn = map[int]bool{}
	}
	s.srv.tvOn[world] = true
	enable := packet.NewOpcodeWriter(opcodes.Send_ENABLE_TV)
	enable.WriteInt(0)
	enable.WriteByteInt(0)
	s.srv.toWorldLocked(world, enable)
	s.srv.toWorldLocked(world, w)
	srv := s.srv
	srv.after(long, func() {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		srv.tvOn[world] = false
		srv.toWorldLocked(world, packet.NewOpcodeWriter(opcodes.Send_REMOVE_TV))
	})
	if megassenger {
		srv.toWorldLocked(world, chat.ServerMessage(chat.NoticeSuperMega, s.channel, name+shout.String(), false, ear, 0))
	}
	return true
}

// avatarMega is the player's avatar megaphone of these lines.
// Port of tools/PacketCreator.java getAvatarMega.
func (s *session) avatarMega(id int32, lines []string, ear bool) *packet.Writer {
	c := s.player.Char
	medal := ""
	if it := c.Inventory(character.InventoryEquipped).Item(slotMedal); it != nil {
		medal = "<" + s.srv.book().name(it.ItemID) + "> "
	}
	w := packet.NewOpcodeWriter(opcodes.Send_SET_AVATAR_MEGAPHONE)
	w.WriteInt(id)
	w.WriteMapleString(medal + c.Name)
	for _, line := range lines {
		w.WriteMapleString(line)
	}
	w.WriteInt(int32(s.channel - 1))
	w.WriteBool(ear)
	look := slices.Clone(charLookBytes(s.player))
	look[6] = 0 // addCharLook with mega: after the gender, skin and face
	w.WriteBytes(look)
	return w
}

// avatarMegaphone shouts with the player's picture to the world, for a while.
// Port of PacketCreator.java getAvatarMega and byeAvatarMega.
func (s *session) avatarMegaphone(id int32, p *packet.Reader) {
	world := s.world
	lines := make([]string, 4)
	for i := range lines {
		lines[i] = p.ReadLengthPrefixedString()
	}
	w := s.avatarMega(id, lines, p.ReadSignedByte() != 0)

	srv := s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.toWorldLocked(world, w)
	srv.after(avatarMegaphoneTime, func() {
		bye := packet.NewOpcodeWriter(opcodes.Send_CLEAR_AVATAR_MEGAPHONE)
		bye.WriteByteInt(1)
		srv.mu.Lock()
		defer srv.mu.Unlock()
		srv.toWorldLocked(world, bye)
	})
}

// kite is a message that hangs on a map for an hour.
// Port of server/maps/Kite.java.
type kite struct {
	oid, item   int32
	owner, text string
	x           int32
	foothold    int16
}

// Port of PacketCreator.java spawnKite.
func (k *kite) spawn() *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_SPAWN_KITE)
	w.WriteInt(k.oid)
	w.WriteInt(k.item)
	w.WriteMapleString(k.text)
	w.WriteMapleString(k.owner)
	w.WriteShort(int(k.x))
	w.WriteShort(int(k.foothold))
	return w
}

// showKites shows who enters a map its kites. srv.mu must be held.
func (srv *Server) showKites(p *Player) {
	if f := srv.fields[p.field()]; f != nil {
		for _, k := range f.kites {
			p.send(k.spawn())
		}
	}
}

// flyKite hangs a kite where the player stands, which is not done in the Free Market.
// Port of server/maps/MapleMap.java spawnKite.
func (s *session) flyKite(id int32, text string) bool {
	me := s.player
	refuse := func() bool {
		s.send(packet.NewOpcodeWriter(opcodes.Send_CANNOT_SPAWN_KITE))
		return false
	}
	if isFreeMarketRoom(me.Map.ID()) {
		return refuse()
	}
	key := me.field()
	s.srv.loadField(key, me.Map)
	srv := s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	f := srv.fields[key]
	if f == nil { // a map without data holds nothing
		return refuse()
	}
	f.lastID++
	k := &kite{oid: f.lastID, item: id, owner: me.Char.Name, text: text, x: me.Position.X, foothold: me.Foothold}
	f.kites = append(f.kites, k)
	srv.toField(f, k.spawn())
	srv.after(kiteTime, func() {
		gone := packet.NewOpcodeWriter(opcodes.Send_REMOVE_KITE) // removeKite
		gone.WriteByteInt(0)
		gone.WriteInt(k.oid)
		srv.mu.Lock()
		defer srv.mu.Unlock()
		f.kites = slices.DeleteFunc(f.kites, func(o *kite) bool { return o == k })
		srv.toField(f, gone)
	})
	return true
}

// weather starts the weather of an item over the map, with a message. Some also do to
// everyone there what another item does.
func (s *session) weather(id int32, p *packet.Reader) bool {
	me, book := s.player, s.srv.book()
	text := p.ReadLengthPrefixedString()
	msg := ""
	if book.text != nil {
		if root := book.text("Cash.img"); root != nil {
			if n := root.ChildByPath(strconv.Itoa(int(id))); n != nil {
				msg = data.GetStringPathDefault("msg", n, "")
			}
		}
	}
	if msg == "" { // Java fails without one
		return false
	}
	var change int32
	if n := book.item(id); n != nil {
		change = int32(data.GetIntConvertPath("info/stateChangeItem", n, 0))
	}
	if change != 0 {
		effect := book.use(change).effect
		s.srv.mu.Lock()
		s.srv.onMap(me, func(o *member, _ *view) {
			o.session.post(func(p *Player) {
				if p.session.applyItem(effect) {
					p.session.useItemBuff(change)
				}
			})
		})
		s.srv.mu.Unlock()
	}
	msg = strings.Replace(strings.Replace(msg, "%s", me.Char.Name, 1), "%s", text, 1)
	(&liveMap{s.srv, s, me.field(), me.Map}).StartMapEffect(msg, id, weatherTime.Milliseconds())
	return true
}
