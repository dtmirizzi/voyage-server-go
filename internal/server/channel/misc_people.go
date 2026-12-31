package channel

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// Fame is one that a character gave.
type Fame struct {
	To int32
	At time.Time
}

const (
	fameLevel = 15
	fameDay   = 24 * time.Hour
	fameMonth = 30 * fameDay // for the same person
)

// The answers to giving fame.
const (
	fameGiven     = 0
	fameNobody    = 1
	fameTooLow    = 2
	fameToday     = 3
	fameThisMonth = 4
	fameReceived  = 5
)

func fameResponse(result int) *packet.Writer {
	w := packet.NewOpcodeWriter(opcodes.Send_FAME_RESPONSE)
	w.WriteByteInt(result)
	return w
}

// handleFame has someone on the map gain or lose a point of fame. That is for its own session
// to do, which then lets this one know.
// Port of net/server/channel/handlers/GiveFameHandler.java, and of canGiveFame, gainFame and
// hasGivenFame in client/Character.java.
func (s *session) handleFame(ctx context.Context, p *packet.Reader) error {
	me, now := s.player, s.srv.now()
	target, mode := s.neighbor(p.ReadInt()), int(p.ReadSignedByte())
	switch {
	case target == nil || target == me.member:
		s.send(fameResponse(fameNobody))
		return nil
	case me.Char.Level < fameLevel:
		s.send(fameResponse(fameTooLow))
		return nil
	case mode != 0 && mode != 1:
		s.autobanAlert(abPacketEdit, me.Char.Name+" tried to packet edit fame.")
		s.hangUp("strange fame", "mode", mode)
		return nil
	case !me.misc.faming.IsZero() && now.Sub(me.misc.faming) < workTimeout:
		return nil // or it could be given twice
	}
	if !me.Char.IsGM() {
		given, err := s.srv.store.FameGiven(ctx, me.Char.ID, now.Add(-fameMonth))
		if err != nil {
			return err
		}
		for _, f := range given {
			if now.Sub(f.At) <= fameDay {
				s.send(fameResponse(fameToday))
				return nil
			}
		}
		if slices.ContainsFunc(given, func(f Fame) bool { return f.To == target.id }) {
			s.send(fameResponse(fameThisMonth))
			return nil
		}
	}

	me.misc.faming = now
	from := me.Char.Name
	target.session.post(func(o *Player) {
		changed := o.Char.GainFame(int32(2*mode-1)) != 0
		name, fame := o.Char.Name, o.Char.Fame
		if changed {
			o.send(statChanged(o, false, statValue{character.StatFame, fame}))
			w := fameResponse(fameReceived)
			w.WriteMapleString(from)
			w.WriteByteInt(mode)
			o.send(w)
		}
		s.post(func(me *Player) {
			me.misc.faming = time.Time{}
			if !changed {
				s.tell(chat.NoticePinkText, "Could not process the request, since this character currently has the minimum/maximum level of fame.")
				return
			}
			w := fameResponse(fameGiven)
			w.WriteMapleString(name)
			w.WriteByteInt(mode)
			w.WriteShort(int(fame))
			w.WriteShort(0)
			s.send(w)
			if me.Char.IsGM() {
				return
			}
			s.within(context.Background(), func(ctx context.Context) {
				if err := s.srv.store.AddFame(ctx, me.Char.ID, target.id, now); err != nil {
					s.log.Error("could not store who got fame", "from", me.Char.ID, "to", target.id, "err", err)
				}
			})
		})
	})
	return nil
}

// neighbor returns a player on the same map, the player itself too, or nil.
func (s *session) neighbor(id int32) (found *member) {
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.onMap(s.player, func(o *member, _ *view) {
		if o.id == id {
			found = o
		}
	})
	return found
}

// Report is a player's complaint about another one, a row of the reports table.
type Report struct {
	At                   time.Time
	Reporter, Victim     int32 // the victim is -1 if there is nobody of that name
	Reason               int32
	Chatlog, Description string
}

const (
	reportProgram      = 0 // an illegal program
	reportConversation = 1
	reportCost         = 300

	// The answers.
	reportNoneLeft = 2
	reportTooPoor  = 4
)

