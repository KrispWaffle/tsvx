package main

import (
	"crypto/sha256"
	"fmt"
	"go/types"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

// typeMap keys values by type identity.
type typeMap struct{ m typeutil.Map }

func (m *typeMap) get(t types.Type) (any, bool) {
	v := m.m.At(t)
	return v, v != nil
}
func (m *typeMap) set(t types.Type, v any) { m.m.Set(t, v) }

type structInfo struct {
	name   string
	typ    types.Type // Named or Struct
	st     *types.Struct
	fields []fieldInfo
	pkg    string
	named  bool
	file   string
	doc    string
}

type fieldInfo struct {
	name string
	typ  types.Type
	vt   string
}

// Words that a local variable or a field cannot use: Vx keywords, and names of the runtime.
var reserved = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`fn let mut for in if else loop while break continue return spawn tasks on where
transfer transfer_async unroll across match struct unsafe safe extern pub trait type impl comptime import assert enum as
grad vjp jvp requires ensures invariant macro_rules Topology Memory ref Verified Distinct DisjointRanges Pinned
HardwareState true false self Self const pkg sealed get set void bool
i4 i8 i16 i32 i64 i128 i256 u4 u8 u16 u32 u64 u128 u256 usize isize f16 bf16 f32 f64 Tensor String Vec Box Option Result
at atp at_in lit zero new_ box_ nil peq main print println panic abort select null null_mut offset add sub copy eq is_null read write alloc grow dealloc
find_byte swap replace drop forget sizeof size_of mix mix2 str_eq Str Slice Map Iface min max clone unreachable todo not
assume linear raw lanes blocks ptr mem slice map func str fmt lit_hex put_rune inputs returns dialects effect valid initialized overlaps frees static dyn move async await yield crate super use mod union old result range`) {
		reserved[w] = true
	}
}

func ident(s string) string {
	if reserved[s] {
		return s + "_"
	}
	for _, r := range s {
		if r > 127 {
			var b strings.Builder
			for _, r := range s {
				if r > 127 {
					fmt.Fprintf(&b, "u%x", r)
				} else {
					b.WriteRune(r)
				}
			}
			return b.String()
		}
	}
	return s
}

func (t *Tr) pkgName(path string) string {
	if p, ok := t.replace[path]; ok {
		path = p
	}
	if s, ok := t.short[path]; ok {
		return s
	}
	s := path[strings.LastIndexByte(path, '/')+1:]
	if s == "v2" {
		s = "json2"
	}
	s = strings.NewReplacer("-", "_", ".", "_").Replace(s)
	if reserved[s] {
		s = "go" + s
	}
	for {
		if other, ok := t.shorts[s]; !ok || other == path {
			break
		}
		if strings.HasPrefix(path, "internal/") {
			s = "i" + s
		} else {
			s = "go" + s
		}
	}
	t.short[path], t.shorts[s] = s, path
	return s
}

// canonNamed maps a type of a replaced standard package to its replacement.
func (t *Tr) canonObj(o types.Object) types.Object {
	if o == nil || o.Pkg() == nil {
		return o
	}
	rp, ok := t.replace[o.Pkg().Path()]
	if !ok {
		return o
	}
	p := t.pkgs[rp]
	if fn, ok := o.(*types.Func); ok {
		if recv := fn.Signature().Recv(); recv != nil {
			rt := types.Unalias(recv.Type())
			if pt, ok := rt.(*types.Pointer); ok {
				rt = types.Unalias(pt.Elem())
			}
			n, ok := rt.(*types.Named)
			if !ok {
				return o
			}
			tn := p.Types.Scope().Lookup(n.Obj().Name())
			if tn == nil {
				t.fail(o.Pos(), "replacement of %s has no type %s", o.Pkg().Path(), n.Obj().Name())
				return o
			}
			m, _, _ := types.LookupFieldOrMethod(types.NewPointer(tn.Type()), true, p.Types, fn.Name())
			if mf, ok := m.(*types.Func); ok {
				return mf
			}
			if _, isI := tn.Type().Underlying().(*types.Interface); isI {
				return o
			}
			t.fail(o.Pos(), "replacement of %s.%s has no method %s", o.Pkg().Path(), n.Obj().Name(), fn.Name())
			return o
		}
	}
	r := p.Types.Scope().Lookup(o.Name())
	if r == nil {
		t.fail(o.Pos(), "replacement of %s has no %s", o.Pkg().Path(), o.Name())
		return o
	}
	return r
}

