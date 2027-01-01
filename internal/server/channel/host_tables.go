package channel

import (
	"fmt"
	"slices"
	"strings"

	"github.com/dtmirizzi/voyage-go/internal/character"
	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
	"github.com/dtmirizzi/voyage-go/internal/net/packet"
	"github.com/dtmirizzi/voyage-go/internal/script"
)

// Compile-time assertions that questBook implements the table-driven host interfaces.
var (
	_ script.GachaponLister = (*questBook)(nil)
	_ script.CommandLister  = (*questBook)(nil)
	_ script.GachaponPlayer = (*npcTalk)(nil)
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

// gachaponSortedKeys returns the gachapon table keys in the order of the Java enum.
func gachaponSortedKeys() []string {
	var keys []string
	for k := range gachaponTables {
		keys = append(keys, k)
	}
	// Sort in the order they appear in the Java enum
	order := map[string]int{
		"HENESYS": 0, "ELLINIA": 1, "PERION": 2, "KERNING_CITY": 3,
		"SLEEPYWOOD": 4, "MUSHROOM_SHRINE": 5, "SHOWA_SPA_MALE": 6,
		"SHOWA_SPA_FEMALE": 7, "LUDIBRIUM": 8, "NEW_LEAF_CITY": 9,
		"EL_NATH": 10, "NAUTILUS_HARBOR": 11, "GLOBAL": -1,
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

// ---- GachaponPlayer ----

// RollGachapon picks what the machine of an NPC gives: a tier by its odds, then one of the
// tier's items, the machine's own or a global one. Port of Gachapon.java process.
func (t *npcTalk) RollGachapon(npc int32) (itemID, tier int32, ok bool) {
	table, ok := gachaponTables[gachaponNPCs[npc]]
	if !ok {
		return 0, 0, false
	}
	switch chance := t.s.srv.random(table.commonOdds+table.uncommonOdds+table.rareOdds) + 1; {
	case chance > table.commonOdds+table.uncommonOdds:
		tier = 2
	case chance > table.commonOdds:
		tier = 1
	}
	global := gachaponTables["GLOBAL"]
	own := [3][]int32{table.commonItems, table.uncommonItems, table.rareItems}[tier]
	items := slices.Concat(own, [3][]int32{global.commonItems, global.uncommonItems, global.rareItems}[tier])
	if len(items) == 0 {
		return 0, 0, false
	}
	return items[t.s.srv.random(int32(len(items)))], tier, true
}

// gachaponTowns are the maps named in the news of a win, by how far the NPC is from the
// first one. Port of the table in NPCConversationManager.java doGachapon.
var gachaponTowns = []int32{100000000, 101000000, 102000000, 103000000, 105040300, 800000000,
	809000101, 809000201, 600000000, 120000000}

// AnnounceGachapon tells the world of a win. Port of the end of doGachapon and of
// PacketCreator.java gachaponMessage.
func (t *npcTalk) AnnounceGachapon(npc, itemID, quantity int32) {
	at := int(npc - 9100100)
	switch npc {
	case 9100109: // New Leaf City
		at = 8
	case 9100117: // Nautilus Harbor
		at = 9
	}
	if at < 0 || at >= len(gachaponTowns) {
		return // Java throws here, so nothing is said
	}
	town, err := t.s.srv.maps.Map(gachaponTowns[at])
	if err != nil || town == nil {
		return
	}
	var item *character.Item
	if kind := character.ItemInventoryType(itemID); kind == character.InventoryEquip {
		have := t.p.Char.Inventory(kind).ListByID(itemID)
		if len(have) == 0 {
			return // no room for it
		}
		item = have[len(have)-1]
	} else {
		item = character.NewItem(itemID, 0, int16(quantity))
	}
	w := packet.NewOpcodeWriter(opcodes.Send_SERVERMESSAGE)
	w.WriteByteInt(0x0B)
	w.WriteMapleString(t.p.Char.Name + " : got a(n)")
	w.WriteInt(0)
	name := ""
	if d := mapData(town); d != nil {
		name = d.Name
	}
	w.WriteMapleString(name)
	t.s.srv.addItemDetails(w, t.p, item)

	srv := t.s.srv
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, m := range srv.players {
		if m.world == t.p.world {
			m.send(w)
		}
	}
}
