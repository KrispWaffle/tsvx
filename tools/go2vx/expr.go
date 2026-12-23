package main

import (
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return fmt.Sprintf("%x", h[:5])
}

// deref gives the place that a pointer expression points at.
func deref(p string) string {
	if strings.HasPrefix(p, "(&mut ") {
		if i := strings.LastIndex(p, " as *mut "); i > 0 && balanced(p[6:i]) {
			return p[6:i]
		}
	}
	return "*" + p
}

func balanced(s string) bool {
	d := 0
	for _, c := range s {
		switch c {
		case '(':
			d++
		case ')':
			d--
			if d < 0 {
				return false
			}
		}
	}
	return d == 0
}

// addrOf gives a pointer to a place of type vt.
func addrOf(place, vt string) string {
	if strings.HasPrefix(place, "*") {
		return place[1:]
	}
	return "(&mut " + place + " as *mut " + vt + ")"
}

// field gives the place of a field.
func field(place, name string) string {
	if strings.HasPrefix(place, "*") {
		return "(" + place + ")." + name
	}
	return place + "." + name
}

func strLit(s string) string {
	if s == "" {
		return "zero<Str>()"
	}
	ok := utf8.ValidString(s)
	for i := 0; ok && i < len(s); i++ {
		if c := s[i]; c == 0x7f || c < 0x20 && c != '\n' && c != '\t' && c != '\r' {
			ok = false
		}
	}
	if !ok || strings.ContainsAny(s, "\u2028\u2029\ufeff\u0085") {
		return fmt.Sprintf("lit_hex(\"%x\", %di64)", s, len(s))
	}
	r := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n", "\t", "\\t", "\r", "\\r").Replace(s)
	return fmt.Sprintf("lit(\"%s\", %di64)", r, len(s))
}

// constOf gives a constant as a literal of a type.
func (t *Tr) constOf(v constant.Value, ty types.Type, pos token.Pos) string {
	vt := t.vt(ty)
	switch vt {
	case "bool":
		return strconv.FormatBool(constant.BoolVal(v))
	case "Str":
		return strLit(constant.StringVal(v))
	case "f64", "f32":
		x, _ := constant.Float64Val(constant.ToFloat(v))
		return floatLit(x, vt)
	case "i8", "i16", "i32", "i64", "u8", "u16", "u32", "u64":
		iv := constant.ToInt(v)
		if iv.Kind() != constant.Int {
			return t.fail(pos, "constant %s as %s", v, vt)
		}
		s := iv.ExactString()
		if s == "-9223372036854775808" {
			return "(-9223372036854775807i64 - 1i64)"
		}
		if s[0] == '-' {
			return "(" + s + vt + ")"
		}
		return s + vt
	}
	return t.fail(pos, "constant of type %s", ty)
}

func floatLit(x float64, vt string) string {
	if math.IsInf(x, 0) || math.IsNaN(x) {
		return fmt.Sprintf("f64_from_bits(%du64)", math.Float64bits(x))
	}
	s := strconv.FormatFloat(x, 'g', -1, 64)
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	s = strings.Replace(s, "e+", "e", 1)
	if s[0] == '-' {
		return "(" + s + vt + ")"
	}
	return s + vt
}

// constUse names a typed package constant, or gives its value.
func (f *fctx) constUse(e ast.Expr, v constant.Value, ty types.Type) string {
	var id *ast.Ident
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		id = x
	case *ast.SelectorExpr:
		id = x.Sel
	}
	if id != nil {
		if c, ok := f.pkg.TypesInfo.Uses[id].(*types.Const); ok && c.Pkg() != nil && c.Parent() == c.Pkg().Scope() {
			if _, ok := types.Unalias(c.Type()).(*types.Named); ok && types.Identical(f.sub(c.Type()), ty) {
				vt := f.t.vt(ty)
				if vt != "Str" && vt != "f64" {
					return f.t.constName(c)
				}
			}
		}
	}
	return f.t.constOf(v, ty, e.Pos())
}

