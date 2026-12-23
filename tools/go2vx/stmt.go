package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

func (f *fctx) block(list []ast.Stmt) {
	for i, s := range list {
		if l, ok := s.(*ast.LabeledStmt); ok && i > 0 && !isLoop(l.Stmt) {
			f.gotoBlock(list)
			return
		}
	}
	f.plainBlock(list)
}

func (f *fctx) plainBlock(list []ast.Stmt) {
	for _, s := range list {
		f.stmt(s, "")
	}
}

// gotoBlock writes a body whose gotos all jump forward to labels of the body itself. Each label
// ends a loop of one turn, and a goto leaves that loop.
func (f *fctx) gotoBlock(list []ast.Stmt) {
	hasGoto := func(s ast.Stmt) bool {
		r := false
		ast.Inspect(s, func(n ast.Node) bool {
			if b, ok := n.(*ast.BranchStmt); ok && b.Tok == token.GOTO {
				r = true
			}
			return !r
		})
		return r
	}
	first := slices.IndexFunc(list, hasGoto)
	if first < 0 {
		f.plainBlock(list)
		return
	}
	if f.backward(list) {
		f.states(list)
		return
	}
	last := first
	for i, s := range list {
		if l, ok := s.(*ast.LabeledStmt); ok && i > first && !isLoop(l.Stmt) {
			last = i
		}
	}
	if last == first {
		f.plainBlock(list)
		return
	}
	f.plainBlock(list[:first])
	var part func(end int)
	part = func(end int) {
		f.loop("loop", &target{label: list[end].(*ast.LabeledStmt).Label.Name}, func() {
			start := first
			for i := end - 1; i > first; i-- {
				if l, ok := list[i].(*ast.LabeledStmt); ok && !isLoop(l.Stmt) {
					part(i)
					f.stmt(l.Stmt, "")
					start = i + 1
					break
				}
			}
			f.plainBlock(list[start:end])
			f.line("break;")
		})
	}
	part(last)
	f.stmt(list[last].(*ast.LabeledStmt).Stmt, "")
	f.plainBlock(list[last+1:])
}

// backward says whether a goto in a block jumps to a label before it.
func (f *fctx) backward(list []ast.Stmt) bool {
	at := map[string]int{}
	for i, s := range list {
		if l, ok := s.(*ast.LabeledStmt); ok {
			at[l.Label.Name] = i
		}
	}
	r := false
	for i, s := range list {
		ast.Inspect(s, func(n ast.Node) bool {
			if b, ok := n.(*ast.BranchStmt); ok && b.Tok == token.GOTO {
				if j, ok := at[b.Label.Name]; ok && j <= i {
					r = true
				}
			}
			return !r
		})
	}
	return r
}

// states writes a block with gotos in both directions. The parts between its labels stand in a
// loop, and a goto sets the part to start from.
func (f *fctx) states(list []ast.Stmt) {
	st := f.tmp("part")
	f.line("let mut %s = 0i64;", st)
	n := 0
	var parts [][]ast.Stmt
	start := 0
	for i, s := range list {
		if l, ok := s.(*ast.LabeledStmt); ok && !isLoop(l.Stmt) {
			parts = append(parts, list[start:i])
			start = i
			n++
			f.targets = append(f.targets, &target{label: l.Label.Name, gotos: true, post: func() { f.line("%s = %di64;", st, n) }})
		}
	}
	parts = append(parts, list[start:])
	mine := f.targets[len(f.targets)-n:]
	// A later part can use the variables of an earlier one, so those stand before the loop.
	for _, p := range parts[:n] {
		for _, s := range p {
			var ids []*ast.Ident
			switch x := s.(type) {
			case *ast.AssignStmt:
				if x.Tok == token.DEFINE {
					for _, l := range x.Lhs {
						ids = append(ids, l.(*ast.Ident))
					}
				}
			case *ast.DeclStmt:
				for _, sp := range x.Decl.(*ast.GenDecl).Specs {
					if vs, ok := sp.(*ast.ValueSpec); ok {
						ids = append(ids, vs.Names...)
					}
				}
			}
			for _, id := range ids {
				if o, ok := f.pkg.TypesInfo.Defs[id].(*types.Var); ok && id.Name != "_" {
					f.an.assigned[o] = true
					f.define(o, f.t.zeroOf(f.sub(o.Type())))
					f.t.hoisted[o] = true
				}
			}
		}
	}
	f.loop("loop", nil, func() {
		for _, t := range mine {
			t.loop = f.loops[len(f.loops)-1]
		}
		for i, p := range parts {
			f.line("if %s <= %di64 {", st, i)
			f.depth++
			if i > 0 {
				f.stmt(p[0].(*ast.LabeledStmt).Stmt, "")
				p = p[1:]
			}
			f.plainBlock(p)
			f.depth--
			f.line("}")
		}
		f.line("break;")
	})
	f.targets = f.targets[:len(f.targets)-n]
}

func isLoop(s ast.Stmt) bool {
	switch s.(type) {
	case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
		return true
	}
	return false
}

func (f *fctx) nested(list []ast.Stmt) {
	f.depth++
	f.block(list)
	f.depth--
}