func (t *Tr) canonNamed(n *types.Named) *types.Named {
	o := n.Obj()
	if o.Pkg() == nil || t.replace[o.Pkg().Path()] == "" {
		return n
	}
	r, ok := t.canonObj(o).(*types.TypeName)
	if !ok || r == o {
		return n
	}
	rn, ok := types.Unalias(r.Type()).(*types.Named)
	if !ok {
		return n
	}
	if ta := n.TypeArgs(); ta != nil && rn.TypeParams().Len() == ta.Len() {
		var args []types.Type
		for i := range ta.Len() {
			args = append(args, ta.At(i))
		}
		x, err := types.Instantiate(t.ctxt, rn, args, false)
		if err == nil {
			return x.(*types.Named)
		}
	}
	return rn
}

// subst puts the types of env in place of type parameters, removes aliases, and maps replaced types.
func (t *Tr) subst(ty types.Type, env map[*types.TypeParam]types.Type) types.Type {
	switch u := ty.(type) {
	case nil:
		return nil
	case *types.Alias:
		return t.subst(types.Unalias(u), env)
	case *types.TypeParam:
		if r, ok := env[u]; ok {
			return r
		}
		return u
	case *types.Basic:
		return u
	case *types.Pointer:
		e := t.subst(u.Elem(), env)
		if e == u.Elem() {
			return u
		}
		return types.NewPointer(e)
	case *types.Slice:
		e := t.subst(u.Elem(), env)
		if e == u.Elem() {
			return u
		}
		return types.NewSlice(e)
	case *types.Array:
		e := t.subst(u.Elem(), env)
		if e == u.Elem() {
			return u
		}
		return types.NewArray(e, u.Len())
	case *types.Chan:
		e := t.subst(u.Elem(), env)
		if e == u.Elem() {
			return u
		}
		return types.NewChan(u.Dir(), e)
	case *types.Map:
		k, e := t.subst(u.Key(), env), t.subst(u.Elem(), env)
		if k == u.Key() && e == u.Elem() {
			return u
		}
		return types.NewMap(k, e)
	case *types.Tuple:
		vars := make([]*types.Var, u.Len())
		same := true
		for i := range u.Len() {
			v := u.At(i)
			nt := t.subst(v.Type(), env)
			if nt != v.Type() {
				same = false
				v = types.NewVar(v.Pos(), v.Pkg(), v.Name(), nt)
			}
			vars[i] = v
		}
		if same {
			return u
		}
		return types.NewTuple(vars...)
	case *types.Signature:
		p := t.subst(u.Params(), env).(*types.Tuple)
		r := t.subst(u.Results(), env).(*types.Tuple)
		if p == u.Params() && r == u.Results() && u.TypeParams().Len() == 0 && u.Recv() == nil {
			return u
		}
		return types.NewSignatureType(nil, nil, nil, p, r, u.Variadic())
	case *types.Struct:
		same := true
		fields := make([]*types.Var, u.NumFields())
		tags := make([]string, u.NumFields())
		for i := range u.NumFields() {
			f := u.Field(i)
			nt := t.subst(f.Type(), env)
			if nt != f.Type() {
				same = false
				f = types.NewField(f.Pos(), f.Pkg(), f.Name(), nt, f.Embedded())
			}
			fields[i], tags[i] = f, u.Tag(i)
		}
		if same {
			return u
		}
		return types.NewStruct(fields, tags)
	case *types.Interface:
		return u
	case *types.Named:
		u = t.canonNamed(u)
		ta := u.TypeArgs()
		if ta == nil {
			return u
		}
		args := make([]types.Type, ta.Len())
		same := true
		for i := range ta.Len() {
			args[i] = t.subst(ta.At(i), env)
			if args[i] != ta.At(i) {
				same = false
			}
		}
		if same {
			return u
		}
		r, err := types.Instantiate(t.ctxt, u.Origin(), args, false)
		if err != nil {
			t.fail(u.Obj().Pos(), "cannot instantiate %s: %v", u, err)
			return u
		}
		return r
	case *types.Union:
		return u
	}
	panic(fmt.Sprintf("subst %T", ty))
}

