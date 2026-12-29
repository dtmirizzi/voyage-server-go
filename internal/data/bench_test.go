package data

import (
	"os"
	"path/filepath"
	"testing"
)

func assetsDirForBench() string {
	if env := os.Getenv("ASSETS_PATH"); env != "" {
		if info, err := os.Stat(env); err == nil && info.IsDir() {
			return env
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "voyage-monorepo", "voyage-assets")
}

func BenchmarkGetInt(b *testing.B) {
	b.ReportAllocs()
	root := assetsDirForBench()
	if _, err := os.Stat(root); err != nil {
		b.Skipf("real assets not available at %s: %v", root, err)
	}

	prov, err := NewProvider(filepath.Join(root, "Etc"))
	if err != nil {
		b.Fatalf("NewProvider: %v", err)
	}
	node, err := prov.GetData("Commodity.img")
	if err != nil {
		b.Fatalf("GetData(Commodity.img): %v", err)
	}

	// Find a node with an int value to benchmark lookups
	// Commodity.img has numeric properties under each commodity entry.
	// Benchmark direct GetInt on a known int leaf.
	var intNode *Node
	var walk func(n *Node, depth int)
	walk = func(n *Node, depth int) {
		if intNode != nil || depth > 10 {
			return
		}
		if n.Type() == TypeInt {
			intNode = n
			return
		}
		for _, c := range n.Children() {
			walk(c, depth+1)
		}
	}
	walk(node, 0)

	if intNode == nil {
		b.Skip("no int node found in Commodity.img")
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = GetInt(intNode)
	}
}

func BenchmarkGetString(b *testing.B) {
	b.ReportAllocs()
	root := assetsDirForBench()
	if _, err := os.Stat(root); err != nil {
		b.Skipf("real assets not available at %s: %v", root, err)
	}

	prov, err := NewProvider(filepath.Join(root, "String"))
	if err != nil {
		b.Fatalf("NewProvider: %v", err)
	}
	node, err := prov.GetData("CashEquip.img")
	if err != nil {
		// Try Eqp.img which is more likely to exist
		node, err = prov.GetData("Eqp.img")
		if err != nil {
			b.Fatalf("GetData: %v", err)
		}
	}

	var strNode *Node
	var walk func(n *Node, depth int)
	walk = func(n *Node, depth int) {
		if strNode != nil || depth > 10 {
			return
		}
		if n.Type() == TypeString {
			strNode = n
			return
		}
		for _, c := range n.Children() {
			walk(c, depth+1)
		}
	}
	walk(node, 0)

	if strNode == nil {
		b.Skip("no string node found")
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = GetString(strNode)
	}
}

func BenchmarkGetIntPath(b *testing.B) {
	b.ReportAllocs()
	root := assetsDirForBench()
	if _, err := os.Stat(root); err != nil {
		b.Skipf("real assets not available at %s: %v", root, err)
	}

	prov, err := NewProvider(filepath.Join(root, "Etc"))
	if err != nil {
		b.Fatalf("NewProvider: %v", err)
	}
	node, err := prov.GetData("Commodity.img")
	if err != nil {
		b.Fatalf("GetData: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Path lookup into the tree (typical hot path in server logic)
		_ = GetIntPath("0/itemId", node)
	}
}

func BenchmarkGetStringPath(b *testing.B) {
	b.ReportAllocs()
	root := assetsDirForBench()
	if _, err := os.Stat(root); err != nil {
		b.Skipf("real assets not available at %s: %v", root, err)
	}

	prov, err := NewProvider(filepath.Join(root, "String"))
	if err != nil {
		b.Fatalf("NewProvider: %v", err)
	}
	node, err := prov.GetData("CashEquip.img")
	if err != nil {
		node, err = prov.GetData("Eqp.img")
		if err != nil {
			b.Fatalf("GetData: %v", err)
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = GetStringPath("0/name", node)
	}
}

func BenchmarkChildByPath(b *testing.B) {
	b.ReportAllocs()
	root := assetsDirForBench()
	if _, err := os.Stat(root); err != nil {
		b.Skipf("real assets not available at %s: %v", root, err)
	}

	prov, err := NewProvider(filepath.Join(root, "Etc"))
	if err != nil {
		b.Fatalf("NewProvider: %v", err)
	}
	node, err := prov.GetData("Commodity.img")
	if err != nil {
		b.Fatalf("GetData: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = node.ChildByPath("0")
	}
}

func BenchmarkProviderGetData(b *testing.B) {
	b.ReportAllocs()
	root := assetsDirForBench()
	if _, err := os.Stat(root); err != nil {
		b.Skipf("real assets not available at %s: %v", root, err)
	}

	prov, err := NewProvider(filepath.Join(root, "Etc"))
	if err != nil {
		b.Fatalf("NewProvider: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = prov.GetData("Commodity.img")
	}
}
