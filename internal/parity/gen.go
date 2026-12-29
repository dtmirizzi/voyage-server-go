//go:build ignore

package main

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: go run gen.go <path/to/PacketProcessor.java>")
		os.Exit(1)
	}
	src, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading Java source: %v\n", err)
		os.Exit(1)
	}

	login := parseMethods(string(src), "registerLoginHandlers", "registerCommonHandlers")
	channel := parseMethods(string(src), "registerChannelHandlers", "registerCommonHandlers")

	writeFile("java_login_handlers.txt", login)
	writeFile("java_channel_handlers.txt", channel)

	fmt.Printf("java_login_handlers.txt: %d opcodes\n", len(login))
	fmt.Printf("java_channel_handlers.txt: %d opcodes\n", len(channel))
}

func writeFile(path string, ops []string) {
	data := strings.Join(ops, "\n") + "\n"
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		fmt.Fprintf(os.Stderr, "writing %s: %v\n", path, err)
		os.Exit(1)
	}
}

// parseMethods extracts opcodes registered via registerHandler(RecvOpcode.XXX, ...)
// inside the named methods' bodies.
func parseMethods(src string, methodNames ...string) []string {
	seen := map[string]bool{}
	handlerRE := regexp.MustCompile(`registerHandler\(RecvOpcode\.(\w+)`)
	for _, name := range methodNames {
		body := methodBody(src, name)
		if body == "" {
			continue
		}
		for _, m := range handlerRE.FindAllStringSubmatch(body, -1) {
			seen[m[1]] = true
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// methodBody returns the brace-delimited body of the first method definition
// named methodName in src. It matches method definitions like:
//
//	private void registerLoginHandlers() {
//
// not call sites like registerLoginHandlers();
func methodBody(src, methodName string) string {
	re := regexp.MustCompile(`(?:public|private|protected)\s+(?:static\s+)?\w+\s+` + regexp.QuoteMeta(methodName) + `\s*\(`)
	loc := re.FindStringIndex(src)
	if loc == nil {
		return ""
	}
	// loc[0] points to the start of the access modifier; loc[1] is right after "(".
	// Find the matching ")" for the parameter list.
	pos := loc[1]
	depth := 1
	for pos < len(src) && depth > 0 {
		switch src[pos] {
		case '(':
			depth++
		case ')':
			depth--
		case '"':
			pos = skipStr(src, pos)
			continue
		case '/':
			if pos+1 < len(src) {
				if src[pos+1] == '/' {
					pos = skipLineComment(src, pos)
					continue
				} else if src[pos+1] == '*' {
					pos = skipBlockComment(src, pos)
					continue
				}
			}
		}
		pos++
	}
	if depth > 0 {
		return ""
	}
	// Skip whitespace and comments to find the opening "{"
	for pos < len(src) && src[pos] != '{' {
		if src[pos] == '/' {
			if pos+1 < len(src) {
				if src[pos+1] == '/' {
					pos = skipLineComment(src, pos)
					continue
				} else if src[pos+1] == '*' {
					pos = skipBlockComment(src, pos)
					continue
				}
			}
		}
		pos++
	}
	if pos >= len(src) || src[pos] != '{' {
		return ""
	}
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
			pos = skipStr(src, pos)
			continue
		case '/':
			if pos+1 < len(src) {
				if src[pos+1] == '/' {
					pos = skipLineComment(src, pos)
					continue
				} else if src[pos+1] == '*' {
					pos = skipBlockComment(src, pos)
					continue
				}
			}
		}
		pos++
	}
	return src[bodyStart : pos-1]
}

func skipStr(src string, pos int) int {
	pos++
	for pos < len(src) {
		switch src[pos] {
		case '\\':
			pos += 2
		case '"':
			return pos + 1
		default:
			pos++
		}
	}
	return pos
}

func skipLineComment(src string, pos int) int {
	for pos < len(src) && src[pos] != '\n' {
		pos++
	}
	return pos
}

func skipBlockComment(src string, pos int) int {
	pos += 2
	for pos+1 < len(src) {
		if src[pos] == '*' && src[pos+1] == '/' {
			return pos + 2
		}
		pos++
	}
	return pos
}
