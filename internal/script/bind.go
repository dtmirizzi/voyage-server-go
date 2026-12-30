package script

import (
	"fmt"
	"math"
	"reflect"

	"github.com/dop251/goja"
)

// methods is a Java object as scripts see it: for each method name, its overloads as Go
// functions. A call takes the first overload whose parameters fit the arguments.
//
// The rules are those of GraalJS host interop, which are stricter than goja's own: the
// argument count must match, and a number goes to an integer parameter only if it is whole
// and in range. A call that fits no overload throws a TypeError in the script.
//
// Parameters: int8 (byte), int16 (short), int32 (int), int64 (long), float64 (Double),
// bool, any, string, *string (a String that may be null), []int32 (int[] or List<Integer>),
// and a struct for a Java object, see handle.
type methods map[string][]any

// handle is a Java object that scripts can also pass to a method, as in
// eim.gridInsert(cm.getPlayer(), 1). host is what the method gets, in a parameter of the
// same struct type; null gives it the zero value. A handle without methods is null.
type handle struct {
	host    any
	methods methods
}

// hostKey is where the object of a handle keeps its host, out of reach of scripts.
var hostKey = goja.NewSymbol("host")

// property is a public field of a Java object. It stands in for the overloads of a name.
type property func() any

// list is a java.util.List.
type list []any

// array is a Java array, which scripts see as an array of their own.
type array []any

// listRef is the parameter of methods that take a List.
type listRef struct{ items *[]any }

// handle is the list as scripts see it, which another method can take back.
func (l listRef) handle() handle {
	return handle{l, l.methods()}
}

func (l listRef) methods() methods {
	all := func() list { return *l.items }
	return methods{
		"add": {func(item any) bool {
			*l.items = append(*l.items, item)
			return true
		}},
		"addAll": {func(other listRef) bool {
			*l.items = append(*l.items, *other.items...)
			return len(*other.items) > 0
		}},
		"toArray": {func() array { return array(all()) }},
		"size":    {func() int32 { return int32(len(all())) }},
		"isEmpty": {func() bool { return len(all()) == 0 }},
		"get": {func(n int32) any {
			l := all()
			if n < 0 || int(n) >= len(l) {
				panic(fmt.Sprintf("Index %d out of bounds for length %d", n, len(l)))
			}
			return l[n]
		}},
		"iterator": {func() methods {
			next := 0
			return methods{
				"hasNext": {func() bool { return next < len(all()) }},
				"next": {func() any {
					l := all()
					if next >= len(l) {
						panic("NoSuchElementException")
					}
					next++
					return l[next-1]
				}},
			}
		}},
	}
}

// constant is a host that is one object in a Runtime, however often a script gets it, so
// that == works as it does for an enum in Java.
type constant interface{ constant() string }

// constantsKey is where the global object keeps those objects.
var constantsKey = goja.NewSymbol("constants")

func constantsOf(vm *goja.Runtime) map[string]*goja.Object {
	global := vm.GlobalObject()
	if kept := global.GetSymbol(constantsKey); kept != nil {
		return *kept.Export().(*map[string]*goja.Object)
	}
	all := map[string]*goja.Object{}
	_ = global.DefineDataPropertySymbol(constantsKey, vm.ToValue(&all), goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_FALSE)
	return all
}

// extend adds the entries of other, replacing those with the same name.
func (m methods) extend(other methods) methods {
	for name, overloads := range other {
		m[name] = overloads
	}
	return m
}

// toValue is vm.ToValue that also understands methods, where nil is null.
func toValue(vm *goja.Runtime, value any) goja.Value {
	switch v := value.(type) {
	case methods:
		if v == nil {
			return goja.Null()
		}
		return bind(vm, v)
	case handle:
		if v.methods == nil {
			return goja.Null()
		}
		var all map[string]*goja.Object
		one, isConstant := v.host.(constant)
		if isConstant {
			all = constantsOf(vm)
			if object := all[one.constant()]; object != nil {
				return object
			}
		}
		object := bind(vm, v.methods)
		_ = object.DefineDataPropertySymbol(hostKey, vm.ToValue(&v.host), goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_FALSE)
		if isConstant {
			all[one.constant()] = object
		}
		return object
	case list:
		items := []any(v)
		ref := listRef{&items}
		obj := toValue(vm, ref.handle()).(*goja.Object)
		// Add stream() method with access to the runtime.
		_ = obj.Set("stream", func(goja.FunctionCall) goja.Value {
			return streamObject(vm, items)
		})
		return obj
	case array:
		values := make([]any, len(v))
		for i, item := range v {
			values[i] = toValue(vm, item)
		}
		return vm.NewArray(values...)
	case *string:
		if v == nil {
			return goja.Null()
		}
		return vm.ToValue(*v)
	case *int32:
		if v == nil {
			return goja.Null()
		}
		return vm.ToValue(*v)
	}
	return vm.ToValue(value)
}

