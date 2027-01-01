package parity

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/script"
)

const (
	corpusReportPath = "script_corpus_report.json"
	corpusSteps      = 5
)

type failureCategory string

const (
	catAPIGap    failureCategory = "api_gap"
	catJavaType  failureCategory = "java_type"
	catScriptBug failureCategory = "script_bug"
)

type corpusKindStats struct {
	Total      int `json:"total"`
	Passed     int `json:"passed"`
	LoadFailed int `json:"load_failed"`
	RunFailed  int `json:"run_failed"`
	APIGap     int `json:"api_gap"`
	JavaType   int `json:"java_type"`
	ScriptBug  int `json:"script_bug"`
}

type corpusCategoryCounts struct {
	APIGap    int `json:"api_gap"`
	JavaType  int `json:"java_type"`
	ScriptBug int `json:"script_bug"`
}

type corpusItemCount struct {
	Name     string   `json:"name"`
	Count    int      `json:"count"`
	Examples []string `json:"examples,omitempty"`
}

type corpusFailure struct {
	Script   string          `json:"script"`
	Kind     string          `json:"kind"`
	Stage    string          `json:"stage"`
	Category failureCategory `json:"category"`
	Detail   string          `json:"detail,omitempty"`
	Error    string          `json:"error"`
}

type corpusReport struct {
	TotalScripts          int                        `json:"total_scripts"`
	Passed                int                        `json:"passed"`
	Failed                int                        `json:"failed"`
	StaticJavaTypeScripts int                        `json:"static_java_type_scripts"`
	ByCategory            corpusCategoryCounts       `json:"by_category"`
	ByKind                map[string]corpusKindStats `json:"by_kind"`
	MissingAPIs           []corpusItemCount          `json:"missing_apis"`
	JavaTypeClasses       []corpusItemCount          `json:"java_type_classes"`
	ScriptBugs            []corpusFailure            `json:"script_bugs"`
	Failures              []corpusFailure            `json:"failures"`
}

// corpusPlayer is a minimal deterministic Player/PacketSink/QuestData fixture
// for driving scripts through the landed script/ bridge.
type corpusPlayer struct {
	mapID    int32
	meso     int32
	items    map[int32]int32
	quests   map[int32]script.QuestStatus
	progress map[int32]string
	saved    map[string]int32
	reactors []script.MapObject
	event    *script.EventInstance
}

func newCorpusPlayer() *corpusPlayer {
	return &corpusPlayer{
		mapID:    100000000,
		meso:     100000,
		items:    map[int32]int32{},
		quests:   map[int32]script.QuestStatus{},
		progress: map[int32]string{},
		saved:    map[string]int32{},
	}
}

