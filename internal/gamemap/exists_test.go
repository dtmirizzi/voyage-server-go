package gamemap

import (
	"os"
	"path/filepath"
	"testing"
)

// MapFactory.java mapExists asks the data now: a map taken out since it was read is gone.
func TestExists(t *testing.T) {
	assets := t.TempDir()
	path := filepath.Join(assets, "Map", "Map", "Map0", "000000001.img.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(assets, "String"), 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := NewRegistryFromAssets(assets)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Exists(1) || r.Exists(2) {
		t.Error("map 1 is there and map 2 is not")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if r.Exists(1) {
		t.Error("a removed map is still there")
	}
}
