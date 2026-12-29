// Package parity holds the full-port validation gates. TestHandlerCoverage is
// THE completion metric: every RecvOpcode the Java server registers a handler
// for must have a Go dispatch case. It fails until the port is complete.
//
// The lists of Java handlers are committed as java_login_handlers.txt and
// java_channel_handlers.txt so the gate runs everywhere (CI included) without
// the Java source. When the Java checkout is present (VOYAGE_JAVA_SRC, or the
// default local path), the test also checks the committed list still matches
// the source, so an upstream handler change is caught.
package parity

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// javaLoginHandlerList and javaChannelHandlerList are the committed lists of
// opcodes the Java PacketProcessor registers in registerLoginHandlers() +
// registerCommonHandlers(), and registerChannelHandlers() +
// registerCommonHandlers(), respectively. Regenerate with `go generate ./parity`.
const (
	javaLoginHandlerList   = "java_login_handlers.txt"
	javaChannelHandlerList = "java_channel_handlers.txt"
)

// defaultJavaRepo is where the Java reference usually sits in the author's tree.
// CI and other machines set VOYAGE_JAVA_SRC, or the drift check is skipped.
const defaultJavaRepo = "../../../voyage-monorepo/apps/Voyage-Server"

// TestHandlerCoverage: no Java-registered opcode may lack a Go dispatch case,
// separately for the login and channel servers.
func TestHandlerCoverage(t *testing.T) {
	loginWant := loadJavaHandlers(t, javaLoginHandlerList)
	channelWant := loadJavaHandlers(t, javaChannelHandlerList)

	loginGo := loadGoLoginCovers(t)
	channelGo := loadGoChannelCovers(t)

	var loginMissing []string
	for _, op := range loginWant {
		if !loginGo[op] {
			loginMissing = append(loginMissing, op)
		}
	}
	if len(loginMissing) > 0 {
		t.Errorf("LOGIN PORT INCOMPLETE: %d of %d Java login handlers unported. Missing: %v",
			len(loginMissing), len(loginWant), strings.Join(loginMissing, ", "))
	}

	var channelMissing []string
	for _, op := range channelWant {
		if !channelGo[op] {
			channelMissing = append(channelMissing, op)
		}
	}
	if len(channelMissing) > 0 {
		t.Errorf("CHANNEL PORT INCOMPLETE: %d of %d Java channel handlers unported. Missing: %v",
			len(channelMissing), len(channelWant), strings.Join(channelMissing, ", "))
	}
}

// TestJavaHandlerListMatchesSource checks the committed lists against the Java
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
	src := string(pp)

	for _, tc := range []struct {
		name     string
		methods  []string
		listFile string
	}{
		{"login", []string{"registerLoginHandlers", "registerCommonHandlers"}, javaLoginHandlerList},
		{"channel", []string{"registerChannelHandlers", "registerCommonHandlers"}, javaChannelHandlerList},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fromSource := parseJavaHandlersInMethods(src, tc.methods...)
			committed := loadJavaHandlers(t, tc.listFile)
			if strings.Join(fromSource, "\n") != strings.Join(committed, "\n") {
				t.Errorf("%s is stale: run `go generate ./parity`\n"+
					"  source has %d, committed has %d\n  diff: %v",
					tc.listFile, len(fromSource), len(committed),
					diffSummary(fromSource, committed))
			}
		})
	}
}

