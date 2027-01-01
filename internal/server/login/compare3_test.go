package login

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// ViewAllCharHandler.java cutAfterChrLimit: the world that goes over 60 is cut and counted,
// though none of its characters fit.
func TestViewAllLimitAcrossWorlds(t *testing.T) {
	store := manyCharacters(60)
	for i := range store.chars[1] {
		store.chars[1][i].World = 0
	}
	over := store.chars[1][0]
	over.ID, over.World = 900, 1
	store.chars[1] = append(store.chars[1], over)
	cfg := DefaultConfig()
	cfg.Worlds = append(slices.Clone(cfg.Worlds[:1]), cfg.Worlds[0])
	c := loggedIn(t, cfg, store)
	listServers(t, c, 2)
	c.send(request(opcodes.Recv_VIEW_ALL_CHAR))
	count := answer(t, c, opcodes.Send_VIEW_ALL_CHAR)
	count.ReadSignedByte()
	if worlds, shown := count.ReadInt(), count.ReadInt(); worlds != 2 || shown != 60 {
		t.Errorf("%d worlds, %d shown, want 2 and 60", worlds, shown)
	}
}

type itemsStore struct {
	*fakeStore
	items chan []database.StartingItem
}

func (s itemsStore) CreateCharacter(ctx context.Context, c *character.Character, items []database.StartingItem) (int32, error) {
	s.items <- items
	return s.fakeStore.CreateCharacter(ctx, c, items)
}

// CharacterFactory.java: the equipment has its usual stats, and the game masters are told.
func TestNewCharacterEquipmentAndNotice(t *testing.T) {
	assets := t.TempDir()
	path := filepath.Join(assets, "Character", "Weapon", "01302000.img.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"info": {"incPAD": 17, "tuc": 7, "tradeBlock": 1}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	equips, err := LoadStartingEquips(assets)
	if err != nil {
		t.Fatal(err)
	}
	if bare := equips(1040002); *bare.Equip != *character.NewEquip(1040002, 0, 0).Equip {
		t.Errorf("an unknown one: %+v", bare.Equip)
	}
	told := make(chan string, 1)
	cfg := DefaultConfig()
	cfg.NewEquip = equips
	cfg.CharacterCreated = func(world int, account, name string) { told <- account + " " + name }
	store := itemsStore{seededStore(), make(chan []database.StartingItem, 1)}
	c := loggedIn(t, cfg, store)

	w := request(opcodes.Recv_CREATE_CHAR)
	w.WriteMapleString("NewHero42")
	for _, v := range []int32{1, 20000, 30030, 0, 0, 1040002, 1060002, 1072001, 1302000} {
		w.WriteInt(v)
	}
	w.WriteByteInt(0)
	c.send(w)
	answer(t, c, opcodes.Send_ADD_NEW_CHAR_ENTRY)
	for _, it := range <-store.items {
		if it.ItemID == 1302000 && (it.Equip == nil || it.Equip.WAtk != 17 || it.Equip.UpgradeSlots != 7 || it.Flag != character.FlagUntradeable) {
			t.Errorf("the sword: %+v %+v", it, it.Equip)
		}
	}
	select {
	case got := <-told:
		if got != "admin NewHero42" {
			t.Errorf("told of %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("no one was told")
	}
}