func (t *Tr) constName(c *types.Const) string {
	if r, ok := t.canonObj(c).(*types.Const); ok {
		c = r
	}
	if n, ok := t.consts[c]; ok {
		return n
	}
	n := t.pkgName(c.Pkg().Path()) + "_" + ident(c.Name())
	t.consts[c] = n
	t.constOrder = append(t.constOrder, c)
	return n
}

// needsSpill says whether the value of an expression can change when other code runs first.
func needsSpill(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '(' || c == '*' || c == '.' || c == '<' {
			return !strings.HasPrefix(s, "zero<") && !strings.HasPrefix(s, "null_mut<") && !strings.HasPrefix(s, "lit(")
		}
	}
	return s != "" && s[0] >= 'a' && s != "true" && s != "false"
}

// exprs evaluates several expressions in order. When a later one needs statements of its own, the
// earlier ones go into variables first.
func (f *fctx) exprs(gen []func() string) []string {
	vals := make([]string, len(gen))
	pre := make([]string, len(gen))
	last := -1
	for i, g := range gen {
		pre[i] = f.capture(func() { vals[i] = g() })
		if pre[i] != "" {
			last = i
		}
	}
	for i := range gen {
		f.w.WriteString(pre[i])
		if i < last && needsSpill(vals[i]) {
			n := f.tmp("t")
			f.line("let %s = %s;", n, vals[i])
			vals[i] = n
		}
	}
	return vals
}

// conv evaluates e as a value of type to.
func (f *fctx) conv(e ast.Expr, to types.Type) string {
	info := f.pkg.TypesInfo
	tv := info.Types[e]
	if tv.IsNil() {
		return f.t.zeroOf(to)
	}
	if tv.Value != nil {
		if isIface(to) {
			from := f.sub(tv.Type)
			if b, ok := from.(*types.Basic); ok && b.Info()&types.IsUntyped != 0 {
				from = types.Default(from)
			}
			return f.t.toIface(f.constUse(e, tv.Value, from), from, to)
		}
		return f.constUse(e, tv.Value, to)
	}
	from := f.typeOf(e)
	if b, ok := from.(*types.Basic); ok && b.Kind() == types.UntypedBool && isIface(to) {
		from = types.Typ[types.Bool]
	}
	return f.coerce(f.expr(e), from, to)
}

func (f *fctx) coerce(v string, from, to types.Type) string {
	if isIface(to) && !isIface(from) {
		return f.t.toIface(v, from, to)
	}
	return v
}

// toIface puts a value in an interface.
func (t *Tr) toIface(v string, from, to types.Type) string {
	id := t.tidOf(from, true)
	vt := t.vt(from)
	if e, ok := strings.CutPrefix(vt, "*mut "); ok {
		return fmt.Sprintf("iface_ptr<%s>(%s, %s)", e, id, v)
	}
	return fmt.Sprintf("iface_val<%s>(%s, %s)", vt, id, v)
}

// fromIface takes the value of a known type out of an interface.
func (t *Tr) fromIface(v string, ty types.Type) string {
	vt := t.vt(ty)
	if e, ok := strings.CutPrefix(vt, "*mut "); ok {
		return fmt.Sprintf("pcast<i8, %s>(%s.d)", e, v)
	}
	return fmt.Sprintf("*pcast<i8, %s>(%s.d)", vt, v)
}

