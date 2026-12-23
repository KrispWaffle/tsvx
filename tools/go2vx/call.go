package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

// callee is what a call reaches after the type arguments are known.
type callee struct {
	name string   // the Vx function, or a dispatcher
	args []string // arguments that come first: the receiver
	sig  *types.Signature
}

// method finds the method of a value of type ty. recv is a place or a value, and isPlace says
// whether its address can be taken.
func (t *Tr) method(recv string, isPlace bool, ty types.Type, pkg *types.Package, name string, targs []types.Type, via string) (c callee, ok bool) {
	obj, path, _ := types.LookupFieldOrMethod(ty, true, pkg, name)
	m, isF := obj.(*types.Func)
	if !isF {
		return c, false
	}
	for _, i := range path[:len(path)-1] {
		if e, p := ptrElem(ty); p {
			recv, ty, isPlace = deref(recv), e, true
		}
		t.vt(ty)
		fd := under(ty).(*types.Struct).Field(i)
		recv, ty = field(recv, ident(fd.Name())), t.subst(fd.Type(), nil)
	}
	var env map[*types.TypeParam]types.Type
	if len(targs) > 0 {
		env = map[*types.TypeParam]types.Type{}
		for i, a := range targs {
			env[m.Signature().TypeParams().At(i)] = a
		}
	}
	sig := t.subst(m.Type(), env).(*types.Signature)
	if isIface(ty) {
		return callee{t.dispatcher(m, sig), []string{recv}, sig}, true
	}
	base, isPtr := ptrElem(ty)
	if !isPtr {
		base = ty
	}
	// The name of a pointer type has no methods of its own.
	n, isN := types.Unalias(base).(*types.Named)
	if !isN {
		return c, false
	}
	n = t.canonNamed(n)
	var ta []types.Type
	if l := n.TypeArgs(); l != nil {
		for i := range l.Len() {
			ta = append(ta, t.subst(l.At(i), nil))
		}
	}
	_, wantPtr := types.Unalias(m.Signature().Recv().Type()).(*types.Pointer)
	switch {
	case wantPtr && !isPtr:
		if !isPlace {
			recv = "box_<" + t.vt(base) + ">(" + recv + ")"
		} else {
			recv = addrOf(recv, t.vt(base))
		}
	case !wantPtr && isPtr:
		recv = deref(recv)
	}
	return callee{t.need(m, ta, targs, via), []string{recv}, sig}, true
}

func isPlaceExpr(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return isPlaceExpr(x.X)
	case *ast.Ident, *ast.SelectorExpr, *ast.StarExpr:
		return true
	case *ast.IndexExpr:
		return true
	}
	return false
}

// funcRef resolves an expression that names a function or method. ok is false for a function value.
func (f *fctx) funcRef(e ast.Expr) (c callee, ok bool) {
	info := f.pkg.TypesInfo
	e = ast.Unparen(e)
	var id *ast.Ident
	switch x := e.(type) {
	case *ast.Ident:
		id = x
	case *ast.SelectorExpr:
		id = x.Sel
		if s := info.Selections[x]; s != nil {
			if s.Kind() == types.FieldVal {
				return c, false
			}
			if s.Kind() == types.MethodExpr {
				return c, false
			}
			rt := f.typeOf(x.X)
			place := isPlaceExpr(x.X)
			if place {
				if ix, ok := ast.Unparen(x.X).(*ast.IndexExpr); ok {
					if _, isM := under(f.typeOf(ix.X)).(*types.Map); isM {
						place = false
					}
				}
			}
			c, ok = f.t.method(f.expr(x.X), place, rt, s.Obj().Pkg(), x.Sel.Name, f.typeArgs(x.Sel), f.in.name)
			if !ok {
				f.t.fail(x.Pos(), "method %s of %s", x.Sel.Name, rt)
			}
			return c, true
		}
	case *ast.IndexExpr:
		return f.funcRef(x.X)
	case *ast.IndexListExpr:
		return f.funcRef(x.X)
	default:
		return c, false
	}
	fn, isF := info.Uses[id].(*types.Func)
	if !isF {
		return c, false
	}
	ta := f.typeArgs(id)
	sig := fn.Signature()
	if len(ta) > 0 {
		env := map[*types.TypeParam]types.Type{}
		for i := range ta {
			env[sig.TypeParams().At(i)] = ta[i]
		}
		sig = f.t.subst(sig, env).(*types.Signature)
	} else {
		sig = f.sub(sig).(*types.Signature)
	}
	return callee{f.t.need(fn, nil, ta, f.in.name), nil, sig}, true
}

