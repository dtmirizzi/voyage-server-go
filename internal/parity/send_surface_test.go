// Package parity's outgoing-packet gate. Every SendOpcode the Java server emits is a
// packet a client can be shown; if the Go server never sends one, that feature is
// missing. This test requires every Java-used SendOpcode to be referenced by the Go
// source (opcodes.Send_X) or listed in parity/send_allowlist.txt with a reason.
package parity

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const sendOpcodesList = "java_send_opcodes.txt"
const sendAllowList = "send_allowlist.txt"

func TestSendOpcodeCoverage(t *testing.T) {
	want, err := readLines(sendOpcodesList)
	if err != nil {
		t.Fatalf("read %s: %v", sendOpcodesList, err)
	}
	allowed := map[string]string{}
	if lines, err := readLines(sendAllowList); err == nil {
		for _, l := range lines {
			name, reason, _ := strings.Cut(l, "#")
			if name = strings.TrimSpace(name); name != "" {
				allowed[name] = strings.TrimSpace(reason)
			}
		}
	}
	used := goSentOpcodes(t)
	var missing []string
	for _, op := range want {
		if used[op] {
			continue
		}
		if _, ok := allowed[op]; ok {
			continue
		}
		missing = append(missing, op)
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Errorf("SEND OPCODE GAP: %d of %d SendOpcodes Java uses are never sent by Go.\n"+
			"Send them (or list them in %s with a reason).\nMissing: %s",
			len(missing), len(want), sendAllowList, strings.Join(missing, ", "))
	}
}

// goSentOpcodes is every opcodes.Send_X the Go source references (not the opcode table
// itself, which defines them all).
func goSentOpcodes(t *testing.T) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	files, err := filepathGlob("../server/**/*.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`opcodes\.Send_([A-Z0-9_]+)`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			out[m[1]] = true
		}
	}
	if len(out) == 0 {
		t.Fatal("found no send opcodes in server/** — wrong working directory?")
	}
	return out
}
