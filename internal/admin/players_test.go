package admin

import (
	"testing"
)

func TestJobName(t *testing.T) {
	tests := []struct {
		id   int
		want string
	}{
		{0, "Beginner"},
		{100, "Warrior"},
		{200, "Magician"},
		{300, "Bowman"},
		{400, "Thief"},
		{500, "Pirate"},
		{900, "Gm"},
		// Cygnus: 1000 % 1000 = 0 -> "beginner"
		{1000, "Beginner"},
		// 1100 % 1000 = 100, 100/100 = 1 -> "warrior"
		{1100, "Warrior"},
		// 2000 % 1000 = 0 -> "beginner"
		{2000, "Beginner"},
		// Aran: 2100 % 1000 = 100, 100/100 = 1 -> "warrior"
		{2100, "Warrior"},
		// Hero: 112 % 1000 = 112, 112/100 = 1 -> "warrior"
		{112, "Warrior"},
		// 212 % 1000 = 212, 212/100 = 2 -> "magician"
		{212, "Magician"},
		{412, "Thief"},
		{512, "Pirate"},
	}
	for _, tt := range tests {
		got := jobName(tt.id)
		if got != tt.want {
			t.Errorf("jobName(%d) = %q, want %q", tt.id, got, tt.want)
		}
	}
}

func TestJobClass(t *testing.T) {
	tests := []struct {
		id   int
		want string
	}{
		{0, "beginner"},
		{100, "warrior"},
		{112, "warrior"},
		{200, "magician"},
		{300, "bowman"},
		{400, "thief"},
		{500, "pirate"},
		{900, "gm"},
	}
	for _, tt := range tests {
		got := jobClass(tt.id)
		if got != tt.want {
			t.Errorf("jobClass(%d) = %q, want %q", tt.id, got, tt.want)
		}
	}
}

func TestWorldName(t *testing.T) {
	if got := worldName(0); got != "Scania" {
		t.Errorf("worldName(0) = %q, want Scania", got)
	}
	if got := worldName(1); got != "Bera" {
		t.Errorf("worldName(1) = %q, want Bera", got)
	}
	if got := worldName(99); got != "99" {
		t.Errorf("worldName(99) = %q, want 99", got)
	}
}

func TestWords(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"beginner", "Beginner"},
		{"dark_knight", "Dark knight"},
		{"f_p_archmage", "F p archmage"},
		{"", ""},
	}
	for _, tt := range tests {
		got := words(tt.in)
		if got != tt.want {
			t.Errorf("words(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestSpan(t *testing.T) {
	tests := []struct {
		minutes int64
		want    string
	}{
		{0, "0 minutes"},
		{1, "1 minute"},
		{59, "59 minutes"},
		{60, "1 hour"},
		{120, "2 hours"},
		{1440, "1 day"},
		{2880, "2 days"},
		{30, "30 minutes"},
	}
	for _, tt := range tests {
		got := span(tt.minutes)
		if got != tt.want {
			t.Errorf("span(%d) = %q, want %q", tt.minutes, got, tt.want)
		}
	}
}

func TestNameIn(t *testing.T) {
	// Valid name
	name, err := nameIn(map[string]any{"name": "Evan"})
	if err != nil || name != "Evan" {
		t.Errorf("nameIn(Evan) = (%q, %v), want (Evan, nil)", name, err)
	}

	// Empty name
	_, err = nameIn(map[string]any{"name": ""})
	if err == nil {
		t.Error("expected error for empty name")
	}

	// Missing key
	_, err = nameIn(map[string]any{})
	if err == nil {
		t.Error("expected error for missing name")
	}

	// Too long
	_, err = nameIn(map[string]any{"name": "thisnameiswaytoolong"})
	if err == nil {
		t.Error("expected error for too-long name")
	}
}

func TestText(t *testing.T) {
	if got := text("hello", 10); got != "hello" {
		t.Errorf("text = %q", got)
	}
	if got := text("hello world this is long", 10); len(got) > 10 {
		t.Errorf("text should be truncated to 10: %q", got)
	}
	if got := text("  trimmed  ", 100); got != "trimmed" {
		t.Errorf("text should be trimmed: %q", got)
	}
}

func TestQueryNumber(t *testing.T) {
	if got := queryNumber("42"); got != 42 {
		t.Errorf("queryNumber(42) = %d", got)
	}
	if got := queryNumber(""); got != 0 {
		t.Errorf("queryNumber('') = %d", got)
	}
	if got := queryNumber("abc"); got != 0 {
		t.Errorf("queryNumber(abc) = %d", got)
	}
}

func TestContains(t *testing.T) {
	list := []string{"a", "b", "c"}
	if !contains(list, "b") {
		t.Error("contains should find b")
	}
	if contains(list, "d") {
		t.Error("contains should not find d")
	}
}

func TestCmpFuncs(t *testing.T) {
	if cmp("a", "b") != -1 {
		t.Error("cmp(a,b)")
	}
	if cmp("b", "a") != 1 {
		t.Error("cmp(b,a)")
	}
	if cmp("a", "a") != 0 {
		t.Error("cmp(a,a)")
	}
	if cmpInt(1, 2) != -1 {
		t.Error("cmpInt(1,2)")
	}
	if cmpInt(2, 1) != 1 {
		t.Error("cmpInt(2,1)")
	}
	if cmpInt64(1, 2) != -1 {
		t.Error("cmpInt64(1,2)")
	}
}

func TestSortSlice(t *testing.T) {
	list := []playerRow{
		{name: "c"},
		{name: "a"},
		{name: "b"},
	}
	sortSlice(list, func(a, b playerRow) int { return cmp(a.name, b.name) }, false)
	if list[0].name != "a" || list[1].name != "b" || list[2].name != "c" {
		t.Errorf("sorted = %v", list)
	}

	// Descending
	sortSlice(list, func(a, b playerRow) int { return cmp(a.name, b.name) }, true)
	if list[0].name != "c" || list[1].name != "b" || list[2].name != "a" {
		t.Errorf("desc sorted = %v", list)
	}
}

func TestSortedKeys(t *testing.T) {
	set := map[int]struct{}{3: {}, 1: {}, 2: {}}
	keys := sortedKeys(set)
	if len(keys) != 3 || keys[0] != 1 || keys[1] != 2 || keys[2] != 3 {
		t.Errorf("sortedKeys = %v", keys)
	}
}

func TestStatusOrder(t *testing.T) {
	if statusOrder(playerRow{online: true}) != 0 {
		t.Error("online status order")
	}
	if statusOrder(playerRow{online: false, banned: false}) != 1 {
		t.Error("offline status order")
	}
	if statusOrder(playerRow{online: false, banned: true}) != 2 {
		t.Error("banned status order")
	}
}