func (f *fctx) typeArgs(id *ast.Ident) []types.Type {
	var ta []types.Type
	if in, ok := f.pkg.TypesInfo.Instances[id]; ok {
		for i := range in.TypeArgs.Len() {
			ta = append(ta, f.sub(in.TypeArgs.At(i)))
		}
	}
	return ta
}

func (f *fctx) call(x *ast.CallExpr) string {
	info := f.pkg.TypesInfo
	fun := ast.Unparen(x.Fun)
	if tv := info.Types[fun]; tv.IsType() {
		return f.convert(x.Args[0], f.sub(tv.Type), x)
	}
	if id := calleeIdent(fun); id != nil {
		if b, ok := info.Uses[id].(*types.Builtin); ok {
			return f.builtin(b.Name(), x)
		}
	}
	var c callee
	ok := false
	gen := []func() string{func() string {
		c, ok = f.funcRef(fun)
		if ok {
			if len(c.args) > 0 {
				return c.args[0]
			}
			return ""
		}
		return f.expr(fun)
	}}
	// The signature decides how to convert the arguments, and it is known only after the callee.
	sig := (*types.Signature)(nil)
	if s, isS := under(f.typeOf(fun)).(*types.Signature); isS {
		sig = f.sub(s).(*types.Signature)
	}
	if sig == nil {
		return f.t.fail(x.Pos(), "call of %s", f.typeOf(fun))
	}
	np := sig.Params().Len()
	if len(x.Args) == 1 && np > 0 {
		if tup, isT := f.typeOf(x.Args[0]).(*types.Tuple); isT {
			head := gen[0]()
			v := f.expr(x.Args[0])
			var names []string
			for i := range tup.Len() {
				names = append(names, f.tmp("r"))
				_ = i
			}
			f.unpack(names, v)
			var args []string
			if ok && len(c.args) > 0 {
				args = append(args, head)
			}
			fixed := np
			if sig.Variadic() {
				fixed--
			}
			for i := range fixed {
				args = append(args, f.coerce(names[i], tup.At(i).Type(), sig.Params().At(i).Type()))
			}
			if sig.Variadic() {
				el := under(sig.Params().At(np - 1).Type()).(*types.Slice).Elem()
				var rest []string
				for i := fixed; i < tup.Len(); i++ {
					rest = append(rest, f.coerce(names[i], tup.At(i).Type(), el))
				}
				args = append(args, f.packSlice(rest, el))
			}
			return f.emitCall(ok, c, head, args, sig)
		}
	}
	if fn, isF := info.Uses[calleeIdentAny(fun)].(*types.Func); isF && fn.Pkg() != nil && strings.HasSuffix(strings.TrimSuffix(fn.Pkg().Path(), "/v2"), "/json") {
		for i, a := range x.Args {
			if i < np && isIface(sig.Params().At(i).Type()) && !isIface(f.typeOf(a)) && !f.isNil(a) {
				f.t.jsonType(f.typeOf(a), true)
			}
		}
	}
	for i, a := range x.Args {
		if sig.Variadic() && i >= np-1 {
			break
		}
		pt := sig.Params().At(i).Type()
		gen = append(gen, func() string { return f.conv(a, pt) })
	}
	nvar := -1
	if sig.Variadic() {
		last := sig.Params().At(np - 1).Type()
		if x.Ellipsis.IsValid() {
			a := x.Args[np-1]
			gen = append(gen, func() string {
				if isString(f.typeOf(a)) {
					return "bytes_of_str(" + f.expr(a) + ")"
				}
				return f.conv(a, last)
			})
		} else {
			nvar = len(gen)
			el := under(last).(*types.Slice).Elem()
			for _, a := range x.Args[np-1:] {
				gen = append(gen, func() string { return f.conv(a, el) })
			}
		}
	}
	v := f.exprs(gen)
	head := v[0]
	args := v[1:]
	if nvar >= 0 {
		el := under(sig.Params().At(np - 1).Type()).(*types.Slice).Elem()
		args = append(append([]string{}, v[1:nvar]...), f.packSlice(v[nvar:], el))
	}
	if ok && len(c.args) > 0 {
		args = append([]string{head}, args...)
	}
	return f.emitCall(ok, c, head, args, sig)
}