// TestParseJavaHandlersInMethods ensures the Java method body parser handles
// braces in strings/comments and does not mix login vs channel bodies.
func TestParseJavaHandlersInMethods(t *testing.T) {
	fixture := `
private void registerCommonHandlers() {
    registerHandler(RecvOpcode.PONG, new KeepAliveHandler());
}

private void registerLoginHandlers() {
    registerHandler(RecvOpcode.LOGIN_PASSWORD, new LoginPasswordHandler());
    // A brace { in a comment is fine
    registerHandler(RecvOpcode.CHECK_CHAR_NAME, new CheckCharNameHandler());
}

private void registerChannelHandlers() {
    registerHandler(RecvOpcode.GENERAL_CHAT, new GeneralChatHandler());
    /* A block comment with { braces } too */
    registerHandler(RecvOpcode.WHISPER, new WhisperHandler());
}
`
	// Login: common + login
	login := parseJavaHandlersInMethods(fixture, "registerLoginHandlers", "registerCommonHandlers")
	if len(login) != 3 || login[0] != "CHECK_CHAR_NAME" || login[1] != "LOGIN_PASSWORD" || login[2] != "PONG" {
		t.Fatalf("login handlers = %v, want [CHECK_CHAR_NAME LOGIN_PASSWORD PONG]", login)
	}

	// Channel: common + channel
	channel := parseJavaHandlersInMethods(fixture, "registerChannelHandlers", "registerCommonHandlers")
	if len(channel) != 3 || channel[0] != "GENERAL_CHAT" || channel[1] != "PONG" || channel[2] != "WHISPER" {
		t.Fatalf("channel handlers = %v, want [GENERAL_CHAT PONG WHISPER]", channel)
	}
}

// ---- Java parser ----

// parseJavaHandlersInMethods extracts opcodes registered via
// registerHandler(RecvOpcode.XXX, ...) calls inside the named methods' bodies.
// It finds each method by name and brace-matches its body.
func parseJavaHandlersInMethods(src string, methodNames ...string) []string {
	seen := map[string]bool{}
	handlerRE := regexp.MustCompile(`registerHandler\(RecvOpcode\.(\w+)`)
	for _, name := range methodNames {
		body := javaMethodBody(src, name)
		if body == "" {
			continue
		}
		for _, m := range handlerRE.FindAllStringSubmatch(body, -1) {
			seen[m[1]] = true
		}
	}
	return sorted(seen)
}

// javaMethodBody returns the brace-delimited body of the first method definition
// named methodName in src. It matches method definitions (not call sites) and
// handles braces in // comments, /* */ block comments, and string literals ("...").
func javaMethodBody(src, methodName string) string {
	// Match a method definition: access modifier + optional static + return type + name + (
	re := regexp.MustCompile(`(?:public|private|protected)\s+(?:static\s+)?\w+\s+` + regexp.QuoteMeta(methodName) + `\s*\(`)
	loc := re.FindStringIndex(src)
	if loc == nil {
		return ""
	}
	// Scan from the matched position forward to find the opening brace of the body.
	// We need to skip past the parameter list (which may contain nested parens).
	pos := loc[1] // right after "("
	depth := 1
	// Find the matching ')' for the parameter list
	for pos < len(src) && depth > 0 {
		switch src[pos] {
		case '(':
			depth++
		case ')':
			depth--
		case '"':
			pos = skipJavaString(src, pos)
			continue
		case '/':
			if pos+1 < len(src) {
				if src[pos+1] == '/' {
					pos = skipJavaLineComment(src, pos)
					continue
				} else if src[pos+1] == '*' {
					pos = skipJavaBlockComment(src, pos)
					continue
				}
			}
		}
		pos++
	}
	if depth > 0 {
		return ""
	}
	// Now pos is at the ')' ending params. Skip whitespace and find '{'.
	for pos < len(src) && src[pos] != '{' {
		if src[pos] == '/' {
			if pos+1 < len(src) {
				if src[pos+1] == '/' {
					pos = skipJavaLineComment(src, pos)
					continue
				} else if src[pos+1] == '*' {
					pos = skipJavaBlockComment(src, pos)
					continue
				}
			}
		}
		pos++
	}
	if pos >= len(src) || src[pos] != '{' {
		return ""
	}
	// Brace-match the body
	bodyStart := pos + 1
	depth = 1
	pos = bodyStart
	for pos < len(src) && depth > 0 {
		switch src[pos] {
		case '{':
			depth++
		case '}':
			depth--
		case '"':
			pos = skipJavaString(src, pos)
			continue
		case '/':
			if pos+1 < len(src) {
				if src[pos+1] == '/' {
					pos = skipJavaLineComment(src, pos)
					continue
				} else if src[pos+1] == '*' {
					pos = skipJavaBlockComment(src, pos)
					continue
				}
			}
		}
		pos++
	}
	return src[bodyStart : pos-1]
}

