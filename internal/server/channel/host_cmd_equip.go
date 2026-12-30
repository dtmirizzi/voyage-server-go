package channel

import (
	"strconv"

	"github.com/dtmirizzi/voyage-go/internal/character"
)

// Port of constants/game/ExpTable.java equip.
var equipExpTable = [...]int32{1, 15, 19, 23, 35, 43, 98, 188, 237, 280, 304, 331, 571, 656, 840, 1060, 1193, 1467, 1784, 1976, 2357, 2791, 3052, 3560, 4128, 4469, 5123, 5844, 6276, 7093, 10000}

// equipMaxLevelSet is USE_EQUIPMNT_LVLUP of config.yaml.
const equipMaxLevelSet = 1

// equipFeatures is the line of @equiplv for one piece, "" for one that cannot be
// upgraded. Port of client/inventory/Equip.java showEquipFeatures and reachedMaxLevel,
// and of ItemInformationProvider.java isUpgradeable and getEquipLevel.
func (b *questBook) equipFeatures(name string, it *character.Item) string {
	info, e := b.itemInfo(it.ItemID), it.Equip
	if info.slots <= 0 && info.stats == (character.Equip{}) {
		return ""
	}
	elemental, maxLevel := false, int32(1)
	if n := b.item(it.ItemID); n != nil {
		if levels := n.ChildByPath("info/level/info"); levels != nil {
			if one := levels.Child("1"); one != nil && one.ChildCount() > 1 {
				elemental = true
			}
			for {
				next := levels.Child(strconv.Itoa(int(maxLevel)))
				if next == nil || next.ChildCount() <= 1 {
					break
				}
				maxLevel++
			}
		}
	}
	level := int32(e.ItemLevel)
	progress := " #e#rMAX LEVEL#k#n"
	if reached := (!elemental || level >= maxLevel) && level >= equipMaxLevelSet; !reached && level >= 0 && int(level) < len(equipExpTable) {
		progress = " EXP: #e#b" + decimal(e.ItemExpInt()) + "#k#n / " + decimal(equipExpTable[level])
	}
	return "'" + name + "' -> LV: #e#b" + decimal(level) + "#k#n    " + progress + "\r\n"
}

func decimal(v int32) string { return strconv.Itoa(int(v)) }