func calleeIdentAny(e ast.Expr) *ast.Ident {
	switch x := ast.Unparen(e).(type) {
	case *ast.IndexExpr:
		return calleeIdent(x.X)
	case *ast.IndexListExpr:
		return calleeIdent(x.X)
	}
	return calleeIdent(ast.Unparen(e))
}

func calleeIdent(e ast.Expr) *ast.Ident {
	switch x := e.(type) {
	case *ast.Ident:
		return x
	case *ast.SelectorExpr:
		return x.Sel
	}
	return nil
}

func (f *fctx) emitCall(static bool, c callee, head string, args []string, sig *types.Signature) string {
	if static {
		return c.name + "(" + strings.Join(args, ", ") + ")"
	}
	name := fmt.Sprintf("call%d", sig.Params().Len())
	if sig.Results().Len() == 0 {
		name = fmt.Sprintf("do%d", sig.Params().Len())
	}
	return name + "(" + strings.Join(append([]string{head}, args...), ", ") + ")"
}

func (f *fctx) packSlice(v []string, el types.Type) string {
	vt := f.t.vt(el)
	switch {
	case len(v) == 0:
		return "zero<Slice<" + vt + ">>()"
	case len(v) <= 4:
		return fmt.Sprintf("slice%d<%s>(%s)", len(v), vt, strings.Join(v, ", "))
	}
	s := f.tmp("s")
	f.line("let %s = slice_make<%s>(%di64, %di64);", s, vt, len(v), len(v))
	for i, e := range v {
		f.line("*offset_mut(%s.p, %di64) = %s;", s, i, e)
	}
	return s
}

func (f *fctx) convert(e ast.Expr, to types.Type, at ast.Expr) string {
	if tv := f.pkg.TypesInfo.Types[e]; tv.IsNil() {
		return f.t.zeroOf(to)
	}
	from := f.typeOf(e)
	if isUntyped(from) {
		if tv := f.pkg.TypesInfo.Types[e]; tv.Value != nil {
			b := from.(*types.Basic)
			switch {
			case isString(to) && b.Info()&types.IsString != 0, isBool(to), (isInteger(to) || isFloat(to)) && b.Info()&types.IsNumeric != 0, isIface(to):
				return f.conv(e, to)
			}
			from = types.Default(from)
			return f.convVal(f.t.constOf(tv.Value, from, e.Pos()), from, to, e.Pos())
		}
		if b := from.(*types.Basic); b.Kind() == types.UntypedBool {
			return f.expr(e)
		}
	}
	if isIface(to) {
		return f.conv(e, to)
	}
	return f.convVal(f.expr(e), from, to, e.Pos())
}

func (f *fctx) convVal(v string, from, to types.Type, pos token.Pos) string {
	a, b := f.t.vt(from), f.t.vt(to)
	if isString(to) {
		switch u := under(from).(type) {
		case *types.Basic:
			if isString(from) {
				return v
			}
			if isInteger(from) {
				if a != "i32" {
					v = "(" + v + " as i32)"
				}
				return "str_of_rune(" + v + ")"
			}
		case *types.Slice:
			if f.t.vt(u.Elem()) == "u8" {
				return "str_of_bytes(" + v + ")"
			}
			return "str_of_runes(" + v + ")"
		}
	}
	if s, ok := under(to).(*types.Slice); ok && isString(from) {
		if f.t.vt(s.Elem()) == "u8" {
			return "bytes_of_str(" + v + ")"
		}
		return "runes_of_str(" + v + ")"
	}
	if a == b {
		return v
	}
	numA, numB := isInteger(from) || isFloat(from), isInteger(to) || isFloat(to)
	if numA && numB {
		if isFloat(from) && isInteger(to) {
			if a == "f32" {
				v = "(" + v + " as f64)"
			}
			if b == "u64" {
				return "f2u(" + v + ")"
			}
			if b == "i64" {
				return "f2i(" + v + ")"
			}
			return "(f2i(" + v + ") as " + b + ")"
		}
		return "(" + v + " as " + b + ")"
	}
	pa, okA := strings.CutPrefix(a, "*mut ")
	pb, okB := strings.CutPrefix(b, "*mut ")
	switch {
	case okA && okB:
		return "pcast<" + pa + ", " + pb + ">(" + v + ")"
	case okA && b == "u64":
		return "(paddr(" + v + ") as u64)"
	case a == "u64" && okB:
		return "((" + v + " as i64) as *mut " + pb + ")"
	}
	// Two struct types with the same fields.
	if _, ok := under(from).(*types.Struct); ok {
		n := f.tmp("t")
		f.line("let mut %s : %s = %s;", n, a, v)
		return "*pcast<" + a + ", " + b + ">(&mut " + n + " as *mut " + a + ")"
	}
	return f.t.fail(pos, "conversion of %s to %s", a, b)
}

