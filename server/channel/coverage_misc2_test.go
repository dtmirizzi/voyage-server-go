package channel

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/dtmirizzi/voyage-go/character"
	"github.com/dtmirizzi/voyage-go/net/opcodes"
)

// coverage_misc2_test.go — second pass for misc2.go + transfers.go uncovered branches.

// ---- misc2.go remaining branches ----

// TestOwlOpenSearched exercises the len(searched) >= 5 path of handleOwlOpen.
func TestOwlOpenSearched(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	hub := misc2Of(p.Server)
	hub.mu.Lock()
	hub.owlSearched[0] = map[int32]int{
		1082002: 3, 2070005: 5, 2070006: 2, 1022047: 7, 1102041: 1,
	}
	hub.mu.Unlock()
	got := ask2(p, req(opcodes.Recv_OWL_ACTION))
	wantIn(t, "owl sorted", got, pkt(opcodes.Send_SHOP_SCANNER_RESULT, "07", "05"))
	wantIn(t, "most popular first", got, le32(1022047)+le32(2070005)+le32(1082002))
}

// TestOwlWarpBranches covers the error paths of handleOwlWarp.
func TestOwlWarpBranches(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	hub := economyOf(p.Server)

	// Own shop.
	wantIn(t, "own shop", ask2(p, req(opcodes.Recv_OWL_WARP, int32(200), int32(1))),
		popup("You cannot visit your own shop."))

	// Does not exist.
	p.change(t, 200, func(p *Player) { p.misc2.owlSearch = 4000000 })
	wantIn(t, "no shop", ask2(p, req(opcodes.Recv_OWL_WARP, int32(999), int32(1))),
		pkt(opcodes.Send_SHOP_LINK_RESULT, "01"))

	// Shop exists but doesn't sell the searched item.
	p.change(t, 210, func(p *Player) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hm := &hiredMerchant{
			objID: 9, mapID: 1, ownerID: 210, ownerName: "Spouse",
			ownerMember: p.member, open: true,
			items: []*shopItem{{item: item(4000001, 0, 1), bundles: 2, perBundle: 5, price: 77}},
		}
		hub.hiredMerchants[9], hub.merchantByOwner[210] = hm, hm
	})
	p.change(t, 200, func(p *Player) { p.misc2.owlSearch = 4000000 })
	wantIn(t, "doesn't sell", ask2(p, req(opcodes.Recv_OWL_WARP, int32(210), int32(1))),
		pkt(opcodes.Send_SHOP_LINK_RESULT, "03"))

	// Shop sells the item but is closed → shop == 0.
	p.change(t, 210, func(p *Player) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hm := &hiredMerchant{
			objID: 10, mapID: 1, ownerID: 211, ownerName: "Spouse",
			ownerMember: p.member, open: false,
			items: []*shopItem{{item: item(4000000, 0, 1), bundles: 2, perBundle: 5, price: 77}},
		}
		hub.hiredMerchants[10], hub.merchantByOwner[211] = hm, hm
	})
	p.change(t, 200, func(p *Player) { p.misc2.owlSearch = 4000000 })
	wantIn(t, "shop closed", ask2(p, req(opcodes.Recv_OWL_WARP, int32(211), int32(1))),
		pkt(opcodes.Send_SHOP_LINK_RESULT, "12"))
}

// TestStorageMode6And8 tests storage arrange (mode 6) and close (mode 8).
func TestStorageMode6And8(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 15
		}
	})
	p.change(t, 200, func(p *Player) { p.session.storage() })
	wantIn(t, "arrange", ask2(p, req(opcodes.Recv_STORAGE, int8(6))),
		pkt(opcodes.Send_STORAGE, "12"))
	if got := ask2(p, req(opcodes.Recv_STORAGE, int8(8))); got != "" {
		t.Errorf("close: expected silence, got %s", got)
	}
}

// TestWeddingMode8 tests leaving the registry (mode 8) and unknown mode.
func TestWeddingMode8(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	wantIn(t, "leave registry", ask2(p, req(opcodes.Recv_WEDDING_ACTION, int8(8))), enabled)
	wantIn(t, "unknown mode", ask2(p, req(opcodes.Recv_WEDDING_ACTION, int8(9))), enabled)
}

// TestMakerCrystal tests the crystal-making branch of handleMaker.
func TestMakerCrystal(t *testing.T) {
	db := openTestDB(t)
	_, id := addThrowaway(t, db)
	var mob int32
	err := db.sql.QueryRowContext(t.Context(),
		"SELECT dropperid FROM drop_data WHERE itemid = 4000000 ORDER BY dropperid LIMIT 1").Scan(&mob)
	if err != nil {
		t.Skip("no drop_data for item 4000000:", err)
	}
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.ID = id
			p.Char.Skills.Change(20001007, character.Skill{Level: 1})
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4000000, 1, 100))
		}
	})
	misc2Of(p.Server).db = db.sql
	got := ask2(p, req(opcodes.Recv_MAKER_SKILL, int32(3), int32(4000000)))
	wantIn(t, "crystal", got, pkt(opcodes.Send_MAKER_RESULT, le32(0), le32(3)))
}

