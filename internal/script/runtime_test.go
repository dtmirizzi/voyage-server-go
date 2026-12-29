package script

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

func mustRuntime(t *testing.T, src string) *Runtime {
	t.Helper()
	rt, err := NewRuntime("test.js", src)
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func TestRuntimeKeepsGlobalsBetweenCalls(t *testing.T) {
	rt := mustRuntime(t, `var status = -1; function action(mode) { status += mode; return status; }`)
	for want := int64(0); want < 3; want++ {
		got, err := rt.Invoke("action", int8(1))
		if err != nil || got != want {
			t.Fatalf("action = %v, %v, want %d", got, err, want)
		}
	}
	if got := rt.Get("status"); got != int64(2) {
		t.Fatalf("status = %v, want 2", got)
	}
	if got := rt.Get("nope"); got != nil {
		t.Fatalf("undefined global = %v, want nil", got)
	}
}

func TestRuntimeErrors(t *testing.T) {
	if _, err := NewRuntime("bad.js", "function ("); err == nil {
		t.Error("a syntax error was accepted")
	}
	rt := mustRuntime(t, `
		function boom() { throw new Error("no"); }
		function loop() { loop(); }
		function host() { h.fail(); }
		function caught() { try { h.fail(); } catch (e) { return "caught"; } }`)
	if err := rt.Set("h", methods{"fail": {func() { panic("host") }}}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Invoke("missing"); !errors.Is(err, ErrNoFunction) {
		t.Errorf("missing function: %v", err)
	}
	for _, name := range []string{"boom", "loop", "host"} {
		if _, err := rt.Invoke(name); err == nil || errors.Is(err, ErrNoFunction) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if got, err := rt.Invoke("caught"); err != nil || got != "caught" {
		t.Errorf("caught = %v, %v", got, err)
	}
}

func TestOverloads(t *testing.T) {
	var got string
	note := func(s string) { got = s }
	rt := mustRuntime(t, `function run(src) { return eval(src); }`)
	err := rt.Set("o", methods{
		"f": {
			func() { note("none") },
			func(int16) { note("short") },
			func(bool) { note("bool") },
			func(float64) { note("double") },
			func(string) { note("string") },
			func(ids []int32) { note("ints") },
			func(int32, *string) { note("nullable") },
		},
		"null":   {func() *string { return nil }},
		"object": {func() methods { return methods{"id": {func() int32 { return 7 }}} }},
	})
	if err != nil {
		t.Fatal(err)
	}
	for src, want := range map[string]string{
		`o.f()`:             "none",
		`o.f(5)`:            "short",
		`o.f(1000 / 10)`:    "short",
		`o.f(40000)`:        "double",
		`o.f(1.5)`:          "double",
		`o.f(NaN)`:          "double",
		`o.f(true)`:         "bool",
		`o.f("5")`:          "string",
		`o.f([1, 2])`:       "ints",
		`o.f(1, null)`:      "nullable",
		`o.f(1, undefined)`: "nullable",
		`o.f(1, "x")`:       "nullable",
	} {
		got = ""
		if _, err := rt.Invoke("run", src); err != nil || got != want {
			t.Errorf("%s chose %q (%v), want %q", src, got, err, want)
		}
	}
	for _, src := range []string{`o.f(null)`, `o.f([1.5])`, `o.f([,1])`, `o.f({})`, `o.f(1.5, "x")`, `o.f(1, 2)`, `o.f(1, "x", 3)`} {
		if _, err := rt.Invoke("run", src); err == nil || !strings.Contains(err.Error(), "TypeError") {
			t.Errorf("%s: err = %v, want a TypeError", src, err)
		}
	}
	if v, err := rt.Invoke("run", `o.null() === null && o.object().id() === 7`); err != nil || v != true {
		t.Errorf("return values = %v, %v", v, err)
	}
}

// A Runtime is owned by one goroutine; this checks the guard for when that is broken.
func TestRuntimeGuard(t *testing.T) {
	rt := mustRuntime(t, `var n = 0; function inc() { n++; }`)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				if _, err := rt.Invoke("inc"); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if got := rt.Get("n"); got != int64(400) {
		t.Fatalf("n = %v, want 400", got)
	}
}