func (f *fctx) builtin(name string, x *ast.CallExpr) string {
	arg := func(i int) string { return f.expr(x.Args[i]) }
	ty := func(i int) types.Type { return f.typeOf(x.Args[i]) }
	switch name {
	case "len", "cap":
		switch u := under(ty(0)).(type) {
		case *types.Map:
			return "map_len(" + arg(0) + ")"
		case *types.Array:
			return fmt.Sprintf("%di64", u.Len())
		case *types.Pointer:
			return fmt.Sprintf("%di64", under(u.Elem()).(*types.Array).Len())
		case *types.Chan:
			return "chan_len(" + arg(0) + ")"
		}
		s := arg(0)
		if name == "len" {
			return field(s, "n")
		}
		return field(s, "c")
	case "append":
		el := under(ty(0)).(*types.Slice).Elem()
		if tv := f.pkg.TypesInfo.Types[x.Args[0]]; tv.IsNil() {
			el = under(f.typeOf(x)).(*types.Slice).Elem()
		}
		st := types.NewSlice(el)
		if x.Ellipsis.IsValid() {
			v := f.exprs([]func() string{func() string { return f.conv(x.Args[0], st) }, func() string {
				if f.isNil(x.Args[1]) {
					return f.t.zeroOf(st)
				}
				return arg(1)
			}})
			if isString(ty(1)) {
				return "append_str(" + v[0] + ", " + v[1] + ")"
			}
			return "append_slice(" + v[0] + ", " + v[1] + ")"
		}
		if len(x.Args) == 1 {
			return f.conv(x.Args[0], st)
		}
		gen := []func() string{func() string { return f.conv(x.Args[0], st) }}
		for _, a := range x.Args[1:] {
			gen = append(gen, func() string { return f.conv(a, el) })
		}
		v := f.exprs(gen)
		if len(v) == 2 {
			return "append1(" + v[0] + ", " + v[1] + ")"
		}
		return "append_slice(" + v[0] + ", " + f.packSlice(v[1:], el) + ")"
	case "make":
		mt := f.typeOf(x)
		switch u := under(mt).(type) {
		case *types.Slice:
			gen := []func() string{func() string { return f.indexVal(x.Args[1]) }}
			if len(x.Args) > 2 {
				gen = append(gen, func() string { return f.indexVal(x.Args[2]) })
			}
			v := f.exprs(gen)
			if len(v) == 1 {
				v = append(v, f.temp(v[0]))
				v[0] = v[1]
			}
			return "slice_make<" + f.t.vt(u.Elem()) + ">(" + v[0] + ", " + v[1] + ")"
		case *types.Map:
			n := "0i64"
			if len(x.Args) > 1 {
				n = f.indexVal(x.Args[1])
			}
			return "map_new<" + f.t.kt(u.Key()) + ", " + f.t.vt(u.Elem()) + ">(" + n + ")"
		case *types.Chan:
			return "chan_new<" + f.t.vt(u.Elem()) + ">()"
		}
	case "new":
		if tv := f.pkg.TypesInfo.Types[x.Args[0]]; !tv.IsType() {
			el, _ := ptrElem(f.typeOf(x))
			return "box_<" + f.t.vt(el) + ">(" + f.conv(x.Args[0], el) + ")"
		}
		return "new_<" + f.t.vt(ty(0)) + ">()"
	case "copy":
		v := f.exprs([]func() string{func() string { return arg(0) }, func() string { return arg(1) }})
		if isString(ty(1)) {
			return "copy_str(" + v[0] + ", " + v[1] + ")"
		}
		return "slice_copy(" + v[0] + ", " + v[1] + ")"
	case "delete":
		m := under(ty(0)).(*types.Map)
		v := f.exprs([]func() string{func() string { return arg(0) }, func() string { return f.mapKey(x.Args[1], m.Key()) }})
		return "map_delete(" + v[0] + ", " + v[1] + ")"
	case "clear":
		if _, ok := under(ty(0)).(*types.Map); ok {
			return "map_clear(" + arg(0) + ")"
		}
		return "slice_clear(" + arg(0) + ")"
	case "min", "max":
		rt := f.typeOf(x)
		if isUntyped(rt) {
			rt = types.Default(rt)
		}
		var gen []func() string
		for _, a := range x.Args {
			gen = append(gen, func() string { return f.conv(a, rt) })
		}
		v := f.exprs(gen)
		r := v[0]
		fn := name + "_" + f.t.vt(rt)
		for _, b := range v[1:] {
			r = fn + "(" + r + ", " + b + ")"
		}
		return r
	case "panic":
		v := f.conv(x.Args[0], types.NewInterfaceType(nil, nil))
		if p := f.t.pkgs[f.t.std+"/sys"]; p != nil {
			return f.t.need(p.Types.Scope().Lookup("Panic").(*types.Func), nil, nil, "") + "(" + v + ")"
		}
		return "iface_fail(" + v + ".t)"
	case "recover":
		return "zero<Iface>()"
	case "print", "println":
		f.t.fail(x.Pos(), "print")
		return "unsupported_()"
	case "close":
		return "chan_close(" + arg(0) + ")"
	case "String": // unsafe
		v := f.exprs([]func() string{func() string { return arg(0) }, func() string { return f.indexVal(x.Args[1]) }})
		return "Str { p : " + v[0] + ", n : " + v[1] + " }"
	case "StringData", "SliceData":
		return field(arg(0), "p")
	case "Slice":
		v := f.exprs([]func() string{func() string { return arg(0) }, func() string { return f.temp(f.indexVal(x.Args[1])) }})
		el, _ := ptrElem(ty(0))
		return "Slice<" + f.t.vt(el) + "> { p : " + v[0] + ", n : " + v[1] + ", c : " + v[1] + " }"
	case "Add":
		v := f.exprs([]func() string{func() string { return arg(0) }, func() string { return f.indexVal(x.Args[1]) }})
		return "offset_mut(" + v[0] + ", " + v[1] + ")"
	case "Sizeof":
		return "(sizeof<" + f.t.vt(ty(0)) + ">() as u64)"
	}
	return f.t.fail(x.Pos(), "builtin %s", name)
}