func bind(vm *goja.Runtime, m methods) *goja.Object {
	object := vm.NewObject()
	bindTo(vm, object, m)
	return object
}

func bindTo(vm *goja.Runtime, object *goja.Object, m methods) {
	for name, overloads := range m {
		if get, ok := overloads[0].(property); ok {
			getter := vm.ToValue(func(goja.FunctionCall) goja.Value { return toValue(vm, get()) })
			_ = object.DefineAccessorProperty(name, getter, nil, goja.FLAG_FALSE, goja.FLAG_TRUE)
			continue
		}
		// Set fails only on a frozen object or a setter that throws.
		_ = object.Set(name, func(call goja.FunctionCall) goja.Value {
			for _, overload := range overloads {
				fn := reflect.ValueOf(overload)
				if args, ok := convertArgs(vm, fn.Type(), call.Arguments); ok {
					return callHost(vm, name, fn, args)
				}
			}
			panic(vm.NewTypeError("%s: no overload takes the arguments %v", name, call.Arguments))
		})
	}
}

// callHost turns a panic into a script exception, which is what GraalJS does with an
// exception thrown by a Java method.
func callHost(vm *goja.Runtime, name string, fn reflect.Value, args []reflect.Value) goja.Value {
	results, err := callRecovered(fn, args)
	if err != nil {
		panic(vm.NewGoError(fmt.Errorf("%s: %w", name, err)))
	}
	if len(results) == 0 {
		return goja.Undefined()
	}
	return toValue(vm, results[0].Interface())
}

func callRecovered(fn reflect.Value, args []reflect.Value) (results []reflect.Value, err error) {
	defer func() {
		if x := recover(); x != nil {
			err = fmt.Errorf("panic: %v", x)
		}
	}()
	return fn.Call(args), nil
}

func convertArgs(vm *goja.Runtime, fn reflect.Type, args []goja.Value) ([]reflect.Value, bool) {
	if fn.NumIn() != len(args) {
		return nil, false
	}
	converted := make([]reflect.Value, len(args))
	for i, arg := range args {
		v, ok := convertArg(vm, fn.In(i), arg)
		if !ok {
			return nil, false
		}
		converted[i] = v
	}
	return converted, true
}

func convertArg(vm *goja.Runtime, t reflect.Type, arg goja.Value) (reflect.Value, bool) {
	v := reflect.New(t).Elem()
	if t == reflect.TypeOf(list(nil)) { // a java.util.List that a method returned
		object, ok := arg.(*goja.Object)
		if !ok {
			return v, false
		}
		hidden := object.GetSymbol(hostKey)
		if hidden == nil {
			return v, false
		}
		var all list
		switch host := (*hidden.Export().(*any)).(type) {
		case list:
			all = host
		case listRef: // with what scripts have added to it since
			all = *host.items
		default:
			return v, false
		}
		v.Set(reflect.ValueOf(all))
		return v, true
	}
	switch t.Kind() {
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if !goja.IsNumber(arg) {
			return v, false
		}
		f := arg.ToFloat()
		// A long is at most 2^63-1, and float64(1<<63) is the first value past it.
		if f != math.Trunc(f) || f < -(1<<63) || f >= 1<<63 || v.OverflowInt(int64(f)) {
			return v, false
		}
		v.SetInt(int64(f))
	case reflect.Float64:
		if !goja.IsNumber(arg) {
			return v, false
		}
		v.SetFloat(arg.ToFloat())
	case reflect.Bool:
		b, ok := arg.Export().(bool)
		if !ok {
			return v, false
		}
		v.SetBool(b)
	case reflect.String:
		if !goja.IsString(arg) {
			return v, false
		}
		v.SetString(arg.String())
	case reflect.Pointer:
		if goja.IsNull(arg) || goja.IsUndefined(arg) {
			return v, true
		}
		elem, ok := convertArg(vm, t.Elem(), arg)
		if !ok {
			return v, false
		}
		v.Set(reflect.New(t.Elem()))
		v.Elem().Set(elem)
	case reflect.Slice:
		array, ok := arg.(*goja.Object)
		if !ok || array.ClassName() != "Array" {
			return v, false
		}
		n := int(array.Get("length").ToInteger())
		v.Set(reflect.MakeSlice(t, n, n))
		for i := range n {
			item := array.Get(fmt.Sprint(i))
			if item == nil {
				return v, false
			}
			elem, ok := convertArg(vm, t.Elem(), item)
			if !ok {
				return v, false
			}
			v.Index(i).Set(elem)
		}
	case reflect.Struct:
		if goja.IsNull(arg) || goja.IsUndefined(arg) {
			return v, true
		}
		object, ok := arg.(*goja.Object)
		if !ok {
			return v, false
		}
		hidden := object.GetSymbol(hostKey)
		if hidden == nil {
			return v, false
		}
		host := reflect.ValueOf(*hidden.Export().(*any))
		if host.Type() != t {
			return v, false
		}
		v.Set(host)
	case reflect.Interface: // any: the value as Go has it, nil for null and undefined
		if x := arg.Export(); x != nil && t.NumMethod() == 0 {
			v.Set(reflect.ValueOf(x))
		}
	default:
		panic(fmt.Sprintf("script: unsupported parameter type %s", t))
	}
	return v, true
}