// handleReport tells the game masters of a player, and stores it.
// Port of net/server/channel/handlers/ReportHandler.java.
func (s *session) handleReport(ctx context.Context, p *packet.Reader) error {
	me := s.player
	kind, victim, reason, description := p.ReadSignedByte(), p.ReadLengthPrefixedString(), p.ReadSignedByte(), p.ReadLengthPrefixedString()
	news := victim + " was reported for: " + description
	r := Report{At: s.srv.now(), Reporter: me.Char.ID, Reason: int32(reason), Description: description}
	refuse := func(why int) {
		w := packet.NewOpcodeWriter(opcodes.Send_SUE_CHARACTER_RESULT)
		w.WriteByteInt(why)
		s.send(w)
	}
	left := me.misc.reportsUsed < maxReports
	switch kind {
	case reportProgram:
		r.Reason = 0
		if !left {
			refuse(reportNoneLeft)
			return nil
		}
	case reportConversation:
		r.Chatlog = p.ReadLengthPrefixedString()
	default:
		news = me.Char.Name + " is probably packet editing. Got unknown report type, which is impossible."
	}
	if known := kind == reportProgram || kind == reportConversation; known {
		if left { // a conversation can be reported for free when there are none left
			if me.Char.Meso < reportCost {
				refuse(reportTooPoor)
				return nil
			}
			me.misc.reportsUsed++
			s.pay(reportCost)
		}
		defer func() { s.tellGMs(news) }()
		var err error
		if r.Victim, _, err = s.srv.store.CharacterID(ctx, victim); err != nil {
			return err
		}
		return s.srv.store.AddReport(ctx, r)
	}
	s.tellGMs(news)
	return nil
}

func (s *session) tellGMs(text string) {
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.broadcastGM(s.world, chat.ServerNotice(chat.NoticeLightBlue, text))
}

// pay takes mesos, and says so above the chat.
// Port of client/Character.java gainMeso(int, true), for a loss that one can afford.
func (s *session) pay(mesos int32) {
	c := s.player.Char
	c.Meso -= mesos
	s.send(statChanged(s.player, false, statValue{character.StatMeso, c.Meso}))
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO)
	w.WriteByteInt(0)
	w.WriteShort(1)
	w.WriteInt(-mesos)
	w.WriteShort(0)
	s.send(w)
}

// handleCharInfo shows the window about someone on the map.
// Port of net/server/channel/handlers/CharInfoRequestHandler.java.
func (s *session) handleCharInfo(p *packet.Reader) {
	p.Skip(4)
	target := s.neighbor(p.ReadInt())
	switch target {
	case nil:
		s.send(chat.EnableActions())
	case s.player.member:
		s.send(s.srv.charWindow(s.player))
	default:
		target.session.post(func(o *Player) {
			for _, w := range o.exclusionPackets() {
				s.send(w)
			}
			s.send(s.srv.charWindow(o))
		})
	}
}

// The slots that the window shows something of.
const (
	petEquipSlot = -114
	medalSlot    = -49
)

// firstMedalQuest is the first of the quests that give medals.
const firstMedalQuest = 29000

// charWindow describes a player, without its wish list, which is not loaded.
// The player's owner calls it. Port of tools/PacketCreator.java charInfo.
func (srv *Server) charWindow(p *Player) *packet.Writer {
	c := p.Char
	worn := c.Inventory(character.InventoryEquipped)
	idAt := func(slot int16) int32 {
		if it := worn.Item(slot); it != nil {
			return it.ItemID
		}
		return 0
	}
	w := packet.NewOpcodeWriter(opcodes.Send_CHAR_INFO)
	w.WriteInt(c.ID)
	w.WriteByteInt(int(c.Level))
	w.WriteShort(int(c.Job))
	w.WriteShort(int(c.Fame))
	w.WriteBool(p.MarriageRing != nil)
	guild, alliance := srv.guildNames(c.GuildID)
	w.WriteMapleString(guild)
	w.WriteMapleString(alliance)
	w.WriteByteInt(0)
	for _, pet := range p.Pets {
		if pet == nil {
			continue
		}
		w.WriteByteInt(int(pet.ID))
		w.WriteInt(pet.ItemID)
		w.WriteMapleString(pet.Name)
		w.WriteByteInt(int(pet.Level))
		w.WriteShort(int(pet.Tameness))
		w.WriteByteInt(int(pet.Fullness))
		w.WriteShort(0)
		w.WriteInt(idAt(petEquipSlot))
	}
	w.WriteByteInt(0)
	if mount := idAt(mountSlot); mount != 0 && srv.data.Equip(mount).ReqLevel <= c.Level {
		kind := 5
		if mount < 1903000 {
			kind = int(mount - 1901999)
		}
		w.WriteByteInt(kind)
		w.WriteInt(c.Mount.Level)
		w.WriteInt(c.Mount.Exp)
		w.WriteInt(c.Mount.Tiredness)
	} else {
		w.WriteByteInt(0)
	}
	w.WriteByteInt(0) // wish list
	level, normal, special := bookLevel(p.Cards)
	w.WriteInt(level)
	w.WriteInt(normal)
	w.WriteInt(special)
	w.WriteInt(normal + special)
	w.WriteInt(srv.cardMob(c.MonsterBookCover))
	w.WriteInt(idAt(medalSlot))
	var medals []int16
	for _, q := range p.Quests {
		if q.Status == questCompleted && q.ID >= firstMedalQuest {
			medals = append(medals, q.ID)
		}
	}
	slices.SortFunc(medals, cmp.Compare[int16])
	w.WriteShort(len(medals))
	for _, id := range medals {
		w.WriteShort(int(id))
	}
	return w
}

