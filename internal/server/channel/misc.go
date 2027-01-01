package channel

import (
	"context"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
)

// The long tail of small handlers. Each family has a file:
//
//	misc.go           looks, chairs, effects of skills, and what does nothing
//	misc_keys.go      keys, macros, quickslots, teleport rock maps, the monster book
//	misc_stats.go     AP, SP, resting and gachapon exp
//	misc_people.go    fame, reports, character info, names
//	misc_newyear.go   new year cards
//	misc_items.go     small things to use, and items and NPCs with scripts
//	misc_mobs.go      what clients say that monsters do
//	misc_npcs.go      which client moves the NPCs
//	misc_pets.go      pets, but for feeding and looting
//	misc_summons.go   summoned creatures and dragons
//	misc_rps.go       rock, paper, scissors
//	misc_carnival.go  the Monster Carnival
//	misc_admin.go     the client's own game master commands
//	misc_channel.go   changing channels

// miscState is what those handlers keep of a player. Its owner's alone, like the Player.
type miscState struct {
	lastFace   time.Time
	itemEffect int32
	chair      int32 // an item, a seat of the map plus 1, or 0
	combo      int16
	comboWatk  int32 // of the buff of an Aran's combo
	comboAt    time.Time

	// Berserk, see berserk.go. berserkRun tells a showing that another took its place.
	berserk      bool
	berserkHP    uint64 // what was looked at last
	berserkRun   int
	berserkTimer *time.Timer

	reportsUsed int
	healedHP    time.Time
	healedMP    time.Time
	faming      time.Time // since when an answer is on its way, zero for none

	rps      *rpsGame
	summons  []*summon
	energy   int32     // of an Energy Charge, 15000 when it is full
	aura     time.Time // when the Beholder last healed
	hex      time.Time // when it last gave a stat of its Hex
	carnival *carnivalPlayer
}

// maxReports is how often one can report someone per login.
const maxReports = 10

