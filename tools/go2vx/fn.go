package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/packages"
)

// fctx is the state of the translation of one function body.
type fctx struct {
	t      *Tr
	in     *inst
	pkg    *packages.Package
	env    map[*types.TypeParam]types.Type
	an     *analysis
	names  map[types.Object]string
	used   map[string]int
	w      *strings.Builder
	depth  int
	params []types.Type
	result *types.Tuple // with types substituted
	named  []types.Object
	defers bool
	jumps  bool // uses brk_
	parent *fctx
	base   string
	lits   *int
	tmps   int
	caps   []types.Object
	capSet map[types.Object]bool
	owned  map[types.Object]bool

	targets []*target
	loops   []*vloop
	rng     *rangeBody
	wraps   map[string]string
	retVars []*types.Var
}

// target is a statement that break or continue can name.
type target struct {
	label  string
	isLoop bool
	loop   *vloop // the Vx loop to break from
	post   func()
	stmt   ast.Stmt
	gotos  bool // a label that only a goto names
}

type vloop struct{ pending []jump }

type jump struct {
	tgt  *target
	cont bool
}

// rangeBody is set in a closure that is the body of a loop over an iterator function.
type rangeBody struct {
	outer   *fctx
	flagVar *types.Var
	label   string
	keys    []string
	codes   []func()
}

type analysis struct {
	assigned map[types.Object]bool
	addr     map[types.Object]bool
	captured map[types.Object]bool
	declIn   map[types.Object]ast.Node
	rangeFn  map[*ast.RangeStmt]bool
}

func rootVar(info *types.Info, e ast.Expr) types.Object {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.Ident:
			o := info.Uses[x]
			if o == nil {
				o = info.Defs[x]
			}
			if v, ok := o.(*types.Var); ok && !v.IsField() {
				return v
			}
			return nil
		case *ast.SelectorExpr:
			s := info.Selections[x]
			if s == nil || s.Indirect() {
				return nil
			}
			if _, ok := under(info.TypeOf(x.X)).(*types.Pointer); ok {
				return nil
			}
			e = x.X
		case *ast.IndexExpr:
			if _, ok := under(info.TypeOf(x.X)).(*types.Array); !ok {
				return nil
			}
			e = x.X
		default:
			return nil
		}
	}
}

// analyze finds the variables that need an address: those whose address the function takes, and
// those that a closure shares and that change.
func (f *fctx) analyze(root ast.Node) *analysis {
	a := &analysis{map[types.Object]bool{}, map[types.Object]bool{}, map[types.Object]bool{}, map[types.Object]ast.Node{}, map[*ast.RangeStmt]bool{}}
	info := f.pkg.TypesInfo
	var stack []ast.Node // enclosing closures
	stack = append(stack, root)
	assign := func(e ast.Expr) {
		if o := rootVar(info, e); o != nil {
			a.assigned[o] = true
		}
	}
	takeAddr := func(e ast.Expr) {
		if o := rootVar(info, e); o != nil {
			a.addr[o] = true
		}
	}
	var walk func(n ast.Node)
	visit := func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			stack = append(stack, x)
			for _, fl := range []*ast.FieldList{x.Type.Params, x.Type.Results} {
				if fl != nil {
					walk(fl)
				}
			}
			walk(x.Body)
			stack = stack[:len(stack)-1]
			return false
		case *ast.RangeStmt:
			tx := f.typeOf(x.X)
			if x.Tok == token.ASSIGN {
				if x.Key != nil {
					assign(x.Key)
				}
				if x.Value != nil {
					assign(x.Value)
				}
			}
			if _, ok := under(tx).(*types.Signature); ok {
				a.rangeFn[x] = true
				walk(x.X)
				stack = append(stack, x)
				if x.Key != nil {
					walk(x.Key)
				}
				if x.Value != nil {
					walk(x.Value)
				}
				walk(x.Body)
				stack = stack[:len(stack)-1]
				return false
			}
			if _, ok := under(tx).(*types.Array); ok {
				takeAddr(x.X)
			}
		case *ast.AssignStmt:
			for _, l := range x.Lhs {
				if x.Tok == token.DEFINE {
					if id, ok := l.(*ast.Ident); ok && info.Defs[id] != nil {
						continue
					}
				}
				assign(l)
			}
		case *ast.IncDecStmt:
			assign(x.X)
		case *ast.UnaryExpr:
			if x.Op == token.AND {
				takeAddr(x.X)
			}
		case *ast.SliceExpr:
			if _, ok := under(f.typeOf(x.X)).(*types.Array); ok {
				takeAddr(x.X)
			}
		case *ast.IndexExpr:
			if tv, ok := info.Types[x.X]; ok && tv.IsValue() {
				if _, ok := under(f.typeOf(x.X)).(*types.Array); ok {
					takeAddr(x.X)
				}
			}
		case *ast.SelectorExpr:
			if s := info.Selections[x]; s != nil && s.Kind() == types.MethodVal {
				rt := f.typeOf(x.X)
				if _, ok := under(rt).(*types.Pointer); !ok {
					obj, idx, _ := types.LookupFieldOrMethod(rt, true, f.pkg.Types, x.Sel.Name)
					if m, ok := obj.(*types.Func); ok {
						if r := m.Signature().Recv(); r != nil {
							if _, ok := r.Type().(*types.Pointer); ok && !pathHasPtr(rt, idx) {
								takeAddr(x.X)
							}
						}
					}
				}
			}
		case *ast.Ident:
			if o := info.Defs[x]; o != nil {
				if _, ok := o.(*types.Var); ok {
					a.declIn[o] = stack[len(stack)-1]
				}
			} else if o, ok := info.Uses[x].(*types.Var); ok {
				if d, ok := a.declIn[o]; ok && d != stack[len(stack)-1] {
					a.captured[o] = true
				}
			}
		case *ast.CaseClause:
			if o := info.Implicits[x]; o != nil {
				a.declIn[o] = stack[len(stack)-1]
			}
		}
		return true
	}
	walk = func(n ast.Node) { ast.Inspect(n, visit) }
	walk(root)
	return a
}