func under(ty types.Type) types.Type { return types.Unalias(ty).Underlying() }

func isIface(ty types.Type) bool {
	_, ok := under(ty).(*types.Interface)
	return ok
}

func ptrElem(ty types.Type) (types.Type, bool) {
	if p, ok := under(ty).(*types.Pointer); ok {
		return p.Elem(), true
	}
	return nil, false
}

func isString(ty types.Type) bool {
	b, ok := under(ty).(*types.Basic)
	return ok && b.Info()&types.IsString != 0
}

func isInteger(ty types.Type) bool {
	b, ok := under(ty).(*types.Basic)
	return ok && b.Info()&types.IsInteger != 0
}

func isUnsigned(ty types.Type) bool {
	b, ok := under(ty).(*types.Basic)
	return ok && b.Info()&types.IsUnsigned != 0
}

func isFloat(ty types.Type) bool {
	b, ok := under(ty).(*types.Basic)
	return ok && b.Info()&types.IsFloat != 0
}

func isBool(ty types.Type) bool {
	b, ok := under(ty).(*types.Basic)
	return ok && b.Info()&types.IsBoolean != 0
}

// vt gives the Vx type of a Go type that has no type parameters.
func (t *Tr) vt(ty types.Type) string {
	switch u := ty.(type) {
	case *types.Alias:
		return t.vt(types.Unalias(u))
	case *types.Basic:
		switch u.Kind() {
		case types.Bool, types.UntypedBool:
			return "bool"
		case types.Int, types.Int64, types.UntypedInt:
			return "i64"
		case types.Int8:
			return "i8"
		case types.Int16:
			return "i16"
		case types.Int32, types.UntypedRune:
			return "i32"
		case types.Uint, types.Uint64, types.Uintptr:
			return "u64"
		case types.Uint8:
			return "u8"
		case types.Uint16:
			return "u16"
		case types.Uint32:
			return "u32"
		case types.Float64, types.UntypedFloat:
			return "f64"
		case types.Float32:
			return "f32"
		case types.String, types.UntypedString:
			return "Str"
		case types.UnsafePointer:
			return "*mut i8"
		case types.UntypedNil:
			return "*mut i8"
		}
	case *types.Named:
		u = t.canonNamed(u)
		switch x := u.Underlying().(type) {
		case *types.Struct:
			return t.structOf(u, x)
		case *types.Interface:
			return "Iface"
		default:
			return t.vt(x)
		}
	case *types.Struct:
		return t.structOf(u, u)
	case *types.Interface:
		return "Iface"
	case *types.Pointer:
		return "*mut " + t.vt(u.Elem())
	case *types.Slice:
		return "Slice<" + t.vt(u.Elem()) + ">"
	case *types.Array:
		return t.arrayOf(u)
	case *types.Map:
		return "*mut Map<" + t.kt(u.Key()) + ", " + t.vt(u.Elem()) + ">"
	case *types.Chan:
		return "*mut Chan<" + t.vt(u.Elem()) + ">"
	case *types.Signature:
		return t.fnType(u)
	case *types.Tuple:
		switch u.Len() {
		case 0:
			return "void"
		case 1:
			return t.vt(u.At(0).Type())
		}
		var p []string
		for i := range u.Len() {
			p = append(p, t.vt(u.At(i).Type()))
		}
		return pack(p)
	}
	return t.fail(0, "type %s", ty)
}