// handleMisc handles the packets of the long tail for a player in the world.
func (s *session) handleMisc(ctx context.Context, op opcodes.RecvOpcode, p *packet.Reader) error {
	switch op {
	case opcodes.Recv_FACE_EXPRESSION:
		s.handleFace(p)
	case opcodes.Recv_ARAN_COMBO_COUNTER:
		s.handleAranCombo()
	case opcodes.Recv_USE_ITEMEFFECT:
		s.handleItemEffect(p)
	case opcodes.Recv_USE_DEATHITEM:
		s.handleDeathItem(p)
	case opcodes.Recv_USE_CHAIR:
		s.handleChair(p)
	case opcodes.Recv_CANCEL_CHAIR:
		s.handleSeat(p)
	case opcodes.Recv_GRENADE_EFFECT:
		s.handleGrenade(p)
	case opcodes.Recv_SKILL_EFFECT:
		s.handleSkillEffect(p)
	case opcodes.Recv_LEFT_KNOCKBACK:
		s.send(packet.NewOpcodeWriter(opcodes.Send_LEFT_KNOCK_BACK))
		s.send(chat.EnableActions())
	case opcodes.Recv_USE_HAMMER:
		s.handleHammer()
	case opcodes.Recv_WEDDING_TALK:
		s.handleWeddingTalk(p)
	case opcodes.Recv_CUSTOM_PACKET:
		s.handleCustomPacket(p)
	case opcodes.Recv_USE_INNER_PORTAL, opcodes.Recv_CANCEL_DEBUFF, opcodes.Recv_ADMIN_LOG, opcodes.Recv_PARTY_SEARCH_REGISTER:
		// These do nothing in Java either: InnerPortalHandler, CancelDebuffHandler,
		// AdminLogHandler and PartySearchRegisterHandler.

	case opcodes.Recv_CHANGE_KEYMAP:
		s.handleKeymap(p)
	case opcodes.Recv_SKILL_MACRO:
		s.handleMacros(p)
	case opcodes.Recv_CHANGE_QUICKSLOT:
		s.handleQuickslots(p)
	case opcodes.Recv_TROCK_ADD_MAP:
		s.handleTeleportMaps(p)
	case opcodes.Recv_MONSTER_BOOK_COVER:
		s.handleBookCover(p)

	case opcodes.Recv_DISTRIBUTE_AP:
		s.handleAP(p)
	case opcodes.Recv_AUTO_DISTRIBUTE_AP:
		s.handleAutoAP(p)
	case opcodes.Recv_DISTRIBUTE_SP:
		s.handleSP(p)
	case opcodes.Recv_HEAL_OVER_TIME:
		s.handleRest(p)
	case opcodes.Recv_USE_GACHA_EXP:
		s.handleGachaExp()

	case opcodes.Recv_GIVE_FAME:
		return s.handleFame(ctx, p)
	case opcodes.Recv_REPORT:
		return s.handleReport(ctx, p)
	case opcodes.Recv_CHAR_INFO_REQUEST:
		s.handleCharInfo(p)
	case opcodes.Recv_CHECK_CHAR_NAME:
		return s.handleCheckName(ctx, p)
	case opcodes.Recv_USE_MAPLELIFE:
		return s.handleMapleLife(ctx, p)
	case opcodes.Recv_NEW_YEAR_CARD_REQUEST:
		return s.handleNewYearCard(ctx, p)

	case opcodes.Recv_USE_SOLOMON_ITEM:
		s.handleSolomon(p)
	case opcodes.Recv_USE_ITEM_REWARD:
		s.handleItemReward(p)
	case opcodes.Recv_USE_SUMMON_BAG:
		s.handleSummonBag(p)
	case opcodes.Recv_SCRIPTED_ITEM:
		s.handleScriptedItem(p)
	case opcodes.Recv_USE_REMOTE:
		s.handleRemoteGachapon(p)
	case opcodes.Recv_CLICK_GUIDE:
		s.handleGuide()
	case opcodes.Recv_WATER_OF_LIFE:
		s.openNPC(npcMar, "waterOfLife")
	case opcodes.Recv_USE_TELEPORT_ROCK:
		s.handleTeleportRock(p)
	case opcodes.Recv_OPEN_ITEMUI:
		s.handleOpenItemUI(p)
	case opcodes.Recv_USE_ITEMUI:
		s.handleUseItemUI(p)

	case opcodes.Recv_NPC_ACTION:
		s.handleNPCAction(p)
	case opcodes.Recv_AUTO_AGGRO:
		s.handleAutoAggro(p)
	case opcodes.Recv_MONSTER_BOMB:
		s.handleMobBomb(p)
	case opcodes.Recv_MOB_BANISH_PLAYER:
		return s.handleBanish(p)
	case opcodes.Recv_GUILD_BOSS_PULLEY_HIT:
		s.handlePulleyHit()
	case opcodes.Recv_MOB_DAMAGE_MOB:
		s.handleMobHitsMob(p)
	case opcodes.Recv_MOB_DAMAGE_MOB_FRIENDLY:
		s.handleMobHitsFriend(p)

	case opcodes.Recv_SPAWN_PET:
		s.handleSpawnPet(p)
	case opcodes.Recv_MOVE_PET:
		return s.handleMovePet(p)
	case opcodes.Recv_PET_CHAT:
		s.handlePetChat(p)
	case opcodes.Recv_PET_COMMAND:
		s.handlePetCommand(p)
	case opcodes.Recv_PET_EXCLUDE_ITEMS:
		s.handlePetExclusions(p)

	case opcodes.Recv_MOVE_SUMMON:
		return s.handleMoveSummon(p)
	case opcodes.Recv_SUMMON_ATTACK:
		s.handleSummonAttack(p)
	case opcodes.Recv_DAMAGE_SUMMON:
		s.handleDamageSummon(p)
	case opcodes.Recv_BEHOLDER:
		s.handleBeholder(p)
	case opcodes.Recv_MOVE_DRAGON:
		return s.handleMoveDragon(p)

	case opcodes.Recv_RPS_ACTION:
		s.handleRPS(p)
	case opcodes.Recv_MONSTER_CARNIVAL:
		s.handleCarnival(p)
	case opcodes.Recv_ADMIN_COMMAND:
		return s.handleAdminCommand(ctx, p)
	case opcodes.Recv_CHANGE_MAP_SPECIAL:
		return s.handleSpecialPortal(p)
	case opcodes.Recv_CHANGE_CHANNEL:
		s.handleChangeChannel(ctx, p)
	default:
		s.log.Debug("no handler for packet", "opcode", op)
	}
	return nil
}

// showOthers sends to the others on the player's map.
func (s *session) showOthers(w *packet.Writer) {
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	s.srv.othersOnMap(s.player, func(o *member, _ *view) { o.send(w) })
}

