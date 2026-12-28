package parity

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/dtmirizzi/voyage-go/net/opcodes"
)

// strictMode returns true when GOLDEN_STRICT=1, which disables spawn normalization
// and requires the Java server to have all mobs alive.
func strictMode() bool {
	return os.Getenv("GOLDEN_STRICT") == "1"
}

// isMobSpawnOpcode returns true if op is a SPAWN_MONSTER or SPAWN_MONSTER_CONTROL packet.
func isMobSpawnOpcode(op uint16) bool {
	return op == uint16(opcodes.Send_SPAWN_MONSTER) || op == uint16(opcodes.Send_SPAWN_MONSTER_CONTROL)
}

// mobSpawnKey extracts the mob ID from a SPAWN_MONSTER or SPAWN_MONSTER_CONTROL payload.
// For SPAWN_MONSTER (0xEC): mobID is at bytes [5:9].
// For SPAWN_MONSTER_CONTROL (0xEE): mobID is at bytes [6:10].
// Returns 0 if the payload is too short.
func mobSpawnKey(op uint16, payload []byte) int32 {
	switch op {
	case uint16(opcodes.Send_SPAWN_MONSTER):
		if len(payload) < 9 {
			return 0
		}
		return int32(binary.LittleEndian.Uint32(payload[5:9]))
	case uint16(opcodes.Send_SPAWN_MONSTER_CONTROL):
		if len(payload) < 10 {
			return 0
		}
		return int32(binary.LittleEndian.Uint32(payload[6:10]))
	}
	return 0
}

// normalizeMobSpawns sorts consecutive SPAWN_MONSTER and SPAWN_MONSTER_CONTROL
// packets by mob ID so that a live count difference (one mob on respawn timer)
// does not misalign the rest of the sequence. Non-spawn packets keep their
// relative order.
//
// In strict mode (GOLDEN_STRICT=1) the packets are returned unchanged.
func normalizeMobSpawns(pkts []recordedPacket) []recordedPacket {
	if strictMode() {
		return pkts
	}

	// Walk through the list; when we hit a run of spawn packets, sort them by mob ID.
	out := make([]recordedPacket, 0, len(pkts))
	i := 0
	for i < len(pkts) {
		if isMobSpawnOpcode(pkts[i].Opcode) {
			// Collect the run.
			start := i
			for i < len(pkts) && isMobSpawnOpcode(pkts[i].Opcode) {
				i++
			}
			run := slices.Clone(pkts[start:i])
			// Sort by mob ID. SPAWN_MONSTER and SPAWN_MONSTER_CONTROL for the
			// same mob will stay together because they share the same mob ID.
			slices.SortStableFunc(run, func(a, b recordedPacket) int {
				ka := mobSpawnKey(a.Opcode, a.Payload)
				kb := mobSpawnKey(b.Opcode, b.Payload)
				if ka < kb {
					return -1
				}
				if ka > kb {
					return 1
				}
				// Same mob ID: SPAWN_MONSTER before SPAWN_MONSTER_CONTROL.
				if a.Opcode != b.Opcode {
					if a.Opcode == uint16(opcodes.Send_SPAWN_MONSTER) {
						return -1
					}
					return 1
				}
				return 0
			})
			out = append(out, run...)
		} else {
			out = append(out, pkts[i])
			i++
		}
	}
	return out
}

// mobSpawnCount returns the number of SPAWN_MONSTER (non-control) packets in the list.
func mobSpawnCount(pkts []recordedPacket) int {
	var n int
	for _, p := range pkts {
		if p.Opcode == uint16(opcodes.Send_SPAWN_MONSTER) {
			n++
		}
	}
	return n
}

// filterNonSpawn returns packets that are not SPAWN_MONSTER or SPAWN_MONSTER_CONTROL.
func filterNonSpawn(pkts []recordedPacket) []recordedPacket {
	var out []recordedPacket
	for _, p := range pkts {
		if !isMobSpawnOpcode(p.Opcode) {
			out = append(out, p)
		}
	}
	return out
}

// spawnCountDiff returns the difference in SPAWN_MONSTER pairs (Java - Go).
func spawnCountDiff(javaPkts, goPkts []recordedPacket) int {
	return mobSpawnCount(javaPkts) - mobSpawnCount(goPkts)
}

