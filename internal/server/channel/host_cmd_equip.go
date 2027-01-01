package channel

import (
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// Port of constants/game/ExpTable.java equip.
var equipExpTable = [...]int32{1, 15, 19, 23, 35, 43, 98, 188, 237, 280, 304, 331, 571, 656, 840, 1060, 1193, 1467, 1784, 1976, 2357, 2791, 3052, 3560, 4128, 4469, 5123, 5844, 6276, 7093, 10000}

// equipFeatures is the line of @equiplv for one piece, "" for one that cannot be
// upgraded. Port of client/inventory/Equip.java showEquipFeatures and reachedMaxLevel,
// and of ItemInformationProvider.java isUpgradeable and getEquipLevel.
func (b *questBook) equipFeatures(name string, it *character.Item, maxLevelSet int32) string {
	if !b.upgradeable(it.ItemID) {
		return ""
	}
	e := it.Equip
	elemental, maxLevel := b.equipLevels(it.ItemID)
	level := int32(e.ItemLevel)
	progress := " #e#rMAX LEVEL#k#n"
	if reached := (!elemental || level >= maxLevel) && level >= maxLevelSet; !reached && level >= 0 && int(level) < len(equipExpTable) {
		progress = " EXP: #e#b" + decimal(e.ItemExpInt()) + "#k#n / " + decimal(equipExpTable[level])
	}
	return "'" + name + "' -> LV: #e#b" + decimal(level) + "#k#n    " + progress + "\r\n"
}

func decimal(v int32) string { return strconv.Itoa(int(v)) }
