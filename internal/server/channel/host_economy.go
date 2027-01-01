package channel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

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
	_ script.Jailed        = (*npcTalk)(nil)
	_ script.NPCTimer      = (*npcTalk)(nil)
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
	items, err := hub.store.LoadMerchantItems(ctx, t.p.Char.ID)
	if err != nil {
		t.s.log.Error("could not load Fredrick's items", "character", t.p.Char.ID, "err", err)
		return false
	}
	return len(items) > 0 || t.merchantMesos(ctx) != 0
}

// merchantMesos are what the player's merchant has made. A merchant that sells writes them
// to the store, not to the character in memory.
func (t *npcTalk) merchantMesos(ctx context.Context) int32 {
	mesos, err := economyOf(t.s.srv).store.LoadMerchantMesos(ctx, t.p.Char.ID)
	if err != nil {
		t.s.log.Error("could not load merchant mesos", "character", t.p.Char.ID, "err", err)
		return 0
	}
	return mesos
}

// fredrickDater knows since when Fredrick keeps a character's things.
type fredrickDater interface {
	FredrickSince(ctx context.Context, charID int32) (since time.Time, kept bool, err error)
}

// FredrickSince is the timestamp of fredstorage.
func (d *mysqlEconomyStore) FredrickSince(ctx context.Context, charID int32) (since time.Time, kept bool, err error) {
	err = d.db.QueryRowContext(ctx, "SELECT `timestamp` FROM fredstorage WHERE cid = ?", charID).Scan(&since)
	if errors.Is(err, sql.ErrNoRows) {
		return since, false, nil
	}
	return since, err == nil, err
}

// netMerchantMesos is the mesos less one percent for each day, up to 100, that Fredrick
// kept them. Port of client/Character.java getMerchantNetMeso.
func (t *npcTalk) netMerchantMesos(ctx context.Context) int32 {
	mesos := int64(t.merchantMesos(ctx))
	days := int64(0)
	if store, ok := economyOf(t.s.srv).store.(fredrickDater); ok {
		since, kept, err := store.FredrickSince(ctx, t.p.Char.ID)
		if err != nil {
			t.s.log.Error("could not read Fredrick's storage", "character", t.p.Char.ID, "err", err)
		} else if kept {
			days = int64(t.s.srv.now().Sub(since) / (24 * time.Hour))
		}
	}
	return int32(mesos * (100 - min(days, 100)) / 100)
}

// ShowFredrick opens the Fredrick window for the player.
// Port of NPCConversationManager.java showFredrick and tools/PacketCreator.java getFredrick.
func (t *npcTalk) ShowFredrick() {
	hub := economyOf(t.s.srv)
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	items, err := hub.store.LoadMerchantItems(ctx, t.p.Char.ID)
	if err != nil {
		t.s.log.Error("could not load Fredrick's items", "character", t.p.Char.ID, "err", err)
	}

	w := packet.NewOpcodeWriter(opcodes.Send_FREDRICK)
	w.WriteByteInt(0x23)
	w.WriteInt(9030000) // Fredrick NPC id
	w.WriteInt(32272)   // id
	w.WriteZeroBytes(5)
	w.WriteInt(t.netMerchantMesos(ctx))
	w.WriteByteInt(0)
	if err == nil {
		w.WriteByteInt(len(items))
		for _, row := range items {
			t.s.srv.addItemDetails(w, t.p, row.Item)
		}
	}
	w.WriteZeroBytes(3)
	t.s.send(w)
}

// ---- CashHolder ----

// Cash returns the player's cash balance of a kind. It is read anew, as the cash shop and
// others change it too. Port of server/CashShop.java getCash.
func (t *npcTalk) Cash(kind int32) int32 {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	acct, err := economyOf(t.s.srv).store.AccountEconomy(ctx, t.p.Char.AccountID)
	if err != nil {
		panic(fmt.Sprintf("could not load the cash of account %d: %v", t.p.Char.AccountID, err))
	}
	switch kind {
	case cashNXCredit:
		return acct.NXCredit
	case cashMaplePoint:
		return acct.MaplePoint
	case cashNXPrepaid:
		return acct.NXPrepaid
	}
	return 0
}

// GainCash adds cash of a kind to the player's account.
// Port of server/CashShop.java gainCash.
func (t *npcTalk) GainCash(kind, amount int32) {
	t.changing()
	if kind != cashNXCredit && kind != cashMaplePoint && kind != cashNXPrepaid {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := economyOf(t.s.srv).store.ModifyCash(ctx, t.p.Char.AccountID, int(kind), amount); err != nil {
		panic(fmt.Sprintf("could not save the cash of account %d: %v", t.p.Char.AccountID, err))
	}
}

// ---- Jailed and NPCTimer ----

// JailTimeLeft returns how many milliseconds remain of the player's jail sentence,
// or a negative number when free.
// Port of client/Character.java getJailExpirationTimeLeft.
func (t *npcTalk) JailTimeLeft() int64 {
	return t.p.Char.JailExpiration - t.s.srv.now().UnixMilli()
}

// NPCCooldown returns the time of the player's last NPC conversation, in milliseconds
// since 1970, or 0. Port of client/Character.java getNpcCooldown.
func (t *npcTalk) NPCCooldown() int64 {
	if t.cooldown.IsZero() {
		return 0
	}
	return t.cooldown.UnixMilli()
}

// ---- MapHost (MarketPortalID) ----

// MarketPortalID returns the id of a map's market portal, or of one of its spawn points if
// there is none. Port of AbstractPlayerInteraction.java getMarketPortalId.
func (t *npcTalk) MarketPortalID(mapID int32) int32 {
	m, err := t.s.srv.maps.Map(mapID)
	if err != nil {
		panic(fmt.Sprintf("there is no map %d: %v", mapID, err))
	}
	gm, ok := m.(gameMap)
	if !ok {
		panic(fmt.Sprintf("map %d has no portals", mapID))
	}
	for _, p := range gm.m.Portals {
		if strings.Contains(p.Script, "market") {
			return int32(p.ID)
		}
	}
	p := randomSpawnPoint(gm.m)
	if p == nil {
		panic(fmt.Sprintf("map %d has no spawn point", mapID))
	}
	return int32(p.ID)
}
