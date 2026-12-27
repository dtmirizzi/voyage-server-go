// Package parity holds the full-port validation gates. This test is THE
// completion metric: every RecvOpcode the Java server registers a handler
// for (net/PacketProcessor.java) must have a Go dispatch case. It fails
// until the port is complete; when it passes, the port is done.
package parity

import (
	"os"
	"regexp"
	"testing"
)

const javaRepo = "/Users/dtmirizzi/voyage-monorepo/apps/Voyage-Server"

// TestHandlerCoverage: no Java-registered opcode may lack a Go dispatch case.
// Excluded (documented, intentional): opcodes whose Java handler is a stub or
// admin-only tooling not applicable to parity (keep this list EMPTY unless
// the exclusion is justified in docs/ROADMAP.md).
var excluded = map[string]string{}

func TestHandlerCoverage(t *testing.T) {
	pp, err := os.ReadFile(javaRepo + "/src/main/java/net/PacketProcessor.java")
	if err != nil {
		t.Skipf("Java reference not present: %v", err)
	}
	re := regexp.MustCompile(`registerHandler\(RecvOpcode\.(\w+),\s*new\s+\w+\(\)`)
	var missing []string
	seen := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(string(pp), -1) {
		op := m[1]
		if seen[op] || excluded[op] != "" {
			continue
		}
		seen[op] = true
		if !goCovers[op] {
			missing = append(missing, op)
		}
	}
	if len(missing) > 0 {
		t.Errorf("FULL PORT INCOMPLETE: %d of %d Java handlers unported. Missing: %v",
			len(missing), len(seen), missing)
	}
}

// goCovers is generated from the Go dispatchers by parity/gen.sh; regenerate
// with `go generate ./parity` after adding dispatch cases.
//go:generate sh gen.sh
func init() {
	body, err := os.ReadFile("gocovers.txt")
	if err != nil {
		return // generated file absent: fall back to the embedded table
	}
	re := regexp.MustCompile(`\S+`)
	goCovers = map[string]bool{}
	for _, op := range re.FindAllString(body, -1) {
		goCovers[op] = true
	}
}
