package channel

import (
	"context"
	"fmt"
	"math/bits"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The diseases that monsters give players. They belong to the session's goroutine.
// Port of client/Disease.java and of the disease parts of client/Character.java.

// disease is a kind of one. Its value is its place in Disease.java, as the database has it.
type disease int32

const (
	diseaseSlow disease = iota + 1
	diseaseSeduce
	diseaseFishable
	diseaseZombify
	diseaseConfuse
	diseaseStun
	diseasePoison
	diseaseSeal
	diseaseDarkness
	diseaseWeaken
	diseaseCurse
)

// diseases are the client's bit and the monster skill of each kind.
var diseases = map[disease]struct {
	mask  uint64
	skill int32
}{
	diseaseSlow:     {0x1, 126},
	diseaseSeduce:   {0x80, 128},
	diseaseFishable: {0x100, 0},
	diseaseZombify:  {0x4000, 133},
	diseaseConfuse:  {0x80000, 132},
	diseaseStun:     {0x2000000000000, 123},
	diseasePoison:   {0x4000000000000, 125},
	diseaseSeal:     {0x8000000000000, 120},
	diseaseDarkness: {0x10000000000000, 121},
	diseaseWeaken:   {0x4000000000000000, 122},
	diseaseCurse:    {0x8000000000000000, 124},
}

func diseaseOfSkill(skill int32) (disease, bool) {
	for d, k := range diseases {
		if k.skill == skill && skill != 0 {
			return d, true
		}
	}
	return 0, false
}

const (
	skillHolyShield = 2321005
	skillAranCombo  = 21000000 // Aran.COMBO_ABILITY
	mostDiseases    = 2
)

// ailment is a disease that a player has.
type ailment struct {
	kind         disease
	skill, level int32 // of the monster skill that gave it
	x            int32
	duration     time.Duration // as the client is told
	ends         time.Time
	timer        *time.Timer
}

func (p *Player) ailment(d disease) *ailment {
	if i := slices.IndexFunc(p.diseases, func(a *ailment) bool { return a.kind == d }); i >= 0 {
		return p.diseases[i]
	}
	return nil
}

// giveDebuff gives the player a disease, if it can have it.
// Port of client/Character.java giveDebuff. Chairs are not ported, so a seduced one is not
// sat down.
func (s *session) giveDebuff(d disease, k *MobSkill) {
	me := s.player
	if me.ailment(d) != nil || len(me.diseases) >= mostDiseases {
		return
	}
	if d != diseaseSeduce && d != diseaseStun && slices.ContainsFunc(me.buffs, func(b *buff) bool { return b.source == skillHolyShield }) {
		return
	}
	a := &ailment{kind: d, skill: k.ID, level: k.Level, x: k.X, duration: k.Duration, ends: s.srv.now().Add(k.Duration)}
	me.diseases = append(me.diseases, a)
	me.unsaved = true
	s.expireDisease(a, k.Duration)
	s.send(giveDebuff(a))
	if d != diseaseSlow { // the client shows no one else's Slow
		s.showBuffToOthers(giveForeignDebuff(me.Char.ID, a))
	}
}

// expireDisease ends a disease after its time, on the session's goroutine.
func (s *session) expireDisease(a *ailment, in time.Duration) {
	a.timer = s.srv.after(max(in, 0), func() {
		s.later(func(p *Player) {
			if slices.Contains(p.diseases, a) {
				p.session.dispelDebuff(a.kind)
			}
		})
	})
}

// dispelDebuff is the port of client/Character.java dispelDebuff.
func (s *session) dispelDebuff(d disease) {
	me := s.player
	a := me.ailment(d)
	if a == nil {
		return
	}
	a.timer.Stop()
	mask := diseases[d].mask
	s.send(cancelDebuff(mask))
	if d != diseaseSlow {
		s.showBuffToOthers(cancelForeignDebuff(me.Char.ID, mask))
	}
	me.diseases = slices.DeleteFunc(me.diseases, func(o *ailment) bool { return o == a })
	me.unsaved = true
}

// dispelDebuffs ends those that dying, Dispel and the all cure potion end.
func (s *session) dispelDebuffs() {
	for _, d := range []disease{diseaseCurse, diseaseDarkness, diseasePoison, diseaseSeal, diseaseWeaken, diseaseSlow} {
		s.dispelDebuff(d)
	}
}

// purgeDebuffs ends what Hero's Will ends.
func (s *session) purgeDebuffs() {
	for _, d := range []disease{diseaseSeduce, diseaseZombify, diseaseConfuse} {
		s.dispelDebuff(d)
	}
	s.dispelDebuffs()
}

// cancelAllDebuffs forgets every disease without a word.
func (s *session) cancelAllDebuffs() {
	for _, a := range s.player.diseases {
		if a.timer != nil {
			a.timer.Stop()
		}
	}
	if len(s.player.diseases) > 0 {
		s.player.diseases, s.player.unsaved = nil, true
	}
}

// dispelSkillBuffs is a monster's Dispel. Port of client/Character.java dispel.
// USE_UNDISPEL_HOLY_SHIELD is off in config.yaml.
func (s *session) dispelSkillBuffs() {
	s.cancelBuffs(func(b *buff) bool { return b.source > 0 && b.source != skillAranCombo })
}

// The cures. Port of net/server/channel/handlers/UseItemHandler.java.
func (s *session) cure(itemID int32) bool {
	switch itemID {
	case itemAllCure:
		s.dispelDebuffs()
	case itemEyedrop:
		s.dispelDebuff(diseaseDarkness)
	case itemTonic:
		s.dispelDebuff(diseaseWeaken)
		s.dispelDebuff(diseaseSlow)
	case itemHolyWater:
		s.dispelDebuff(diseaseSeal)
		s.dispelDebuff(diseaseCurse)
	default:
		return false
	}
	return true
}

const itemWhiteElixir = 2022544

// cureByData ends what an item's data says it cures.
// Port of the cureDebuffs of server/StatEffect.java loadFromData and applyTo.
func (s *session) cureByData(itemID int32) {
	if itemID == itemWhiteElixir {
		s.purgeDebuffs()
		return
	}
	book := s.srv.book()
	if book == nil || len(s.player.diseases) == 0 {
		return
	}
	n := book.item(itemID)
	if n == nil {
		return
	}
	spec := n.ChildByPath("spec")
	if spec == nil {
		return
	}
	for _, c := range []struct {
		name string
		ends []disease
	}{
		{"poison", []disease{diseasePoison}},
		{"seal", []disease{diseaseSeal}},
		{"darkness", []disease{diseaseDarkness}},
		{"weakness", []disease{diseaseWeaken, diseaseSlow}},
		{"curse", []disease{diseaseCurse}},
	} {
		if data.GetIntConvertPath(c.name, spec, 0) > 0 {
			for _, d := range c.ends {
				s.dispelDebuff(d)
			}
		}
	}
}

// showDiseases shows those on a map the diseases of a player that came, and it theirs.
// Port of announceDiseases and collectDiseases in client/Character.java. srv.mu must be
// held, on the player's own session.
func (srv *Server) showDiseases(p *Player) {
	for _, a := range p.diseases {
		if a.kind != diseaseSlow && !p.chat.hidden {
			w := giveForeignDebuff(p.Char.ID, a)
			srv.othersOnMap(p, func(o *member, _ *view) { o.send(w) })
		}
	}
	me := p.member
	srv.othersOnMap(p, func(o *member, _ *view) {
		o.session.later(func(other *Player) {
			for _, a := range other.diseases {
				if a.kind != diseaseSlow {
					me.send(giveForeignDebuff(other.Char.ID, a))
				}
			}
		})
	})
}

// mobSkillBook is a GameData that knows the levels of monsters' skills.
type mobSkillBook interface {
	mobSkillLevel(skill, level int32) (*MobSkill, bool)
}

func (n *NPCs) mobSkillLevel(skill, level int32) (*MobSkill, bool) {
	if d, ok := n.GameData.(mobSkillBook); ok {
		return d.mobSkillLevel(skill, level)
	}
	return nil, false
}

// resumeDiseases begins the time of the diseases that a player came with. It reads files.
func (s *session) resumeDiseases() {
	book, ok := s.srv.data.(mobSkillBook)
	s.player.diseases = slices.DeleteFunc(s.player.diseases, func(a *ailment) bool {
		if !ok {
			return true
		}
		k, known := book.mobSkillLevel(a.skill, a.level)
		if !known {
			s.log.Error("no such monster skill", "skill", a.skill, "level", a.level)
			return true
		}
		a.x, a.duration = k.X, k.Duration
		left := a.ends.Sub(time.UnixMilli(0)) // as loaded: how long is left
		a.ends = s.srv.now().Add(left)
		s.expireDisease(a, left)
		return false
	})
}

// The database, as client/Character.java loadCharFromDB and saveCharToDB use it. A loaded
// ailment's ends is how long is left, from the start of 1970, until resumeDiseases.

func (d *DB) loadDiseases(ctx context.Context, p *Player) error {
	return d.each(ctx, func(row character.Row) error {
		var kind, skill, level int32
		var left int64
		if err := row.Scan(&kind, &skill, &level, &left); err != nil {
			return err
		}
		if _, ok := diseases[disease(kind)]; ok {
			p.diseases = append(p.diseases, &ailment{kind: disease(kind), skill: skill, level: level, ends: time.UnixMilli(left)})
		}
		return nil
	}, "SELECT disease, mobskillid, mobskilllv, length FROM playerdiseases WHERE charid = ?", p.Char.ID)
}

type savedDisease struct {
	kind         disease
	skill, level int32
	left         time.Duration
}

func copyDiseases(p *Player) (saved []savedDisease) {
	for _, a := range p.diseases {
		var left time.Duration
		if p.session != nil {
			left = a.ends.Sub(p.session.srv.now())
		}
		saved = append(saved, savedDisease{a.kind, a.skill, a.level, max(left, 0)})
	}
	return saved
}

func saveDiseases(ctx context.Context, tx execer, id int32, saved []savedDisease) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM playerdiseases WHERE charid = ?", id); err != nil {
		return fmt.Errorf("diseases: %w", err)
	}
	for _, a := range saved {
		if _, err := tx.ExecContext(ctx, "INSERT INTO playerdiseases (charid, disease, mobskillid, mobskilllv, length) VALUES (?, ?, ?, ?, ?)",
			id, a.kind, a.skill, a.level, a.left.Milliseconds()); err != nil {
			return fmt.Errorf("disease %d: %w", a.kind, err)
		}
	}
	return nil
}

