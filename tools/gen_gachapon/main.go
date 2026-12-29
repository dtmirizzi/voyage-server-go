// Command gen_gachapon reads the Java gachapon source files and generates
// internal/server/channel/gachapon_data.go with the item tables and NPC mappings.
//
// Usage: go run ./tools/gen_gachapon <path-to-Voyage-Server/src/main/java>
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type gachaponEntry struct {
	name                               string
	npcID                              int32
	commonOdds, uncommonOdds, rareOdds int32
	commonItems, uncommonItems         []int32
	rareItems                          []int32
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintf(os.Stderr, "Usage: gen_gachapon <path-to-Voyage-Server/src/main/java>\n")
		os.Exit(1)
	}
	javaRoot := os.Args[1]
	gachaponDir := filepath.Join(javaRoot, "server/gachapon")
	npcIDPath := filepath.Join(javaRoot, "constants/id/NpcId.java")
	gachaponPath := filepath.Join(gachaponDir, "Gachapon.java")

	// Read source files once
	gachaponSrc := readFile(gachaponPath)
	npcIDSrc := readFile(npcIDPath)
	allText := gachaponSrc + "\n" + npcIDSrc

	// Parse NPC mappings from Gachapon.java enum
	entries, oddsMap := parseEnum(gachaponSrc, allText)

	// Read each location's item arrays
	dirEntries := readDir(gachaponDir)
	for _, de := range dirEntries {
		name := de.Name()
		if name == "Gachapon.java" || name == "GachaponItems.java" || !strings.HasSuffix(name, ".java") {
			continue
		}
		locName := strings.TrimSuffix(name, ".java")
		src := readFile(filepath.Join(gachaponDir, name))
		e := parseLocation(src, locName)
		if e == nil {
			continue
		}
		// Fill in odds from the enum
		upper := strings.ToUpper(locName)
		if odds, ok := oddsMap[upper]; ok {
			e.commonOdds = odds.common
			e.uncommonOdds = odds.uncommon
			e.rareOdds = odds.rare
			e.npcID = odds.npcID
		}
		entries = append(entries, *e)
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })

	writeGoFile(entries)
}

type oddsInfo struct {
	npcID                  int32
	common, uncommon, rare int32
}

func readFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading %s: %v\n", path, err)
		os.Exit(1)
	}
	return string(b)
}

func readDir(path string) []os.DirEntry {
	entries, err := os.ReadDir(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading dir %s: %v\n", path, err)
		os.Exit(1)
	}
	return entries
}

// parseEnum extracts NPC IDs and odds from the Gachapon.java enum.
func parseEnum(gachaponSrc, fullText string) ([]gachaponEntry, map[string]oddsInfo) {
	oddsMap := make(map[string]oddsInfo)
	var entries []gachaponEntry

	// Match: HENESYS(NpcId.GACHAPON_HENESYS, 90, 8, 2, new Henesys()),
	re := regexp.MustCompile(`(\w+)\((?:NpcId\.)?(\w+),\s*(-?\d+),\s*(-?\d+),\s*(-?\d+),\s*new (\w+)\(\)\)`)
	for _, m := range re.FindAllStringSubmatch(gachaponSrc, -1) {
		enumName := m[1]
		npcConst := m[2]
		common, _ := strconv.Atoi(m[3])
		uncommon, _ := strconv.Atoi(m[4])
		rare, _ := strconv.Atoi(m[5])
		locName := m[6]

		npcID := findNpcID(fullText, npcConst)
		oddsMap[strings.ToUpper(locName)] = oddsInfo{
			npcID: npcID, common: int32(common), uncommon: int32(uncommon), rare: int32(rare),
		}
		// Also save for GLOBAL and entries without a location file
		if locName == "Global" {
			entries = append(entries, gachaponEntry{
				name: enumName, npcID: npcID,
				commonOdds: int32(common), uncommonOdds: int32(uncommon), rareOdds: int32(rare),
			})
		}
	}
	return entries, oddsMap
}