func (f *fctx) expr(e ast.Expr) string {
	info := f.pkg.TypesInfo
	if tv, ok := info.Types[e]; ok && tv.Value != nil {
		return f.constUse(e, tv.Value, f.sub(tv.Type))
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return f.expr(x.X)
	case *ast.Ident:
		return f.identExpr(x)
	case *ast.SelectorExpr:
		return f.selector(x)
	case *ast.StarExpr:
		return deref(f.expr(x.X))
	case *ast.UnaryExpr:
		return f.unary(x)
	case *ast.BinaryExpr:
		return f.binary(x)
	case *ast.CallExpr:
		return f.call(x)
	case *ast.CompositeLit:
		return f.composite(x, f.typeOf(x))
	case *ast.FuncLit:
		return f.funcLit(x)
	case *ast.IndexExpr:
		return f.index(x)
	case *ast.IndexListExpr:
		return f.funcValue(x)
	case *ast.SliceExpr:
		return f.slice(x)
	case *ast.TypeAssertExpr:
		v := f.exprTemp(x.X)
		ty := f.typeOf(x)
		if isIface(ty) {
			return fmt.Sprintf("iface_must(%s, %s)", v, f.t.implCall(ty, v+".t"))
		}
		f.line("iface_check(%s, %s);", v, f.t.tid(ty))
		return f.t.fromIface(v, ty)
	}
	return f.t.fail(e.Pos(), "expression %T", e)
}

// exprTemp evaluates e and gives a name that can be used more than once.
func (f *fctx) exprTemp(e ast.Expr) string { return f.temp(f.expr(e)) }

func (f *fctx) temp(v string) string {
	if !needsSpill(v) || isName(v) {
		return v
	}
	n := f.tmp("t")
	f.line("let %s = %s;", n, v)
	return n
}

func isName(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func (f *fctx) identExpr(x *ast.Ident) string {
	switch o := f.pkg.TypesInfo.ObjectOf(x).(type) {
	case *types.Var:
		return f.varExpr(o)
	case *types.Func:
		return f.funcValue(x)
	case *types.Nil:
		return "null_mut<i8>()"
	}
	return f.t.fail(x.Pos(), "identifier %s", x.Name)
}

func (f *fctx) varExpr(o *types.Var) string {
	if o.Pkg() != nil && o.Parent() == o.Pkg().Scope() {
		return f.t.global(o)
	}
	return f.varPlace(o)
}

// global gives the place of a package variable.
func (t *Tr) global(v *types.Var) string {
	v = t.canonObj(v).(*types.Var)
	g, ok := t.globals[v]
	if !ok {
		g = &globalInfo{name: ident(v.Name()), pkg: t.pkgName(v.Pkg().Path()), typ: t.subst(v.Type(), nil)}
		t.globals[v] = g
		t.vt(g.typ)
		t.initVar(v)
	}
	return "(*g_" + g.pkg + "())." + g.name
}

// place gives the place of an addressable expression.
func (f *fctx) place(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return f.place(x.X)
	case *ast.Ident:
		if o, ok := f.pkg.TypesInfo.ObjectOf(x).(*types.Var); ok {
			return f.varExpr(o)
		}
	case *ast.StarExpr:
		return deref(f.expr(x.X))
	case *ast.SelectorExpr:
		return f.selector(x)
	case *ast.IndexExpr:
		return f.index(x)
	case *ast.CompositeLit, *ast.CallExpr:
		// Not addressable in Go, but methods and arrays reach here with a value.
		n := f.tmp("t")
		vt := f.t.vt(f.typeOf(e))
		f.line("let %s = box_<%s>(%s);", n, vt, f.expr(e))
		return "*" + n
	}
	return f.t.fail(e.Pos(), "place %T", e)
}

func (f *fctx) addr(e ast.Expr) string {
	return addrOf(f.place(e), f.t.vt(f.typeOf(e)))
}

// walkFields follows embedded fields from a value of type ty. It gives the place reached.
func (f *fctx) walkFields(place string, ty types.Type, path []int) (string, types.Type) {
	for _, i := range path {
		if e, ok := ptrElem(ty); ok {
			place, ty = deref(place), e
		}
		st, ok := under(ty).(*types.Struct)
		if !ok {
			return f.t.fail(0, "field of %s", ty), ty
		}
		f.t.vt(ty)
		fd := st.Field(i)
		place, ty = field(place, ident(fd.Name())), f.t.subst(fd.Type(), nil)
	}
	return place, ty
}