// isNoopCall says whether a call does nothing in a program with one thread.
func (f *fctx) isNoopCall(x *ast.CallExpr) bool {
	s, ok := ast.Unparen(x.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	sel := f.pkg.TypesInfo.Selections[s]
	if sel == nil || sel.Kind() != types.MethodVal {
		return false
	}
	switch sel.Obj().(*types.Func).FullName() {
	case "(*sync.Mutex).Lock", "(*sync.Mutex).Unlock", "(*sync.RWMutex).Lock", "(*sync.RWMutex).Unlock", "(*sync.RWMutex).RLock", "(*sync.RWMutex).RUnlock", "(sync.Locker).Lock", "(sync.Locker).Unlock":
		return true
	}
	return false
}

func (f *fctx) stmt(s ast.Stmt, label string) {
	switch x := s.(type) {
	case *ast.EmptyStmt:
	case *ast.BlockStmt:
		f.block(x.List)
	case *ast.LabeledStmt:
		f.stmt(x.Stmt, x.Label.Name)
	case *ast.ExprStmt:
		f.exprStmt(x.X)
	case *ast.DeclStmt:
		f.declStmt(x.Decl.(*ast.GenDecl))
	case *ast.AssignStmt:
		f.assign(x)
	case *ast.IncDecStmt:
		op := token.ADD
		if x.Tok == token.DEC {
			op = token.SUB
		}
		ty := f.typeOf(x.X)
		one := "1" + f.t.vt(ty)
		if isFloat(ty) {
			one = "1.0" + f.t.vt(ty)
		}
		f.update(x.X, func(p string) string { return f.t.arith(p, one, op, ty, x.Pos()) })
	case *ast.ReturnStmt:
		f.returnStmt(x)
	case *ast.IfStmt:
		f.ifStmt(x)
	case *ast.ForStmt:
		f.forStmt(x, label)
	case *ast.RangeStmt:
		f.rangeStmt(x, label)
	case *ast.SwitchStmt:
		f.switchStmt(x, label)
	case *ast.TypeSwitchStmt:
		f.typeSwitch(x, label)
	case *ast.BranchStmt:
		f.branch(x)
	case *ast.DeferStmt:
		if f.isNoopCall(x.Call) {
			return
		}
		if f.rng != nil {
			f.t.fail(x.Pos(), "defer in a loop over a function")
		}
		f.line("defer_push(defers_, %s);", f.thunk(x.Call))
	case *ast.GoStmt:
		f.line("go_(%s);", f.thunk(x.Call))
	case *ast.SelectStmt:
		f.selectStmt(x)
	case *ast.SendStmt:
		v := f.exprs([]func() string{func() string { return f.expr(x.Chan) }, func() string {
			return f.conv(x.Value, under(f.typeOf(x.Chan)).(*types.Chan).Elem())
		}})
		f.line("chan_send(%s, %s);", v[0], v[1])
	default:
		f.t.fail(s.Pos(), "statement %T", s)
	}
}

// selectStmt handles a select with a default, which with one thread is the only sound case.
func (f *fctx) selectStmt(x *ast.SelectStmt) {
	for _, c := range x.Body.List {
		if cc := c.(*ast.CommClause); cc.Comm == nil {
			f.line("unsafe {")
			f.nested(cc.Body)
			f.line("}")
			return
		}
	}
	f.t.fail(x.Pos(), "select without default")
	f.line("unsupported_();")
}

func (f *fctx) exprStmt(e ast.Expr) {
	if c, ok := ast.Unparen(e).(*ast.CallExpr); ok && f.isNoopCall(c) {
		return
	}
	v := f.expr(e)
	if isName(v) || v == "true" || strings.HasPrefix(v, "zero<") {
		return
	}
	if !strings.HasSuffix(v, ")") || v[0] == '(' || v[0] == '*' {
		f.line("let %s = %s;", f.tmp("u"), v)
		return
	}
	f.line("%s;", v)
}

func (f *fctx) declStmt(d *ast.GenDecl) {
	if d.Tok != token.VAR {
		return
	}
	for _, s := range d.Specs {
		vs := s.(*ast.ValueSpec)
		info := f.pkg.TypesInfo
		if len(vs.Values) == 1 && len(vs.Names) > 1 {
			var lhs []ast.Expr
			for _, n := range vs.Names {
				lhs = append(lhs, n)
			}
			f.assignMulti(lhs, vs.Values[0], true)
			continue
		}
		var vals []string
		if len(vs.Values) > 0 {
			var gen []func() string
			for i, v := range vs.Values {
				ty := f.typeOf(v)
				if o := info.Defs[vs.Names[i]]; o != nil {
					ty = f.sub(o.Type())
				}
				gen = append(gen, func() string { return f.conv(v, ty) })
			}
			vals = f.exprs(gen)
		}
		for i, n := range vs.Names {
			o := info.Defs[n]
			if n.Name == "_" || o == nil {
				if vals != nil {
					f.line("let %s = %s;", f.tmp("u"), vals[i])
				}
				continue
			}
			if vals == nil {
				f.define(o, f.t.zeroOf(f.sub(o.Type())))
			} else {
				f.define(o, vals[i])
			}
		}
	}
}

// simplePlace says whether a place can be evaluated twice.
func simplePlace(p string) bool {
	return !strings.Contains(p, "atp(") && !strings.Contains(p, "arr_at<") && strings.Count(p, "(")-strings.Count(p, "(*") == strings.Count(p, "()") && !strings.Contains(strings.ReplaceAll(p, "(*g_", ""), "()")
}

// update changes a place in terms of its old value.
func (f *fctx) update(e ast.Expr, g func(old string) string) {
	e = ast.Unparen(e)
	if ix, ok := e.(*ast.IndexExpr); ok {
		if m, ok := under(f.typeOf(ix.X)).(*types.Map); ok {
			p := f.tmp("p")
			f.line("let %s = map_slot(%s);", p, f.mapArgs(ix, m))
			f.line("*%s = %s;", p, g("*"+p))
			return
		}
	}
	p := f.place(e)
	if !simplePlace(p) {
		n := f.tmp("p")
		f.line("let %s = %s;", n, addrOf(p, f.t.vt(f.typeOf(e))))
		p = "*" + n
	}
	v := g(p)
	f.line("%s = %s;", p, v)
}

func hasCall(e ast.Expr) bool {
	r := false
	ast.Inspect(e, func(n ast.Node) bool {
		if _, ok := n.(*ast.CallExpr); ok {
			r = true
		}
		return !r
	})
	return r
}

// store assigns a value that is already evaluated.
func (f *fctx) store(l ast.Expr, v string) {
	l = ast.Unparen(l)
	if id, ok := l.(*ast.Ident); ok && id.Name == "_" {
		if needsSpill(v) && !isName(v) {
			f.line("let %s = %s;", f.tmp("u"), v)
		}
		return
	}
	if ix, ok := l.(*ast.IndexExpr); ok {
		if m, ok := under(f.typeOf(ix.X)).(*types.Map); ok {
			var a string
			pre := f.capture(func() { a = f.mapArgs(ix, m) })
			if pre != "" {
				v = f.temp(v)
				f.w.WriteString(pre)
			}
			f.line("map_set(%s, %s);", a, v)
			return
		}
	}
	var p string
	pre := f.capture(func() { p = f.place(l) })
	if pre != "" {
		v = f.temp(v)
		f.w.WriteString(pre)
	}
	f.set(p, v, f.typeOf(l))
}

// set writes an assignment. Vx stores a struct in a field from a name, a call or a literal only.
func (f *fctx) set(p, v string, ty types.Type) {
	if p[0] != '*' && strings.Contains(p, ".") && !f.isScalar(ty) && !isName(v) && !isCallText(v) {
		v = f.temp(v)
	}
	f.line("%s = %s;", p, v)
}

func (f *fctx) isScalar(ty types.Type) bool {
	switch u := under(ty).(type) {
	case *types.Basic:
		return u.Info()&types.IsString == 0
	case *types.Pointer, *types.Map, *types.Chan:
		return true
	}
	return false
}

// isCallText says whether an expression is one call or one struct literal.
func isCallText(v string) bool {
	i := 0
	for i < len(v) && isName(v[i:i+1]) {
		i++
	}
	if i == 0 || i == len(v) || strings.HasPrefix(v, "if ") {
		return false
	}
	if v[i] == '<' {
		j := strings.IndexAny(v[i:], "({")
		if j < 0 {
			return false
		}
		i += j
	} else if strings.HasPrefix(v[i:], " {") {
		i++
	}
	return (v[i] == '(' && v[len(v)-1] == ')' || v[i] == '{' && v[len(v)-1] == '}') && balanced(v[i+1:len(v)-1])
}

func (f *fctx) assign(x *ast.AssignStmt) {
	info := f.pkg.TypesInfo
	switch x.Tok {
	case token.ASSIGN, token.DEFINE:
	default:
		op := x.Tok + (token.ADD - token.ADD_ASSIGN)
		ty := f.typeOf(x.Lhs[0])
		f.update(x.Lhs[0], func(old string) string {
			if op == token.SHL || op == token.SHR {
				return f.shiftVal(func() string { return old }, x.Rhs[0], op, ty)
			}
			return f.t.arith(old, f.conv(x.Rhs[0], ty), op, ty, x.Pos())
		})
		return
	}
	isDef := func(l ast.Expr) types.Object {
		if id, ok := l.(*ast.Ident); ok && x.Tok == token.DEFINE {
			return info.Defs[id]
		}
		return nil
	}
	if len(x.Lhs) > 1 && len(x.Rhs) == 1 {
		f.assignMulti(x.Lhs, x.Rhs[0], x.Tok == token.DEFINE)
		return
	}
	lt := func(i int) types.Type {
		if id, ok := x.Lhs[i].(*ast.Ident); ok && id.Name == "_" {
			ty := f.typeOf(x.Rhs[i])
			if isUntyped(ty) {
				ty = types.Default(ty)
			}
			return ty
		}
		return f.typeOf(x.Lhs[i])
	}
	if len(x.Lhs) == 1 {
		l := x.Lhs[0]
		if o := isDef(l); o != nil {
			f.define(o, f.conv(x.Rhs[0], lt(0)))
			return
		}
		if f.isNil(x.Rhs[0]) && isBlank(l) {
			return
		}
		v := f.conv(x.Rhs[0], lt(0))
		// Go calls the functions on the right before it loads what is on the left.
		if _, ok := ast.Unparen(l).(*ast.Ident); !ok && hasCall(x.Rhs[0]) && needsSpill(v) {
			v = f.temp(v)
		}
		f.store(l, v)
		return
	}
	var gen []func() string
	for i, r := range x.Rhs {
		gen = append(gen, func() string { return f.conv(r, lt(i)) })
	}
	vals := f.exprs(gen)
	allNew := true
	for _, l := range x.Lhs {
		if isDef(l) == nil && !isBlank(l) {
			allNew = false
		}
	}
	if !allNew {
		for i, v := range vals {
			if needsSpill(v) {
				n := f.tmp("t")
				f.line("let %s = %s;", n, v)
				vals[i] = n
			}
		}
	}
	for i, l := range x.Lhs {
		if o := isDef(l); o != nil {
			f.define(o, vals[i])
		} else {
			f.store(l, vals[i])
		}
	}
}

func isBlank(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "_"
}

// assignMulti assigns the results of one expression that gives several.
func (f *fctx) assignMulti(lhs []ast.Expr, r ast.Expr, define bool) {
	info := f.pkg.TypesInfo
	r = ast.Unparen(r)
	names := make([]string, len(lhs))
	tys := make([]types.Type, len(lhs))
	done := make([]bool, len(lhs))
	put := func() {
		for i, l := range lhs {
			if done[i] || isBlank(l) {
				continue
			}
			if id, ok := l.(*ast.Ident); ok && define {
				if o := info.Defs[id]; o != nil {
					f.define(o, f.coerce(names[i], tys[i], f.sub(o.Type())))
					continue
				}
			}
			f.store(l, f.coerce(names[i], tys[i], f.typeOf(l)))
		}
	}
	// A new variable that never changes takes the place in the pattern itself.
	pattern := func() {
		for i, l := range lhs {
			if id, ok := l.(*ast.Ident); ok && define && !isBlank(l) {
				if o := info.Defs[id]; o != nil && !f.isCell(o) && !f.an.assigned[o] && types.Identical(tys[i], f.sub(o.Type())) {
					names[i] = f.declare(o)
					done[i] = true
					continue
				}
			}
			names[i] = f.tmp("r")
		}
	}
	switch x := r.(type) {
	case *ast.CallExpr:
		tup := f.typeOf(x).(*types.Tuple)
		for i := range lhs {
			tys[i] = tup.At(i).Type()
		}
		v := f.call(x)
		pattern()
		f.unpack(names, v)
		put()
	case *ast.IndexExpr:
		m := under(f.typeOf(x.X)).(*types.Map)
		tys[0], tys[1] = m.Elem(), types.Typ[types.Bool]
		if isBlank(lhs[0]) {
			names[1] = "map_has(" + f.mapArgs(x, m) + ")"
			put()
			return
		}
		v := f.mapArgs(x, m)
		pattern()
		f.line("let (%s) = map_get2(%s);", strings.Join(names, ", "), v)
		put()
	case *ast.TypeAssertExpr:
		v := f.temp(f.expr(x.X))
		ty := f.sub(info.TypeOf(x.Type))
		tys[0], tys[1] = ty, types.Typ[types.Bool]
		ok := ""
		if isIface(ty) {
			ok = f.t.implCall(ty, v+".t")
		} else {
			ok = "(" + v + ".t == " + f.t.tid(ty) + ")"
		}
		if !isBlank(lhs[0]) {
			ok1 := f.tmp("ok")
			f.line("let %s = %s;", ok1, ok)
			ok = ok1
			val := v
			if !isIface(ty) {
				val = f.t.fromIface(v, ty)
			}
			names[0] = "(if " + ok + " { " + val + " } else { " + f.t.zeroOf(ty) + " })"
		}
		names[1] = ok
		put()
	case *ast.UnaryExpr: // <-c
		tys[0], tys[1] = under(f.typeOf(x.X)).(*types.Chan).Elem(), types.Typ[types.Bool]
		v := f.expr(x.X)
		pattern()
		f.line("let (%s) = chan_recv2(%s);", strings.Join(names, ", "), v)
		put()
	default:
		f.t.fail(r.Pos(), "multiple values from %T", r)
	}
}

func (f *fctx) returnStmt(x *ast.ReturnStmt) {
	// In the body of a loop over a function, a return ends the function around it.
	out := f
	for out.rng != nil {
		out = out.rng.outer
	}
	var vals []string
	if len(x.Results) == 1 && out.result.Len() > 1 {
		tup := f.typeOf(x.Results[0]).(*types.Tuple)
		same := true
		for i := range tup.Len() {
			if isIface(out.result.At(i).Type()) != isIface(tup.At(i).Type()) {
				same = false
			}
		}
		v := f.expr(x.Results[0])
		if same && out == f && !f.defers && len(f.named) == 0 {
			f.line("return %s;", v)
			return
		}
		var names []string
		for range tup.Len() {
			names = append(names, f.tmp("r"))
		}
		f.unpack(names, v)
		for i, n := range names {
			vals = append(vals, f.coerce(n, tup.At(i).Type(), out.result.At(i).Type()))
		}
	} else if len(x.Results) > 0 {
		var gen []func() string
		for i, r := range x.Results {
			ty := out.result.At(i).Type()
			gen = append(gen, func() string { return f.conv(r, ty) })
		}
		vals = f.exprs(gen)
	}
	if out == f {
		f.ret(vals)
		return
	}
	f.rangeReturn(out, vals)
}

func (f *fctx) ifStmt(x *ast.IfStmt) {
	if x.Init != nil {
		f.stmt(x.Init, "")
	}
	c := f.expr(x.Cond)
	f.line("if %s {", trimParens(c))
	f.nested(x.Body.List)
	for x.Else != nil {
		if e, ok := x.Else.(*ast.IfStmt); ok && e.Init == nil {
			var c string
			pre := f.capture(func() { f.depth++; c = f.expr(e.Cond); f.depth-- })
			if pre == "" {
				f.line("} else if %s {", trimParens(c))
				f.nested(e.Body.List)
				x = e
				continue
			}
		}
		f.line("} else {")
		f.nested([]ast.Stmt{x.Else})
		break
	}
	f.line("}")
}

func trimParens(s string) string {
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") && balanced(s[1:len(s)-1]) && !strings.Contains(s, "\n") && !strings.Contains(s, " { ") {
		return s[1 : len(s)-1]
	}
	return s
}

func terminates(list []ast.Stmt) bool {
	if len(list) == 0 {
		return false
	}
	switch x := list[len(list)-1].(type) {
	case *ast.ReturnStmt, *ast.BranchStmt:
		return true
	case *ast.BlockStmt:
		return terminates(x.List)
	case *ast.ExprStmt:
		if c, ok := x.X.(*ast.CallExpr); ok {
			if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "panic" {
				return true
			}
		}
	}
	return false
}

// loop writes a Vx loop around body, and then the jumps that leave through it.
func (f *fctx) loop(head string, tgt *target, body func()) {
	f.line("%s {", head)
	vl := &vloop{}
	f.loops = append(f.loops, vl)
	if tgt != nil {
		tgt.loop = vl
		f.targets = append(f.targets, tgt)
	}
	f.depth++
	body()
	f.depth--
	if tgt != nil {
		f.targets = f.targets[:len(f.targets)-1]
	}
	f.loops = f.loops[:len(f.loops)-1]
	f.line("}")
	done := map[jump]bool{}
	for _, j := range vl.pending {
		if done[j] {
			continue
		}
		done[j] = true
		f.line("if brk_ == %di64 {", f.code(j))
		f.depth++
		if j.tgt.loop == f.loops[len(f.loops)-1] {
			f.line("brk_ = 0i64;")
		}
		f.jump(j)
		f.depth--
		f.line("}")
	}
}

func (f *fctx) code(j jump) int {
	i := slices.Index(f.targets, j.tgt)
	n := (i+1)*2 + 1
	if j.cont {
		n++
	}
	return n
}

func (f *fctx) jump(j jump) {
	top := f.loops[len(f.loops)-1]
	if j.tgt.loop == top {
		if j.cont {
			if j.tgt.post != nil {
				j.tgt.post()
			}
			f.line("continue;")
		} else {
			f.line("break;")
		}
		return
	}
	f.jumps = true
	f.line("brk_ = %di64;", f.code(j))
	f.line("break;")
	top.pending = append(top.pending, j)
}

func (f *fctx) branch(x *ast.BranchStmt) {
	label := ""
	if x.Label != nil {
		label = x.Label.Name
	}
	if x.Tok == token.FALLTHROUGH {
		return // the switch handles it
	}
	cont := x.Tok == token.CONTINUE
	for i := len(f.targets) - 1; i >= 0; i-- {
		t := f.targets[i]
		if t.gotos {
			if x.Tok == token.GOTO && t.label == label {
				f.jump(jump{tgt: t, cont: true})
				return
			}
			continue
		}
		if label != "" && t.label != label || label == "" && cont && !t.isLoop {
			continue
		}
		f.jump(jump{tgt: t, cont: cont})
		return
	}
	if x.Tok == token.GOTO {
		f.t.fail(x.Pos(), "goto %s", label)
		f.line("unsupported_();")
		return
	}
	f.rangeJump(x, label, cont)
}

func (f *fctx) forStmt(x *ast.ForStmt, label string) {
	info := f.pkg.TypesInfo
	var cells []types.Object
	if x.Init != nil {
		if a, ok := x.Init.(*ast.AssignStmt); ok && a.Tok == token.DEFINE {
			for _, l := range a.Lhs {
				if o := info.Defs[l.(*ast.Ident)]; o != nil && f.isCell(o) && f.onHeap(o) {
					cells = append(cells, o)
				}
			}
		}
		before := f.w.Len()
		f.stmt(x.Init, "")
		if len(cells) > 0 {
			// Each turn of the loop has variables of its own.
			s := f.w.String()
			tail := s[before:]
			for _, o := range cells {
				n, _ := f.lookup(o)
				tail = strings.Replace(tail, "let "+n+" = ", "let mut "+n+" = ", 1)
			}
			f.w.Reset()
			f.w.WriteString(s[:before] + tail)
		}
	}
	tgt := &target{label: label, isLoop: true}
	tgt.post = func() {
		for _, o := range cells {
			n, _ := f.lookup(o)
			f.line("%s = box_<%s>(*%s);", n, f.t.vt(f.sub(o.Type())), n)
		}
		if x.Post != nil {
			f.stmt(x.Post, "")
		}
	}
	head := "loop"
	cond := ""
	pre := ""
	if x.Cond != nil {
		pre = f.capture(func() { f.depth++; cond = f.expr(x.Cond); f.depth-- })
		if pre == "" {
			head = "while " + trimParens(cond)
		}
	}
	f.loop(head, tgt, func() {
		if pre != "" {
			f.w.WriteString(pre)
			f.line("if !(%s) { break; }", cond)
		}
		f.block(x.Body.List)
		if !terminates(x.Body.List) {
			tgt.post()
		}
	})
}

// bind gives a loop variable its value.
func (f *fctx) bind(e ast.Expr, tok token.Token, val string, from types.Type) {
	if e == nil || isBlank(e) {
		return
	}
	if tok == token.DEFINE {
		o := f.pkg.TypesInfo.Defs[e.(*ast.Ident)]
		f.define(o, val)
		return
	}
	f.store(e, f.coerce(val, from, f.typeOf(e)))
}

func (f *fctx) rangeStmt(x *ast.RangeStmt, label string) {
	ty := f.typeOf(x.X)
	tgt := &target{label: label, isLoop: true}
	k := f.tmp("k")
	uses := func(e ast.Expr) bool { return e != nil && !isBlank(e) }
	intT := types.Typ[types.Int]
	switch u := under(ty).(type) {
	case *types.Basic:
		if isString(ty) {
			s := f.temp(f.expr(x.X))
			f.line("let mut %s = 0i64;", k)
			f.loop("while "+k+" < "+field(s, "n"), tgt, func() {
				r, w := f.tmp("c"), f.tmp("w")
				f.line("let (%s, %s) = str_decode(%s, %s);", r, w, s, k)
				at := f.tmp("i")
				f.line("let %s = %s;", at, k)
				f.line("%s = %s + %s;", k, k, w)
				f.bind(x.Key, x.Tok, at, intT)
				f.bind(x.Value, x.Tok, r, types.Typ[types.Int32])
				f.block(x.Body.List)
			})
			return
		}
		kt := ty
		if isUntyped(ty) {
			kt = intT
			if x.Key != nil && !isBlank(x.Key) {
				kt = f.typeOf(x.Key)
			}
		}
		vt := f.t.vt(kt)
		n := f.conv(x.X, kt)
		if needsSpill(n) {
			t := f.tmp("n")
			f.line("let %s = %s;", t, n)
			n = t
		}
		f.line("let mut %s = 0%s;", k, vt)
		f.loop("while "+k+" < "+n, tgt, func() {
			if uses(x.Key) {
				f.bind(x.Key, x.Tok, k, kt)
			}
			f.line("%s = %s + 1%s;", k, k, vt)
			f.block(x.Body.List)
		})
	case *types.Slice:
		s := f.temp2(f.expr(x.X))
		f.line("let mut %s = 0i64;", k)
		f.loop("while "+k+" < "+s+".n", tgt, func() {
			f.bind(x.Key, x.Tok, k, intT)
			if uses(x.Value) {
				f.bind(x.Value, x.Tok, "at_in("+s+", "+k+")", u.Elem())
			}
			f.line("%s = %s + 1i64;", k, k)
			f.block(x.Body.List)
		})
	case *types.Array, *types.Pointer:
		p, a := "", (*types.Array)(nil)
		if !uses(x.Value) {
			if pt, ok := u.(*types.Pointer); ok {
				a = under(pt.Elem()).(*types.Array)
			} else {
				a = u.(*types.Array)
			}
		} else {
			p, a = f.arrayBase(x.X)
			p = f.temp(p)
		}
		f.line("let mut %s = 0i64;", k)
		f.loop(fmt.Sprintf("while %s < %di64", k, a.Len()), tgt, func() {
			f.bind(x.Key, x.Tok, k, intT)
			if uses(x.Value) {
				f.bind(x.Value, x.Tok, fmt.Sprintf("*arr_at<%s, %s>(%s, %s, %di64)", f.t.vt(a), f.t.vt(a.Elem()), p, k, a.Len()), a.Elem())
			}
			f.line("%s = %s + 1i64;", k, k)
			f.block(x.Body.List)
		})
	case *types.Map:
		m := f.temp2(f.expr(x.X))
		f.line("let mut %s = map_next(%s, 0i64);", k, m)
		f.loop("while "+k+" >= 0i64", tgt, func() {
			e := f.tmp("e")
			if uses(x.Key) || uses(x.Value) {
				f.line("let %s = map_entry(%s, %s);", e, m, k)
			}
			key := "(*" + e + ").key"
			if _, ok := ptrElem(u.Key()); ok {
				key += ".p"
			}
			f.bind(x.Key, x.Tok, key, u.Key())
			f.bind(x.Value, x.Tok, "(*"+e+").value", u.Elem())
			tgt.post = func() { f.line("%s = map_next(%s, %s + 1i64);", k, m, k) }
			f.block(x.Body.List)
			if !terminates(x.Body.List) {
				tgt.post()
			}
		})
	case *types.Signature:
		f.rangeFunc(x, label, u)
	case *types.Chan:
		c := f.temp2(f.expr(x.X))
		f.loop("loop", tgt, func() {
			v, ok := f.tmp("v"), f.tmp("ok")
			f.line("let (%s, %s) = chan_recv2(%s);", v, ok, c)
			f.line("if !%s { break; }", ok)
			f.bind(x.Key, x.Tok, v, u.Elem())
			f.block(x.Body.List)
		})
	default:
		f.t.fail(x.Pos(), "range over %s", ty)
	}
}

// temp2 copies a value to a new variable also when it is a name, since a loop body can change it.
func (f *fctx) temp2(v string) string {
	n := f.tmp("s")
	f.line("let %s = %s;", n, v)
	return n
}

// rangeFunc turns the body of a loop over an iterator function into a function that gives false
// to stop.
func (f *fctx) rangeFunc(x *ast.RangeStmt, label string, sig *types.Signature) {
	yield := f.sub(under(sig.Params().At(0).Type())).(*types.Signature)
	fn := f.expr(x.X)
	fn = f.temp(fn)
	out := f
	for out.rng != nil {
		out = out.rng.outer
	}
	flag := types.NewVar(x.Pos(), nil, "leave", types.Typ[types.Int])
	f.an.addr[flag] = true
	c := f.child()
	rb := &rangeBody{outer: f, flagVar: flag, label: label}
	c.rng = rb
	var names, params []string
	for i := range yield.Params().Len() {
		names = append(names, f.tmp("a"))
		params = append(params, names[i]+" : "+f.t.vt(yield.Params().At(i).Type()))
	}
	// Whether the body leaves is known only after its translation, and the flag is declared before.
	decl := f.capture(func() { f.define(flag, "0i64") })
	body := c.capture(func() {
		for i, e := range []ast.Expr{x.Key, x.Value} {
			if e == nil || isBlank(e) {
				continue
			}
			c.bind(e, x.Tok, names[i], yield.Params().At(i).Type())
		}
		c.block(x.Body.List)
		if !terminates(x.Body.List) {
			c.line("return true;")
		} else {
			c.line("unreachable_()")
		}
	})
	if c.jumps {
		body = "  let mut brk_ : i64 = 0i64;\n" + body
	}
	if len(rb.codes) > 0 {
		f.w.WriteString(decl)
	}
	v := f.closure(f.captured(c), params, yield, body)
	f.line("do1(%s, %s);", fn, v)
	place := ""
	if len(rb.codes) > 0 {
		place = f.varPlace(flag)
	}
	for i, e := range rb.codes {
		f.line("if %s == %di64 {", place, i+1)
		f.depth++
		e()
		f.depth--
		f.line("}")
	}
}

// leave stops the loop, and has the function around it go on with g.
func (f *fctx) leave(key string, g func()) {
	rb := f.rng
	n := 0
	for i, k := range rb.keys {
		if k == key {
			n = i + 1
		}
	}
	if n == 0 {
		rb.keys = append(rb.keys, key)
		rb.codes = append(rb.codes, g)
		n = len(rb.keys)
	}
	f.line("%s = %di64;", f.varPlace(rb.flagVar), n)
	f.line("return false;")
}

func (f *fctx) rangeReturn(out *fctx, vals []string) {
	// The values wait in variables of the outermost function.
	if len(vals) > 0 && out.named == nil && out.retVars == nil {
		var pre []*types.Var
		for i := range out.result.Len() {
			v := types.NewVar(token.NoPos, nil, "result", out.result.At(i).Type())
			f.an.addr[v] = true
			pre = append(pre, v)
			out.declare(v)
		}
		out.retVars = pre
	}
	vars := out.named
	if vars == nil {
		for _, v := range out.retVars {
			vars = append(vars, v)
		}
	}
	for i, v := range vals {
		f.line("%s = %s;", f.varPlace(vars[i]), v)
	}
	var again func(g *fctx) func()
	again = func(g *fctx) func() {
		return func() {
			if g.rng != nil {
				g.leave("return", again(g.rng.outer))
				return
			}
			if g.named != nil {
				g.ret(nil)
				return
			}
			var vs []string
			for _, v := range g.retVars {
				vs = append(vs, g.varPlace(v))
			}
			g.ret(vs)
		}
	}
	f.leave("return", again(f.rng.outer))
}

func (f *fctx) rangeJump(x *ast.BranchStmt, label string, cont bool) {
	rb := f.rng
	if rb == nil {
		f.t.fail(x.Pos(), "jump to an unknown statement")
		return
	}
	if label == "" || label == rb.label {
		if cont {
			f.line("return true;")
		} else {
			f.line("return false;")
		}
		return
	}
	f.leave(fmt.Sprint(label, cont), func() { rb.outer.branch(x) })
}

func hasSwitchBreak(body *ast.BlockStmt, label string) bool {
	found := false
	var walk func(n ast.Node, inner bool)
	walk = func(n ast.Node, inner bool) {
		ast.Inspect(n, func(m ast.Node) bool {
			if m == n {
				return true
			}
			switch b := m.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
				if !inner {
					walk(m, true)
					return false
				}
			case *ast.BranchStmt:
				if b.Tok == token.BREAK && (b.Label == nil && !inner || b.Label != nil && b.Label.Name == label && label != "") {
					found = true
				}
			}
			return true
		})
	}
	walk(body, false)
	return found
}

