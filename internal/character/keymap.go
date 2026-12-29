package character

// DefaultKeymap returns the key configuration a character that has never changed
// its keys gets, as {key, type, action} rows.
//
// Port of constants/game/GameConstants.java DEFAULT_KEY / DEFAULT_TYPE /
// DEFAULT_ACTION (Alt jumps, Ctrl attacks, and so on). The client keeps the same
// three arrays (Voyage-Client src/input/keymap.js DK/DT/DA). client/Character.java
// getDefault seeds a new character's keymap from them, and insertNewChar writes the
// rows, so a character created in game has them from its first save.
func DefaultKeymap() [][3]int32 {
	keys := []int32{18, 65, 2, 23, 3, 4, 5, 6, 16, 17, 19, 25, 26, 27, 31, 34, 35, 37, 38, 40, 43, 44, 45, 46, 50, 56, 59, 60, 61, 62, 63, 64, 57, 48, 29, 7, 24, 33, 41, 39}
	types := []int32{4, 6, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 5, 5, 4, 4, 5, 6, 6, 6, 6, 6, 6, 5, 4, 5, 4, 4, 4, 4, 4}
	actions := []int32{0, 106, 10, 1, 12, 13, 18, 24, 8, 5, 4, 19, 14, 15, 2, 17, 11, 3, 20, 16, 9, 50, 51, 6, 7, 53, 100, 101, 102, 103, 104, 105, 54, 22, 52, 21, 25, 26, 23, 27}
	out := make([][3]int32, len(keys))
	for i := range keys {
		out[i] = [3]int32{keys[i], types[i], actions[i]}
	}
	return out
}
