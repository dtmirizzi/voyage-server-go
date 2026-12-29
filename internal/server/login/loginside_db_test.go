package login

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// TestViewAllAndDeleteInDatabase shows and deletes a throwaway character, with a row in
// every table that deleting clears. No other row of the database is written to: people
// play on it.
func TestViewAllAndDeleteInDatabase(t *testing.T) {
	db, err := database.Open(t.Context(), database.DSNFromEnv())
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	raw, err := sql.Open("mysql", database.DSNFromEnv())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })

	var b [4]byte
	_, _ = rand.Read(b[:])
	name := "zz" + hex.EncodeToString(b[:])
	insert := func(query string, args ...any) int64 {
		t.Helper()
		res, err := raw.ExecContext(t.Context(), query, args...)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	// remove deletes rows of this test's own, should the handler have left them.
	remove := func(query string, args ...any) {
		t.Cleanup(func() {
			if _, err := raw.ExecContext(context.Background(), query, args...); err != nil {
				t.Errorf("%s: %v", query, err)
			}
		})
	}

	hash, err := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	account := insert("INSERT INTO accounts (name, password, tempban, tos, gender) VALUES (?, ?, '2005-05-11', 1, 0)", name, hash)
	remove("DELETE FROM accounts WHERE id = ? AND name = ?", account, name)
	ch := character.NewDefault(int32(account))
	ch.Name = name
	query, args := character.InsertCharacterSQL(ch)
	id := insert(query, args...)
	remove("DELETE FROM characters WHERE id = ? AND name = ?", id, name)

	// counts holds how to count the rows of this character in each table.
	counts := map[string]func() (string, int64){}
	own := func(table, column string, key int64) {
		remove("DELETE FROM "+table+" WHERE "+column+" = ?", key)
		counts[table] = func() (string, int64) { return "SELECT COUNT(*) FROM " + table + " WHERE " + column + " = ?", key }
	}
	add := func(table, column, query string, args ...any) {
		t.Helper()
		insert(query, args...)
		own(table, column, id)
	}
	add("buddies", "characterid", "INSERT INTO buddies (characterid, buddyid) VALUES (?, 0)", id)
	add("wishlists", "charid", "INSERT INTO wishlists (charid, sn) VALUES (?, 1)", id)
	add("cooldowns", "charid", "INSERT INTO cooldowns (charid, SkillID, length, StartTime) VALUES (?, 1, 1, 1)", id)
	add("playerdiseases", "charid", "INSERT INTO playerdiseases (charid, disease, mobskillid, mobskilllv) VALUES (?, 1, 1, 1)", id)
	add("area_info", "charid", "INSERT INTO area_info (charid, area, info) VALUES (?, 1, '')", id)
	add("monsterbook", "charid", "INSERT INTO monsterbook (charid, cardid) VALUES (?, 2380000)", id)
	add("famelog", "characterid", "INSERT INTO famelog (characterid, characterid_to) VALUES (?, 0)", id)
	add("fredstorage", "cid", "INSERT INTO fredstorage (cid, daynotes) VALUES (?, 0)", id)
	add("keymap", "characterid", "INSERT INTO keymap (characterid) VALUES (?)", id)
	add("savedlocations", "characterid", "INSERT INTO savedlocations (characterid, locationtype, map, portal) VALUES (?, 'FREE_MARKET', 0, 0)", id)
	add("trocklocations", "characterid", "INSERT INTO trocklocations (characterid, mapid, vip) VALUES (?, 0, 0)", id)
	add("skillmacros", "characterid", "INSERT INTO skillmacros (characterid) VALUES (?)", id)
	add("skills", "characterid", "INSERT INTO skills (characterid, skillid) VALUES (?, 1000)", id)
	add("eventstats", "characterid", "INSERT INTO eventstats (characterid, info) VALUES (?, 0)", id)
	add("medalmaps", "characterid", "INSERT INTO medalmaps (characterid, queststatusid, mapid) VALUES (?, 0, 0)", id)
	add("questprogress", "characterid", "INSERT INTO questprogress (characterid) VALUES (?)", id)
	add("queststatus", "characterid", "INSERT INTO queststatus (characterid) VALUES (?)", id)

	thread := insert("INSERT INTO bbs_threads (postercid, timestamp, icon, startpost, guildid, localthreadid) VALUES (?, 0, 0, '', 0, 0)", id)
	own("bbs_threads", "postercid", id)
	insert("INSERT INTO bbs_replies (threadid, postercid, timestamp) VALUES (?, 0, 0)", thread)
	own("bbs_replies", "threadid", thread)

	pet := insert("INSERT INTO pets (level, closeness, fullness) VALUES (1, 0, 100)")
	own("pets", "petid", pet)
	ring := insert("INSERT INTO rings (partnername) VALUES (?)", name)
	own("rings", "id", ring)
	item := insert("INSERT INTO inventoryitems (type, characterid, itemid, inventorytype, position, quantity, owner, petid, flag, giftFrom) "+
		"VALUES (1, ?, 1040002, -1, -5, 1, '', ?, 0, '')", id, pet)
	own("inventoryitems", "characterid", id)
	insert("INSERT INTO inventoryequipment (inventoryitemid, ringid) VALUES (?, ?)", item, ring)
	own("inventoryequipment", "inventoryitemid", item)
	// a cart row with the id of the listing, which is what the deletion goes by
	listing := insert("INSERT INTO mts_items (sellername, sell_ends, giftFrom) VALUES (?, '', '')", name)
	own("mts_items", "id", listing)
	insert("INSERT INTO mts_cart (id, cid, itemid) VALUES (?, ?, ?)", listing, id, listing)
	own("mts_cart", "cid", id)

	count := func(table string) (n int) {
		t.Helper()
		query, key := counts[table]()
		if err := raw.QueryRowContext(t.Context(), query, key).Scan(&n); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		return n
	}
	for table := range counts {
		if count(table) != 1 {
			t.Fatalf("%s has %d rows before", table, count(table))
		}
	}

	srv := testServer(t, DefaultConfig(), db)
	srv.timing.viewAllWait = viewWait
	conn, _ := startSession(t, srv, tcpAddr("127.0.0.1"))
	c := handshake(t, conn)
	c.send(passwordRequest(name, "pw"))
	if p := answer(t, c, opcodes.Send_LOGIN_STATUS); p.ReadInt() != loginOK {
		t.Fatal("not logged in")
	}
	listServers(t, c, len(srv.cfg.Worlds))
	c.send(request(opcodes.Recv_VIEW_ALL_CHAR))
	c.expect("0800" + "01" + "01000000" + "01000000")
	p := answer(t, c, opcodes.Send_VIEW_ALL_CHAR)
	p.ReadShort()
	if n, got := p.ReadSignedByte(), p.ReadInt(); n != 1 || int64(got) != id {
		t.Errorf("%d characters, first %d, want %d", n, got, id)
	}

	c.send(deleteRequest("", int32(id)))
	c.expect(packetHex(deleteCharResponse(int32(id), deleteOK)))
	for table := range counts {
		if n := count(table); n != 0 {
			t.Errorf("%s still has %d rows", table, n)
		}
	}
	var left int
	if err := raw.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM characters WHERE id = ?", id).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d characters left, %v", left, err)
	}
	c.send(deleteRequest("", int32(id)))
	c.expect(packetHex(deleteCharResponse(int32(id), deleteFailed)))
}