// findNpcID looks up the numeric value of an NpcId constant.
func findNpcID(fullText, constName string) int32 {
	if constName == "" {
		return 0
	}
	re := regexp.MustCompile(constName + `\s*=\s*(\d+)`)
	m := re.FindStringSubmatch(fullText)
	if m != nil {
		v, _ := strconv.Atoi(m[1])
		return int32(v)
	}
	return 0
}

// parseLocation extracts item arrays from a gachapon location Java file.
func parseLocation(src, name string) *gachaponEntry {
	e := &gachaponEntry{name: name}
	e.commonItems = extractIntArray(src, "getCommonItems")
	e.uncommonItems = extractIntArray(src, "getUncommonItems")
	e.rareItems = extractIntArray(src, "getRareItems")
	if e.commonItems == nil && e.uncommonItems == nil && e.rareItems == nil {
		return nil
	}
	return e
}

// extractIntArray finds a method body and extracts all integer literals.
func extractIntArray(src, methodName string) []int32 {
	idx := strings.Index(src, methodName)
	if idx < 0 {
		return nil
	}
	// Find the method body between { }
	braceStart := strings.Index(src[idx:], "{")
	if braceStart < 0 {
		return nil
	}
	braceStart += idx
	depth := 0
	for i := braceStart; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return parseInts(src[braceStart+1 : i])
			}
		}
	}
	return nil
}

// parseInts extracts all integer literals from text.
func parseInts(text string) []int32 {
	re := regexp.MustCompile(`\b\d+\b`)
	var result []int32
	for _, m := range re.FindAllString(text, -1) {
		v, _ := strconv.Atoi(m)
		result = append(result, int32(v))
	}
	return result
}

func writeGoFile(entries []gachaponEntry) {
	var buf strings.Builder
	buf.WriteString(`// Code generated by gen_gachapon; DO NOT EDIT.
package channel

// gachaponTable holds the gachapon item data for one location.
type gachaponTable struct {
	npcID                       int32
	commonOdds, uncommonOdds    int32
	rareOdds                    int32
	commonItems, uncommonItems  []int32
	rareItems                   []int32
}

var gachaponTables = map[string]*gachaponTable{
`)

	for _, e := range entries {
		fmt.Fprintf(&buf, "\t%q: {\n", strings.ToUpper(e.name))
		fmt.Fprintf(&buf, "\t\tnpcID: %d,\n", e.npcID)
		fmt.Fprintf(&buf, "\t\tcommonOdds: %d, uncommonOdds: %d, rareOdds: %d,\n",
			e.commonOdds, e.uncommonOdds, e.rareOdds)
		writeSlice(&buf, "commonItems", e.commonItems)
		writeSlice(&buf, "uncommonItems", e.uncommonItems)
		writeSlice(&buf, "rareItems", e.rareItems)
		buf.WriteString("\t},\n")
	}
	buf.WriteString("}\n")

	// NPC ID -> name lookup
	buf.WriteString("\nvar gachaponNPCs = map[int32]string{\n")
	for _, e := range entries {
		if e.npcID > 0 {
			fmt.Fprintf(&buf, "\t%d: %q,\n", e.npcID, strings.ToUpper(e.name))
		}
	}
	buf.WriteString("}\n")

	outPath := "internal/server/channel/gachapon_data.go"
	if err := os.WriteFile(outPath, []byte(buf.String()), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "writing %s: %v\n", outPath, err)
		os.Exit(1)
	}
	// gofmt the output
	if out, err := exec.Command("gofmt", "-w", outPath).CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "gofmt %s: %v\n%s", outPath, err, out)
		os.Exit(1)
	}
	fmt.Printf("wrote %s (%d locations)\n", outPath, len(entries))
}

func writeSlice(buf *strings.Builder, name string, items []int32) {
	fmt.Fprintf(buf, "\t\t%s: []int32{", name)
	for i, v := range items {
		if i > 0 {
			buf.WriteString(", ")
		}
		if i%12 == 0 {
			buf.WriteString("\n\t\t\t")
		}
		buf.WriteString(strconv.Itoa(int(v)))
	}
	buf.WriteString("},\n")
}