// maybeLoop puts a loop of one turn around a switch that a break leaves.
func (f *fctx) maybeLoop(body *ast.BlockStmt, label string, g func()) {
	if !hasSwitchBreak(body, label) {
		g()
		return
	}
	f.loop("loop", &target{label: label}, func() {
		g()
		f.line("break;")
	})
}

func (f *fctx) switchStmt(x *ast.SwitchStmt, label string) {
	if x.Init != nil {
		f.stmt(x.Init, "")
	}
	tag := ""
	var tagT types.Type
	if x.Tag != nil {
		tagT = f.typeOf(x.Tag)
		if isUntyped(tagT) {
			tagT = types.Default(tagT)
		}
		tag = f.conv(x.Tag, tagT)
		if !isName(tag) || needsSpill(tag) && f.tagChanges(x) {
			n := f.tmp("t")
			f.line("let %s = %s;", n, tag)
			tag = n
		}
	}
	cond := func(cc *ast.CaseClause) string {
		var gen []func() string
		for _, e := range cc.List {
			gen = append(gen, func() string {
				if x.Tag == nil {
					return f.expr(e)
				}
				if f.isNil(e) {
					switch under(tagT).(type) {
					case *types.Interface:
						return "(" + tag + ".t == 0i64)"
					}
					return "nil(" + tag + ")"
				}
				ty := tagT
				if et := f.typeOf(e); isIface(et) && !isIface(tagT) {
					return f.t.eqExpr(f.t.toIface(tag, tagT, et), f.expr(e), et)
				}
				return f.t.eqExpr(tag, f.conv(e, ty), ty)
			})
		}
		v := f.exprs(gen)
		if len(v) == 1 {
			return v[0]
		}
		return strings.Join(v, " || ")
	}
	f.maybeLoop(x.Body, label, func() { f.cases(x.Body.List, cond, func(cc *ast.CaseClause) { f.block(cc.Body) }) })
}

