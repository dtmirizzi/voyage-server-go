package channel

// Fishing, of USE_FISHING_SYSTEM: mesos thrown from a fishing chair are bait, and every ten
// seconds each who threw some may catch something.
// Port of tools/packets/Fishing.java, net/server/task/FishingTask.java and the fishing parts
// of net/server/world/World.java and client/Character.java.

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

const (
	fishingEvery = 10 * time.Second
	fishingChair = 3011000 // ItemId.FISHING_CHAIR
	fishingLevel = 30
	manaElixir   = 2000006 // ItemId.MANA_ELIXIR

	fishingFailed = "Effect/BasicEff.img/Catch/Fail"
	fishingCaught = "Effect/BasicEff.img/Catch/Success"
)

// The filler of getRandomItem.
var (
	fishCommons = []int32{1002851, 2002020, 2002020, manaElixir, 2000018, 2002018, 2002024, 2002027, 2002027,
		2000018, 2000018, 2000018, 2000018, 2002030, 2002018, 2000016}
	fishUncommons = []int32{1000025, 1002662, 1002812, 1002850, 1002881, 1002880, 1012072, 4020009, 2043220,
		2043022, 2040543, 2044420, 2040943, 2043713, 2044220, 2044120, 2040429, 2043220, 2040943}
	fishRares = []int32{1002859, 1002553, 1002762, 1002763, 1002764, 1002765, 1002766, 1002663, 1002788,
		1002949, 2049100, 2340000, 2040822, 2040822, 2040822, 2040822}
)

// isFishingArea is MapId.isFishingArea.
func isFishingArea(mapID int32) bool {
	return mapID == 120010000 || mapID == 251000100 || mapID == 541010110
}

// fishers are those with bait out, by world and character, with the mesos they threw.
type fishers struct {
	mu   sync.Mutex
	bait map[int]map[int32]int32
}

// attemptCatchFish takes bait thrown from a fishing chair, and reports whether it did.
func (s *session) attemptCatchFish(bait int32) bool {
	me := s.player
	if !s.srv.cfg.game().UseFishing || !isFishingArea(me.Map.ID()) || me.Position.Y <= 0 || me.misc.chair != fishingChair {
		return false
	}
	f := &s.srv.fishers
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, out := f.bait[me.world][me.Char.ID]; out {
		return false
	}
	if f.bait == nil {
		f.bait = map[int]map[int32]int32{}
	}
	if f.bait[me.world] == nil {
		f.bait[me.world] = map[int32]int32{}
	}
	f.bait[me.world][me.Char.ID] = bait
	return true
}

// stopFishing takes the player's bait back in.
func (s *session) stopFishing() {
	f := &s.srv.fishers
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.bait[s.player.world], s.player.Char.ID)
}

// fishingLikelihood is getFishingLikelihood.
func fishingLikelihood(x int) float64 {
	return 50 + 7*(7*math.Sin(float64(x)))*math.Cos(math.Pow(float64(x), 0.777))
}

// runFishing is one run of FishingTask over all worlds.
func (srv *Server) runFishing(context.Context) {
	now := srv.gameTime()
	year := fishingLikelihood(now.YearDay())
	// Calendar.HOUR counts to 12
	clock := fishingLikelihood(now.Hour()%12 + now.Minute() + now.Second())
	srv.fishers.mu.Lock()
	bait := srv.fishers.bait
	srv.fishers.bait = nil
	srv.fishers.mu.Unlock()
	for world, those := range bait {
		for id, mesos := range those {
			srv.mu.Lock()
			m := srv.player(world, id)
			srv.mu.Unlock()
			if m != nil {
				m.session.post(func(p *Player) { p.session.doFishing(mesos, year, clock) })
			}
		}
	}
}

// doFishing is Fishing.doFishing.
func (s *session) doFishing(bait int32, year, clock float64) {
	me, c := s.player, s.player.Char
	if c.HP <= 0 {
		return
	}
	if !isFishingArea(me.Map.ID()) {
		s.tell(chat.NoticePopup, "You are not in a fishing area!")
		return
	}
	if c.Level < fishingLevel {
		s.tell(chat.NoticePinkText, "You must be above level 30 to fish!")
		return
	}
	likely := 0.0002 * float64(s.ch.World().Rates().Fishing) * float64(bait)
	if s.srv.cfg.game().UseDebug {
		s.tell(chat.NoticePinkText, "----- FISHING RESULT -----")
		s.tell(chat.NoticePinkText, fmt.Sprintf("Likelihoods - Year: %v Time: %v Meso: %v", year, clock, likely))
		s.tell(chat.NoticePinkText, fmt.Sprintf("Score rolls - Year: %v Time: %v Meso: %v", 0.23*year, 0.77*clock, likely))
	}
	effect := fishingFailed
	if 0.23*year+0.77*clock+likely > 57.777 {
		effect = fishingCaught
		found := s.fishingReward()
		s.srv.mu.Lock()
		s.srv.onMap(me, func(o *member, _ *view) { o.send(chat.ServerNotice(chat.NoticeLightBlue, c.Name+" found "+found)) })
		s.srv.mu.Unlock()
	}
	w := packet.NewOpcodeWriter(opcodes.Send_SHOW_ITEM_GAIN_INCHAT)
	w.WriteByteInt(0x17)
	w.WriteMapleString(effect)
	w.WriteInt(1)
	s.send(w)
	other := ints(opcodes.Send_SHOW_FOREIGN_EFFECT, c.ID)
	other.WriteByteInt(0x17)
	other.WriteMapleString(effect)
	other.WriteInt(1)
	s.showOthers(other)
}

// fishingReward gives the player mesos, exp or an item, and says what for the map.
func (s *session) fishingReward() string {
	c, t := s.player.Char, s.npcTalk()
	switch s.srv.random(3) {
	case 0:
		mesos := int32(1400*rand.Float64()+1201)*s.mesoRate() + 15*c.Level/5
		t.gainMeso(mesos)
		s.enableActions()
		return fmt.Sprintf("%d mesos.", mesos)
	case 1:
		exp := int32(645*rand.Float64()+620)*s.expRate() + 15*c.Level/4
		t.gainExp(exp)
		return fmt.Sprintf("%d EXP.", exp)
	}
	id := s.fishingItem()
	name := s.srv.book().name(id)
	found := "a(n) " + name + "."
	item := script.ItemStack{ID: id, Quantity: 1}
	if t.canHold([]script.ItemStack{item}) && t.AddItem(item, false, -1) {
		s.send(showItemGain(id, 1))
		return found
	}
	s.showHint("Couldn't catch a(n) #r"+name+"#k due to #e#b"+inventoryName(character.ItemInventoryType(id))+"#k#n inventory limit.", 500)
	return found + ".. but has goofed up due to full inventory."
}

// fishingItem is getRandomItem.
func (s *session) fishingItem() int32 {
	pick := func(of []int32) int32 { return of[s.srv.random(int32(len(of)))] }
	switch roll := s.srv.random(100); {
	case roll >= 25:
		return pick(fishCommons)
	case roll <= 7 && roll >= 4:
		return pick(fishUncommons)
	default:
		return pick(fishRares)
	}
}

// inventoryName is how InventoryType names itself.
func inventoryName(kind character.InventoryType) string {
	names := map[character.InventoryType]string{
		character.InventoryEquip: "EQUIP", character.InventoryUse: "USE", character.InventorySetup: "SETUP",
		character.InventoryEtc: "ETC", character.InventoryCash: "CASH",
	}
	return names[kind]
}