func (*corpusPlayer) SendPacket([]byte)                                        {}
func (*corpusPlayer) BroadcastToMap([]byte)                                    {}
func (*corpusPlayer) ID() int32                                                { return 1 }
func (*corpusPlayer) Name() string                                             { return "CorpusTester" }
func (*corpusPlayer) Gender() int32                                            { return 0 }
func (*corpusPlayer) Level() int32                                             { return 50 }
func (*corpusPlayer) JobID() int32                                             { return 100 }
func (*corpusPlayer) GainExp(int32)                                            {}
func (*corpusPlayer) GainFame(int32)                                           {}
func (*corpusPlayer) QuestExpRate() int32                                      { return 1 }
func (*corpusPlayer) QuestMesoRate() int32                                     { return 1 }
func (*corpusPlayer) IsPartyLeader() bool                                      { return true }
func (p *corpusPlayer) ChangeMap(id int32)                                     { p.mapID = id }
func (p *corpusPlayer) ChangeMapToPortal(id, _ int32)                          { p.mapID = id }
func (p *corpusPlayer) ChangeMapToPortalName(id int32, _ string)               { p.mapID = id }
func (*corpusPlayer) WarpEveryone(int32)                                       {}
func (p *corpusPlayer) Meso() int32                                            { return p.meso }
func (p *corpusPlayer) GainMeso(n int32)                                       { p.meso += n }
func (p *corpusPlayer) ItemQuantity(id int32, _ bool) int32                    { return p.items[id] }
func (p *corpusPlayer) HaveItemWithID(id int32, _ bool) bool                   { return p.items[id] > 0 }
func (*corpusPlayer) CanHoldAll([]script.ItemStack) bool                       { return true }
func (*corpusPlayer) CanHoldAfterRemoving(script.ItemStack, int32, int32) bool { return true }
func (p *corpusPlayer) AddItem(it script.ItemStack, _ bool, _ int64) bool {
	p.items[it.ID] += int32(it.Quantity)
	return true
}
func (p *corpusPlayer) RemoveItem(id, n int32)                    { p.items[id] -= n }
func (*corpusPlayer) RemoveEquipped(int32, int32)                 {}
func (p *corpusPlayer) QuestStatus(id int32) script.QuestStatus   { return p.quests[id] }
func (p *corpusPlayer) QuestProgress(id, _ int32) string          { return p.progress[id] }
func (p *corpusPlayer) SetQuestProgress(id, _ int32, prog string) { p.progress[id] = prog }
func (p *corpusPlayer) ForceStartQuest(id, _ int32) bool {
	p.quests[id] = script.QuestStarted
	return true
}
func (p *corpusPlayer) ForceCompleteQuest(id, _ int32) bool {
	p.quests[id] = script.QuestCompleted
	return true
}
func (*corpusPlayer) QuestNoRecord(int32) script.QuestStatus { return script.QuestNotStarted }
func (*corpusPlayer) ResetAllQuestProgress(int32)            {}
func (*corpusPlayer) ResetQuestProgress(int32, int32)        {}
func (*corpusPlayer) ContainsAreaInfo(int16, string) bool    { return false }
func (*corpusPlayer) UpdateAreaInfo(int16, string)           {}
func (p *corpusPlayer) MapID() int32                         { return p.mapID }
func (*corpusPlayer) MapContainsNPC(int32) bool              { return true }
func (*corpusPlayer) PlayerCount(int32) int32                { return 1 }
func (*corpusPlayer) BlockPortal(string)                     {}
func (*corpusPlayer) UnblockPortal(string)                   {}
func (p *corpusPlayer) SaveLocation(k string)                { p.saved[k] = p.mapID }
func (p *corpusPlayer) SavedLocation(k string) int32 {
	if v, ok := p.saved[k]; ok {
		delete(p.saved, k)
		return v
	}
	return -1
}
func (*corpusPlayer) SetCS(bool)                            {}
func (*corpusPlayer) SetNPCCooldown(time.Time)              {}
func (*corpusPlayer) FlushDelayedQuestUpdates()             {}
func (*corpusPlayer) HasScriptRequirement(int16, bool) bool { return true }
func (*corpusPlayer) IsAutoComplete(int16) bool             { return false }
func (*corpusPlayer) IsMedalQuest(int16) bool               { return false }

// The optional interfaces of script/ that corpusPlayer has are in script_corpus_host_test.go.