// capv is a variable that a generated function value holds.
type capv struct{ name, vt, val string }

// closure writes a function that takes an environment, and gives a value of the function.
func (f *fctx) closure(caps []capv, params []string, sig *types.Signature, body string) string {
	r := f.root()
	*r.lits++
	name := fmt.Sprintf("%s_f%d", r.base, *r.lits)
	ret := f.t.vt(sig.Results())
	var b strings.Builder
	if len(caps) > 0 {
		fmt.Fprintf(&b, "struct Env_%s {\n", name)
		for _, c := range caps {
			fmt.Fprintf(&b, "  %s : %s,\n", c.name, c.vt)
		}
		fmt.Fprintf(&b, "}\nimpl Copy for Env_%s {}\n", name)
	}
	fmt.Fprintf(&b, "fn %s(env_ : *mut i8%s) -> %s { unsafe {\n", name, prefixed(params), ret)
	for _, c := range caps {
		fmt.Fprintf(&b, "  let %s = (*pcast<i8, Env_%s>(env_)).%s;\n", c.name, name, c.name)
	}
	b.WriteString(body)
	b.WriteString("} }\n")
	r.in.aux += b.String()
	ft := f.t.fnType(sig)
	if len(caps) == 0 {
		return ft + " { f : " + name + ", e : no_env() }"
	}
	env := f.tmp("env")
	f.line("let %s = new_<Env_%s>();", env, name)
	for _, c := range caps {
		v := c.val
		if !isName(v) && !isCallText(v) && !strings.HasPrefix(c.vt, "*") {
			v = f.temp(v)
		}
		f.line("(*%s).%s = %s;", env, c.name, v)
	}
	return ft + " { f : " + name + ", e : pcast<Env_" + name + ", i8>(" + env + ") }"
}