// placeOrValue gives a place when e has one, else its value.
func (f *fctx) placeOrValue(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return f.placeOrValue(x.X)
	case *ast.Ident, *ast.SelectorExpr, *ast.StarExpr, *ast.IndexExpr:
		if tv := f.pkg.TypesInfo.Types[e]; tv.Value == nil {
			return f.expr(x)
		}
	}
	return f.expr(e)
}

func (f *fctx) selector(x *ast.SelectorExpr) string {
	info := f.pkg.TypesInfo
	s := info.Selections[x]
	if s == nil { // package.Name
		switch o := info.Uses[x.Sel].(type) {
		case *types.Var:
			return f.t.global(o)
		case *types.Func:
			return f.funcValue(x)
		}
		return f.t.fail(x.Pos(), "selector %s", x.Sel.Name)
	}
	if s.Kind() != types.FieldVal {
		return f.funcValue(x)
	}
	rt := f.typeOf(x.X)
	obj, path, _ := types.LookupFieldOrMethod(rt, true, s.Obj().Pkg(), x.Sel.Name)
	if obj == nil {
		return f.t.fail(x.Pos(), "field %s of %s", x.Sel.Name, rt)
	}
	p, _ := f.walkFields(f.placeOrValue(x.X), rt, path)
	return p
}

func (f *fctx) unary(x *ast.UnaryExpr) string {
	switch x.Op {
	case token.AND:
		if c, ok := ast.Unparen(x.X).(*ast.CompositeLit); ok {
			return f.newComposite(c, f.typeOf(c))
		}
		return f.addr(x.X)
	case token.NOT:
		return "(!" + f.expr(x.X) + ")"
	case token.SUB:
		ty := f.typeOf(x)
		if isFloat(ty) {
			return "(-" + f.expr(x.X) + ")"
		}
		return "(0" + f.t.vt(ty) + " - " + f.expr(x.X) + ")"
	case token.ADD:
		return f.expr(x.X)
	case token.XOR:
		return "(!" + f.expr(x.X) + ")"
	case token.ARROW:
		return "chan_recv2(" + f.expr(x.X) + ").0"
	}
	return f.t.fail(x.Pos(), "unary %s", x.Op)
}

func (f *fctx) binary(x *ast.BinaryExpr) string {
	info := f.pkg.TypesInfo
	switch x.Op {
	case token.LAND, token.LOR:
		a := f.expr(x.X)
		var b string
		pre := f.capture(func() { f.depth++; b = f.expr(x.Y); f.depth-- })
		op := "&&"
		if x.Op == token.LOR {
			op = "||"
		}
		if pre == "" {
			return "(" + a + " " + op + " " + b + ")"
		}
		ind := strings.Repeat("  ", f.depth)
		if x.Op == token.LAND {
			return "(if " + a + " {\n" + pre + ind + "  " + b + "\n" + ind + "} else { false })"
		}
		return "(if " + a + " { true } else {\n" + pre + ind + "  " + b + "\n" + ind + "})"
	case token.EQL, token.NEQ:
		return f.equal(x)
	case token.SHL, token.SHR:
		return f.shift(x.X, x.Y, x.Op, f.typeOf(x), x.X)
	}
	ty := f.typeOf(x.X)
	if tv := info.Types[x.X]; tv.Value != nil || isUntyped(ty) {
		if ty2 := f.typeOf(x.Y); !isUntyped(ty2) {
			ty = ty2
		}
	}
	if b, ok := ty.(*types.Basic); ok && b.Info()&types.IsUntyped != 0 {
		ty = types.Default(ty)
	}
	v := f.exprs([]func() string{func() string { return f.conv(x.X, ty) }, func() string { return f.conv(x.Y, ty) }})
	return f.t.arith(v[0], v[1], x.Op, ty, x.Pos())
}

func isUntyped(ty types.Type) bool {
	b, ok := ty.(*types.Basic)
	return ok && b.Info()&types.IsUntyped != 0
}