var (
	reNotPortedMethod   = regexp.MustCompile(`GoError:\s*([A-Za-z0-9_]+):\s*panic:\s*this method is not ported yet`)
	reOverloadMethod    = regexp.MustCompile(`TypeError:\s*([A-Za-z0-9_]+):\s*no overload takes the arguments`)
	reObjNoMember       = regexp.MustCompile(`Object has no member '([A-Za-z0-9_]+)'`)
	reReadPropOfUndef   = regexp.MustCompile(`Cannot read property '([A-Za-z0-9_]+)' of undefined`)
	reBridgeClientField = regexp.MustCompile(`\b(?:cm|qm|pi|im)\.c\.`)
	rePropNotFunc       = regexp.MustCompile(`Property '([A-Za-z0-9_]+)' of object .* is not a function`)
	reValNotFunc        = regexp.MustCompile(`Value is not a function:\s*([A-Za-z0-9_]+)`)
	reNotFuncExpr       = regexp.MustCompile(`([A-Za-z0-9_$.()]+)\s+is not a function`)
	reRefNotDefined     = regexp.MustCompile(`ReferenceError:\s*([A-Za-z0-9_$]+)\s+is not defined`)
	reJavaTypeCall      = regexp.MustCompile(`Java\.type\(\s*['"]([^'"]+)['"]\s*\)`)
	reImportPkgCall     = regexp.MustCompile(`import(?:Package|Class)\(\s*([^)]+)\s*\)`)
	reJSComments        = regexp.MustCompile(`(?s)/\*.*?\*/|(?:^|\s)//[^\n]*`)
	knownJavaHostGlobal = map[string]bool{
		"Java": true, "Packages": true, "importPackage": true, "importClass": true,
		"java": true, "org": true, "net": true, "com": true, "javax": true,
	}
	knownBridgeGlobal = map[string]bool{
		"cm": true, "qm": true, "pi": true, "im": true,
		"rm": true, "em": true, "eim": true, "ms": true,
	}
)

// classifyFailure separates script failures into:
//   - catAPIGap: missing or mismatched method/global on the Go script bridge
//   - catJavaType: Java.type / Packages / importPackage host-class access
//   - catScriptBug: syntax error, bad encoding, or runtime bug in the original script
func classifyFailure(stage string, err error, src string) (failureCategory, string) {
	category, detail := classifyByMessage(stage, err, src)
	if category == catAPIGap && notInJava[detail] {
		return catScriptBug, detail + " (fails in Java)"
	}
	return category, detail
}

// notInJava is what scripts call and the Java server does not have either, so that they
// fail there too. No class of it declares a method of these names. openNpc wants a string
// for its second argument, and GraalJS does not make one of the number that
// portal/cannon_tuto_09.js passes. The NPCs that npc/1096005.js and portal/cannon_tuto_07.js
// add and remove are spelled spawnNpc in scripting/, which has no removing at all.
var notInJava = map[string]bool{
	"sendImage": true, "sendDirectionInfo": true, "setDirectionStatus": true,
	"isDojoPartyArea": true, "removeNpc": true, "showItemGain": true, "showWZEffect": true,
	"openNpc (overload)": true, "removeNPC": true, "spawnNPC": true,
}

func classifyByMessage(stage string, err error, src string) (failureCategory, string) {
	msg := err.Error()

	// 1. Explicit not-ported panic from script/interaction.go.
	if m := reNotPortedMethod.FindStringSubmatch(msg); m != nil {
		return catAPIGap, m[1]
	}

	// 2. Overload mismatch on a ported bridge method (script/bind.go).
	if m := reOverloadMethod.FindStringSubmatch(msg); m != nil {
		// Java has no overload for undefined either, except where any object will do.
		if strings.Contains(msg, "[undefined") || strings.Contains(msg, " undefined") {
			return catScriptBug, m[1] + " (undefined)"
		}
		return catAPIGap, m[1] + " (overload)"
	}

	// 3. ReferenceError: check Java host globals first, then script bridge globals.
	if m := reRefNotDefined.FindStringSubmatch(msg); m != nil {
		ident := m[1]
		if knownJavaHostGlobal[ident] {
			return catJavaType, ident
		}
		if knownBridgeGlobal[ident] {
			return catAPIGap, "global:" + ident
		}
		return catScriptBug, "undef:" + ident
	}

	// 4. Go-bound host object missing a member (e.g. getPlayer().getMap(),
	//    getPlayer().getStorage(), qm.sendImage()).
	if m := reObjNoMember.FindStringSubmatch(msg); m != nil {
		return catAPIGap, m[1]
	}

	// 5. Property/expression "is not a function" — usually a missing method on
	//    cm/qm/pi/im or getPlayer()/getChar()/getPortal().
	if m := rePropNotFunc.FindStringSubmatch(msg); m != nil {
		return catAPIGap, m[1]
	}
	if m := reValNotFunc.FindStringSubmatch(msg); m != nil {
		return catAPIGap, m[1]
	}
	if m := reNotFuncExpr.FindStringSubmatch(msg); m != nil {
		expr := m[1]
		if strings.Contains(expr, ".") {
			parts := strings.Split(expr, ".")
			root := strings.TrimSuffix(parts[0], "()")
			if knownBridgeGlobal[root] || root == "player" || root == "chr" || root == "p" || root == "c" {
				return catAPIGap, strings.Join(parts[len(parts)-1:], ".")
			}
			// Any dotted method call on a host object (e.g. getPlayer().foo)
			return catAPIGap, expr
		}
		if knownJavaHostGlobal[expr] {
			return catJavaType, expr
		}
		return catScriptBug, expr
	}

	// 6. Bridge field missing (e.g. Java's public Client field `cm.c.getPlayer()`).
	if reReadPropOfUndef.MatchString(msg) && reBridgeClientField.MatchString(src) {
		return catAPIGap, "cm.c"
	}

	// 7. Fallback: if a top-level load failed on a script containing Java.type
	//    and it is not a syntax/UTF-8 error, check for Java host access.
	if stage == "load" && (strings.Contains(msg, "SyntaxError") || strings.Contains(msg, "not UTF-8")) {
		return catScriptBug, "syntax"
	}
	if strings.Contains(msg, "Java.") || strings.Contains(msg, "Packages.") {
		return catJavaType, "Java"
	}

	return catScriptBug, "runtime"
}