func prefixed(p []string) string {
	s := ""
	for _, x := range p {
		s += ", " + x
	}
	return s
}

// funcValue makes a value of a function, a method of a value, or a method expression.
func (f *fctx) funcValue(e ast.Expr) string {
	info := f.pkg.TypesInfo
	sig := f.sub(under(f.typeOf(e))).(*types.Signature)
	var params, names []string
	for i := range sig.Params().Len() {
		names = append(names, fmt.Sprintf("a%d", i))
		params = append(params, fmt.Sprintf("a%d : %s", i, f.t.vt(sig.Params().At(i).Type())))
	}
	ret := func(call string) string {
		if sig.Results().Len() == 0 {
			return "  " + call + ";\n"
		}
		return "  return " + call + ";\n"
	}
	if s, ok := ast.Unparen(e).(*ast.SelectorExpr); ok {
		if sel := info.Selections[s]; sel != nil && sel.Kind() == types.MethodExpr {
			c, ok := f.t.method("a0", false, sig.Params().At(0).Type(), sel.Obj().Pkg(), s.Sel.Name, f.typeArgs(s.Sel), f.in.name)
			if !ok {
				return f.t.fail(e.Pos(), "method expression")
			}
			return f.closure(nil, params, sig, ret(c.name+"("+strings.Join(append(c.args, names[1:]...), ", ")+")"))
		}
	}
	c, ok := f.funcRef(e)
	if !ok {
		return f.t.fail(e.Pos(), "function value %T", e)
	}
	var caps []capv
	if len(c.args) > 0 {
		s := ast.Unparen(e).(*ast.SelectorExpr)
		rt := f.recvType(s)
		caps = []capv{{"recv_", f.t.vt(rt), c.args[0]}}
		names = append([]string{"recv_"}, names...)
	} else if len(caps) == 0 {
		// One wrapper for each function is enough.
		key := c.name
		r := f.root()
		if w, ok := r.wraps[key]; ok {
			return f.t.fnType(sig) + " { f : " + w + ", e : no_env() }"
		}
		v := f.closure(nil, params, sig, ret(c.name+"("+strings.Join(names, ", ")+")"))
		r.wraps[key] = fmt.Sprintf("%s_f%d", r.base, *r.lits)
		return v
	}
	return f.closure(caps, params, sig, ret(c.name+"("+strings.Join(names, ", ")+")"))
}

// recvType gives the type that the receiver of a method value has when the method gets it.
func (f *fctx) recvType(s *ast.SelectorExpr) types.Type {
	rt := f.typeOf(s.X)
	obj, path, _ := types.LookupFieldOrMethod(rt, true, f.pkg.TypesInfo.Selections[s].Obj().Pkg(), s.Sel.Name)
	ty := rt
	for _, i := range path[:len(path)-1] {
		if e, ok := ptrElem(ty); ok {
			ty = e
		}
		ty = f.t.subst(under(ty).(*types.Struct).Field(i).Type(), nil)
	}
	if isIface(ty) {
		return ty
	}
	base, isPtr := ptrElem(ty)
	if !isPtr {
		base = ty
	}
	if _, want := types.Unalias(obj.(*types.Func).Signature().Recv().Type()).(*types.Pointer); want {
		return types.NewPointer(base)
	}
	return base
}

// child makes the state for a function inside this one.
func (f *fctx) child() *fctx {
	return &fctx{t: f.t, in: f.in, pkg: f.pkg, env: f.env, an: f.an, names: map[types.Object]string{}, w: &strings.Builder{},
		depth: 1, parent: f, capSet: map[types.Object]bool{}, owned: map[types.Object]bool{}}
}