func (t *Tr) arith(a, b string, op token.Token, ty types.Type, pos token.Pos) string {
	if isString(ty) {
		switch op {
		case token.ADD:
			if in, ok := strings.CutPrefix(a, "str_cat("); ok && balanced(in[:len(in)-1]) {
				return "str_cat3(" + in[:len(in)-1] + ", " + b + ")"
			}
			return "str_cat(" + a + ", " + b + ")"
		case token.LSS, token.GTR, token.LEQ, token.GEQ:
			return "(str_cmp(" + a + ", " + b + ") " + op.String() + " 0i64)"
		}
	}
	switch op {
	case token.ADD, token.SUB, token.MUL, token.QUO, token.REM, token.AND, token.OR, token.XOR, token.LSS, token.GTR, token.LEQ, token.GEQ:
		return "(" + a + " " + op.String() + " " + b + ")"
	case token.AND_NOT:
		return "(" + a + " & (!" + b + "))"
	}
	return t.fail(pos, "operator %s", op)
}

func (f *fctx) shift(l, r ast.Expr, op token.Token, ty types.Type, at ast.Expr) string {
	return f.shiftVal(func() string { return f.conv(l, ty) }, r, op, ty)
}

func (f *fctx) shiftVal(l func() string, r ast.Expr, op token.Token, ty types.Type) string {
	vt := f.t.vt(ty)
	sym := " << "
	if op == token.SHR || op == token.SHR_ASSIGN {
		sym = " >> "
	}
	if tv := f.pkg.TypesInfo.Types[r]; tv.Value != nil {
		n, _ := constant.Int64Val(constant.ToInt(tv.Value))
		bits := map[string]int64{"i8": 8, "u8": 8, "i16": 16, "u16": 16, "i32": 32, "u32": 32, "i64": 64, "u64": 64}[vt]
		if n >= bits {
			if sym == " >> " && vt[0] == 'i' {
				n = bits - 1
			} else {
				return "0" + vt
			}
		}
		return fmt.Sprintf("(%s%s%d%s)", l(), sym, n, vt)
	}
	v := f.exprs([]func() string{l, func() string { return f.expr(r) }})
	name := "shl_"
	if sym == " >> " {
		name = "shr_"
	}
	wide := "i64"
	if vt[0] == 'u' {
		wide = "u64"
	}
	a, n := v[0], v[1]
	if vt != wide {
		a = "(" + a + " as " + wide + ")"
	}
	if f.t.vt(f.typeOf(r)) != "i64" {
		n = "(" + n + " as i64)"
	}
	s := name + wide + "(" + a + ", " + n + ")"
	if vt != wide {
		s = "(" + s + " as " + vt + ")"
	}
	return s
}

func (f *fctx) isNil(e ast.Expr) bool { return f.pkg.TypesInfo.Types[e].IsNil() }

func (f *fctx) nilTest(e ast.Expr) string {
	v := f.expr(e)
	switch under(f.typeOf(e)).(type) {
	case *types.Interface:
		return "(" + field(v, "t") + " == 0i64)"
	case *types.Slice:
		return "nil(" + field(v, "p") + ")"
	case *types.Signature:
		return "nil(" + field(v, "e") + ")"
	}
	return "nil(" + v + ")"
}