// witnesses calls f for the others on p's map who can see it: of a hidden game master
// those are other game masters. srv.mu must be held.
func (srv *Server) witnesses(p *Player, f func(*member, *view)) {
	srv.othersOnMap(p, func(o *member, v *view) {
		if !p.chat.hidden || o.gmLevel.Load() > 1 {
			f(o, v)
		}
	})
}

// random returns a number from 0 to n-1.
func (s *session) random(n int32) int32 {
	if game := s.npcTalk().game(); game != nil {
		return game.random(n)
	}
	return rand.Int32N(n)
}

// between returns a number from low to high. Port of tools/Randomizer.java rand.
func (s *session) between(low, high int32) int32 { return low + s.random(high-low+1) }

// hangUp ends the connection of a client that sends what no honest one would.
func (s *session) hangUp(why string, args ...any) {
	s.log.Warn("hanging up: "+why, append([]any{"character", s.player.Char.ID, "name", s.player.Char.Name}, args...)...)
	s.close()
}

func ints(op opcodes.SendOpcode, values ...int32) *packet.Writer {
	w := packet.NewOpcodeWriter(op)
	for _, v := range values {
		w.WriteInt(v)
	}
	return w
}

const (
	faceCooldown  = 1500 * time.Millisecond
	freeFaces     = 7 // the first ones need no item
	faceItems     = 5159992
	firstFaceItem = 5160000
	lastFaceItem  = 5160014
)

// Port of net/server/channel/handlers/FaceExpressionHandler.java.
func (s *session) handleFace(p *packet.Reader) {
	emote, now := p.ReadInt(), s.srv.now()
	if emote > freeFaces {
		item := faceItems + emote
		own := slices.Contains(s.srv.beautyOffered().expressions, item)
		if !own && (item < firstFaceItem || item > lastFaceItem) || s.player.Char.Inventory(character.InventoryCash).FindByID(item) == nil {
			return
		}
	} else if emote < 1 {
		return
	}
	if now.Sub(s.player.misc.lastFace) < faceCooldown {
		return
	}
	s.player.misc.lastFace = now
	s.showOthers(ints(opcodes.Send_FACIAL_EXPRESSION, s.player.Char.ID, emote))
}

const (
	skillComboAbility = 21000000
	legend            = character.Job(2000)
	comboLasts        = 3 * time.Second
	maxCombo          = 30000
)

// handleAranCombo counts the hits in a row of an Aran, and gives the buff of every tenth
// one. Port of net/server/channel/handlers/AranComboHandler.java.
func (s *session) handleAranCombo() {
	c, m, now := s.player.Char, &s.player.misc, s.srv.now()
	skill, _ := c.Skills.Get(skillComboAbility)
	if c.Job != legend && (!c.Job.IsAran() || skill.Level <= 0) {
		return
	}
	count := m.combo
	if now.Sub(m.comboAt) > comboLasts {
		count = 0
	}
	count = min(count+1, maxCombo)
	s.comboBuff(count, int32(skill.Level))
	s.setCombo(count)
	m.comboAt = now
}

// The effects that are not bought.
const (
	goldenChickenEffect = 4290000
	bummerEffect        = 4290001
)

// Port of net/server/channel/handlers/UseItemEffectHandler.java.
func (s *session) handleItemEffect(p *packet.Reader) {
	me, item := s.player, p.ReadInt()
	kind := character.InventoryCash
	if item == bummerEffect || item == goldenChickenEffect {
		kind = character.InventoryEtc
	}
	if item != 0 && me.Char.Inventory(kind).CountByID(item) < 1 {
		return
	}
	me.misc.itemEffect = item
	s.srv.publish(me)
	s.showOthers(ints(opcodes.Send_SHOW_ITEM_EFFECT, me.Char.ID, item))
}

// Port of net/server/channel/handlers/UseDeathItemHandler.java.
func (s *session) handleDeathItem(p *packet.Reader) {
	me, item := s.player, p.ReadInt()
	me.misc.itemEffect = item
	s.srv.publish(me)
	s.send(ints(opcodes.Send_SHOW_ITEM_EFFECT, me.Char.ID, item))
}

