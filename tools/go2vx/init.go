package main

import (
	"fmt"
	"go/ast"
	"go/types"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

// initVar translates the initial value of a package variable.
func (t *Tr) initVar(v *types.Var) {
	vi := t.varInits[v]
	if vi == nil || vi.done {
		return
	}
	vi.done = true
	in := &inst{name: t.pkgName(vi.pkg.PkgPath) + "_init_" + ident(vi.lhs[0].Name()), pkg: vi.pkg, isInit: true, calls: map[string]bool{}, pos: vi.lhs[0].Pos()}
	vi.in = in
	t.order = append(t.order, in)
	t.initQueue = append(t.initQueue, vi)
}

func (t *Tr) translateInit(vi *varInit) {
	in := vi.in
	t.cur = in.name
	f := t.newCtx(in, vi.pkg, map[*types.TypeParam]types.Type{})
	f.result = types.NewTuple()
	f.an = f.analyze(vi.rhs)
	body := f.capture(func() {
		if len(vi.lhs) == 1 {
			v := f.conv(vi.rhs, t.subst(vi.lhs[0].Type(), nil))
			f.set(t.global(vi.lhs[0]), v, vi.lhs[0].Type())
			return
		}
		call := f.expr(vi.rhs)
		var names []string
		for range vi.lhs {
			names = append(names, f.tmp("r"))
		}
		f.line("let (%s) = %s;", strings.Join(names, ", "), call)
		for i, v := range vi.lhs {
			if v.Name() != "_" {
				f.line("%s = %s;", t.global(v), names[i])
			}
		}
	})
	in.declStr = in.name + "() -> void"
	in.text = "FN " + in.name + "() -> void { unsafe {\n" + body + "} }\n"
}

// packageOrder lists the packages of the program in the order Go initialises them.
func (t *Tr) packageOrder(root *packages.Package) []*packages.Package {
	var out []*packages.Package
	seen := map[string]bool{}
	var walk func(p *packages.Package)
	walk = func(p *packages.Package) {
		if r, ok := t.replace[p.PkgPath]; ok {
			p = t.pkgs[r]
		}
		if seen[p.PkgPath] {
			return
		}
		seen[p.PkgPath] = true
		var paths []string
		for k := range p.Imports {
			paths = append(paths, k)
		}
		sort.Strings(paths)
		for _, k := range paths {
			walk(p.Imports[k])
		}
		out = append(out, p)
	}
	walk(root)
	return out
}

func skipInit(path string) bool {
	for _, s := range []string{"runtime", "internal/", "unsafe", "reflect", "syscall"} {
		if path == strings.TrimSuffix(s, "/") || strings.HasPrefix(path, s) {
			return true
		}
	}
	return false
}

// needInits asks for the init functions of the packages.
func (t *Tr) needInits(root *packages.Package) {
	for _, p := range t.packageOrder(root) {
		if skipInit(p.PkgPath) {
			continue
		}
		for _, file := range p.Syntax {
			for _, d := range file.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Recv != nil || fd.Name.Name != "init" {
					continue
				}
				fn := p.TypesInfo.Defs[fd.Name].(*types.Func)
				t.inits = append(t.inits, initFn{p.PkgPath, t.need(fn, nil, nil, "init")})
			}
		}
	}
}

type initFn struct{ pkg, name string }

// finishInit writes the function that sets the package variables and runs the init functions.
func (t *Tr) finishInit(root *packages.Package) {
	byPkg := map[string][]*varInit{}
	for _, vi := range t.varInits {
		if vi.done && !vi.listed {
			vi.listed = true
			byPkg[vi.pkg.PkgPath] = append(byPkg[vi.pkg.PkgPath], vi)
		}
	}
	order := t.packageOrder(root)
	have := map[string]bool{}
	for _, p := range order {
		have[p.PkgPath] = true
	}
	// A package that only code of the runtime reaches comes first.
	var first []string
	for path := range byPkg {
		if !have[path] {
			first = append(first, path)
		}
	}
	sort.Strings(first)
	var all []string
	all = append(all, first...)
	for _, p := range order {
		all = append(all, p.PkgPath)
	}
	var calls []string
	for _, path := range all {
		l := byPkg[path]
		sort.Slice(l, func(i, j int) bool { return l[i].seq < l[j].seq })
		for _, vi := range l {
			calls = append(calls, vi.in.name)
		}
		for _, i := range t.inits {
			if i.pkg == path {
				calls = append(calls, i.name)
			}
		}
	}
	var b strings.Builder
	n := 0
	for i := 0; i < len(calls); i += 200 {
		n++
		name := fmt.Sprintf("init_vars_%d", n)
		in := &inst{name: name, isDyn: true, declStr: name + "() -> void"}
		var c strings.Builder
		for _, s := range calls[i:min(i+200, len(calls))] {
			c.WriteString("  " + s + "();\n")
		}
		in.text = "FN " + name + "() -> void { unsafe {\n" + c.String() + "} }\n"
		t.order = append(t.order, in)
		b.WriteString("  " + name + "();\n")
	}
	t.order = append(t.order, &inst{name: "init_vars", isDyn: true, declStr: "init_vars() -> void", text: "FN init_vars() -> void { unsafe {\n" + b.String() + "} }\n"})
}