// The packets.

// movesDebuff reports whether a disease changes how one moves, which the client is told of
// with a byte more. Port of tools/PacketCreator.java movesYou and clientBuffBit.
func movesDebuff(mask uint64) bool {
	i := bits.TrailingZeros64(mask)
	if i >= 32 {
		i -= 32
	} else {
		i += 32
	}
	return slices.Contains([]int{7, 8, 17, 30, 32, 33, 35, 39, 49, 83, 84, 85}, i)
}

func debuffWriter(op opcodes.SendOpcode, mask uint64, ids ...int32) *packet.Writer {
	w := ints(op, ids...)
	w.WriteLong(0)
	w.WriteLong(int64(mask))
	return w
}

// Port of tools/PacketCreator.java giveDebuff.
func giveDebuff(a *ailment) *packet.Writer {
	mask := diseases[a.kind].mask
	w := debuffWriter(opcodes.Send_GIVE_BUFF, mask)
	w.WriteShort(int(a.x))
	w.WriteShort(int(a.skill))
	w.WriteShort(int(a.level))
	w.WriteInt(int32(a.duration.Milliseconds()))
	w.WriteShort(0)
	w.WriteShort(900) // delay
	if movesDebuff(mask) {
		w.WriteByteInt(1)
	}
	return w
}

// Port of tools/PacketCreator.java giveForeignDebuff.
func giveForeignDebuff(char int32, a *ailment) *packet.Writer {
	w := debuffWriter(opcodes.Send_GIVE_FOREIGN_BUFF, diseases[a.kind].mask, char)
	if a.kind == diseasePoison {
		w.WriteShort(int(a.x))
	}
	w.WriteShort(int(a.skill))
	w.WriteShort(int(a.level))
	w.WriteShort(0)
	w.WriteShort(900)
	return w
}

// Port of tools/PacketCreator.java cancelDebuff.
func cancelDebuff(mask uint64) *packet.Writer {
	w := debuffWriter(opcodes.Send_CANCEL_BUFF, mask)
	if movesDebuff(mask) {
		w.WriteByteInt(0)
	}
	return w
}

// Port of tools/PacketCreator.java cancelForeignDebuff.
func cancelForeignDebuff(char int32, mask uint64) *packet.Writer {
	return debuffWriter(opcodes.Send_CANCEL_FOREIGN_BUFF, mask, char)
}
