package main

import (
	"fmt"
	"go/types"
	"sort"
	"strings"
)

// tidInfo is a type that an interface can hold. Its number is what Iface.t has.
type tidInfo struct {
	id   int
	name string
	typ  types.Type
	conv bool // a value of the type goes into an interface somewhere
}

// dynMethod is a function that calls a method of whatever type an interface holds.
type dynMethod struct {
	fname string
	m     *types.Func
	sig   *types.Signature
	seen  int
	cases []dynCase
}

type dynCase struct {
	ti   *tidInfo
	call string
}

type implInfo struct {
	fname string
	typ   types.Type
}

func (t *Tr) tidOf(ty types.Type, conv bool) string {
	ty = t.subst(ty, nil)
	if v, ok := t.tids.get(ty); ok {
		ti := v.(*tidInfo)
		if conv && !ti.conv {
			ti.conv = true
			t.convs = append(t.convs, ti)
		}
		return ti.name
	}
	ti := &tidInfo{id: len(t.tidOrder) + 1, name: "T_" + t.mangle(ty), typ: ty, conv: conv}
	for t.tidNames[ti.name] {
		ti.name += "_"
	}
	t.tidNames[ti.name] = true
	t.vt(ty)
	t.tids.set(ty, ti)
	t.tidOrder = append(t.tidOrder, ti)
	if conv {
		t.convs = append(t.convs, ti)
	}
	return ti.name
}

func (t *Tr) tid(ty types.Type) string { return t.tidOf(ty, false) }

// implCall gives a test whether the type number id has the methods of an interface.
func (t *Tr) implCall(ty types.Type, id string) string {
	it := under(ty).(*types.Interface)
	if it.NumMethods() == 0 {
		return "(" + id + " != 0i64)"
	}
	if v, ok := t.implKeys.get(ty); ok {
		return v.(*implInfo).fname + "(" + id + ")"
	}
	ii := &implInfo{"is_" + t.mangle(ty), ty}
	t.implKeys.set(ty, ii)
	t.implOrder = append(t.implOrder, ii)
	return ii.fname + "(" + id + ")"
}

func (t *Tr) dispatcher(m *types.Func, sig *types.Signature) string {
	key := m.Name() + "__" + t.mangle(sig)
	if !m.Exported() && m.Pkg() != nil {
		key = t.pkgName(m.Pkg().Path()) + "_" + key
	}
	if d, ok := t.dyn[key]; ok {
		return d.fname
	}
	d := &dynMethod{fname: "dyn_" + key, m: m, sig: sig}
	t.dyn[key] = d
	t.dynOrder = append(t.dynOrder, d)
	return d.fname
}

// findMethod finds a method in the method set of a type, with the signature sig.
func (t *Tr) findMethod(ty types.Type, m *types.Func, sig *types.Signature) bool {
	obj, _, _ := types.LookupFieldOrMethod(ty, false, m.Pkg(), m.Name())
	fn, ok := obj.(*types.Func)
	if !ok {
		return false
	}
	return types.Identical(t.subst(fn.Type(), nil), sig)
}

func (t *Tr) implements(ty types.Type, it *types.Interface) bool {
	for i := range it.NumMethods() {
		m := it.Method(i)
		if !t.findMethod(ty, m, t.subst(m.Type(), nil).(*types.Signature)) {
			return false
		}
	}
	return true
}

// growDyn adds the methods of new types to the dispatchers. It gives false when nothing is new.
func (t *Tr) growDyn() bool {
	grew := false
	for i := 0; i < len(t.dynOrder); i++ {
		d := t.dynOrder[i]
		for ; d.seen < len(t.convs); d.seen++ {
			ti := t.convs[d.seen]
			if !t.findMethod(ti.typ, d.m, d.sig) {
				continue
			}
			recv := t.fromIface("r", ti.typ)
			c, ok := t.method(recv, true, ti.typ, d.m.Pkg(), d.m.Name(), d.fname)
			if !ok {
				t.fail(d.m.Pos(), "no method %s in %s", d.m.Name(), ti.typ)
				continue
			}
			args := c.args
			for i := range d.sig.Params().Len() {
				args = append(args, fmt.Sprintf("a%d", i))
			}
			d.cases = append(d.cases, dynCase{ti, c.name + "(" + strings.Join(args, ", ") + ")"})
			grew = true
		}
	}
	return grew || len(t.queue) > 0
}

