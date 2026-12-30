package channel

import (
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

func TestCashDB(t *testing.T) {
	t.Parallel()
	db := freshDB(t)
	d, ctx := tables{t, db}, t.Context()
	account := d.add("INSERT INTO accounts (name, password, characterslots) VALUES ('cash', 'x', 14)")

	c := character.NewDefault(account)
	c.Name, c.Job, c.Level = "Veteran", character.Warrior, 30
	c.RemainingSP[0] = 46
	c.Skills.Change(1000000, character.Skill{Level: 5, MasterLevel: 16, Expiration: -1})
	sword := character.NewEquip(1302008, -11, 7)
	sword.Equip.WAtk = 48
	c.Inventory(character.InventoryEquipped).AddItemFromDB(sword)
	c.Inventory(character.InventoryUse).AddItemFromDB(character.NewItem(2000002, 1, 100))
	id, err := db.CreateVeteran(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	count := func(query string, args ...any) (n int) {
		t.Helper()
		if err := db.sql.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(query, err)
		}
		return n
	}
	for what, got := range map[string][2]int{
		"the character": {count("SELECT level FROM characters WHERE id = ?", id), 30},
		"its keys":      {count("SELECT COUNT(*) FROM keymap WHERE characterid = ?", id), len(character.DefaultKeymap())},
		"its items":     {count("SELECT SUM(quantity) FROM inventoryitems WHERE characterid = ?", id), 101},
		"its sword":     {count("SELECT watk FROM inventoryequipment JOIN inventoryitems USING (inventoryitemid) WHERE characterid = ?", id), 48},
		"its skill":     {count("SELECT skilllevel FROM skills WHERE characterid = ?", id), 5},
	} {
		if got[0] != got[1] {
			t.Errorf("%s: %d, want %d", what, got[0], got[1])
		}
	}
	if there, err := db.Characters(ctx, account, 0); err != nil || len(there) != 1 {
		t.Error("characters", there, err)
	}

	economy := &mysqlEconomyStore{db: db.sql}
	if n, ok, err := economy.AddCharacterSlot(ctx, account); n != 15 || !ok || err != nil {
		t.Error("a slot", n, ok, err)
	}
	if _, ok, err := economy.AddCharacterSlot(ctx, account); ok || err != nil {
		t.Error("more than fifteen", err)
	}

	d.add("INSERT INTO namechanges (characterid, old, new) VALUES (?, 'Veteran', 'Other')", id)
	d.add("INSERT INTO worldtransfers (characterid, `from`, `to`) VALUES (?, 0, 1)", id)
	for _, cancel := range []func() (bool, error){
		func() (bool, error) { return db.CancelNameChange(ctx, id) },
		func() (bool, error) { return db.CancelWorldTransfer(ctx, id) },
	} {
		for _, want := range []bool{true, false} {
			if got, err := cancel(); got != want || err != nil {
				t.Error("cancel", got, err)
			}
		}
	}
}