func skipJavaString(src string, pos int) int {
	pos++ // skip opening "
	for pos < len(src) {
		switch src[pos] {
		case '\\':
			pos += 2 // skip escaped char
		case '"':
			return pos + 1
		default:
			pos++
		}
	}
	return pos
}

func skipJavaLineComment(src string, pos int) int {
	for pos < len(src) && src[pos] != '\n' {
		pos++
	}
	return pos
}

func skipJavaBlockComment(src string, pos int) int {
	pos += 2 // skip /*
	for pos+1 < len(src) {
		if src[pos] == '*' && src[pos+1] == '/' {
			return pos + 2
		}
		pos++
	}
	return pos
}

// ---- Go dispatch extraction ----

// loadGoLoginCovers reads the handlers map in server/login/handlers.go and
// returns the opcode names (without the Recv_ prefix) that are registered.
func loadGoLoginCovers(t *testing.T) map[string]bool {
	t.Helper()
	body, err := os.ReadFile("../server/login/handlers.go")
	if err != nil {
		t.Fatalf("cannot read server/login/handlers.go: %v", err)
	}
	re := regexp.MustCompile(`opcodes\.Recv_(\w+)`)
	covers := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(string(body), -1) {
		covers[m[1]] = true
	}
	return covers
}

// loadGoChannelCovers reads all case opcodes.Recv_X: labels from non-test .go
// files in server/channel/ and returns the opcode names.
func loadGoChannelCovers(t *testing.T) map[string]bool {
	t.Helper()
	covers := map[string]bool{}
	// Walk all .go files in server/channel/ excluding _test.go files
	entries, err := os.ReadDir("../server/channel")
	if err != nil {
		t.Fatalf("cannot read server/channel/: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		body, err := os.ReadFile(filepath.Join("../server/channel", e.Name()))
		if err != nil {
			t.Fatalf("cannot read server/channel/%s: %v", e.Name(), err)
		}
		// Match both `case opcodes.Recv_X:` and `, opcodes.Recv_Y:` (multi-case).
		re := regexp.MustCompile(`(?:case|,)\s+opcodes\.Recv_(\w+)`)
		for _, m := range re.FindAllStringSubmatch(string(body), -1) {
			covers[m[1]] = true
		}
	}
	return covers
}

// ---- shared helpers ----

// loadJavaHandlers reads the committed opcode list from file.
func loadJavaHandlers(t *testing.T, path string) []string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("cannot read %s (run `go generate ./parity`): %v", path, err)
	}
	var ops []string
	for _, line := range strings.Split(string(body), "\n") {
		if op := strings.TrimSpace(line); op != "" {
			ops = append(ops, op)
		}
	}
	return ops
}

func sorted(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// diffSummary returns a human-readable diff between two sorted string slices.
func diffSummary(have, want []string) string {
	inWant := map[string]bool{}
	for _, w := range want {
		inWant[w] = true
	}
	inHave := map[string]bool{}
	for _, h := range have {
		inHave[h] = true
	}
	var missing, extra []string
	for _, h := range have {
		if !inWant[h] {
			extra = append(extra, h)
		}
	}
	for _, w := range want {
		if !inHave[w] {
			missing = append(missing, w)
		}
	}
	parts := []string{}
	if len(missing) > 0 {
		parts = append(parts, fmt.Sprintf("missing from committed: %v", strings.Join(missing, ", ")))
	}
	if len(extra) > 0 {
		parts = append(parts, fmt.Sprintf("extra in committed: %v", strings.Join(extra, ", ")))
	}
	return strings.Join(parts, "; ")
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

// filepathGlob is filepath.Glob, kept here so this package has one helper.
func filepathGlob(pattern string) ([]string, error) { return filepath.Glob(pattern) }
