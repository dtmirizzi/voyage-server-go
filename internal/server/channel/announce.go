package channel

import (
	"fmt"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/chat"
)

// What config.yaml can have the server say, which it has off, and the other switches of
// the same kind.

// announceItemSold tells the owner of a hired merchant of a sale, if it is on.
// Port of announceItemSold of server/maps/HiredMerchant.java.
func (s *session) announceItemSold(owner, item int32, quantity int16, mesos, left int32) {
	if !s.srv.cfg.game().UseAnnounceShopItemSold {
		return
	}
	o, _ := s.srv.findOnlineByID(s.player.world, owner)
	if o == nil {
		return
	}
	name := "null"
	if book := s.srv.book(); book != nil {
		if n, ok := book.ItemName(item); ok {
			name = n
		}
	}
	amount := ""
	if quantity > 1 {
		amount = fmt.Sprintf(" x %d", quantity)
	}
	o.send(chat.ServerNotice(chat.NoticeLightBlue, fmt.Sprintf(
		"[Hired Merchant] Item '%s'%s has been sold for %d mesos. (%d left)", name, amount, mesos, left)))
}

// announceNewJob tells the player's buddies and family of its new job, if that is on.
// Port of the USE_ANNOUNCE_CHANGEJOB part of client/Character.java changeJob and of
// broadcastAcquaintances.
func (s *session) announceNewJob(family []int32) {
	me := s.player
	if !s.srv.cfg.game().UseAnnounceChangeJob || me.Char.IsGM() {
		return
	}
	job := me.Char.Job
	branch := 2 + int(job%10) // GameConstants.getJobBranch
	switch {
	case job%1000 == 0:
		branch = 0
	case job%100 == 0:
		branch = 1
	}
	w := chat.ServerNotice(chat.NoticeLightBlue, fmt.Sprintf("[%s Job] %s has just become a %s.", ordinal(branch), me.Char.Name, jobTitle(job)))
	var buddies []int32
	for _, b := range me.Buddies {
		buddies = append(buddies, b.ID)
	}
	s.srv.broadcastToIDs(me.world, buddies, me.Char.ID, w)
	s.srv.broadcastToIDs(me.world, family, me.Char.ID, w)
}

// ordinal is the port of GameConstants.java ordinal.
func ordinal(i int) string {
	suffix := []string{"th", "st", "nd", "rd", "th", "th", "th", "th", "th", "th"}[i%10]
	if h := i % 100; h >= 11 && h <= 13 {
		suffix = "th"
	}
	return fmt.Sprintf("%d%s", i, suffix)
}

// jobTitle is the port of GameConstants.java getJobName.
func jobTitle(job character.Job) string {
	name := strings.Map(func(r rune) rune {
		if r == '*' || r >= '0' && r <= '9' {
			return -1
		}
		return r
	}, strings.ToLower(job.String()))
	if name == "" {
		return ""
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

// slotsForLevel has the bags grow at every 20th level, if that is on.
// Port of the USE_ADD_SLOTS_BY_LEVEL part of client/Character.java levelUp and of
// gainSlots.
func (s *session) slotsForLevel() {
	me := s.player
	if !s.srv.cfg.game().UseAddSlotsByLevel || me.Char.Level%20 != 0 || me.Char.IsGM() {
		return
	}
	for kind := character.InventoryEquip; kind <= character.InventoryEtc; kind++ {
		inv := me.Char.Inventory(kind)
		if limit := int(inv.SlotLimit()) + 4; limit <= character.MaxSlotLimit {
			inv.SetSlotLimit(limit)
			me.unsaved = true
			s.send(inventoryGrow(kind, inv.SlotLimit()))
		}
	}
	s.send(chat.YellowTip(fmt.Sprintf("You reached level %d. Congratulations! As a token of your success, your inventory has been expanded a little bit.", me.Char.Level)))
}

// ratesForLevel says so when a 20th level raises the player's rates, with
// USE_ADD_RATES_BY_LEVEL. Port of that part of client/Character.java levelUp.
func (s *session) ratesForLevel() {
	level := s.player.Char.Level
	if !s.srv.cfg.game().UseAddRatesByLevel || level%20 != 0 {
		return
	}
	s.send(chat.YellowTip(fmt.Sprintf("You managed to get level %d! Getting experience and items seems a little easier now, huh?", level)))
}
