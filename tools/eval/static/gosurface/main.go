// Command gosurface writes what every function of the Go server calls and names, the
// counterpart of JavaSurface.java.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

type fn struct {
	ID     string   `json:"id"`
	File   string   `json:"file"`
	Start  int      `json:"start"`
	End    int      `json:"end"`
	Calls  []string `json:"calls"`
	Nums   []string `json:"nums"`
	Strs   []string `json:"strs"`
	Send   []string `json:"send"`
	Recv   []string `json:"recv"`
	Config []string `json:"config"`
}

type out struct {
	Funcs   map[string]*fn      `json:"funcs"`
	Opcodes map[string][]string `json:"opcodes"` // recv opcode -> what its case or map entry refers to
	Cases   map[string][]string `json:"cases"`   // recv opcode -> where it is dispatched
}

type set map[string]bool

func (s set) list() []string {
	l := make([]string, 0, len(s))
	for k := range s {
		l = append(l, k)
	}
	sort.Strings(l)
	return l
}

type builder struct{ calls, nums, strs, send, recv, config set }

func newBuilder() *builder { return &builder{set{}, set{}, set{}, set{}, set{}, set{}} }

func funcID(f *types.Func) string {
	f = f.Origin()
	if f.Pkg() == nil {
		return f.Name()
	}
	p := f.Pkg().Path()
	p = strings.TrimPrefix(p, "github.com/dtmirizzi/voyage-go/")
	sig := f.Type().(*types.Signature)
	if r := sig.Recv(); r != nil {
		t := r.Type()
		if ptr, ok := t.(*types.Pointer); ok {
			t = ptr.Elem()
		}
		if n, ok := t.(*types.Named); ok {
			return p + "." + n.Obj().Name() + "." + f.Name()
		}
		return p + ".?." + f.Name()
	}
	return p + "." + f.Name()
}