// streamObject creates a goja object that implements the Java Stream API over items.
// It is a chainable shim: filter returns a new stream, toList/count/forEach end it.
func streamObject(vm *goja.Runtime, items []any) *goja.Object {
	obj := vm.NewObject()
	// Copy the items so each filter creates a new snapshot.
	_ = obj.Set("filter", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) < 1 {
			panic(vm.NewTypeError("filter requires a predicate function"))
		}
		pred, ok := goja.AssertFunction(call.Arguments[0])
		if !ok {
			panic(vm.NewTypeError("filter: argument is not a function"))
		}
		var filtered []any
		for _, item := range items {
			result, err := pred(goja.Undefined(), toValue(vm, item))
			if err != nil {
				panic(vm.NewGoError(err))
			}
			if result.ToBoolean() {
				filtered = append(filtered, item)
			}
		}
		return streamObject(vm, filtered)
	})
	_ = obj.Set("allMatch", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) < 1 {
			panic(vm.NewTypeError("allMatch requires a predicate function"))
		}
		pred, ok := goja.AssertFunction(call.Arguments[0])
		if !ok {
			panic(vm.NewTypeError("allMatch: argument is not a function"))
		}
		for _, item := range items {
			result, err := pred(goja.Undefined(), toValue(vm, item))
			if err != nil {
				panic(vm.NewGoError(err))
			}
			if !result.ToBoolean() {
				return vm.ToValue(false)
			}
		}
		return vm.ToValue(true)
	})
	_ = obj.Set("noneMatch", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) < 1 {
			panic(vm.NewTypeError("noneMatch requires a predicate function"))
		}
		pred, ok := goja.AssertFunction(call.Arguments[0])
		if !ok {
			panic(vm.NewTypeError("noneMatch: argument is not a function"))
		}
		for _, item := range items {
			result, err := pred(goja.Undefined(), toValue(vm, item))
			if err != nil {
				panic(vm.NewGoError(err))
			}
			if result.ToBoolean() {
				return vm.ToValue(false)
			}
		}
		return vm.ToValue(true)
	})
	_ = obj.Set("anyMatch", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) < 1 {
			panic(vm.NewTypeError("anyMatch requires a predicate function"))
		}
		pred, ok := goja.AssertFunction(call.Arguments[0])
		if !ok {
			panic(vm.NewTypeError("anyMatch: argument is not a function"))
		}
		for _, item := range items {
			result, err := pred(goja.Undefined(), toValue(vm, item))
			if err != nil {
				panic(vm.NewGoError(err))
			}
			if result.ToBoolean() {
				return vm.ToValue(true)
			}
		}
		return vm.ToValue(false)
	})
	_ = obj.Set("toList", func(goja.FunctionCall) goja.Value {
		return toValue(vm, list(items))
	})
	_ = obj.Set("count", func(goja.FunctionCall) goja.Value {
		return vm.ToValue(int64(len(items)))
	})
	_ = obj.Set("forEach", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) < 1 {
			panic(vm.NewTypeError("forEach requires a function"))
		}
		action, ok := goja.AssertFunction(call.Arguments[0])
		if !ok {
			panic(vm.NewTypeError("forEach: argument is not a function"))
		}
		for _, item := range items {
			if _, err := action(goja.Undefined(), toValue(vm, item)); err != nil {
				panic(vm.NewGoError(err))
			}
		}
		return goja.Undefined()
	})
	return obj
}