func (f *fctx) equal(x *ast.BinaryExpr) string {
	not := func(s string) string {
		if x.Op == token.EQL {
			return s
		}
		if a, ok := strings.CutPrefix(s, "("); ok && strings.Count(s, " == ") == 1 && balanced(a[:len(a)-1]) && !strings.ContainsAny(s, "{") {
			return strings.Replace(s, " == ", " != ", 1)
		}
		return "(!" + s + ")"
	}
	if f.isNil(x.Y) {
		return not(f.nilTest(x.X))
	}
	if f.isNil(x.X) {
		return not(f.nilTest(x.Y))
	}
	ta, tb := f.typeOf(x.X), f.typeOf(x.Y)
	ty := ta
	if isUntyped(ta) || f.pkg.TypesInfo.Types[x.X].Value != nil && !isUntyped(tb) {
		ty = tb
	}
	if isIface(tb) && !isIface(ta) {
		ty = tb
	}
	if isUntyped(ty) {
		ty = types.Default(ty)
	}
	v := f.exprs([]func() string{func() string { return f.conv(x.X, ty) }, func() string { return f.conv(x.Y, ty) }})
	if isString(ty) {
		if v[1] == "zero<Str>()" {
			return not("(" + field(v[0], "n") + " == 0i64)")
		}
	}
	if isBool(ty) {
		if v[1] == "true" {
			return not(v[0])
		}
	}
	return not(f.t.eqExpr(v[0], v[1], ty))
}

// arrayBase gives a pointer to an array.
func (f *fctx) arrayBase(e ast.Expr) (string, *types.Array) {
	ty := f.typeOf(e)
	if el, ok := ptrElem(ty); ok {
		return f.expr(e), under(el).(*types.Array)
	}
	return f.addr(e), under(ty).(*types.Array)
}

func (f *fctx) index(x *ast.IndexExpr) string {
	if tv := f.pkg.TypesInfo.Types[x.X]; tv.IsValue() {
		if _, ok := under(f.typeOf(x.X)).(*types.Signature); ok {
			return f.funcValue(x)
		}
	}
	ty := f.typeOf(x.X)
	int64T := types.Typ[types.Int]
	idx := func() string { return f.indexVal(x.Index) }
	_ = int64T
	switch u := under(ty).(type) {
	case *types.Slice:
		v := f.exprs([]func() string{func() string { return f.expr(x.X) }, idx})
		return "*atp(" + v[0] + ", " + v[1] + ")"
	case *types.Basic:
		v := f.exprs([]func() string{func() string { return f.expr(x.X) }, idx})
		return "str_at(" + v[0] + ", " + v[1] + ")"
	case *types.Map:
		v := f.mapArgs(x, u)
		return "map_get(" + v + ")"
	case *types.Array, *types.Pointer:
		var a *types.Array
		v := f.exprs([]func() string{func() string { p, arr := f.arrayBase(x.X); a = arr; return p }, idx})
		at := types.Type(a)
		return fmt.Sprintf("*arr_at<%s, %s>(%s, %s, %di64)", f.t.vt(at), f.t.vt(a.Elem()), v[0], v[1], a.Len())
	}
	return f.t.fail(x.Pos(), "index of %s", ty)
}

func (f *fctx) indexVal(e ast.Expr) string {
	if tv := f.pkg.TypesInfo.Types[e]; tv.Value != nil {
		return f.t.constOf(tv.Value, types.Typ[types.Int], e.Pos())
	}
	v := f.expr(e)
	if f.t.vt(f.typeOf(e)) != "i64" {
		v = "(" + v + " as i64)"
	}
	return v
}

func (f *fctx) mapArgs(x *ast.IndexExpr, m *types.Map) string {
	v := f.exprs([]func() string{func() string { return f.expr(x.X) }, func() string { return f.mapKey(x.Index, m.Key()) }})
	return v[0] + ", " + v[1]
}

func (f *fctx) mapKey(e ast.Expr, ty types.Type) string {
	return f.t.wrapKey(f.conv(e, ty), ty)
}

func (t *Tr) wrapKey(v string, ty types.Type) string {
	kt := t.kt(ty)
	if strings.HasPrefix(kt, "PtrKey<") {
		return kt + " { p : " + v + " }"
	}
	return v
}