// tagChanges says whether the body of a switch may assign to the variable it switches on. The
// comparisons all come before the bodies, so only calls in the cases matter.
func (f *fctx) tagChanges(x *ast.SwitchStmt) bool {
	for _, c := range x.Body.List {
		for _, e := range c.(*ast.CaseClause).List {
			if hasCall(e) {
				return true
			}
		}
	}
	return false
}

func fallsThrough(cc *ast.CaseClause) bool {
	if n := len(cc.Body); n > 0 {
		b, ok := cc.Body[n-1].(*ast.BranchStmt)
		return ok && b.Tok == token.FALLTHROUGH
	}
	return false
}

func (f *fctx) cases(list []ast.Stmt, cond func(*ast.CaseClause) string, body func(*ast.CaseClause)) {
	var clauses []*ast.CaseClause
	var def *ast.CaseClause
	falls := false
	for _, s := range list {
		cc := s.(*ast.CaseClause)
		if cc.List == nil {
			def = cc
		} else {
			clauses = append(clauses, cc)
		}
		falls = falls || fallsThrough(cc)
	}
	if falls {
		// First find the case, then run the bodies from there.
		n := f.tmp("case")
		f.line("let mut %s = -1i64;", n)
		idx := map[*ast.CaseClause]int{}
		for i, s := range list {
			idx[s.(*ast.CaseClause)] = i
		}
		f.chain(clauses, def, cond, func(cc *ast.CaseClause) { f.line("%s = %di64;", n, idx[cc]) })
		for i, s := range list {
			cc := s.(*ast.CaseClause)
			f.line("if %s == %di64 {", n, i)
			f.depth++
			body(cc)
			if fallsThrough(cc) {
				f.line("%s = %di64;", n, i+1)
			}
			f.depth--
			f.line("}")
		}
		return
	}
	f.chain(clauses, def, cond, body)
}