// handleChair sits the player on a chair it has with it.
// Port of net/server/channel/handlers/UseChairHandler.java and of sitChair in
// client/Character.java.
func (s *session) handleChair(p *packet.Reader) {
	me, item := s.player, p.ReadInt()
	if item/10000 != 301 || me.Char.Inventory(character.InventorySetup).FindByID(item) == nil {
		return
	}
	if me.misc.chair == 0 {
		me.misc.chair = item
		s.srv.publish(me)
		s.showOthers(ints(opcodes.Send_SHOW_CHAIR, me.Char.ID, item))
	}
	s.send(chat.EnableActions())
}

// handleSeat sits the player on a seat of its map, or has it stand up.
// Port of net/server/channel/handlers/CancelChairHandler.java and of sitChair in
// client/Character.java.
func (s *session) handleSeat(p *packet.Reader) {
	me, seat := s.player, p.ReadShort()
	seats := 0
	if m := mapData(me.Map); m != nil {
		seats = m.Seats
	}
	if int(seat) >= seats {
		return
	}
	w := packet.NewOpcodeWriter(opcodes.Send_CANCEL_CHAIR)
	if seat >= 0 {
		if me.misc.chair != 0 {
			return
		}
		me.misc.chair = int32(seat) + 1
		if s.registerChairBuff() {
			s.showOthers(foreignChairShown(me.Char.ID))
		}
		w.WriteByteInt(1)
		w.WriteShort(int(seat))
		s.send(w)
		return
	}
	if me.misc.chair == fishingChair {
		s.stopFishing()
	}
	if me.misc.chair != 0 {
		me.misc.chair = 0
		if s.unregisterChairBuff() {
			s.showOthers(foreignChairGone(me.Char.ID))
		}
		s.srv.publish(me)
		s.showOthers(ints(opcodes.Send_SHOW_CHAIR, me.Char.ID, 0))
	}
	w.WriteByteInt(0)
	s.send(w)
}

// shownChair returns the chair the others see the player on, 0 for none or a seat.
func (p *Player) shownChair() int32 {
	if character.ItemInventoryType(p.misc.chair) == character.InventorySetup {
		return p.misc.chair
	}
	return 0
}

const skillGrenade = 5201002

// Port of net/server/channel/handlers/GrenadeEffectHandler.java.
func (s *session) handleGrenade(p *packet.Reader) {
	x, y, keyDown, id := p.ReadInt(), p.ReadInt(), p.ReadInt(), p.ReadInt()
	skill, _ := s.player.Char.Skills.Get(id)
	if id != skillPoisonBomb && id != skillGrenade || skill.Level <= 0 {
		return
	}
	s.showOthers(ints(opcodes.Send_THROW_GRENADE, s.player.Char.ID, x, y, keyDown, id, int32(skill.Level)))
}

// heldSkills are those that the others see while their key is held.
// Port of net/server/channel/handlers/SkillEffectHandler.java.
var heldSkills = []int32{
	2111002, 2121001, 2221001, 2321001, // Explosion and Big Bang
	3121004, 3221001, 13111002, // Hurricane and Piercing Arrow
	4211001,           // Chakra
	5101004, 15101003, // Corkscrew Blow
	skillGrenade, 5221004, skillPoisonBomb,
	1121001, 1221001, 1321001, // Monster Magnet
	22121000, 22151001, // Ice Breath and Fire Breath
}

func (s *session) handleSkillEffect(p *packet.Reader) {
	id, how := p.ReadInt(), p.ReadBytes(4) // level, flags, speed, direction
	if !slices.Contains(heldSkills, id) {
		s.log.Warn("an unexpected skill is shown", "character", s.player.Char.ID, "skill", id)
		return
	}
	w := ints(opcodes.Send_SKILL_EFFECT, s.player.Char.ID, id)
	w.WriteBytes(how)
	s.showOthers(w)
}

// Port of net/server/channel/handlers/UseHammerHandler.java.
func (s *session) handleHammer() {
	w := packet.NewOpcodeWriter(opcodes.Send_VICIOUS_HAMMER)
	w.WriteByteInt(0x3D)
	w.WriteInt(0)
	s.send(w)
}

// handleCustomPacket sends a game master what it asks for.
// Port of net/server/handlers/CustomPacketHandler.java.
func (s *session) handleCustomPacket(p *packet.Reader) {
	if p.Available() > 0 && s.player.Char.GMLevel == 4 {
		s.send(rawPacket(p.Bytes()))
	}
}
