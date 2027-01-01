package login

import (
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/data"
)

// LoadStartingEquips reads Character below the assets, and returns how a new character's
// equipment is: with its usual stats and upgrade slots. One that the data does not have
// is bare. Port of server/ItemInformationProvider.java getEquipById.
func LoadStartingEquips(assets string) (func(itemID int32) *character.Item, error) {
	provider, err := data.NewProvider(filepath.Join(assets, "Character"))
	if err != nil {
		return nil, fmt.Errorf("login: the equipment of new characters: %w", err)
	}
	return func(itemID int32) *character.Item {
		it := character.NewEquip(itemID, 0, 0)
		file := "0" + strconv.Itoa(int(itemID)) + ".img"
		for _, dir := range provider.Root().Subdirectories() {
			if dir.File(file) == nil {
				continue
			}
			node, err := provider.GetData(dir.Name() + "/" + file)
			if err == nil {
				startingStats(it, node)
			}
			break
		}
		return it
	}, nil
}

func startingStats(it *character.Item, node *data.Node) {
	get := func(name string) int { return data.GetIntConvertPath("info/"+name, node, 0) }
	stat := func(name string) int16 { return int16(get("inc" + name)) }
	e := it.Equip
	e.Str, e.Dex, e.Int, e.Luk = stat("STR"), stat("DEX"), stat("INT"), stat("LUK")
	e.HP, e.MP, e.WAtk, e.MAtk = stat("MHP"), stat("MMP"), stat("PAD"), stat("MAD")
	e.WDef, e.MDef, e.Acc, e.Avoid = stat("PDD"), stat("MDD"), stat("ACC"), stat("EVA")
	e.Speed, e.Jump = stat("Speed"), stat("Jump")
	e.UpgradeSlots = int8(get("tuc"))
	if get("tradeBlock") == 1 {
		it.Flag |= character.FlagUntradeable
	} else if get("fs") > 0 {
		it.Flag |= character.FlagSpikes
	}
}
