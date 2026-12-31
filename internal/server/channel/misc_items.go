package channel

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
	"github.com/dtmirizzi/voyage-go/internal/data"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Port of constants/id/NpcId.java.
const (
	npcMar              = 1032102 // the fairy
	npcMimo             = 1101008
	npcLilin            = 1202000
	npcGachaponNLC      = 9100109
	npcGachaponNautilus = 9100117

	remoteGachaponTicket = 5451000
	noblesseJob          = character.Job(1000)

	// npcItemUI is who starts the quests of items with a window of their own.
	npcItemUI = 22000
)

// useItem returns the item in a slot of the use inventory, or nil if it is not the one that
// the client names.
func (s *session) useItem(slot int16, id int32) *character.Item {
	return s.itemAt(character.InventoryUse, slot, id)
}

func (s *session) itemAt(kind character.InventoryType, slot int16, id int32) *character.Item {
	inv := s.player.Char.Inventory(kind)
	if inv == nil {
		return nil
	}
	if it := inv.Item(slot); it != nil && it.ItemID == id && it.Quantity > 0 {
		return it
	}
	return nil
}

// handleSolomon adds the exp of a book to the gachapon exp.
// Port of net/server/channel/handlers/UseSolomonHandler.java.
func (s *session) handleSolomon(p *packet.Reader) {
	p.Skip(4)
	slot, id := p.ReadShort(), p.ReadInt()
	c, game := s.player.Char, s.npcTalk().game()
	it := s.useItem(slot, id)
	if it == nil || game == nil {
		return
	}
	n := game.book.item(id)
	if n == nil {
		return
	}
	exp := int64(data.GetIntPathDefault("spec/exp", n, 0))
	if c.Level > int32(data.GetIntPathDefault("info/maxLevel", n, 256)) || exp+int64(c.GachaExp) > math.MaxInt32 {
		return
	}
	c.GachaExp += int32(exp)
	s.send(statChanged(s.player, false, statValue{character.StatGachaExp, c.GachaExp}))
	s.useUp(it, 1)
	s.send(chat.EnableActions())
}

// handleItemReward opens a box, which has one of several things in it.
// Port of net/server/channel/handlers/ItemRewardHandler.java, and of getItemReward in
// server/ItemInformationProvider.java.
func (s *session) handleItemReward(p *packet.Reader) {
	slot, id := int16(int8(p.ReadShort())), p.ReadInt()
	t := s.npcTalk()
	it := s.useItem(slot, id)
	if it == nil || t.game() == nil {
		return
	}
	defer s.send(chat.EnableActions())
	book := t.game().book
	n := book.item(id)
	if n == nil || n.ChildByPath("reward") == nil {
		return
	}
	rewards, total := n.ChildByPath("reward").Children(), 0
	for _, r := range rewards {
		total += data.GetIntPathDefault("prob", r, 0)
	}
	if total <= 0 {
		return
	}
	full := func() {
		w := packet.NewOpcodeWriter(opcodes.Send_SHOW_STATUS_INFO)
		w.WriteByteInt(0)
		w.WriteByteInt(0xFF)
		s.send(w)
	}
	stack := func(r *data.Node) script.ItemStack {
		return script.ItemStack{ID: int32(data.GetIntPathDefault("item", r, 0)), Quantity: int16(data.GetIntPathDefault("count", r, 0))}
	}
	for _, r := range rewards { // room for whatever may come out
		won := stack(r)
		if inv := s.player.Char.Inventory(character.ItemInventoryType(won.ID)); inv != nil {
			if _, ok := t.space(inv, won, 0); !ok {
				full()
				return
			}
		}
	}
	roll := s.random(int32(total)) // one of them, each by its share of all the chances
	for _, r := range rewards {
		get := func(name string, def int) int { return data.GetIntPathDefault(name, r, def) }
		if roll -= int32(get("prob", 0)); roll >= 0 {
			continue
		}
		won := stack(r)
		inv := s.player.Char.Inventory(character.ItemInventoryType(won.ID))
		if inv == nil {
			return
		}
		if inv.Type() == character.InventoryEquip {
			e := book.newEquip(won.ID)
			if period := get("period", -1); period != -1 {
				// an hour is 36 seconds here, as in Java
				e.SetExpiration(s.srv.now().UnixMilli() + int64(period)*int64(36*time.Second/time.Millisecond))
			}
			t.addNew(e)
		} else {
			t.addByID(book, won.ID, won.Quantity, -1)
		}
		s.useUp(it, 1)
		if msg := data.GetStringPathDefault("worldMsg", r, ""); msg != "" {
			s.tellWorld(chat.ServerNotice(chat.NoticeLightBlue, msg)) // with its /name, as in Java
		}
		return
	}
}