func (f *fctx) funcLit(x *ast.FuncLit) string {
	sig := f.typeOf(x).(*types.Signature)
	orig := f.pkg.TypesInfo.TypeOf(x).(*types.Signature)
	c := f.child()
	var vars []*types.Var
	for i := range orig.Params().Len() {
		vars = append(vars, orig.Params().At(i))
	}
	var params []string
	body := c.capture(func() {
		params = c.paramList(vars)
		c.body(orig.Results(), x.Body)
	})
	return f.closure(f.captured(c), params, sig, body)
}

// captured lists the variables that the closure c takes from this function.
func (f *fctx) captured(c *fctx) []capv {
	var caps []capv
	for _, o := range c.caps {
		n, _ := f.lookup(o)
		vt := f.t.vt(f.sub(o.Type()))
		if f.isCell(o) {
			vt = "*mut " + vt
		}
		caps = append(caps, capv{n, vt, n})
	}
	return caps
}

// thunk makes a function value without parameters that does a call. It takes the arguments now.
func (f *fctx) thunk(x *ast.CallExpr) string {
	if lit, ok := ast.Unparen(x.Fun).(*ast.FuncLit); ok && len(x.Args) == 0 {
		if s := f.typeOf(lit).(*types.Signature); s.Results().Len() == 0 {
			return f.funcLit(lit)
		}
	}
	// The arguments are evaluated here. Only the call itself happens later.
	void := types.NewSignatureType(nil, nil, nil, nil, nil, false)
	call := f.call(x)
	open := strings.IndexByte(call, '(')
	if open <= 0 || !isName(call[:open]) {
		return f.t.fail(x.Pos(), "deferred call")
	}
	args := splitArgs(call[open+1 : len(call)-1])
	tys := f.thunkTypes(x, len(args))
	var caps []capv
	var names []string
	for i, a := range args {
		n := fmt.Sprintf("d%d_", i)
		caps = append(caps, capv{n, tys[i], a})
		names = append(names, n)
	}
	return f.closure(caps, nil, void, "  "+call[:open]+"("+strings.Join(names, ", ")+");\n")
}

// thunkTypes gives the types of the arguments of the call that call() writes.
func (f *fctx) thunkTypes(x *ast.CallExpr, n int) []string {
	var r []string
	fun := ast.Unparen(x.Fun)
	if id := calleeIdent(fun); id != nil {
		if b, ok := f.pkg.TypesInfo.Uses[id].(*types.Builtin); ok {
			if b.Name() == "delete" {
				m := under(f.typeOf(x.Args[0])).(*types.Map)
				return []string{f.t.vt(m), f.t.kt(m.Key())}
			}
			for _, a := range x.Args {
				r = append(r, f.t.vt(f.typeOf(a)))
			}
			return r
		}
	}
	sig := under(f.typeOf(fun)).(*types.Signature)
	if n > sig.Params().Len() {
		if s, ok := fun.(*ast.SelectorExpr); ok && f.pkg.TypesInfo.Selections[s] != nil && f.pkg.TypesInfo.Selections[s].Kind() == types.MethodVal {
			r = append(r, f.t.vt(f.recvType(s)))
		} else {
			r = append(r, f.t.vt(f.typeOf(fun)))
		}
	}
	for i := range sig.Params().Len() {
		r = append(r, f.t.vt(sig.Params().At(i).Type()))
	}
	return r
}

func splitArgs(s string) []string {
	var r []string
	d, start := 0, 0
	str := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case str && c == '\\':
			i++
		case c == '"':
			str = !str
		case str:
		case c == '(' || c == '{' || c == '<' && i > 0 && s[i-1] != ' ':
			d++
		case c == ')' || c == '}' || c == '>' && d > 0 && i > 0 && s[i-1] != ' ' && s[i-1] != '-':
			d--
		case c == ',' && d == 0:
			r = append(r, strings.TrimSpace(s[start:i]))
			start = i + 1
		}
	}
	if t := strings.TrimSpace(s[start:]); t != "" {
		r = append(r, t)
	}
	return r
}
