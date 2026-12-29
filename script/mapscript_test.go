package script

import "testing"

// The real onUserEnter scripts on Maple Island call ms.setQuestProgress(20010, 20022, 1).
// Run them against the Java server's scripts folder when it is present.
func TestMapScriptOnUserEnterSetsTutorialProgress(t *testing.T) {
	loader := Loader{ScriptsDir: "/Users/dtmirizzi/voyage-monorepo/apps/Voyage-Server/scripts"}
	if loader.File("map/onUserEnter/130030000.js") == "" {
		t.Skip("Java scripts folder not present")
	}
	for _, path := range []string{"onUserEnter/130030000", "onUserEnter/130030001"} {
		g := newGame(t, loader)
		if !g.m.RunMapScript(g.c, path) {
			t.Fatalf("map script %s did not run: %s", path, g.log.String())
		}
		g.expect(`progress 20010/20022 "1"`)
	}
}
