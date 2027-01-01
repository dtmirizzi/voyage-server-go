// Package parity's script-API surface gate. The wrapper classes in the Java server
// (AbstractPlayerInteraction, NPCConversationManager, QuestActionManager,
// MapScriptMethods, PortalPlayerInteraction, ReactorActionManager,
// EventInstanceManager, EventManager) ARE the scripting API: a script calls their
// public methods through cm/qm/pi/ms/rm/eim/em, and every one of them is reachable.
//
// This test reads the committed list of those methods (parity/java_script_api.txt,
// regenerated from the Java source by gen.sh) and requires each to be provided by the
// Go bridge (script/*.go) or listed in parity/api_allowlist.txt with a reason. It is
// the completeness proof for the script API: while it fails, the port is not done.
package parity

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const (
	scriptAPIList  = "java_script_api.txt"
	scriptAPIAllow = "api_allowlist.txt"
)

// scriptAPINotInJava are names that gen.sh picks up from the wrapper classes' files and
// that no script can call.
var scriptAPINotInJava = map[string]bool{
	// EventManager.java has one "public void run()": that of its private inner class
	// EventManagerTask implements Runnable, which only its own thread pool gets.
	"run": true,
}

// TestScriptAPISurface: no Java wrapper method may be missing without a reason.
func TestScriptAPISurface(t *testing.T) {
	want, err := readLines(scriptAPIList)
	if err != nil {
		t.Fatalf("read %s: %v", scriptAPIList, err)
	}
	allowed := map[string]string{}
	if lines, err := readLines(scriptAPIAllow); err == nil {
		for _, l := range lines {
			// "name  # reason"
			name, reason, _ := strings.Cut(l, "#")
			name = strings.TrimSpace(name)
			if name != "" {
				allowed[name] = strings.TrimSpace(reason)
			}
		}
	}
	provided := goProvidedMethods(t)

	var missing []string
	for _, name := range want {
		if provided[name] || scriptAPINotInJava[name] {
			continue
		}
		if _, ok := allowed[name]; ok {
			continue
		}
		missing = append(missing, name)
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Errorf("SCRIPT API INCOMPLETE: %d of %d wrapper methods missing from the Go bridge.\n"+
			"Port them (script/*.go), or list them in %s with a reason.\nMissing: %s",
			len(missing), len(want), scriptAPIAllow, strings.Join(missing, ", "))
	}
}

// goProvidedMethods is every method name the Go bridge binds for scripts: the string
// keys of its methods{...} literals, in either `"x": ...` or `h["x"] = ...` form.
func goProvidedMethods(t *testing.T) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	files, err := filepathGlob("../script/*.go")
	if err != nil {
		t.Fatal(err)
	}
	keyRe := regexp.MustCompile(`"(\w+)"\s*:`)
	assignRe := regexp.MustCompile(`\[\s*"(\w+)"\s*\]\s*=`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, m := range keyRe.FindAllStringSubmatch(string(b), -1) {
			out[m[1]] = true
		}
		for _, m := range assignRe.FindAllStringSubmatch(string(b), -1) {
			out[m[1]] = true
		}
	}
	if len(out) == 0 {
		t.Fatal("found no methods in script/*.go — wrong working directory?")
	}
	return out
}

func readLines(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out, nil
}