// kt gives the type of a map key. A pointer needs a struct around it to have a hash.
func (t *Tr) kt(ty types.Type) string {
	if e, ok := ptrElem(ty); ok {
		return "PtrKey<" + t.vt(e) + ">"
	}
	t.needEq(ty)
	switch under(ty).(type) {
	case *types.Struct, *types.Array:
		t.keyStruct[t.vt(ty)] = true
	}
	return t.vt(ty)
}

func (t *Tr) fnType(s *types.Signature) string {
	n := s.Params().Len()
	var p []string
	for i := range n {
		p = append(p, t.vt(s.Params().At(i).Type()))
	}
	if n > 12 {
		t.fail(0, "function value with %d parameters", n)
	}
	if s.Results().Len() == 0 {
		if n == 0 {
			return "Do0"
		}
		return fmt.Sprintf("Do%d<%s>", n, strings.Join(p, ", "))
	}
	p = append(p, t.vt(s.Results()))
	return fmt.Sprintf("Fn%d<%s>", n, strings.Join(p, ", "))
}

// mangle gives a name for a type that is safe in an identifier.
func (t *Tr) mangle(ty types.Type) string {
	if v, ok := t.names.get(ty); ok {
		return v.(string)
	}
	s := t.mangle1(ty)
	if len(s) > 90 {
		h := sha256.Sum256([]byte(s))
		s = s[:60] + fmt.Sprintf("_%x", h[:5])
	}
	t.names.set(ty, s)
	return s
}

func (t *Tr) mangle1(ty types.Type) string {
	switch u := ty.(type) {
	case *types.Alias:
		return t.mangle(types.Unalias(u))
	case *types.Basic:
		return strings.ReplaceAll(strings.ReplaceAll(u.Name(), " ", "_"), ".", "_")
	case *types.Named:
		u = t.canonNamed(u)
		o := u.Obj()
		s := o.Name()
		if o.Pkg() != nil {
			s = t.pkgName(o.Pkg().Path()) + "_" + s
			if o.Parent() != o.Pkg().Scope() && o.Parent() != nil {
				s += fmt.Sprintf("_l%d", t.fset.Position(o.Pos()).Line)
			}
		}
		if ta := u.TypeArgs(); ta != nil {
			s += "_" // List_of_X
			for i := range ta.Len() {
				s += "_" + t.mangle(ta.At(i))
			}
		}
		return s
	case *types.Pointer:
		return "p_" + t.mangle(u.Elem())
	case *types.Slice:
		return "s_" + t.mangle(u.Elem())
	case *types.Array:
		return fmt.Sprintf("a%d_%s", u.Len(), t.mangle(u.Elem()))
	case *types.Map:
		return "m_" + t.mangle(u.Key()) + "_" + t.mangle(u.Elem())
	case *types.Chan:
		return "c_" + t.mangle(u.Elem())
	case *types.Signature:
		s := "f"
		for i := range u.Params().Len() {
			s += "_" + t.mangle(u.Params().At(i).Type())
		}
		s += "_r"
		for i := range u.Results().Len() {
			s += "_" + t.mangle(u.Results().At(i).Type())
		}
		return s
	case *types.Interface:
		if u.Empty() {
			return "any"
		}
		h := sha256.Sum256([]byte(types.TypeString(u, nil)))
		return fmt.Sprintf("i_%x", h[:5])
	case *types.Struct:
		if u.NumFields() == 0 {
			return "Unit"
		}
		h := sha256.Sum256([]byte(types.TypeString(u, nil)))
		return fmt.Sprintf("anon_%x", h[:5])
	}
	return t.fail(0, "mangle %s", ty)
}

