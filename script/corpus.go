package script

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dop251/goja"
)

// CorpusKind identifies which subdirectory a Voyage-Server JS script belongs to.
type CorpusKind string

const (
	KindNPC     CorpusKind = "npc"
	KindQuest   CorpusKind = "quest"
	KindPortal  CorpusKind = "portal"
	KindReactor CorpusKind = "reactor"
	KindEvent   CorpusKind = "event"
	KindMap     CorpusKind = "map"
	KindItem    CorpusKind = "item"
	KindOther   CorpusKind = "other"
)

// CorpusNPCOID is the object id of the NPC that scripts talk for, on its map.
const CorpusNPCOID = 1

// corpusTimeout is how long a script may run in all. Most take a few milliseconds.
const corpusTimeout = 5 * time.Second

// CorpusRunResult captures the outcome of loading, evaluating, and (for
// interactive script kinds) driving a single script through the goja bridge.
type CorpusRunResult struct {
	Path      string
	Kind      CorpusKind
	LoadErr   error
	RunErr    error
	Steps     int
	Disposed  bool
	StaticRef []string // Java.* references found statically in source (outside comments)
}

// RunCorpusScript evaluates src in a fresh goja Runtime bound to the landed
// script/ bridge (fake cm/qm/pi/im backed by player/sink/quests).
//
// All script kinds are checked for UTF-8 validity and top-level evaluation.
// Interactive scripts are additionally driven:
//   - npc / item: start() (if present) followed by up to steps calls to
//     action(1, 0, 0) until cm/im.dispose() is called.
//   - quest: up to steps calls to start(1, 0, 0) (or end(1, 0, 0) if no start)
//     until qm.dispose() is called.
//   - portal: enter(pi) with real portalMethods.
//   - reactor / event / map / other: top-level evaluation only.
func RunCorpusScript(relPath string, raw []byte, kind CorpusKind, player Player, sink PacketSink, quests QuestData, steps int) CorpusRunResult {
	res := CorpusRunResult{Path: relPath, Kind: kind}
	if !utf8.Valid(raw) {
		res.LoadErr = fmt.Errorf("script %s is not UTF-8", relPath)
		return res
	}
	src := string(raw)
	res.StaticRef = scanJavaRefs(src)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := NewManager(Loader{}, quests, log)

	rt, err := newRuntime(relPath, src, m)
	if err != nil {
		res.LoadErr = err
		return res
	}

	watchdog := time.AfterFunc(corpusTimeout, func() {
		rt.vm.Interrupt("the script does not end")
	})
	defer watchdog.Stop()

	if steps <= 0 {
		steps = 5
	}

	now := time.UnixMilli(1_000_000)
	m.now = func() time.Time { return now }
	client := &Client{Player: player, Sink: sink}

	switch kind {
	case KindNPC, KindItem:
		global := "cm"
		itemScript := kind == KindItem
		if itemScript {
			global = "im"
		}
		// A script is named after its NPC, or shared by several.
		npc := int32(9010000)
		if id, err := strconv.ParseInt(baseScriptName(relPath), 10, 32); err == nil {
			npc = int32(id)
		}
		disposed := false
		cm := newConversation(m, client, npc, CorpusNPCOID, baseScriptName(relPath), itemScript)
		origEnd := cm.end
		cm.end = func() {
			disposed = true
			origEnd()
		}
		if err := rt.Set(global, cm.methods()); err != nil {
			res.RunErr = err
			return res
		}
		if rt.HasFunction("start") {
			var args []any
			if start, ok := rt.vm.Get("start").(*goja.Object); ok && start.Get("length").ToInteger() == 1 {
				// the members of the party that challenged this one, in the monster carnival
				args = append(args, m.members([]PartyMember{{ID: 2, Level: 50, JobID: 100, Name: "Challenger", Online: true}}))
			}
			if _, err := rt.Invoke("start", args...); err != nil {
				res.RunErr = err
				return res
			}
		}
		if disposed {
			res.Disposed = true
			return res
		}
		if !rt.HasFunction("action") {
			return res
		}
		for range steps {
			if disposed {
				break
			}
			now = now.Add(time.Second)
			res.Steps++
			if _, err := rt.Invoke("action", int8(1), int8(0), int32(0)); err != nil {
				res.RunErr = err
				return res
			}
		}
		res.Disposed = disposed

	case KindQuest:
		disposed := false
		qm := newQuestConversation(m, client, 1000, 9010000, true)
		origEnd := qm.end
		qm.end = func() {
			disposed = true
			origEnd()
		}
		if err := rt.Set("qm", qm.methods()); err != nil {
			res.RunErr = err
			return res
		}
		entry := ""
		switch {
		case rt.HasFunction("start"):
			entry = "start"
		case rt.HasFunction("end"):
			entry = "end"
		default:
			return res
		}
		for range steps {
			if disposed {
				break
			}
			now = now.Add(time.Second)
			res.Steps++
			if _, err := rt.Invoke(entry, int8(1), int8(0), int32(0)); err != nil {
				res.RunErr = err
				return res
			}
		}
		res.Disposed = disposed

	case KindPortal:
		if !rt.HasFunction("enter") {
			return res
		}
		res.Steps = 1
		portal := Portal{ID: 1, Name: "p00", ScriptName: baseScriptName(relPath)}
		if _, err := rt.Invoke("enter", portalMethods(m, client, portal)); err != nil && !errors.Is(err, ErrNoFunction) {
			res.RunErr = err
			return res
		}
	}

	return res
}

func baseScriptName(relPath string) string {
	name := relPath
	if idx := strings.LastIndex(name, "/"); idx >= 0 {
		name = name[idx+1:]
	}
	return strings.TrimSuffix(name, ".js")
}

func scanJavaRefs(src string) []string {
	stripped := comments.ReplaceAllString(src, " ")
	var matches []string
	for _, m := range javaUse.FindAllString(stripped, -1) {
		call, _, _ := strings.Cut(m, "(")
		matches = append(matches, call)
	}
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if _, ok := seen[m]; !ok {
			seen[m] = struct{}{}
			out = append(out, m)
		}
	}
	return out
}
