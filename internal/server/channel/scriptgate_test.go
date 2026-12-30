package channel

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/dtmirizzi/voyage-go/internal/script"
)

// brokenInJava are the NPC and item scripts that may stay read-only, as they fail in the
// Java server too, with what is wrong with each.
var brokenInJava = map[string]string{}

// Every NPC and item script of the Java server can change the player: a script that names
// something the channel cannot do is kept from changing anything, see npcTalk.refuse.
func TestEveryScriptCanChangeThePlayer(t *testing.T) {
	t.Parallel()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	dir := filepath.Join(home, "voyage-monorepo", "apps", "Voyage-Server", "scripts")
	if _, err := os.Stat(dir); err != nil {
		t.Skip(err)
	}
	// the methods that Java has on cm: a call of one that is missing here is a gap too,
	// which Gaps does not see
	java := map[string]bool{}
	public := regexp.MustCompile(`(?m)^\s*public\s+[^=;(]*?\b(\w+)\s*\(`)
	for _, class := range []string{"AbstractPlayerInteraction", "npc/NPCConversationManager"} {
		src, err := os.ReadFile(filepath.Join(dir, "..", "src", "main", "java", "scripting", class+".java"))
		if err != nil {
			t.Fatal(err)
		}
		for _, found := range public.FindAllStringSubmatch(string(src), -1) {
			java[found[1]] = true
		}
	}
	store := newFakeStore()
	store.players[200] = seedEvan
	ts := npcServer(t, dir, store, func(s *Server) {
		// what WithNPCs gives the scripts: the quest book, which also has the names
		game := s.data.(*NPCs)
		game.scripts = script.NewManager(script.Loader{ScriptsDir: dir}, game.book, discard)
		game.scripts.Cannot = cannotScript
	})
	ts.enter(t, 20, 200)
	m := ts.member(t, 200)
	game := ts.data.(*NPCs)
	gaps, err := ask(t.Context(), m.session, func(*Player) []string {
		client := m.session.npcTalk().client
		var all []string
		for folder, global := range map[string]string{"npc": "cm", "item": "im"} {
			files, err := filepath.Glob(filepath.Join(dir, folder, "*.js"))
			if err != nil || len(files) == 0 {
				return []string{"no scripts in " + folder}
			}
			for _, file := range files {
				path := folder + "/" + filepath.Base(file)
				needs := game.scripts.Gaps(client, path, global)
				for _, call := range game.scripts.Unknown(client, path, global) {
					if java[call] {
						needs = append(needs, global+"."+call)
					}
				}
				_, broken := brokenInJava[path]
				switch {
				case len(needs) > 0 && !broken:
					all = append(all, path+": "+strings.Join(needs, ", "))
				case len(needs) == 0 && broken:
					all = append(all, path+": listed as broken in Java, but nothing keeps it read-only")
				}
			}
		}
		return all
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(gaps) > 0 {
		slices.Sort(gaps)
		t.Errorf("%d read-only scripts:\n%s", len(gaps), strings.Join(gaps, "\n"))
	}
}
