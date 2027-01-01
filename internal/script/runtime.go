// Package script runs the server's JavaScript (NPC dialogs, quests, portals) on goja.
// It is the port of the Java server's scripting package, which runs them on GraalJS.
package script

import (
	"errors"
	"fmt"
	"sync"

	"github.com/dop251/goja"
)

// ErrNoFunction is what Invoke returns when the script has no such function, the
// counterpart of the NoSuchMethodException of javax.script.Invocable.
var ErrNoFunction = errors.New("script has no such function")

// maxCallStack bounds recursion. goja's own default is practically unlimited, so a runaway
// script would use up the server's memory where GraalJS throws a RangeError.
const maxCallStack = 2048

// Runtime is one evaluated script and its global variables, the counterpart of the
// GraalJSScriptEngine that scripting/AbstractScriptManager.java getInvocableScriptEngine
// returns. The globals (such as the "var status" of a dialog) live as long as it does.
//
// A Runtime belongs to one goroutine: the one that handles its player's packets. The mutex
// is a guard for mistakes and for portal scripts, whose Runtime all players share. It is
// held while the script runs and is not reentrant, so a function that a script calls must
// not call back into the same Runtime.
type Runtime struct {
	mu   sync.Mutex
	name string
	vm   *goja.Runtime
}

// NewRuntime evaluates src, which defines its functions and sets its globals.
// Port of scripting/AbstractScriptManager.java getInvocableScriptEngine(String).
func NewRuntime(name, src string) (*Runtime, error) {
	return newRuntime(name, src, nil)
}

// newRuntime is NewRuntime for the scripts of a manager, whose settings and data the Java
// classes of the script see.
func newRuntime(name, src string, m *Manager) (*Runtime, error) {
	vm := goja.New()
	vm.SetMaxCallStackSize(maxCallStack)
	if err := installJava(vm, javaEnv{m: m}); err != nil {
		return nil, fmt.Errorf("evaluate %s: %w", name, err)
	}
	if _, err := vm.RunScript(name, src); err != nil {
		return nil, fmt.Errorf("evaluate %s: %w", name, err)
	}
	return &Runtime{name: name, vm: vm}, nil
}

// Set defines a global, as ScriptEngine.put does for "cm", "qm" and "im".
func (r *Runtime) Set(name string, value any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.vm.Set(name, toValue(r.vm, value))
}

// Get returns a global as a Go value, or nil if it is not defined.
func (r *Runtime) Get(name string) any {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v := r.vm.Get(name); v != nil {
		return v.Export()
	}
	return nil
}

// HasFunction tells whether the script defines a function with this name.
func (r *Runtime) HasFunction(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := goja.AssertFunction(r.vm.Get(name))
	return ok
}

// Invoke calls a function of the script, as Invocable.invokeFunction does. Whatever the
// script throws comes back as an error, and so does a panic in a Go function it called.
func (r *Runtime) Invoke(name string, args ...any) (any, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	result, err := r.call(name, args...)
	if err != nil {
		return nil, err
	}
	return result.Export(), nil
}

// call is Invoke without the lock, and with the result as the script has it. Its caller
// must keep everyone else out of the runtime.
func (r *Runtime) call(name string, args ...any) (goja.Value, error) {
	fn, ok := goja.AssertFunction(r.vm.Get(name))
	if !ok {
		return nil, fmt.Errorf("%s: %s: %w", r.name, name, ErrNoFunction)
	}
	values := make([]goja.Value, len(args))
	for i, arg := range args {
		values[i] = toValue(r.vm, arg)
	}
	result, err := fn(goja.Undefined(), values...)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", r.name, name, err)
	}
	return result, nil
}