// pathHasPtr says whether the embedded fields on the way to a method include a pointer.
func pathHasPtr(ty types.Type, idx []int) bool {
	for _, i := range idx[:len(idx)-1] {
		if e, ok := ptrElem(ty); ok {
			ty = e
		}
		st, ok := under(ty).(*types.Struct)
		if !ok {
			return false
		}
		ty = st.Field(i).Type()
		if _, ok := under(ty).(*types.Pointer); ok {
			return true
		}
	}
	return false
}

func (f *fctx) isCell(o types.Object) bool {
	return f.an.addr[o] || (f.an.captured[o] && f.an.assigned[o])
}

func (f *fctx) onHeap(o types.Object) bool {
	if len(f.t.heap) == 0 {
		return true
	}
	p := f.t.fset.Position(o.Pos())
	return f.t.heap[fmt.Sprintf("%s:%d:%s", p.Filename, p.Line, o.Name())]
}

func (f *fctx) line(format string, a ...any) {
	s := format
	if len(a) > 0 {
		s = fmt.Sprintf(format, a...)
	}
	for range f.depth {
		f.w.WriteString("  ")
	}
	f.w.WriteString(s)
	f.w.WriteByte('\n')
}

// capture runs g and gives the lines it wrote instead of writing them.
func (f *fctx) capture(g func()) string {
	old := f.w
	f.w = &strings.Builder{}
	g()
	s := f.w.String()
	f.w = old
	return s
}

func (f *fctx) root() *fctx {
	for f.parent != nil {
		f = f.parent
	}
	return f
}

func (f *fctx) tmp(prefix string) string {
	r := f.root()
	r.tmps++
	return fmt.Sprintf("%s%d_", prefix, r.tmps)
}

func (f *fctx) typeOf(e ast.Expr) types.Type {
	ty := f.pkg.TypesInfo.TypeOf(e)
	if ty == nil {
		if id, ok := e.(*ast.Ident); ok {
			if o := f.pkg.TypesInfo.ObjectOf(id); o != nil {
				ty = o.Type()
			}
		}
	}
	if ty == nil {
		f.t.fail(e.Pos(), "expression with no type")
		return types.Typ[types.Int]
	}
	return f.t.subst(ty, f.env)
}

func (f *fctx) sub(ty types.Type) types.Type { return f.t.subst(ty, f.env) }