// writeDyn adds the functions that depend on every type in the program.
func (t *Tr) writeDyn() {
	add := func(name, params, ret, body string) {
		in := &inst{name: name, isDyn: true}
		in.declStr = name + "(" + params + ") -> " + ret
		in.text = "FN " + name + "(" + params + ") -> " + ret + " { unsafe {\n" + body + "} }\n"
		t.order = append(t.order, in)
	}
	for _, d := range t.dynOrder {
		params := "r : Iface"
		for i := range d.sig.Params().Len() {
			params += fmt.Sprintf(", a%d : %s", i, t.vt(d.sig.Params().At(i).Type()))
		}
		ret := t.vt(d.sig.Results())
		var b strings.Builder
		sort.Slice(d.cases, func(i, j int) bool { return d.cases[i].ti.id < d.cases[j].ti.id })
		// Types whose case reads the same share an arm only in the machine code.
		if len(d.cases) > 0 {
			b.WriteString("  match r.t {\n")
			for _, c := range d.cases {
				if ret == "void" {
					fmt.Fprintf(&b, "    %di64 => { %s; return; },\n", c.ti.id, c.call)
				} else {
					fmt.Fprintf(&b, "    %di64 => { return %s; },\n", c.ti.id, c.call)
				}
			}
			b.WriteString("    _ => { }\n  }\n")
		}
		fmt.Fprintf(&b, "  iface_fail(r.t);\n  unreachable_()\n")
		add(d.fname, params, ret, b.String())
	}
	for _, ii := range t.implOrder {
		it := under(ii.typ).(*types.Interface)
		var b strings.Builder
		b.WriteString("  match t {\n")
		n := 0
		for _, ti := range t.convs {
			if t.implements(ti.typ, it) {
				fmt.Fprintf(&b, "    %di64 => { return true; },\n", ti.id)
				n++
			}
		}
		b.WriteString("    _ => { }\n  }\n  return false;\n")
		if n == 0 {
			b.Reset()
			b.WriteString("  return false;\n")
		}
		add(ii.fname, "t : i64", "bool", b.String())
	}
	var eq, hash, names strings.Builder
	eq.WriteString("  if a.t != b.t { return false; }\n  match a.t {\n    0i64 => { return true; },\n")
	hash.WriteString("  match a.t {\n    0i64 => { return 0u64; },\n")
	for _, ti := range t.convs {
		if strings.HasPrefix(t.vt(ti.typ), "*mut ") || !types.Comparable(ti.typ) {
			continue
		}
		t.needEq(ti.typ)
		fmt.Fprintf(&eq, "    %di64 => { return %s; },\n", ti.id, t.eqExpr(t.fromIface("a", ti.typ), t.fromIface("b", ti.typ), ti.typ))
		fmt.Fprintf(&hash, "    %di64 => { return %s; },\n", ti.id, t.hashExpr(t.fromIface("a", ti.typ), ti.typ))
	}
	eq.WriteString("    _ => { }\n  }\n  return peq(a.d, b.d);\n")
	hash.WriteString("    _ => { }\n  }\n  return mix(paddr(a.d) as u64);\n")
	add("iface_eq", "a : Iface, b : Iface", "bool", eq.String())
	add("iface_hash", "a : Iface", "u64", hash.String())
	names.WriteString("  match a.t {\n")
	ints, strs, sizes := strings.Builder{}, strings.Builder{}, strings.Builder{}
	sizes.WriteString("  match a.t {\n")
	ints.WriteString("  match a.t {\n")
	strs.WriteString("  match a.t {\n")
	for _, ti := range t.convs {
		s := types.TypeString(ti.typ, func(p *types.Package) string { return p.Name() })
		fmt.Fprintf(&names, "    %di64 => { return %s; },\n", ti.id, strLit(s))
		v := t.fromIface("a", ti.typ)
		if s, ok := under(ti.typ).(*types.Slice); ok {
			fmt.Fprintf(&sizes, "    %di64 => { return sizeof<%s>(); },\n", ti.id, t.vt(s.Elem()))
		}
		switch {
		case isString(ti.typ):
			fmt.Fprintf(&strs, "    %di64 => { return (%s, true); },\n", ti.id, v)
		case isInteger(ti.typ):
			kind := 1
			if isUnsigned(ti.typ) {
				kind = 2
			}
			fmt.Fprintf(&ints, "    %di64 => { return (%di64, (%s as i64)); },\n", ti.id, kind, v)
		}
	}
	names.WriteString("    _ => { }\n  }\n  return lit(\"nil\", 3i64);\n")
	ints.WriteString("    _ => { }\n  }\n  return (0i64, 0i64);\n")
	strs.WriteString("    _ => { }\n  }\n  return (zero<Str>(), false);\n")
	add("sys_type_name", "a : Iface", "Str", names.String())
	sizes.WriteString("    _ => { }\n  }\n  return 0i64;\n")
	add("sys_elem_size", "a : Iface", "i64", sizes.String())
	add("sys_int_kind", "a : Iface", "(i64, i64)", ints.String())
	add("sys_string_kind", "a : Iface", "(Str, bool)", strs.String())
}

// hashExpr gives the hash of a value.
func (t *Tr) hashExpr(v string, ty types.Type) string {
	switch u := under(ty).(type) {
	case *types.Interface:
		return "iface_hash(" + v + ")"
	case *types.Struct, *types.Array:
		n := t.vt(ty)
		if n == "Unit" {
			return "1u64"
		}
		t.keyStruct[n] = true
		return "hash_" + n + "(" + v + ")"
	case *types.Pointer, *types.Map, *types.Chan:
		return "mix(paddr(" + v + ") as u64)"
	case *types.Basic:
		switch {
		case u.Kind() == types.String:
			return "str_hash(" + v + ")"
		case u.Kind() == types.Bool:
			return "(if " + v + " { 1u64 } else { 2u64 })"
		case u.Info()&types.IsFloat != 0:
			return "mix(f64_bits(" + v + " as f64))"
		case t.vt(ty) == "u64":
			return "mix(" + v + ")"
		case u.Kind() == types.UnsafePointer:
			return "mix(paddr(" + v + ") as u64)"
		}
		return "mix(" + v + " as u64)"
	}
	return t.fail(0, "hash of %s", ty)
}
