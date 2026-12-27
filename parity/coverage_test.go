// Package parity holds the full-port validation gates. This test is THE
// completion metric: every RecvOpcode the Java server registers a handler
// for (net/PacketProcessor.java) must have a Go dispatch case. It fails
// until the port is complete; when it passes, the port is done.
package parity

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const javaRepo = "/Users/dtmirizzi/voyage-monorepo/apps/Voyage-Server"

// TestHandlerCoverage: no Java-registered opcode may lack a Go dispatch case.
func TestHandlerCoverage(t *testing.T) {
	pp, err := os.ReadFile(javaRepo + "/src/main/java/net/PacketProcessor.java")
	if err != nil {
		t.Skipf("Java reference not present: %v", err)
	}
	goCovers := loadGoCovers(t)
	re := regexp.MustCompile(`registerHandler\(RecvOpcode\.(\w+),\s*new\s+\w+\(\)`)
	var missing []string
	seen := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(string(pp), -1) {
		op := m[1]
		if seen[op] {
			continue
		}
		seen[op] = true
		if !goCovers[op] {
			missing = append(missing, op)
		}
	}
	if len(missing) > 0 {
		t.Errorf("FULL PORT INCOMPLETE: %d of %d Java handlers unported. Missing: %v",
			len(missing), len(seen), strings.Join(missing, ", "))
	}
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