func (s *session) tellWorld(w *packet.Writer) {
	s.srv.mu.Lock()
	defer s.srv.mu.Unlock()
	for _, m := range s.srv.players {
		if m.world == s.world {
			m.send(w)
		}
	}
}

// handleSummonBag lets out the monsters in a bag.
// Port of net/server/channel/handlers/UseSummonBagHandler.java.
func (s *session) handleSummonBag(p *packet.Reader) {
	defer s.send(chat.EnableActions())
	if s.player.Char.HP <= 0 {
		return
	}
	p.Skip(4)
	slot, id := p.ReadShort(), p.ReadInt()
	if it := s.useItem(slot, id); it != nil && s.npcTalk().game() != nil {
		s.useUp(it, 1)
		s.openSummonBag(id)
	}
}

// openSummonBag is the port of what uses getSummonMobs of
// server/ItemInformationProvider.java.
func (s *session) openSummonBag(id int32) {
	game := s.npcTalk().game()
	if game == nil {
		return
	}
	n := game.book.item(id)
	if n == nil || n.ChildByPath("mob") == nil {
		return
	}
	for _, m := range n.ChildByPath("mob").Children() {
		if s.random(100) >= int32(data.GetIntConvertPath("prob", m, 0)) {
			continue
		}
		if err := s.summonMobs(int32(data.GetIntConvertPath("id", m, 0)), 1); err != nil {
			s.log.Error("a bag with a monster that is not in the game", "item", id, "err", err)
		}
	}
}

// handleTeleportRock uses a teleport rock that is not from the cash shop.
// Port of net/server/channel/handlers/UseTeleportRockHandler.java.
func (s *session) handleTeleportRock(p *packet.Reader) {
	slot, id := p.ReadShort(), p.ReadInt()
	it := s.useItem(slot, id)
	if it == nil || id/10000 != 232 || s.player.Char.HP <= 0 || !s.teleportRock(id, p) {
		s.send(chat.EnableActions())
		return
	}
	s.useUp(it, 1)
}

// openNPC starts a conversation that no click started. script may be empty.
// Port of scripting/AbstractPlayerInteraction.java openNpc.
func (s *session) openNPC(npc int32, script string) {
	t := s.npcTalk()
	game := t.game()
	if game == nil || game.scripts.NPCConversation(t.client) != nil || !game.scripts.StartNPC(t.client, npc, -1, script) {
		s.send(chat.EnableActions())
	}
}

// handleGuide talks to the guide of the player's tutorial.
// Port of net/server/channel/handlers/ClickGuideHandler.java.
func (s *session) handleGuide() {
	if s.player.Char.Job == noblesseJob {
		s.openNPC(npcMimo, "")
	} else {
		s.openNPC(npcLilin, "")
	}
}

// handleRemoteGachapon uses a gachapon somewhere else.
// Port of net/server/channel/handlers/RemoteGachaponHandler.java.
func (s *session) handleRemoteGachapon(p *packet.Reader) {
	ticket, n := p.ReadInt(), p.ReadInt()
	why := ""
	switch {
	case ticket != remoteGachaponTicket:
		why = fmt.Sprintf(" Tried to use RemoteGachaponHandler with item id: %d", ticket)
	case n < 0 || n > 11:
		why = fmt.Sprintf(" Tried to use RemoteGachaponHandler with mode: %d", n)
	case s.player.Char.Inventory(character.InventoryCash).FindByID(ticket) == nil:
		why = " Tried to use RemoteGachaponHandler without a ticket."
	}
	if why != "" {
		s.autobanAlert(abGeneral, why)
		s.hangUp("a remote gachapon that it can't use", "ticket", ticket, "gachapon", n)
		return
	}
	npc := npcGachaponMin + n
	switch n {
	case 8:
		npc = npcGachaponNLC
	case 9:
		npc = npcGachaponNautilus
	}
	s.openNPC(npc, "gachaponRemote")
}

