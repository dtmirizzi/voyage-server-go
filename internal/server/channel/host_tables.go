package channel

import (
	"fmt"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Compile-time assertions that questBook implements the table-driven host interfaces.
var (
	_ script.GachaponLister = (*questBook)(nil)
	_ script.CommandLister  = (*questBook)(nil)
)

// ---- GachaponLister ----

// GachaponLoot returns the gachapon loot info as formatted strings.
// Port of server/gachapon/Gachapon.java GachaponType.getLootInfo.
func (b *questBook) GachaponLoot() []string {
	// Build the menu and loot info in the same format as Java's getLootInfo().
	// Element 0 = menu, elements 1..N = per-location loot descriptions.
	all := make([]string, 0, len(gachaponTables)+1)

	var menuStr strings.Builder
	i := 0
	for _, key := range gachaponSortedKeys() {
		fmt.Fprintf(&menuStr, "#L%d#%s#l\r\n", i, key)
		i++

		table := gachaponTables[key]
		var str strings.Builder
		for tier := int32(0); tier < 3; tier++ {
			var items []int32
			switch tier {
			case 0:
				items = table.commonItems
			case 1:
				items = table.uncommonItems
			case 2:
				items = table.rareItems
			}
			if len(items) > 0 {
				fmt.Fprintf(&str, "  #rTier %d#k:\r\n", tier)
				for _, itemID := range items {
					name, ok := b.ItemName(itemID)
					if !ok {
						name = fmt.Sprintf("MISSING NAME #%d", itemID)
					}
					str.WriteString("    " + name + "\r\n")
				}
				str.WriteString("\r\n")
			}
		}
		str.WriteString("\r\n")
		all = append(all, str.String())
	}

	// Prepend the menu as the first element
	result := make([]string, 0, len(all)+1)
	result = append(result, menuStr.String())
	result = append(result, all...)
	return result
}

// gachaponSortedKeys returns the gachapon table keys in sorted order (excluding GLOBAL).
func gachaponSortedKeys() []string {
	var keys []string
	for k := range gachaponTables {
		if k != "GLOBAL" {
			keys = append(keys, k)
		}
	}
	// Sort in the order they appear in the Java enum
	order := map[string]int{
		"HENESYS": 0, "ELLINIA": 1, "PERION": 2, "KERNING_CITY": 3,
		"SLEEPYWOOD": 4, "MUSHROOM_SHRINE": 5, "SHOWA_SPA_MALE": 6,
		"SHOWA_SPA_FEMALE": 7, "LUDIBRIUM": 8, "NEW_LEAF_CITY": 9,
		"EL_NATH": 10, "NAUTILUS_HARBOR": 11,
	}
	sortByOrder(keys, order)
	return keys
}

func sortByOrder(keys []string, order map[string]int) {
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			oi, ok1 := order[keys[i]]
			oj, ok2 := order[keys[j]]
			if ok1 && ok2 && oi > oj || !ok1 {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
}

// ---- CommandLister ----

// GMCommands returns the list of GM commands grouped by level.
// Port of client/command/CommandsExecutor.java getGmCommands.
func (b *questBook) GMCommands() []script.CommandLevel {
	return gmCommands
}
