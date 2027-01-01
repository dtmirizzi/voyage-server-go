//go:build ignore

// coveragefloor reads a Go coverprofile and fails when PRODUCT coverage (every
// package except the test/wiring ones) is below a floor percentage.
package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

const modulePrefix = "github.com/dtmirizzi/voyage-go/"

var infraPrefixes = []string{"cmd/", "internal/testclient/", "internal/loadgen/", "internal/parity/", "internal/script/corpus.go", "tools/"}

func isInfra(file string) bool {
	f := strings.TrimPrefix(file, modulePrefix)
	for _, p := range infraPrefixes {
		if f == p || strings.HasPrefix(f, p) {
			return true
		}
	}
	return false
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: coveragefloor <coverprofile> <floor-percent>")
		os.Exit(2)
	}
	floor, err := strconv.ParseFloat(os.Args[2], 64)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bad floor:", err)
		os.Exit(2)
	}
	f, err := os.Open(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	defer f.Close()

	var total, covered int
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "mode:") {
			continue
		}
		i := strings.LastIndexByte(line, ' ')
		if i < 0 {
			continue
		}
		count, err := strconv.Atoi(strings.TrimSpace(line[i+1:]))
		if err != nil {
			continue
		}
		rest := line[:i]
		j := strings.LastIndexByte(rest, ' ')
		if j < 0 {
			continue
		}
		stmts, err := strconv.Atoi(strings.TrimSpace(rest[j+1:]))
		if err != nil {
			continue
		}
		loc := line[:j]
		file := loc[:strings.IndexByte(loc, ':')]
		if isInfra(file) {
			continue
		}
		total += stmts
		if count > 0 {
			covered += stmts
		}
	}
	if total == 0 {
		fmt.Fprintln(os.Stderr, "no product statements found")
		os.Exit(2)
	}
	pct := 100 * float64(covered) / float64(total)
	fmt.Printf("product coverage: %.1f%% (floor: %.0f%%)  [%d/%d statements]\n", pct, floor, covered, total)
	if pct < floor {
		fmt.Fprintf(os.Stderr, "FAIL: product coverage %.1f%% is below the floor %.0f%%\n", pct, floor)
		os.Exit(1)
	}
}