// declare gives a local variable its Vx name.
func (f *fctx) declare(o types.Object) string {
	r := f.root()
	n := ident(o.Name())
	if n == "_" {
		return f.tmp("u")
	}
	k := r.used[n]
	r.used[n] = k + 1
	if k > 0 {
		n = fmt.Sprintf("%s_%d", n, k)
		for r.used[n] > 0 {
			k++
			n = fmt.Sprintf("%s_%d", ident(o.Name()), k)
		}
		r.used[n] = 1
	}
	f.names[o] = n
	f.owned[o] = true
	return n
}

func (f *fctx) lookup(o types.Object) (string, bool) {
	if n, ok := f.names[o]; ok {
		return n, true
	}
	if f.parent != nil {
		n, ok := f.parent.lookup(o)
		if ok {
			if !f.capSet[o] {
				f.capSet[o] = true
				f.caps = append(f.caps, o)
			}
			return n, true
		}
	}
	return "", false
}

// define writes the declaration of a local variable with a value.
func (f *fctx) define(o types.Object, val string) {
	ty := f.sub(o.Type())
	vt := f.t.vt(ty)
	if f.t.hoisted[o] {
		f.set(f.varPlace(o), val, ty)
		return
	}
	n := f.declare(o)
	if !f.isCell(o) {
		m := ""
		if f.an.assigned[o] {
			m = "mut "
		}
		f.line("let %s%s : %s = %s;", m, n, vt, val)
		return
	}
	if f.onHeap(o) {
		if strings.HasPrefix(val, "zero<") || strings.HasPrefix(val, "null_mut<") {
			f.line("let %s = new_<%s>();", n, vt)
		} else {
			f.line("let %s = box_<%s>(%s);", n, vt, val)
		}
		return
	}
	f.line("let mut %s__v : %s = %s;", n, vt, val)
	f.line("let %s = &mut %s__v as *mut %s;", n, n, vt)
}

func (t *Tr) need(fn *types.Func, recvT, args []types.Type, via string) string {
	if r, ok := replaceFn[fn.FullName()]; ok && t.pkgs[t.std+"/sys"] != nil {
		fn = t.pkgs[t.std+"/sys"].Types.Scope().Lookup(r).(*types.Func)
	}
	fn = t.canonObj(fn).(*types.Func).Origin()
	key := fn.FullName()
	if fn.Pkg() != nil && fn.Name() == "init" || fn.Name() == "_" {
		key += fmt.Sprint(fn.Pos())
	}
	for _, a := range recvT {
		key += "|" + t.mangle(a)
	}
	for _, a := range args {
		key += "/" + t.mangle(a)
	}
	if in, ok := t.insts[key]; ok {
		return in.name
	}
	if n, ok := intrinsics[fn.FullName()]; ok {
		if n[0] == '~' {
			n = n[1:]
		} else if len(args) > 0 {
			var p []string
			for _, a := range args {
				p = append(p, t.vt(a))
			}
			n += "<" + strings.Join(p, ", ") + ">"
		}
		t.insts[key] = &inst{name: n}
		return n
	}
	if d := t.decls[fn]; d != nil && d.decl.Body == nil && fn.Pkg().Path() == t.std+"/sys" {
		n := "sys" + snake(fn.Name())
		t.insts[key] = &inst{name: n}
		return n
	}
	if fn.Pkg() != nil && fn.Pkg().Path() == "math" && strings.HasPrefix(fn.Name(), "arch") {
		// The version in Go of a function that is in assembly on this machine.
		if o, ok := fn.Pkg().Scope().Lookup(strings.ToLower(fn.Name()[4:])).(*types.Func); ok {
			return t.need(o, nil, nil, via)
		}
	}
	missing := ""
	if d := t.decls[fn]; fn.Pkg() != nil && forbidden(fn.Pkg().Path()) {
		missing = "needs a replacement"
	} else if d == nil || d.decl.Body == nil {
		missing = "function without a body"
	}
	name := ""
	if fn.Pkg() != nil {
		name = t.pkgName(fn.Pkg().Path()) + "_"
	}
	sig := fn.Signature()
	if r := sig.Recv(); r != nil {
		rt := types.Unalias(r.Type())
		if p, ok := rt.(*types.Pointer); ok {
			rt = types.Unalias(p.Elem())
		}
		if n, ok := rt.(*types.Named); ok {
			name += n.Obj().Name() + "_"
		}
	}
	name += ident(fn.Name())
	for _, a := range append(append([]types.Type{}, recvT...), args...) {
		name += "__" + t.mangle(a)
	}
	if len(name) > 150 {
		name = name[:120] + "_" + hash(name)
	}
	if t.byName[name] != nil {
		name += "_" + hash(key)
	}
	d := t.decls[fn]
	in := &inst{fn: fn, recvT: recvT, args: args, name: name, via: via, calls: map[string]bool{}}
	t.insts[key] = in
	t.byName[name] = in
	if missing != "" {
		t.fail(fn.Pos(), "%s: %s (from %s)", missing, fn.FullName(), t.chain(via))
		t.stub(in, sig)
		return in.name
	}
	in.decl, in.pkg = d.decl, d.pkg
	in.env = map[*types.TypeParam]types.Type{}
	if tp := sig.RecvTypeParams(); tp != nil {
		if tp.Len() != len(recvT) {
			t.fail(fn.Pos(), "type arguments of %s (from %s)", fn.FullName(), via)
			return in.name
		}
		for i := range tp.Len() {
			in.env[tp.At(i)] = recvT[i]
		}
	}
	if tp := sig.TypeParams(); tp != nil {
		for i := range tp.Len() {
			in.env[tp.At(i)] = args[i]
		}
	}
	t.order = append(t.order, in)
	t.queue = append(t.queue, in)
	return name
}