func main() {
	root, err := filepath.Abs(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	fset := token.NewFileSet()
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes |
			packages.NeedTypesInfo | packages.NeedImports | packages.NeedDeps,
		Dir: root, Fset: fset,
	}
	pkgs, err := packages.Load(cfg, "./cmd/...", "./internal/...")
	if err != nil {
		log.Fatal(err)
	}
	var keep []*packages.Package
	for _, p := range pkgs {
		if len(p.Errors) > 0 {
			log.Fatal(p.Errors)
		}
		// test support and the parity tests are not the server
		if strings.Contains(p.PkgPath, "testclient") || strings.Contains(p.PkgPath, "loadgen") || strings.Contains(p.PkgPath, "parity") {
			continue
		}
		keep = append(keep, p)
	}
	res := out{Funcs: map[string]*fn{}, Opcodes: map[string][]string{}, Cases: map[string][]string{}}
	// every named type, for calls through interfaces
	var named []*types.Named
	for _, p := range keep {
		for _, name := range p.Types.Scope().Names() {
			if tn, ok := p.Types.Scope().Lookup(name).(*types.TypeName); ok {
				if n, ok := tn.Type().(*types.Named); ok && !types.IsInterface(n) && n.TypeParams().Len() == 0 {
					named = append(named, n)
				}
			}
		}
	}
	impls := map[*types.Func][]string{}
	implsOf := func(f *types.Func, iface *types.Interface) []string {
		if l, ok := impls[f]; ok {
			return l
		}
		var l []string
		for _, n := range named {
			var t types.Type = types.NewPointer(n)
			if !types.Implements(t, iface) {
				continue
			}
			obj, _, _ := types.LookupFieldOrMethod(t, true, f.Pkg(), f.Name())
			if m, ok := obj.(*types.Func); ok {
				l = append(l, funcID(m))
			}
		}
		impls[f] = l
		return l
	}
	for _, p := range keep {
		info := p.TypesInfo
		var visit func(b *builder, n ast.Node)
		visit = func(b *builder, n ast.Node) {
			ast.Inspect(n, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.BasicLit:
					if tv, ok := info.Types[x]; ok && tv.Value != nil {
						addConst(b, tv.Value)
					}
				case *ast.Ident:
					switch o := info.Uses[x].(type) {
					case *types.Func:
						if o.Pkg() == nil || !strings.HasPrefix(o.Pkg().Path(), "github.com/dtmirizzi/voyage-go") {
							return true
						}
						sig := o.Type().(*types.Signature)
						if r := sig.Recv(); r != nil {
							if it, ok := r.Type().Underlying().(*types.Interface); ok {
								for _, id := range implsOf(o, it) {
									b.calls[id] = true
								}
								return true
							}
						}
						b.calls[funcID(o)] = true
					case *types.Const:
						name := o.Name()
						if o.Pkg() != nil && strings.HasSuffix(o.Pkg().Path(), "net/opcodes") {
							if s, ok := strings.CutPrefix(name, "Send_"); ok {
								b.send[s] = true
								return true
							}
							if s, ok := strings.CutPrefix(name, "Recv_"); ok {
								b.recv[s] = true
								return true
							}
						}
						addConst(b, o.Val())
					case *types.Var:
						if o.IsField() && o.Pkg() != nil && strings.HasSuffix(o.Pkg().Path(), "internal/config") {
							b.config[o.Name()] = true
						}
						// a package variable's initialiser belongs to what reads it
						if o.Pkg() != nil && o.Parent() == o.Pkg().Scope() && strings.HasPrefix(o.Pkg().Path(), "github.com/dtmirizzi") {
							b.calls[strings.TrimPrefix(o.Pkg().Path(), "github.com/dtmirizzi/voyage-go/")+".var."+o.Name()] = true
						}
					}
				}
				return true
			})
		}
		record := func(id string, node ast.Node) {
			b := newBuilder()
			visit(b, node)
			pos, end := fset.Position(node.Pos()), fset.Position(node.End())
			rel, _ := filepath.Rel(root, pos.Filename)
			f := &fn{ID: id, File: rel, Start: pos.Line, End: end.Line, Calls: b.calls.list(), Nums: b.nums.list(),
				Strs: b.strs.list(), Send: b.send.list(), Recv: b.recv.list(), Config: b.config.list()}
			for n := 1; res.Funcs[f.ID] != nil; n++ {
				f.ID = fmt.Sprintf("%s~%d", id, n)
			}
			res.Funcs[f.ID] = f
		}
		pkg := strings.TrimPrefix(p.PkgPath, "github.com/dtmirizzi/voyage-go/")
		for _, file := range p.Syntax {
			if strings.HasSuffix(fset.Position(file.Pos()).Filename, "_test.go") {
				continue
			}
			for _, d := range file.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					if o, ok := info.Defs[d.Name].(*types.Func); ok {
						record(funcID(o), d)
					}
				case *ast.GenDecl:
					if d.Tok != token.VAR {
						continue
					}
					for _, s := range d.Specs {
						vs := s.(*ast.ValueSpec)
						for _, n := range vs.Names {
							record(pkg+".var."+n.Name, vs)
						}
					}
				}
			}
			// where each recv opcode is dispatched
			if strings.HasSuffix(pkg, "net/opcodes") {
				continue
			}
			opOf := func(e ast.Expr) string {
				var id *ast.Ident
				switch x := e.(type) {
				case *ast.SelectorExpr:
					id = x.Sel
				case *ast.Ident:
					id = x
				default:
					return ""
				}
				if c, ok := info.Uses[id].(*types.Const); ok && c.Pkg() != nil && strings.HasSuffix(c.Pkg().Path(), "net/opcodes") {
					if s, ok := strings.CutPrefix(c.Name(), "Recv_"); ok {
						return s
					}
				}
				return ""
			}
			add := func(op string, nodes []ast.Node, at token.Pos) {
				b := newBuilder()
				for _, n := range nodes {
					visit(b, n)
				}
				res.Opcodes[op] = append(res.Opcodes[op], b.calls.list()...)
				pos := fset.Position(at)
				rel, _ := filepath.Rel(root, pos.Filename)
				res.Cases[op] = append(res.Cases[op], fmt.Sprintf("%s:%d", rel, pos.Line))
			}
			ast.Inspect(file, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CaseClause:
					var body []ast.Node
					for _, s := range x.Body {
						body = append(body, s)
					}
					for _, e := range x.List {
						if op := opOf(e); op != "" {
							add(op, body, x.Pos())
						}
					}
				case *ast.KeyValueExpr:
					if op := opOf(x.Key); op != "" {
						add(op, []ast.Node{x.Value}, x.Pos())
					}
				case *ast.BinaryExpr:
					if x.Op == token.EQL || x.Op == token.NEQ {
						if op := opOf(x.Y); op != "" {
							pos := fset.Position(x.Pos())
							rel, _ := filepath.Rel(root, pos.Filename)
							res.Cases[op] = append(res.Cases[op], fmt.Sprintf("%s:%d", rel, pos.Line))
						}
					}
				}
				return true
			})
		}
	}
	f, err := os.Create(os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if err := json.NewEncoder(f).Encode(res); err != nil {
		log.Fatal(err)
	}
}

func addConst(b *builder, v constant.Value) {
	switch v.Kind() {
	case constant.Int:
		b.nums[v.ExactString()] = true
	case constant.String:
		b.strs[constant.StringVal(v)] = true
	case constant.Float:
		if f, ok := constant.Float64Val(v); ok && f == float64(int64(f)) {
			b.nums[fmt.Sprint(int64(f))] = true
		}
	}
}
