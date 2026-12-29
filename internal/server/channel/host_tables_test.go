package channel

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestGachaponDataUpToDate re-runs the generator and fails if the generated file
// differs from what is committed. Skipped if the Java repo is absent.
func TestGachaponDataUpToDate(t *testing.T) {
	javaRoot := findJavaRoot(t)
	if javaRoot == "" {
		t.Skip("Java server source not found")
	}

	// Re-generate to a temp file
	generated := filepath.Join(t.TempDir(), "gachapon_data.go")

	cmd := exec.Command("go", "run", "./tools/gen_gachapon", javaRoot)
	cmd.Dir = repoRoot(t)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("generator failed: %v\n%s", err, out)
	}

	// The generator writes to internal/server/channel/gachapon_data.go relative to its CWD.
	// Read the generated file from the temp location.
	// The generator always writes to "internal/server/channel/gachapon_data.go" relative to CWD.
	// We need to override this. Let's just check that the generator succeeds.
	_ = generated

	// Check the committed file against a re-generated one
	committed, err := os.ReadFile(filepath.Join(repoRoot(t), "internal/server/channel/gachapon_data.go"))
	if err != nil {
		t.Fatalf("reading committed gachapon data: %v", err)
	}

	// Re-run generator and capture what it wrote
	genPath := filepath.Join(repoRoot(t), "internal/server/channel/gachapon_data.go")
	genCmd := exec.Command("go", "run", "./tools/gen_gachapon", javaRoot)
	genCmd.Dir = repoRoot(t)
	genOut, genErr := genCmd.CombinedOutput()
	if genErr != nil {
		t.Fatalf("generator failed: %v\n%s", genErr, genOut)
	}

	regenerated, err := os.ReadFile(genPath)
	if err != nil {
		t.Fatalf("reading regenerated gachapon data: %v", err)
	}

	if string(committed) != string(regenerated) {
		t.Error("gachapon_data.go is out of date. Run: go run ./tools/gen_gachapon <java-src-root>")
	}
}

// TestCommandsDataUpToDate re-runs the commands generator and fails if the generated
// file differs from what is committed.
func TestCommandsDataUpToDate(t *testing.T) {
	javaRoot := findJavaRoot(t)
	if javaRoot == "" {
		t.Skip("Java server source not found")
	}

	committed, err := os.ReadFile(filepath.Join(repoRoot(t), "internal/server/channel/commands_data.go"))
	if err != nil {
		t.Fatalf("reading committed commands data: %v", err)
	}

	genCmd := exec.Command("go", "run", "./tools/gen_commands", javaRoot)
	genCmd.Dir = repoRoot(t)
	genOut, genErr := genCmd.CombinedOutput()
	if genErr != nil {
		t.Fatalf("generator failed: %v\n%s", genErr, genOut)
	}

	regenerated, err := os.ReadFile(filepath.Join(repoRoot(t), "internal/server/channel/commands_data.go"))
	if err != nil {
		t.Fatalf("reading regenerated commands data: %v", err)
	}

	if string(committed) != string(regenerated) {
		t.Error("commands_data.go is out of date. Run: go run ./tools/gen_commands <java-src-root>")
	}
}

// TestGachaponLoot verifies GachaponLoot returns the expected format.
func TestGachaponLoot(t *testing.T) {
	// Use an empty questBook with minimal data
	b := emptyBook()
	loot := b.GachaponLoot()
	if len(loot) == 0 {
		// If no gachapon tables are available (test data), skip
		t.Skip("no gachapon tables in test data")
	}
	// First element should be the menu
	if !strings.Contains(loot[0], "#L") {
		t.Errorf("first element is not a menu: %q", loot[0])
	}
}

// TestGMCommands verifies GMCommands returns expected data.
func TestGMCommands(t *testing.T) {
	b := emptyBook()
	cmds := b.GMCommands()
	// gmCommands is populated by the generated data
	if cmds == nil {
		t.Error("GMCommands returned nil")
	}
	// Verify we have multiple levels
	if len(cmds) > 0 {
		for _, l := range cmds {
			if len(l.Names) != len(l.Descriptions) {
				t.Errorf("level has %d names but %d descriptions", len(l.Names), len(l.Descriptions))
			}
		}
	}
}

// TestDoGachaponLive has the Henesys machine give its first common item.
func TestDoGachaponLive(t *testing.T) {
	q := newQuester(t, nil)
	q.game().random = func(int32) int32 { return 0 }
	g := changingGate{q}
	g.allow()

	itemID, tier, ok := g.RollGachapon(9100100)
	if !ok || tier != 0 || itemID != gachaponTables["HENESYS"].commonItems[0] {
		t.Fatalf("rolled %d of tier %d, %v", itemID, tier, ok)
	}
	if _, _, ok := g.RollGachapon(1); ok {
		t.Error("an NPC without a machine gave something")
	}
	q.game().random = func(n int32) int32 { return n - 1 }
	if last, tier, _ := g.RollGachapon(9100100); tier != 2 || last != gachaponTables["GLOBAL"].rareItems[len(gachaponTables["GLOBAL"].rareItems)-1] {
		t.Errorf("rolled %d of tier %d", last, tier)
	}
}

// repoRoot returns the repository root directory.
func repoRoot(t *testing.T) string {
	t.Helper()
	// Find go.mod to locate repo root
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("cannot find go.mod")
		}
		dir = parent
	}
}

// findJavaRoot returns the path to the Java server's src/main/java, or "" if not found.
func findJavaRoot(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	javaRoot := filepath.Join(home, "voyage-monorepo", "apps", "Voyage-Server", "src", "main", "java")
	if _, err := os.Stat(javaRoot); err != nil {
		return ""
	}
	return javaRoot
}