// chain tells how the program reaches a function.
func (t *Tr) chain(via string) string {
	s := via
	for range 6 {
		in := t.byName[via]
		if in == nil || in.via == "" {
			break
		}
		via = in.via
		s += " < " + via
	}
	return s
}

// stub makes a function that ends the program, in place of one that is not translated.
func (t *Tr) stub(in *inst, sig *types.Signature) {
	env := map[*types.TypeParam]types.Type{}
	if tp := sig.RecvTypeParams(); tp != nil {
		for i := range min(tp.Len(), len(in.recvT)) {
			env[tp.At(i)] = in.recvT[i]
		}
	}
	if tp := sig.TypeParams(); tp != nil {
		for i := range tp.Len() {
			env[tp.At(i)] = in.args[i]
		}
	}
	var p []string
	if r := sig.Recv(); r != nil {
		p = append(p, "p0 : "+t.vt(t.subst(r.Type(), env)))
	}
	for i := range sig.Params().Len() {
		p = append(p, fmt.Sprintf("p%d : %s", len(p), t.vt(t.subst(sig.Params().At(i).Type(), env))))
	}
	in.pkg = t.pkgs[in.fn.Pkg().Path()]
	in.declStr = fmt.Sprintf("%s(%s) -> %s", in.name, strings.Join(p, ", "), t.vt(t.subst(sig.Results(), env)))
	in.text = "FN " + in.declStr + " { unsafe {\n  unsupported_()\n} }\n"
	t.order = append(t.order, in)
}

func (t *Tr) newCtx(in *inst, pkg *packages.Package, env map[*types.TypeParam]types.Type) *fctx {
	n := 0
	return &fctx{t: t, in: in, pkg: pkg, env: env, names: map[types.Object]string{}, used: map[string]int{}, w: &strings.Builder{},
		lits: &n, capSet: map[types.Object]bool{}, owned: map[types.Object]bool{}, base: in.name, depth: 1, wraps: map[string]string{}}
}

func (t *Tr) translate(in *inst) {
	t.cur = in.name
	f := t.newCtx(in, in.pkg, in.env)
	f.an = f.analyze(in.decl)
	sig := in.fn.Signature()
	var params []string
	var vars []*types.Var
	if r := sig.Recv(); r != nil {
		vars = append(vars, r)
	}
	for i := range sig.Params().Len() {
		vars = append(vars, sig.Params().At(i))
	}
	body := f.capture(func() {
		params = f.paramList(vars)
		f.body(sig.Results(), in.decl.Body)
	})
	ret := t.vt(f.result)
	in.declStr = fmt.Sprintf("%s(%s) -> %s", in.name, strings.Join(f.plainParams(vars), ", "), ret)
	var b strings.Builder
	if d := in.decl.Doc; d != nil {
		for _, c := range strings.Split(strings.TrimRight(d.Text(), "\n"), "\n") {
			b.WriteString(strings.TrimRight("/// "+c, " ") + "\n")
		}
	}
	fmt.Fprintf(&b, "FN %s(%s) -> %s { unsafe {\n%s} }\n", in.name, strings.Join(params, ", "), ret, body)
	in.text = b.String()
}