// TestBBSDeleteReply tests the BBS delete reply operation (case 5).
func TestBBSDeleteReply(t *testing.T) {
	db := openTestDB(t)
	_, id := addThrowaway(t, db)
	guild := 2000000000 + id%1000000
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	misc2Of(p.Server).db = db.sql
	t.Cleanup(func() {
		ctx := context.Background()
		for _, q := range []string{
			"DELETE FROM bbs_replies WHERE threadid IN (SELECT threadid FROM bbs_threads WHERE guildid = ?)",
			"DELETE FROM bbs_threads WHERE guildid = ?",
		} {
			if _, err := db.sql.ExecContext(ctx, q, guild); err != nil {
				t.Error(err)
			}
		}
	})
	p.change(t, 200, func(p *Player) { p.Char.GuildID, p.Char.GuildRank = guild, 5 })
	ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(0), int8(0), int8(0), "title", "text", int32(1)))
	ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(4), int32(1), "reply text"))
	var replyID int32
	if err := db.sql.QueryRowContext(t.Context(),
		"SELECT r.replyid FROM bbs_replies r JOIN bbs_threads t USING(threadid) WHERE t.guildid = ?", guild).Scan(&replyID); err != nil {
		t.Fatal(err)
	}
	wantIn(t, "delete reply", ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(5), int32(1), replyID)),
		pkt(opcodes.Send_GUILD_BBS_PACKET, "07"))
}

// TestInTxRollback tests the inTx rollback path.
func TestInTxRollback(t *testing.T) {
	db := openTestDB(t)
	ctx := t.Context()
	call := 0
	err := inTx(ctx, db.sql, func(tx *sql.Tx) error {
		call++
		return errors.New("boom")
	})
	if err == nil || call != 1 {
		t.Errorf("expected error, got %v, call=%d", err, call)
	}
}

// TestHandleDueyNilDB tests handleDuey when db is nil.
func TestHandleDueyNilDB(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	wantIn(t, "nil db", ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueyOpen))), enabled)
}

// TestStorageLevelTooLow tests the level < 15 path.
func TestStorageLevelTooLow(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 14
		}
	})
	wantIn(t, "level too low", ask2(p, req(opcodes.Recv_STORAGE, int8(5), int16(1), 4000000, int16(1))),
		popup("You may only use the storage once you have reached level 15."))
}

// TestStorageGMBlocked tests the GM blocked path for storage.
func TestStorageGMBlocked(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Level = 15
			p.Char.SetGMLevel(2)
		}
	})
	p.change(t, 200, func(p *Player) { p.session.storage() })
	got := ask2(p, req(opcodes.Recv_STORAGE, int8(4), int8(character.InventoryEtc), int8(0)))
	wantIn(t, "GM blocked popup", got, popup("You cannot use the storage as a GM of this level."))
}

// TestHandleBBSNilDB tests BBS when db is nil.
func TestHandleBBSNilDB(t *testing.T) {
	t.Parallel()
	p := newDuo(t, fakeData{}, newMobMap(1), nil)
	if got := ask2(p, req(opcodes.Recv_BBS_OPERATION, int8(2), 0)); got != "" {
		t.Errorf("nil db BBS: expected silence, got %s", got)
	}
}

// TestHandleMakerNoSkill tests handleMaker without the Maker skill.
func TestHandleMakerNoSkill(t *testing.T) {
	t.Parallel()
	p := misc2Duo(t, nil)
	got := ask2(p, req(opcodes.Recv_MAKER_SKILL, int32(1), int32(4260000)))
	wantIn(t, "no skill", got, pkt(opcodes.Send_MAKER_RESULT, le32(0), le32(0), le32(0), le32(0)))
}