func (f *fctx) slice(x *ast.SliceExpr) string {
	ty := f.typeOf(x.X)
	gen := []func() string{}
	arr := false
	var a *types.Array
	switch under(ty).(type) {
	case *types.Array, *types.Pointer:
		arr = true
		gen = append(gen, func() string { p, y := f.arrayBase(x.X); a = y; return p })
	default:
		gen = append(gen, func() string { return f.expr(x.X) })
	}
	for _, e := range []ast.Expr{x.Low, x.High, x.Max} {
		if e != nil {
			gen = append(gen, func() string { return f.indexVal(e) })
		}
	}
	v := f.exprs(gen)
	base := v[0]
	v = v[1:]
	lo := "0i64"
	if x.Low != nil {
		lo, v = v[0], v[1:]
	}
	hi := ""
	if x.High != nil {
		hi, v = v[0], v[1:]
	}
	if arr {
		if hi == "" {
			hi = fmt.Sprintf("%di64", a.Len())
		}
		return fmt.Sprintf("arr_slice<%s, %s>(%s, %s, %s, %di64)", f.t.vt(a), f.t.vt(a.Elem()), base, lo, hi, a.Len())
	}
	if hi == "" {
		base = f.temp(base)
		hi = field(base, "n")
	}
	if isString(ty) {
		return "str_sub(" + base + ", " + lo + ", " + hi + ")"
	}
	if x.Max != nil {
		return "slice_sub3(" + base + ", " + lo + ", " + hi + ", " + v[0] + ")"
	}
	return "slice_sub(" + base + ", " + lo + ", " + hi + ")"
}

// composite gives the value of a composite literal.
func (f *fctx) composite(x *ast.CompositeLit, ty types.Type) string {
	switch u := under(ty).(type) {
	case *types.Struct:
		vt := f.t.vt(ty)
		if len(x.Elts) == 0 {
			return f.t.zeroOf(ty)
		}
		si := f.t.structs[vt]
		if (len(si.fields) <= 8 || len(x.Elts)*2 >= len(si.fields)) && !hasPromoted(x, u) {
			names, vals, _ := f.structVals(x, u)
			got := map[string]string{}
			for i, n := range names {
				got[n] = vals[i]
			}
			var p []string
			for _, fd := range si.fields {
				v, ok := got[fd.name]
				if !ok {
					v = f.t.zeroOf(fd.typ)
				}
				p = append(p, fd.name+" : "+v)
			}
			return vt + " { " + strings.Join(p, ", ") + " }"
		}
		n := f.tmp("t")
		names, vals, tys := f.structVals(x, u)
		f.line("let mut %s : %s = zero<%s>();", n, vt, vt)
		for i := range names {
			f.set(n+"."+names[i], vals[i], tys[i])
		}
		return n
	case *types.Slice:
		return f.sliceLit(x, u.Elem())
	case *types.Array:
		if len(x.Elts) == 0 {
			return f.t.zeroOf(ty)
		}
		return deref(f.newComposite(x, ty))
	case *types.Map:
		n := f.tmp("m")
		kt, vt := f.t.kt(u.Key()), f.t.vt(u.Elem())
		f.line("let %s = map_new<%s, %s>(%di64);", n, kt, vt, len(x.Elts))
		for _, e := range x.Elts {
			kv := e.(*ast.KeyValueExpr)
			v := f.exprs([]func() string{func() string { return f.t.wrapKey(f.element(kv.Key, u.Key()), u.Key()) }, func() string { return f.element(kv.Value, u.Elem()) }})
			f.line("map_set(%s, %s, %s);", n, v[0], v[1])
		}
		return n
	case *types.Pointer:
		return f.newComposite(x, u.Elem())
	}
	return f.t.fail(x.Pos(), "composite literal of %s", ty)
}

// element gives an element of a composite literal, whose type may be left out.
func (f *fctx) element(e ast.Expr, ty types.Type) string {
	if c, ok := e.(*ast.CompositeLit); ok && c.Type == nil {
		return f.composite(c, ty)
	}
	return f.conv(e, ty)
}

// hasPromoted says whether a literal names a field of an embedded struct.
func hasPromoted(x *ast.CompositeLit, st *types.Struct) bool {
	for _, e := range x.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok && directField(st, kv.Key.(*ast.Ident).Name) == nil {
			return true
		}
	}
	return false
}