// compareSpawnPayloadsByMobID compares SPAWN_MONSTER and SPAWN_MONSTER_CONTROL
// payloads by matching mob IDs instead of position. This tolerates a live count
// difference where one mob is on its respawn timer.
func compareSpawnPayloadsByMobID(phase string, k maskKey, jList, gList []recordedPacket) []divergence {
	var divs []divergence

	// Build a map from mob ID -> Java packets (there should be at most one per
	// mob ID per opcode, but handle duplicates by tracking indices).
	jByMob := make(map[int32][]recordedPacket)
	for _, p := range jList {
		mid := mobSpawnKey(p.Opcode, p.Payload)
		jByMob[mid] = append(jByMob[mid], p)
	}

	// For each Go packet, find the matching Java packet by mob ID.
	gMatched := make(map[int32]bool)
	for _, gp := range gList {
		mid := mobSpawnKey(gp.Opcode, gp.Payload)
		jpList := jByMob[mid]
		if len(jpList) == 0 {
			// Go has a spawn that Java doesn't — this is expected when a mob
			// is on respawn timer on the Java server.
			continue
		}
		// Take the first unmatched Java packet with this mob ID.
		jp := jpList[0]
		jByMob[mid] = jpList[1:]
		gMatched[mid] = true

		jMasked, _ := applyMask(k.Dir, k.Opcode, jp.Payload)
		gMasked, _ := applyMask(k.Dir, k.Opcode, gp.Payload)
		if !bytes.Equal(jMasked, gMasked) {
			off := firstDiffOffset(jMasked, gMasked)
			divs = append(divs, divergence{
				Phase:  phase,
				Kind:   "payload_bytes",
				Opcode: fmt.Sprintf("%s:%s(mob=%d)", k.Dir, jp.OpcodeName, mid),
				Detail: fmt.Sprintf("len(Java)=%d len(Go)=%d first diff at byte %d",
					len(jMasked), len(gMasked), off),
				JavaHex: hexWindow(jMasked, off),
				GoHex:   hexWindow(gMasked, off),
			})
		}
	}

	// Log unmatched Java packets (these are mobs Java has that Go doesn't).
	for mid, jpList := range jByMob {
		if len(jpList) > 0 && !gMatched[mid] {
			// Java has extra spawns — note it but don't fail (could be a
			// freshly-respawning mob on Java).
		}
	}

	return divs
}

// ---- Asset-based spawn count assertion ----

// assertGoSpawnCountMatchesAssets checks that the Go server's SPAWN_MONSTER count
// equals the number of mob life entries in the map's asset data. It skips if the
// assets folder is absent.
func assertGoSpawnCountMatchesAssets(t testingT, mapID int32, goPkts []recordedPacket) {
	assetsDir, err := resolveAssetsDir()
	if err != nil {
		t.Logf("skip asset spawn count check: %v", err)
		return
	}
	expected, err := countMobSpawnsInAssets(assetsDir, mapID)
	if err != nil {
		t.Logf("skip asset spawn count check for map %d: %v", mapID, err)
		return
	}
	got := mobSpawnCount(goPkts)
	if got != expected {
		t.Errorf("Go SPAWN_MONSTER count = %d, want %d (from assets/Map/Map/%d)", got, expected, mapID/100000000)
	}
}

// testingT is a subset of testing.TB used by assertGoSpawnCountMatchesAssets.
type testingT interface {
	Errorf(format string, args ...any)
	Logf(format string, args ...any)
}

func resolveAssetsDir() (string, error) {
	if env := os.Getenv("ASSETS_PATH"); env != "" {
		return env, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	assetsDir := filepath.Join(home, "voyage-monorepo", "voyage-assets")
	info, err := os.Stat(assetsDir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("assets not found at %s", assetsDir)
	}
	return assetsDir, nil
}

func countMobSpawnsInAssets(assetsDir string, mapID int32) (int, error) {
	// Map assets are under Map/Map/Map<major>/<mapID>.img.json
	// where <major> = mapID / 100000000.
	major := fmt.Sprintf("Map%d", mapID/100000000)
	path := filepath.Join(assetsDir, "Map", "Map", major, fmt.Sprintf("%09d.img.json", mapID))
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("read map asset %s: %w", path, err)
	}
	// Parse the JSON to count "life" entries with type "m".
	return countMobEntries(data)
}

// countMobEntries parses the map's .img.json and counts life entries of type "m" (mobs).
func countMobEntries(data []byte) (int, error) {
	// We need to parse the JSON. The structure is:
	// { ... "life": { "0": { "type": "m", ... }, "1": { "type": "n", ... }, ... } }
	// We'll do a simple scan for "type":"m" inside "life" objects.
	// A proper parse would be safer. Let's use encoding/json.
	var doc struct {
		Life map[string]struct {
			Type string `json:"type"`
		} `json:"life"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return 0, fmt.Errorf("parse map JSON: %w", err)
	}
	var count int
	for _, entry := range doc.Life {
		if entry.Type == "m" {
			count++
		}
	}
	return count, nil
}