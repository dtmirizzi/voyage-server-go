package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// What the scenarios are made from: the Java server's own surface, its scripts and the game data.
type javaMethod struct {
	ID    string   `json:"id"`
	Cls   string   `json:"cls"`
	Name  string   `json:"name"`
	Nums  []string `json:"nums"`
	IO    []string `json:"io"`
	Calls []string `json:"calls"`
	Recv  []string `json:"recv"`
}

var spec struct {
	methods map[string]*javaMethod
	byClass map[string][]*javaMethod
	// recv opcode name -> handler class
	handlers map[string]string
	commands []command
	scripts  string
	assets   string
}

type command struct {
	Name string
	Rank int
}

var quoted = regexp.MustCompile(`"([^"]+)"`)

func loadSpec(javaJSON, scripts, assets string) {
	spec.scripts, spec.assets = scripts, assets
	spec.methods, spec.byClass, spec.handlers = map[string]*javaMethod{}, map[string][]*javaMethod{}, map[string]string{}
	data, err := os.ReadFile(javaJSON)
	if err != nil {
		log.Fatal(err)
	}
	var doc struct {
		Methods       []*javaMethod
		Registrations map[string][]string
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		log.Fatal(err)
	}
	for _, m := range doc.Methods {
		spec.methods[m.ID] = m
		spec.byClass[m.Cls] = append(spec.byClass[m.Cls], m)
	}
	for _, r := range doc.Registrations["handler"] {
		f := strings.Split(r, "\t")
		spec.handlers[strings.TrimPrefix(f[0], "RecvOpcode.")] = f[2]
	}
	for _, r := range doc.Registrations["command"] {
		f := strings.Split(r, "\t")
		rank, _ := strconv.Atoi(f[1])
		for _, m := range quoted.FindAllStringSubmatch(f[0], -1) {
			spec.commands = append(spec.commands, command{m[1], rank})
		}
	}
}

// handlerShape is the small constants a handler names (its mode bytes) and how many reads it makes.
func handlerShape(class string) (modes []int, reads []string) {
	seen := map[int]bool{}
	for _, m := range spec.byClass[class] {
		for _, n := range m.Nums {
			v, err := strconv.Atoi(n)
			if err == nil && v >= 0 && v <= 60 && !seen[v] {
				seen[v] = true
				modes = append(modes, v)
			}
		}
		if m.Name == "handlePacket" {
			reads = m.IO
		}
	}
	sort.Ints(modes)
	return modes, reads
}

func scriptNames(dir string) []string {
	files, _ := filepath.Glob(filepath.Join(spec.scripts, dir, "*.js"))
	var out []string
	for _, f := range files {
		out = append(out, strings.TrimSuffix(filepath.Base(f), ".js"))
	}
	sort.Strings(out)
	return out
}

// wz reads one extracted image.
func wz(path string) map[string]any {
	data, err := os.ReadFile(filepath.Join(spec.assets, path+".json"))
	if err != nil {
		return nil
	}
	var v map[string]any
	if json.Unmarshal(data, &v) != nil {
		return nil
	}
	return v
}

func child(m map[string]any, path ...string) map[string]any {
	for _, p := range path {
		next, _ := m[p].(map[string]any)
		m = next
	}
	return m
}

func num(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(x)
		return n
	}
	return 0
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func sortedKeys(m map[string]any) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	sort.Slice(k, func(i, j int) bool {
		a, e1 := strconv.Atoi(k[i])
		b, e2 := strconv.Atoi(k[j])
		if e1 == nil && e2 == nil {
			return a < b
		}
		return k[i] < k[j]
	})
	return k
}
