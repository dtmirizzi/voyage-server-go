package channel

import (
	"context"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Compile-time assertions: npcTalk implements every script host interface for economy
// that has been ported.
var (
	_ script.Shopper       = (*npcTalk)(nil)
	_ script.Merchant      = (*npcTalk)(nil)
	_ script.MerchantOwner = (*npcTalk)(nil)
	_ script.CashHolder    = (*npcTalk)(nil)
	_ script.StorageHost   = (*npcTalk)(nil)
	_ script.LeafLogger    = (*npcTalk)(nil)
)

// ---- Shopper ----

// OpenShop shows the player an NPC shop by its id. It returns false if there is none.
// Port of server/ShopFactory.java getShop and server/Shop.java sendShop.
func (t *npcTalk) OpenShop(id int32) bool {
	sh := t.s.srv.shop(id, false)
	if sh == nil {
		return false
	}
	t.s.openShop(sh)
	return true
}

// ---- Merchant / MerchantOwner ----

// HasMerchant is in scriptchanges.go.

// HasMerchantItems tells whether Fredrick keeps items or mesos of the player.
// Port of NPCConversationManager.java hasMerchantItems.
func (t *npcTalk) HasMerchantItems() bool {
	hub := economyOf(t.s.srv)
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	items, _ := hub.store.LoadMerchantItems(ctx, t.p.Char.ID)
	if len(items) > 0 {
		return true
	}
	return t.p.Char.MerchantMesos != 0
}

// ShowFredrick opens the Fredrick window for the player.
// Port of NPCConversationManager.java showFredrick and tools/PacketCreator.java getFredrick.
func (t *npcTalk) ShowFredrick() {
	hub := economyOf(t.s.srv)
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	items, _ := hub.store.LoadMerchantItems(ctx, t.p.Char.ID)

	w := packet.NewOpcodeWriter(opcodes.Send_FREDRICK)
	w.WriteByteInt(0x23)
	w.WriteInt(9030000) // Fredrick NPC id
	w.WriteInt(32272)   // id
	w.WriteZeroBytes(5)
	w.WriteInt(t.p.Char.MerchantMesos)
	w.WriteByteInt(0)
	w.WriteByteInt(len(items))
	for _, row := range items {
		t.s.srv.addItemDetails(w, t.p, row.Item)
	}
	w.WriteZeroBytes(3)
	t.s.send(w)
}

// ---- CashHolder ----

// cashInfo caches the account's cash balances, loaded lazily on the npcTalk.
type cashInfo struct {
	nxCredit, maplePoint, nxPrepaid int32
	loaded                          bool
}

// loadCash ensures the cash balances are loaded from the economy store.
func (t *npcTalk) loadCash() {
	if t.cash != nil && t.cash.loaded {
		return
	}
	hub := economyOf(t.s.srv)
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	acct, err := hub.store.AccountEconomy(ctx, t.p.Char.AccountID)
	if err != nil {
		t.s.log.Warn("could not load account economy for cash", "account", t.p.Char.AccountID, "err", err)
		t.cash = &cashInfo{loaded: true}
		return
	}
	t.cash = &cashInfo{
		nxCredit:   acct.NXCredit,
		maplePoint: acct.MaplePoint,
		nxPrepaid:  acct.NXPrepaid,
		loaded:     true,
	}
}

// Cash returns the player's cash balance of a kind.
// Port of server/CashShop.java getCash.
func (t *npcTalk) Cash(kind int32) int32 {
	t.loadCash()
	c := t.cash
	if c == nil {
		return 0
	}
	switch kind {
	case cashNXCredit:
		return c.nxCredit
	case cashMaplePoint:
		return c.maplePoint
	case cashNXPrepaid:
		return c.nxPrepaid
	}
	return 0
}

// GainCash adds cash of a kind to the player's account.
// Port of server/CashShop.java gainCash.
func (t *npcTalk) GainCash(kind, amount int32) {
	t.loadCash()
	c := t.cash
	if c == nil {
		return
	}
	switch kind {
	case cashNXCredit:
		c.nxCredit += amount
	case cashMaplePoint:
		c.maplePoint += amount
	case cashNXPrepaid:
		c.nxPrepaid += amount
	default:
		return
	}
	hub := economyOf(t.s.srv)
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := hub.store.ModifyCash(ctx, t.p.Char.AccountID, int(kind), amount); err != nil {
		t.s.log.Warn("could not save cash", "account", t.p.Char.AccountID, "err", err)
	}
}

// ---- Traveler ----

// JailTimeLeft returns how many milliseconds remain of the player's jail sentence,
// or a negative number when free.
// Port of client/Character.java getJailExpirationTimeLeft.
func (t *npcTalk) JailTimeLeft() int64 {
	return t.p.Char.JailExpiration - t.s.srv.now().UnixMilli()
}

// NPCCooldown returns the time of the player's last NPC conversation, in milliseconds
// since 1970.
// Port of client/Character.java getNpcCooldown.
func (t *npcTalk) NPCCooldown() int64 {
	return t.cooldown.UnixMilli()
}

// ---- Guest ----

// HasLevel30Character and RunMapScript are in portalhost.go.

// ---- MapHost (MarketPortalID) ----

// MarketPortalID returns the id of a map's market portal, or a spawn point if there is none.
// Port of AbstractPlayerInteraction.java getMarketPortalId.
func (t *npcTalk) MarketPortalID(mapID int32) int32 {
	m, err := t.s.srv.maps.Map(mapID)
	if err != nil || m == nil {
		return 0
	}
	// Find a market portal: a portal whose script name contains "market" (case-sensitive,
	// matching Java's portal.getScriptName().contains("market")).
	if gm, ok := m.(gameMap); ok {
		for _, p := range gm.m.Portals {
			if p.Script != "" && strings.Contains(p.Script, "market") {
				return int32(p.ID)
			}
		}
		// Fall back to a random spawn point (Java: map.getRandomPlayerSpawnpoint().getId()).
		// We use the first spawn point since random selection is not critical here.
		for _, p := range gm.m.Portals {
			if p.IsSpawnPoint() {
				return int32(p.ID)
			}
		}
	}
	return 0
}