// TestSendParcelBranches tests sendParcel edge cases via Duey with a DB.
func TestSendParcelBranches(t *testing.T) {
	db := openTestDB(t)
	_, sender := addThrowaway(t, db)
	_, receiver := addThrowaway(t, db)
	var name string
	if err := db.sql.QueryRowContext(t.Context(), "SELECT name FROM characters WHERE id = ?", receiver).Scan(&name); err != nil {
		t.Fatal(err)
	}
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4000000, 1, 10))
		}
	})
	hub := misc2Of(p.Server)
	hub.db = db.sql
	t.Cleanup(func() {
		ctx := context.Background()
		for _, d := range func() []parcel {
			all, _ := hub.parcels(ctx, receiver, 0)
			return all
		}() {
			_, _ = hub.removeParcel(ctx, receiver, d.id)
		}
	})
	send := func(parts ...any) string { return ask2(p, req(opcodes.Recv_DUEY_ACTION, parts...)) }

	// 1. GM level too low (IsGM with GMLevel=2, below minDueyGM=4).
	p.change(t, 200, func(p *Player) {
		p.Char.ID, p.Char.GMLevel, p.Char.Meso = sender, 2, 100000
	})
	wantIn(t, "GM too low", send(int8(dueySend), int8(character.InventoryEtc), int16(1), int16(3), 500, name, int8(0)),
		pkt(opcodes.Send_PARCEL, "0b"))

	// 2. No name found.
	p.change(t, 200, func(p *Player) { p.Char.GMLevel = 0 })
	wantIn(t, "no name", send(int8(dueySend), int8(0), int16(0), int16(0), 500, "nonexistent_zzz", int8(0)),
		pkt(opcodes.Send_PARCEL, "0c"))

	// 3. Not enough mesos.
	p.change(t, 200, func(p *Player) { p.Char.Meso = 100 })
	wantIn(t, "no mesos", send(int8(dueySend), int8(0), int16(0), int16(0), 1000000, name, int8(0)),
		pkt(opcodes.Send_PARCEL, "0a"))

	// 4. Successful send (mesos-only).
	p.change(t, 200, func(p *Player) { p.Char.Meso = 100000 })
	wantIn(t, "sent", send(int8(dueySend), int8(0), int16(0), int16(0), 500, name, int8(0)),
		pkt(opcodes.Send_PARCEL, "12"))
}

// TestDueyRemoveAndClaim tests remove and claim operations via Duey with a DB.
func TestDueyRemoveAndClaim(t *testing.T) {
	db := openTestDB(t)
	_, sender := addThrowaway(t, db)
	_, receiver := addThrowaway(t, db)
	var name string
	if err := db.sql.QueryRowContext(t.Context(), "SELECT name FROM characters WHERE id = ?", receiver).Scan(&name); err != nil {
		t.Fatal(err)
	}
	p := misc2Duo(t, func(p *Player) {
		if p.Char.ID == 200 {
			p.Char.Inventory(character.InventoryEtc).AddItemFromDB(item(4000000, 1, 10))
		}
	})
	hub := misc2Of(p.Server)
	hub.db = db.sql
	t.Cleanup(func() {
		ctx := context.Background()
		for _, d := range func() []parcel {
			all, _ := hub.parcels(ctx, receiver, 0)
			return all
		}() {
			_, _ = hub.removeParcel(ctx, receiver, d.id)
		}
	})
	// Send a parcel as sender.
	p.change(t, 200, func(p *Player) {
		p.Char.ID, p.Char.GMLevel, p.Char.Meso = sender, 0, 100000
	})
	ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueySend), int8(character.InventoryEtc), int16(1), int16(3), 500, name, int8(0)))
	// Switch to receiver.
	p.change(t, 200, func(p *Player) { p.Char.ID = receiver })
	all, err := hub.parcels(t.Context(), receiver, 0)
	if err != nil || len(all) == 0 {
		t.Fatalf("no parcels for receiver %d: %v", receiver, err)
	}
	// Claim the parcel.
	wantIn(t, "claim", ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueyClaim), all[0].id)),
		pkt(opcodes.Send_PARCEL, "17", le32(all[0].id), "04"))
	// Claim again: unknown.
	wantIn(t, "claim again", ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueyClaim), all[0].id)),
		pkt(opcodes.Send_PARCEL, "13"))

	// Send another parcel and remove it.
	p.change(t, 200, func(p *Player) { p.Char.ID, p.Char.Meso = sender, 100000 })
	ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueySend), int8(character.InventoryEtc), int16(1), int16(3), 500, name, int8(0)))
	p.change(t, 200, func(p *Player) { p.Char.ID = receiver })
	all2, err := hub.parcels(t.Context(), receiver, 0)
	if err != nil || len(all2) == 0 {
		t.Fatalf("no second parcel for receiver %d: %v", receiver, err)
	}
	wantIn(t, "remove", ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueyRemove), all2[0].id)),
		pkt(opcodes.Send_PARCEL, "17", le32(all2[0].id), "03"))
	// Remove again: not found.
	wantIn(t, "remove again", ask2(p, req(opcodes.Recv_DUEY_ACTION, int8(dueyRemove), all2[0].id)),
		pkt(opcodes.Send_PARCEL, "13"))
}