func (f *fctx) chain(clauses []*ast.CaseClause, def *ast.CaseClause, cond func(*ast.CaseClause) string, body func(*ast.CaseClause)) {
	closes := 0
	open := false
	for _, cc := range clauses {
		var c string
		if open {
			f.depth++
		}
		pre := f.capture(func() { c = cond(cc) })
		if open {
			f.depth--
		}
		switch {
		case !open:
			f.w.WriteString(pre)
			f.line("if %s {", trimParens(c))
		case pre == "":
			f.line("} else if %s {", trimParens(c))
		default:
			f.line("} else {")
			f.depth++
			closes++
			f.w.WriteString(pre)
			f.line("if %s {", trimParens(c))
		}
		open = true
		f.depth++
		body(cc)
		f.depth--
	}
	if def != nil {
		if open {
			f.line("} else {")
			f.depth++
			body(def)
			f.depth--
		} else {
			f.line("unsafe {")
			f.depth++
			body(def)
			f.depth--
			open = true
		}
	}
	if open {
		f.line("}")
	}
	for range closes {
		f.depth--
		f.line("}")
	}
}

func (f *fctx) typeSwitch(x *ast.TypeSwitchStmt, label string) {
	if x.Init != nil {
		f.stmt(x.Init, "")
	}
	info := f.pkg.TypesInfo
	var e ast.Expr
	switch a := x.Assign.(type) {
	case *ast.ExprStmt:
		e = a.X
	case *ast.AssignStmt:
		e = a.Rhs[0]
	}
	e = ast.Unparen(e).(*ast.TypeAssertExpr).X
	v := f.temp2(f.expr(e))
	cond := func(cc *ast.CaseClause) string {
		var c []string
		for _, e := range cc.List {
			if f.isNil(e) {
				c = append(c, "("+v+".t == 0i64)")
				continue
			}
			ty := f.sub(info.TypeOf(e))
			if isIface(ty) {
				c = append(c, f.t.implCall(ty, v+".t"))
			} else {
				c = append(c, "("+v+".t == "+f.t.tid(ty)+")")
			}
		}
		return strings.Join(c, " || ")
	}
	body := func(cc *ast.CaseClause) {
		if o := info.Implicits[cc]; o != nil && f.usesObj(cc, o) {
			ty := f.sub(o.Type())
			if len(cc.List) == 1 && !isIface(ty) && !f.isNil(cc.List[0]) {
				f.define(o, f.t.fromIface(v, ty))
			} else {
				f.define(o, v)
			}
		}
		f.block(cc.Body)
	}
	f.maybeLoop(x.Body, label, func() { f.cases(x.Body.List, cond, body) })
}

func (f *fctx) usesObj(n ast.Node, o types.Object) bool {
	r := false
	ast.Inspect(n, func(m ast.Node) bool {
		if id, ok := m.(*ast.Ident); ok && f.pkg.TypesInfo.Uses[id] == o {
			r = true
		}
		return !r
	})
	return r
}

// unpack names the results of a call. A Vx tuple has at most 6 elements, so the sixth holds the
// rest of a longer list.
func (f *fctx) unpack(names []string, v string) {
	for len(names) > 6 {
		rest := f.tmp("r")
		f.line("let (%s, %s) = %s;", strings.Join(names[:5], ", "), rest, v)
		names, v = names[5:], rest
	}
	f.line("let (%s) = %s;", strings.Join(names, ", "), v)
}

func pack(v []string) string {
	if len(v) > 6 {
		return "(" + strings.Join(v[:5], ", ") + ", " + pack(v[5:]) + ")"
	}
	return "(" + strings.Join(v, ", ") + ")"
}