func directField(st *types.Struct, name string) *types.Var {
	for i := range st.NumFields() {
		if st.Field(i).Name() == name {
			return st.Field(i)
		}
	}
	return nil
}

func (f *fctx) structVals(x *ast.CompositeLit, st *types.Struct) (names, vals []string, tys []types.Type) {
	var gen []func() string
	for i, e := range x.Elts {
		var name string
		var ty types.Type
		val := e
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			key := kv.Key.(*ast.Ident)
			val = kv.Value
			if fd := directField(st, key.Name); fd != nil {
				name, ty = ident(key.Name), fd.Type()
			} else {
				obj, path, _ := types.LookupFieldOrMethod(st, true, f.pkg.Types, key.Name)
				if obj == nil {
					f.t.fail(x.Pos(), "field %s in literal", key.Name)
					continue
				}
				in := types.Type(st)
				for _, j := range path {
					fd := under(in).(*types.Struct).Field(j)
					if name != "" {
						name += "."
					}
					name += ident(fd.Name())
					in = fd.Type()
				}
				ty = in
			}
		} else {
			name, ty = ident(st.Field(i).Name()), st.Field(i).Type()
		}
		ty = f.sub(ty)
		names, tys = append(names, name), append(tys, ty)
		gen = append(gen, func() string { return f.element(val, ty) })
	}
	return names, f.exprs(gen), tys
}

// newComposite gives a pointer to a new composite value.
func (f *fctx) newComposite(x *ast.CompositeLit, ty types.Type) string {
	vt := f.t.vt(ty)
	switch u := under(ty).(type) {
	case *types.Struct:
		if len(x.Elts) == 0 {
			return "new_<" + vt + ">()"
		}
		names, vals, tys := f.structVals(x, u)
		n := f.tmp("n")
		f.line("let %s = new_<%s>();", n, vt)
		for i := range names {
			f.set("(*"+n+")."+names[i], vals[i], tys[i])
		}
		return n
	case *types.Array:
		n := f.tmp("n")
		f.line("let %s = new_<%s>();", n, vt)
		f.elements(x, func(i int64, v string) {
			f.line("*offset_mut(pcast<%s, %s>(%s), %di64) = %s;", vt, f.t.vt(u.Elem()), n, i, v)
		}, u.Elem())
		return n
	}
	return "box_<" + vt + ">(" + f.composite(x, ty) + ")"
}

func (f *fctx) elements(x *ast.CompositeLit, put func(i int64, v string), ty types.Type) int64 {
	i, n := int64(0), int64(0)
	for _, e := range x.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			i, _ = constant.Int64Val(constant.ToInt(f.pkg.TypesInfo.Types[kv.Key].Value))
			e = kv.Value
		}
		if put != nil {
			put(i, f.element(e, ty))
		}
		i++
		n = max(n, i)
	}
	return n
}

func (f *fctx) sliceLit(x *ast.CompositeLit, elem types.Type) string {
	vt := f.t.vt(elem)
	n := f.elements(x, nil, elem)
	if n == 0 {
		return "slice_make<" + vt + ">(0i64, 0i64)"
	}
	keyed := false
	for _, e := range x.Elts {
		if _, ok := e.(*ast.KeyValueExpr); ok {
			keyed = true
		}
	}
	if n <= 4 && !keyed {
		var gen []func() string
		for _, e := range x.Elts {
			gen = append(gen, func() string { return f.element(e, elem) })
		}
		return fmt.Sprintf("slice%d<%s>(%s)", n, vt, strings.Join(f.exprs(gen), ", "))
	}
	s := f.tmp("s")
	f.line("let %s = slice_make<%s>(%di64, %di64);", s, vt, n, n)
	f.elements(x, func(i int64, v string) {
		f.line("*offset_mut(%s.p, %di64) = %s;", s, i, v)
	}, elem)
	return s
}
