package channel

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/net/opcodes"
)

// The Explorer tutorial leaves the UI locked on the intro map; map 10000's
// onUserEnter is "go10000" (NOT the map id), whose script calls ms.unlockUI().
// Entering map 10000 must therefore send DISABLE_UI(false) + LOCK_UI(false).
func TestEnterMap10000UnlocksUI(t *testing.T) {
	home, _ := os.UserHomeDir()
	root := filepath.Join(home, "voyage-monorepo")
	assets := filepath.Join(root, "voyage-assets")
	scripts := filepath.Join(root, "apps", "Voyage-Server", "scripts")
	if _, err := os.Stat(filepath.Join(scripts, "map", "onUserEnter", "go10000.js")); err != nil {
		t.Skipf("Java scripts not present: %v", err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	real, err := OpenAssets(assets, log)
	if err != nil {
		t.Fatal(err)
	}
	game, err := WithNPCs(real, assets, scripts, log)
	if err != nil {
		t.Fatal(err)
	}
	store := storeOn(10000, nil)
	ts := startServer(t, store, realMaps(t), game, nil)
	c, _ := ts.enter(t, 20, 200)
	c.receiveAll(quietPeriod)
	c.send(mapLoaded())
	got, _ := c.receiveAll(3 * time.Second) // a real script compiles slowly under -race

	seen := map[opcodes.SendOpcode]bool{}
	for _, p := range got {
		seen[opcodes.SendOpcode(uint16(p[0])|uint16(p[1])<<8)] = true
	}
	if !seen[opcodes.Send_DISABLE_UI] || !seen[opcodes.Send_LOCK_UI] {
		t.Errorf("entering map 10000 did not unlock the UI; opcodes seen:")
		for _, p := range got {
			t.Logf("  %s", opcodes.SendOpcode(uint16(p[0])|uint16(p[1])<<8))
		}
	}
}