func extractStaticJavaClasses(src string) []string {
	stripped := reJSComments.ReplaceAllString(src, " ")
	var out []string
	seen := map[string]bool{}
	for _, m := range reJavaTypeCall.FindAllStringSubmatch(stripped, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	for _, m := range reImportPkgCall.FindAllStringSubmatch(stripped, -1) {
		cls := strings.TrimSpace(m[1])
		if !seen[cls] {
			seen[cls] = true
			out = append(out, cls)
		}
	}
	return out
}

func scriptKindForPath(rel string) script.CorpusKind {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) < 2 {
		return script.KindOther
	}
	switch parts[0] {
	case "npc":
		return script.KindNPC
	case "quest":
		return script.KindQuest
	case "portal":
		return script.KindPortal
	case "reactor":
		return script.KindReactor
	case "event":
		return script.KindEvent
	case "map":
		return script.KindMap
	case "item":
		return script.KindItem
	default:
		return script.KindOther
	}
}

func buildSortedItemCounts(counts map[string]int, examples map[string][]string) []corpusItemCount {
	out := make([]corpusItemCount, 0, len(counts))
	for name, n := range counts {
		ex := examples[name]
		if len(ex) > 5 {
			ex = ex[:5]
		}
		out = append(out, corpusItemCount{Name: name, Count: n, Examples: ex})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func runCorpus(t *testing.T, scriptsDir string) corpusReport {
	t.Helper()

	var files []string
	err := filepath.WalkDir(scriptsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".js") {
			rel, err := filepath.Rel(scriptsDir, path)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk scripts dir %s: %v", scriptsDir, err)
	}
	slices.Sort(files)

	rep := corpusReport{
		TotalScripts: len(files),
		ByKind:       make(map[string]corpusKindStats),
	}
	missingAPICounts := map[string]int{}
	missingAPIExamples := map[string][]string{}
	javaClassCounts := map[string]int{}
	javaClassExamples := map[string][]string{}

	for _, rel := range files {
		kind := scriptKindForPath(rel)
		ks := rep.ByKind[string(kind)]
		ks.Total++

		raw, err := os.ReadFile(filepath.Join(scriptsDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}

		// Record static Java.type / importPackage usage across the entire corpus.
		staticClasses := extractStaticJavaClasses(string(raw))
		if len(staticClasses) > 0 {
			rep.StaticJavaTypeScripts++
			for _, cls := range staticClasses {
				javaClassCounts[cls]++
				if len(javaClassExamples[cls]) < 5 {
					javaClassExamples[cls] = append(javaClassExamples[cls], rel)
				}
			}
		}

		player := newCorpusPlayer()
		player.setUp(string(raw))
		res := script.RunCorpusScript(rel, raw, kind, player, player, player, corpusSteps)

		var (
			failStage string
			failErr   error
		)
		if res.LoadErr != nil {
			failStage = "load"
			failErr = res.LoadErr
			ks.LoadFailed++
		} else if res.RunErr != nil {
			failStage = "run"
			failErr = res.RunErr
			ks.RunFailed++
		}

		if failErr == nil {
			rep.Passed++
			ks.Passed++
			rep.ByKind[string(kind)] = ks
			continue
		}

		rep.Failed++
		cat, detail := classifyFailure(failStage, failErr, string(raw))
		cf := corpusFailure{
			Script:   rel,
			Kind:     string(kind),
			Stage:    failStage,
			Category: cat,
			Detail:   detail,
			Error:    failErr.Error(),
		}
		rep.Failures = append(rep.Failures, cf)

		switch cat {
		case catAPIGap:
			rep.ByCategory.APIGap++
			ks.APIGap++
			missingAPICounts[detail]++
			if len(missingAPIExamples[detail]) < 5 {
				missingAPIExamples[detail] = append(missingAPIExamples[detail], rel)
			}
		case catJavaType:
			rep.ByCategory.JavaType++
			ks.JavaType++
		case catScriptBug:
			rep.ByCategory.ScriptBug++
			ks.ScriptBug++
			rep.ScriptBugs = append(rep.ScriptBugs, cf)
		}
		rep.ByKind[string(kind)] = ks
	}

	rep.MissingAPIs = buildSortedItemCounts(missingAPICounts, missingAPIExamples)
	rep.JavaTypeClasses = buildSortedItemCounts(javaClassCounts, javaClassExamples)
	return rep
}

func writeCorpusReport(path string, rep corpusReport) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func readCorpusReport(path string) (corpusReport, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return corpusReport{}, err
	}
	var rep corpusReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		return corpusReport{}, err
	}
	return rep, nil
}

// TestScriptCorpus evaluates every script in Voyage-Server/scripts through goja
// with the landed script/ bridge, classifies failures into (a) api_gap,
// (b) java_type, and (c) script_bug, and enforces a regression gate against
// parity/script_corpus_report.json.
//
// Set VOYAGE_UPDATE_CORPUS_BASELINE=1 to regenerate script_corpus_report.json.
func TestScriptCorpus(t *testing.T) {
	scriptsDir := filepath.Join(javaSourceDir(), "scripts")
	if info, err := os.Stat(scriptsDir); err != nil || !info.IsDir() {
		t.Skipf("Java scripts corpus not present at %s: %v", scriptsDir, err)
	}

	got := runCorpus(t, scriptsDir)
	t.Logf("script corpus: total=%d passed=%d failed=%d (api_gap=%d java_type=%d script_bug=%d; static_java_type_scripts=%d)",
		got.TotalScripts, got.Passed, got.Failed,
		got.ByCategory.APIGap, got.ByCategory.JavaType, got.ByCategory.ScriptBug,
		got.StaticJavaTypeScripts)

	if os.Getenv("VOYAGE_UPDATE_CORPUS_BASELINE") == "1" {
		if err := writeCorpusReport(corpusReportPath, got); err != nil {
			t.Fatalf("write %s: %v", corpusReportPath, err)
		}
		return
	}

	baseline, err := readCorpusReport(corpusReportPath)
	if errors.Is(err, os.ErrNotExist) {
		if err := writeCorpusReport(corpusReportPath, got); err != nil {
			t.Fatalf("write initial %s: %v", corpusReportPath, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("read baseline %s: %v", corpusReportPath, err)
	}

	// Regression gate: fail only if the corpus runs worse than the recorded baseline.
	if got.Passed < baseline.Passed {
		t.Errorf("regression: passed scripts dropped from %d to %d", baseline.Passed, got.Passed)
	}
	if got.Failed > baseline.Failed {
		t.Errorf("regression: failed scripts increased from %d to %d", baseline.Failed, got.Failed)
	}
	for kind, baseStats := range baseline.ByKind {
		curStats := got.ByKind[kind]
		if curStats.Passed < baseStats.Passed {
			t.Errorf("regression in %s: passed dropped from %d to %d", kind, baseStats.Passed, curStats.Passed)
		}
		if curStats.LoadFailed > baseStats.LoadFailed {
			t.Errorf("regression in %s: load_failed increased from %d to %d", kind, baseStats.LoadFailed, curStats.LoadFailed)
		}
	}
}

func TestClassifyFailureAndBaselineReport(t *testing.T) {
	cases := []struct {
		name       string
		stage      string
		errText    string
		src        string
		wantCat    failureCategory
		wantDetail string
	}{
		{
			name:       "not ported bridge method",
			stage:      "run",
			errText:    "npc/100.js: action: GoError: getMap: panic: this method is not ported yet",
			wantCat:    catAPIGap,
			wantDetail: "getMap",
		},
		{
			name:       "bridge overload mismatch",
			stage:      "run",
			errText:    "npc/101.js: action: TypeError: gainItem: no overload takes the arguments [100 1]",
			wantCat:    catAPIGap,
			wantDetail: "gainItem (overload)",
		},
		{
			name:       "undefined argument",
			stage:      "run",
			errText:    "npc/101.js: action: TypeError: warp: no overload takes the arguments [undefined 0]",
			wantCat:    catScriptBug,
			wantDetail: "warp (undefined)",
		},
		{
			name:       "host object missing member",
			stage:      "run",
			errText:    "portal/foo.js: enter: TypeError: Object has no member 'getStorage'",
			wantCat:    catAPIGap,
			wantDetail: "getStorage",
		},
		{
			name:       "missing cm.c client field",
			stage:      "run",
			errText:    "npc/2100.js: action: TypeError: Cannot read property 'getPlayer' of undefined",
			src:        "function action() { cm.c.getPlayer().getMap(); }",
			wantCat:    catAPIGap,
			wantDetail: "cm.c",
		},
		{
			name:       "java type reference error",
			stage:      "load",
			errText:    "evaluate npc/102.js: ReferenceError: Java is not defined at npc/102.js:1:1",
			wantCat:    catJavaType,
			wantDetail: "Java",
		},
		{
			name:       "script syntax error",
			stage:      "load",
			errText:    "evaluate npc/9900000.js: SyntaxError: npc/9900000.js: Line 10:12 Unexpected identifier",
			wantCat:    catScriptBug,
			wantDetail: "syntax",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cat, detail := classifyFailure(tc.stage, errors.New(tc.errText), tc.src)
			if cat != tc.wantCat || detail != tc.wantDetail {
				t.Errorf("classifyFailure(%q) = (%q, %q), want (%q, %q)",
					tc.errText, cat, detail, tc.wantCat, tc.wantDetail)
			}
		})
	}

	// Verify committed baseline report parses cleanly when present.
	rep, err := readCorpusReport(corpusReportPath)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatalf("readCorpusReport(%s): %v", corpusReportPath, err)
	}
	if rep.TotalScripts == 0 || rep.Passed+rep.Failed != rep.TotalScripts {
		t.Fatalf("inconsistent baseline report counts: total=%d passed=%d failed=%d",
			rep.TotalScripts, rep.Passed, rep.Failed)
	}
	if rep.ByCategory.APIGap+rep.ByCategory.JavaType+rep.ByCategory.ScriptBug != rep.Failed {
		t.Fatalf("category sum %d != failed %d",
			rep.ByCategory.APIGap+rep.ByCategory.JavaType+rep.ByCategory.ScriptBug, rep.Failed)
	}
}