// handleScriptedItem runs the script of an item.
// Port of net/server/channel/handlers/ScriptedItemHandler.java.
func (s *session) handleScriptedItem(p *packet.Reader) {
	p.Skip(4)
	slot, id := p.ReadShort(), p.ReadInt()
	t := s.npcTalk()
	if t.game() == nil || id/10000 != 243 || s.useItem(slot, id) == nil {
		return
	}
	n := t.game().book.item(id)
	if n == nil {
		return
	}
	npc, name := int32(data.GetIntPathDefault("spec/npc", n, 0)), data.GetStringPathDefault("spec/script", n, "")
	if !t.game().scripts.StartItem(t.client, npc, name) {
		s.log.Warn("item has no script that works", "item", id, "script", name)
		s.send(chat.EnableActions())
	}
}

// questByInfo returns the quest whose progress another one's number holds, or the one of
// that number. Port of server/quest/Quest.java getInstanceFromInfoNumber.
func (b *questBook) questByInfo(number int16) int16 {
	byNumber, _ := b.infoNumbers.get(struct{}{}, func() (map[int16]int16, error) {
		m := make(map[int16]int16)
		if check := b.quest("Check.img"); check != nil {
			for _, q := range check.Children() {
				id, err := strconv.Atoi(q.Name())
				if err != nil {
					continue
				}
				for _, part := range []string{"1", "2"} {
					if n := q.ChildByPath(part + "/infoNumber"); n != nil {
						if number := data.GetIntConvert(n, 0); number > 0 {
							m[int16(number)] = int16(id)
						}
					}
				}
			}
		}
		return m, nil
	})
	if id, ok := byNumber[number]; ok {
		return id
	}
	return number
}

// handleOpenItemUI opens the window of a quest that an item belongs to.
// Port of net/server/channel/handlers/RaiseUIStateHandler.java.
func (s *session) handleOpenItemUI(p *packet.Reader) {
	number := p.ReadShort()
	t := s.npcTalk()
	if t.game() == nil {
		return
	}
	id := t.game().book.questByInfo(number)
	t.game().scripts.RaiseOpen(t.client, number, s.player.questNPC(id))
	switch q := s.player.quest(id); {
	case q == nil || q.Status == 0:
		t.forceStart(id, npcItemUI)
		t.setProgress(int32(id), int32(number), "0")
	case q.Status == questStarted:
		t.announceQuest(q)
	}
}

// handleUseItemUI feeds an item to the one whose window is open, for its quest.
// Port of net/server/channel/handlers/RaiseIncExpHandler.java, and of
// getQuestConsumablesInfo in server/ItemInformationProvider.java.
func (s *session) handleUseItemUI(p *packet.Reader) {
	kind, slot, id := character.InventoryType(p.ReadSignedByte()), p.ReadShort(), p.ReadInt()
	t := s.npcTalk()
	if t.game() == nil {
		return
	}
	book := t.game().book
	n := book.item(id)
	if n == nil || n.ChildByPath("info/uiData") == nil {
		return
	}
	get := func(name string) int32 { return int32(data.GetIntPathDefault("info/"+name, n, 0)) }
	number := get("questId")
	quest := book.questByInfo(int16(number))
	if q := s.player.quest(quest); q == nil || q.Status != questStarted {
		s.send(chat.EnableActions())
		return
	}
	inv := s.player.Char.Inventory(kind)
	if inv == nil || inv.Item(slot) == nil {
		return
	}
	food := inv.Item(slot)
	worth, ok := int32(0), false
	if list := n.ChildByPath("info/consumeItem"); list != nil {
		for _, c := range list.Children() {
			if int32(data.GetIntPathDefault("0", c, 0)) == food.ItemID {
				worth, ok = int32(data.GetIntPathDefault("1", c, 0)), true
			}
		}
	}
	if !ok || food.Quantity < 1 {
		return
	}
	s.useUp(food, 1)
	had, _ := strconv.Atoi(t.QuestProgress(int32(quest), number)) // none is 0
	t.setProgress(int32(quest), number, strconv.Itoa(int(min(worth+int32(had), get("exp")*get("grade")))))
	s.send(chat.EnableActions())
}