func (f *fctx) plainParams(vars []*types.Var) []string {
	var r []string
	for i, v := range vars {
		r = append(r, fmt.Sprintf("p%d : %s", i, f.t.vt(f.sub(v.Type()))))
	}
	return r
}

// paramList names the parameters, and copies those that need an address.
func (f *fctx) paramList(vars []*types.Var) []string {
	var r []string
	for _, v := range vars {
		vt := f.t.vt(f.sub(v.Type()))
		if v.Name() == "" || v.Name() == "_" {
			r = append(r, fmt.Sprintf("%s : %s", f.tmp("u"), vt))
			continue
		}
		if f.isCell(v) || f.an.assigned[v] {
			// vxc 0.0.7 makes wrong code for a parameter that is a pointer and changes in a loop, so
			// the variable is a copy.
			p := f.tmp("p")
			r = append(r, fmt.Sprintf("%s : %s", p, vt))
			f.define(v, p)
			continue
		}
		r = append(r, fmt.Sprintf("%s : %s", f.declare(v), vt))
	}
	return r
}

func (f *fctx) body(results *types.Tuple, body *ast.BlockStmt) {
	f.result = f.sub(results).(*types.Tuple)
	for i := range results.Len() {
		v := results.At(i)
		if v.Name() != "" {
			if v.Name() == "_" {
				v2 := types.NewVar(v.Pos(), v.Pkg(), "blank", v.Type())
				f.an.assigned[v2] = true
				f.define(v2, f.t.zeroOf(f.result.At(i).Type()))
				f.named = append(f.named, v2)
				continue
			}
			f.an.assigned[v] = true
			f.define(v, f.t.zeroOf(f.result.At(i).Type()))
			f.named = append(f.named, v)
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.DeferStmt:
			if !f.isNoopCall(x.Call) {
				f.defers = true
			}
		}
		return true
	})
	text := f.capture(func() {
		f.block(body.List)
		f.finish(body.List)
	})
	if f.defers {
		f.line("let mut defers__v : *mut Defer = null_mut<Defer>();")
		f.line("let defers_ = &mut defers__v as *mut *mut Defer;")
	}
	if f.jumps {
		f.line("let mut brk_ : i64 = 0i64;")
	}
	for i, v := range f.retVars {
		vt := f.t.vt(f.result.At(i).Type())
		f.line("let %s = new_<%s>();", f.names[v], vt)
	}
	f.w.WriteString(text)
}

// finish ends a body whose last statement is not a return.
func (f *fctx) finish(list []ast.Stmt) {
	if len(list) > 0 {
		if _, ok := list[len(list)-1].(*ast.ReturnStmt); ok {
			return
		}
	}
	if f.result.Len() == 0 {
		if f.defers {
			f.line("defer_run(defers_);")
		}
		return
	}
	f.line("unreachable_()")
}

// ret writes the return of a function, after its deferred calls.
func (f *fctx) ret(vals []string) {
	if len(f.named) > 0 && (f.defers || vals == nil) {
		if vals != nil {
			if len(vals) == 1 {
				f.line("%s = %s;", f.varPlace(f.named[0]), vals[0])
			} else {
				var ts []string
				for _, v := range vals {
					n := f.tmp("r")
					f.line("let %s = %s;", n, v)
					ts = append(ts, n)
				}
				for i, v := range ts {
					f.line("%s = %s;", f.varPlace(f.named[i]), v)
				}
			}
		}
		if f.defers {
			f.line("defer_run(defers_);")
		}
		vals = nil
		for _, o := range f.named {
			vals = append(vals, f.varPlace(o))
		}
	} else if f.defers {
		for i, v := range vals {
			n := f.tmp("r")
			f.line("let %s : %s = %s;", n, f.t.vt(f.result.At(i).Type()), v)
			vals[i] = n
		}
		f.line("defer_run(defers_);")
	}
	switch len(vals) {
	case 0:
		f.line("return;")
	case 1:
		f.line("return %s;", vals[0])
	default:
		f.line("return %s;", pack(vals))
	}
}

// varPlace gives the place of a local variable.
func (f *fctx) varPlace(o types.Object) string {
	n, ok := f.lookup(o)
	if !ok {
		return f.t.fail(o.Pos(), "variable %s is not declared", o.Name())
	}
	if f.isCell(o) {
		return "*" + n
	}
	return n
}

func snake(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('_')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}