func (t *Tr) structOf(ty types.Type, st *types.Struct) string {
	if v, ok := t.structKeys.get(ty); ok {
		return v.(*structInfo).name
	}
	if st.NumFields() == 0 {
		if _, ok := ty.(*types.Struct); ok {
			return "Unit"
		}
	}
	si := &structInfo{name: t.mangle(ty), typ: ty, st: st, pkg: "anon"}
	if n, ok := ty.(*types.Named); ok && n.Obj().Pkg() != nil {
		si.pkg = t.pkgName(n.Obj().Pkg().Path())
		si.named = true
	}
	for i := 2; t.structs[si.name] != nil; i++ {
		si.name = fmt.Sprintf("%s_%d", t.mangle(ty), i)
	}
	t.structs[si.name] = si
	t.structKeys.set(ty, si)
	t.structOrder = append(t.structOrder, si)
	// An empty struct takes one byte in Vx and none in Go. At the end it leaves the offsets of the
	// other fields alone, which the casts between a node and its header need.
	for _, empty := range []bool{false, true} {
		for i := range st.NumFields() {
			f := st.Field(i)
			ft := t.subst(f.Type(), nil)
			if f.Name() == "_" || zeroSize(ft) != empty {
				continue
			}
			si.fields = append(si.fields, fieldInfo{ident(f.Name()), ft, t.vt(ft)})
		}
	}
	return si.name
}

func (t *Tr) arrayOf(a *types.Array) string {
	if v, ok := t.structKeys.get(a); ok {
		return v.(*structInfo).name
	}
	si := &structInfo{name: "Arr_" + t.mangle(a), typ: a, pkg: "anon"}
	t.structs[si.name] = si
	t.structKeys.set(a, si)
	t.structOrder = append(t.structOrder, si)
	e := t.vt(a.Elem())
	if a.Len() > 64 {
		// A long array is an array of arrays. Its elements still follow each other in memory.
		whole := types.NewArray(a.Elem(), 64)
		for i := range a.Len() / 64 {
			si.fields = append(si.fields, fieldInfo{fmt.Sprintf("a%d", i), whole, t.vt(whole)})
		}
		if n := a.Len() % 64; n > 0 {
			rest := types.NewArray(a.Elem(), n)
			si.fields = append(si.fields, fieldInfo{"rest", rest, t.vt(rest)})
		}
		return si.name
	}
	for i := range a.Len() {
		si.fields = append(si.fields, fieldInfo{fmt.Sprintf("a%d", i), a.Elem(), e})
	}
	return si.name
}

// zeroOf gives the zero value of a type as an expression.
func (t *Tr) zeroOf(ty types.Type) string {
	v := t.vt(ty)
	switch v {
	case "bool":
		return "false"
	case "i8", "i16", "i32", "i64", "u8", "u16", "u32", "u64":
		return "0" + v
	case "f32", "f64":
		return "0.0" + v
	}
	if e, ok := strings.CutPrefix(v, "*mut "); ok {
		return "null_mut<" + e + ">()"
	}
	return "zero<" + v + ">()"
}

// needEq asks for a comparison function of a struct, array or interface.
func (t *Tr) needEq(ty types.Type) {
	switch u := under(ty).(type) {
	case *types.Struct:
		n := t.vt(ty)
		if n == "Unit" || t.eqs[n] != nil {
			return
		}
		t.eqs[n] = ty
		t.eqOrder = append(t.eqOrder, n)
		for _, f := range t.structs[n].fields {
			t.needEq(f.typ)
		}
	case *types.Array:
		n := t.vt(ty)
		if t.eqs[n] != nil {
			return
		}
		t.eqs[n] = ty
		t.eqOrder = append(t.eqOrder, n)
		t.needEq(u.Elem())
	}
}

func (t *Tr) eqExpr(a, b string, ty types.Type) string {
	switch u := under(ty).(type) {
	case *types.Basic:
		if u.Info()&types.IsString != 0 {
			return "str_eq(" + a + ", " + b + ")"
		}
		if u.Kind() == types.UnsafePointer {
			return "peq(" + a + ", " + b + ")"
		}
		return "(" + a + " == " + b + ")"
	case *types.Pointer, *types.Map, *types.Chan:
		return "peq(" + a + ", " + b + ")"
	case *types.Interface:
		return "iface_eq(" + a + ", " + b + ")"
	case *types.Struct, *types.Array:
		t.needEq(ty)
		if t.vt(ty) == "Unit" {
			return "true"
		}
		return "eq_" + t.vt(ty) + "(" + a + ", " + b + ")"
	}
	return t.fail(0, "comparison of %s", ty)
}