// guildNames returns the names of a guild and of its alliance, empty if there is none.
func (srv *Server) guildNames(id int32) (guild, alliance string) {
	hub := srv.social()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if g := hub.guilds[id]; g != nil {
		guild = g.name
		if a := hub.alliances[g.allianceID]; a != nil {
			alliance = a.name
		}
	}
	return guild, alliance
}

// bookLevel returns the level of a monster book, and how many kinds of cards are in it.
// Port of client/MonsterBook.java calculateLevel, loadCards and getSpecialCard.
func bookLevel(cards []MonsterCard) (level, normal, special int32) {
	for _, card := range cards {
		if card.ID/1000 >= 2388 {
			special++
		} else {
			normal++
		}
	}
	for next := int32(1); ; {
		level++
		if next += level * 10; normal+special < next {
			return level, normal, special
		}
	}
}

// cardMob returns the monster on a card, or 0. Java has it from the monstercarddata table.
func (srv *Server) cardMob(card int32) int32 {
	if game, ok := srv.data.(*NPCs); ok && card > 0 {
		if n := game.book.item(card); n != nil {
			return int32(data.GetIntConvertPath("info/mob", n, 0))
		}
	}
	return 0
}

// blockedNames may not be a part of a name. Port of client/Character.java BLOCKED_NAMES,
// without those that have capitals: Java looks for them in the name in lower case, which
// never finds them.
var blockedNames = []string{
	"admin", "owner", "moderator", "intern", "donor", "administrator", "help", "helper", "alert", "notice",
	"maplestory", "fuck", "wizet", "fucking", "negro", "fuk", "fuc", "penis", "pussy", "asshole", "gay",
	"nigger", "homo", "suck", "cum", "shit", "shitty", "condom", "security", "official", "rape", "nigga", "sex", "tit",
	"boner", "orgy", "clit", "asshole", "fatass", "bitch", "support", "gamemaster", "cock", "gaay", "gm",
	"operate", "master", "sysop", "party", "community", "message", "event", "test", "meso", "yata", "henesys",
}

var characterName = regexp.MustCompile(`^[a-zA-Z0-9]{3,12}$`)

// canName reports whether a new character may have a name.
// Port of client/Character.java canCreateChar.
func (s *session) canName(ctx context.Context, name string) (bool, error) {
	return s.srv.canName(ctx, name)
}

func (srv *Server) canName(ctx context.Context, name string) (bool, error) {
	lower := strings.ToLower(name)
	if !characterName.MatchString(name) || slices.ContainsFunc(blockedNames, func(b string) bool { return strings.Contains(lower, b) }) {
		return false, nil
	}
	id, _, err := srv.store.CharacterID(ctx, name)
	return id < 0, err
}

// handleCheckName is for the cash shop's new names.
// Port of net/server/channel/handlers/TransferNameResultHandler.java.
func (s *session) handleCheckName(ctx context.Context, p *packet.Reader) error {
	name := p.ReadLengthPrefixedString()
	ok, err := s.canName(ctx, name)
	if err != nil {
		return err
	}
	w := packet.NewOpcodeWriter(opcodes.Send_CASHSHOP_CHECK_NAME_CHANGE)
	w.WriteMapleString(name)
	w.WriteBool(!ok)
	s.send(w)
	return nil
}

// handleMapleLife checks the name for a character that Maple Life would make.
// Port of net/server/channel/handlers/UseMapleLifeHandler.java.
func (s *session) handleMapleLife(ctx context.Context, p *packet.Reader) error {
	defer s.send(chat.EnableActions())
	me, now := s.player, s.srv.now()
	if now.Sub(me.lastCashItem) < cashItemCooldown {
		s.tell(chat.NoticePinkText, "Please wait a moment before trying again.")
		w := packet.NewOpcodeWriter(opcodes.Send_MAPLELIFE_ERROR)
		w.WriteByteInt(0)
		w.WriteInt(3)
		s.send(w)
		return nil
	}
	me.lastCashItem = now
	ok, err := s.canName(ctx, p.ReadLengthPrefixedString())
	if err != nil {
		return err
	}
	if ok {
		s.send(ints(opcodes.Send_MAPLELIFE_RESULT, 0))
		return nil
	}
	w := ints(opcodes.Send_MAPLELIFE_RESULT, 2, 3)
	w.WriteByteInt(0)
	s.send(w)
	return nil
}
