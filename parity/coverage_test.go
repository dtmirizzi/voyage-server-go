// Package parity holds the full-port validation gates. TestHandlerCoverage is
// THE completion metric: every RecvOpcode the Java server registers a handler
// for must have a Go dispatch case. It fails until the port is complete.
//
// The list of Java handlers is committed as java_handlers.txt so the gate runs
// everywhere (CI included) without the Java source. When the Java checkout is
// present (VOYAGE_JAVA_SRC, or the default local path), the test also checks the
// committed list still matches it, so an upstream handler change is caught.
package parity

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// javaHandlerList is the committed list of opcodes the Java PacketProcessor
// registers. Regenerate with `go generate ./parity` (see gen.sh).
const javaHandlerList = "java_handlers.txt"

// defaultJavaRepo is where the Java reference usually sits in the author's tree.
// CI and other machines set VOYAGE_JAVA_SRC, or the drift check is skipped.
const defaultJavaRepo = "../../voyage-monorepo/apps/Voyage-Server"

// TestHandlerCoverage: no Java-registered opcode may lack a Go dispatch case.
func TestHandlerCoverage(t *testing.T) {
	want := loadJavaHandlers(t)
	goCovers := loadGoCovers(t)

	var missing []string
	for _, op := range want {
		if !goCovers[op] {
			missing = append(missing, op)
		}
	}
	if len(missing) > 0 {
		t.Errorf("FULL PORT INCOMPLETE: %d of %d Java handlers unported. Missing: %v",
			len(missing), len(want), strings.Join(missing, ", "))
	}
}

// TestJavaHandlerListMatchesSource checks the committed list against the Java
// source when it is available, so a new upstream handler does not silently go
// unnoticed. It skips when the source is not present (e.g. on CI).
func TestJavaHandlerListMatchesSource(t *testing.T) {
	repo := os.Getenv("VOYAGE_JAVA_SRC")
	if repo == "" {
		repo = defaultJavaRepo
	}
	pp, err := os.ReadFile(filepath.Join(repo, "src/main/java/net/PacketProcessor.java"))
	if err != nil {
		t.Skipf("Java source not present (set VOYAGE_JAVA_SRC to enable): %v", err)
	}
	fromSource := parseJavaHandlers(string(pp))
	committed := loadJavaHandlers(t)
	if strings.Join(fromSource, "\n") != strings.Join(committed, "\n") {
		t.Errorf("java_handlers.txt is stale: run `go generate ./parity`\n"+
			"  source has %d, committed has %d\n  source: %v",
			len(fromSource), len(committed), diff(fromSource, committed))
	}
}

// parseJavaHandlers extracts the opcode names the Java PacketProcessor registers,
// sorted and unique.
func parseJavaHandlers(src string) []string {
	re := regexp.MustCompile(`registerHandler\(RecvOpcode\.(\w+),\s*new\s+\w+\(\)`)
	seen := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(src, -1) {
		seen[m[1]] = true
	}
	return sorted(seen)
}

// loadJavaHandlers reads the committed opcode list.
func loadJavaHandlers(t *testing.T) []string {
	t.Helper()
	body, err := os.ReadFile(javaHandlerList)
	if err != nil {
		t.Fatalf("cannot read %s (run `go generate ./parity`): %v", javaHandlerList, err)
	}
	var ops []string
	for _, line := range strings.Split(string(body), "\n") {
		if op := strings.TrimSpace(line); op != "" {
			ops = append(ops, op)
		}
	}
	return ops
}

// loadGoCovers reads the generated opcode list (gen.sh) or falls back to
// grepping the Go source directly.
func loadGoCovers(t *testing.T) map[string]bool {
	covers := map[string]bool{}
	if body, err := os.ReadFile("gocovers.txt"); err == nil {
		for _, op := range strings.Fields(string(body)) {
			covers[op] = true
		}
		return covers
	}
	t.Log("gocovers.txt absent: grepping Go source (run go generate ./parity)")
	re := regexp.MustCompile(`opcodes\.Recv_([A-Z0-9_]+)`)
	for _, f := range []string{"server/channel/session.go", "server/login/handlers.go"} {
		body, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, m := range re.FindAllStringSubmatch(string(body), -1) {
			covers[m[1]] = true
		}
	}
	return covers
}

func sorted(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func diff(have, want []string) []string {
	in := map[string]bool{}
	for _, w := range want {
		in[w] = true
	}
	var out []string
	for _, h := range have {
		if !in[h] {
			out = append(out, h)
		}
	}
	return out
}

// javaSourceDir returns the Java reference checkout: VOYAGE_JAVA_SRC when set,
// else the default local path. Tests that need the Java source skip when the
// directory is absent.
func javaSourceDir() string {
	if d := os.Getenv("VOYAGE_JAVA_SRC"); d != "" {
		return d
	}
	return defaultJavaRepo
}
