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
			c, ok := t.method(recv, true, ti.typ, d.m.Pkg(), d.m.Name(), nil, d.fname)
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
	t.writeReflect(add)
	add("sys_type_name", "a : Iface", "Str", names.String())
	sizes.WriteString("    _ => { }\n  }\n  return 0i64;\n")
	add("sys_elem_size", "a : Iface", "i64", sizes.String())
	add("sys_int_kind", "a : Iface", "(i64, i64)", ints.String())
	add("sys_string_kind", "a : Iface", "(Str, bool)", strs.String())
}

// jsonType asks for a description of a type, for the JSON package. The description of a struct
// covers its fields when it is the start or a field has a json tag.
func (t *Tr) jsonType(ty types.Type, root bool) {
	ty = t.subst(ty, nil)
	if isIface(ty) {
		t.tidOf(ty, false)
		return
	}
	if v, ok := t.jsonKeys.get(ty); ok {
		ji := v.(*jsonInfo)
		if !root || ji.root {
			return
		}
		ji.root = true
	} else {
		t.tidOf(ty, true)
		if _, isPtr := ptrElem(ty); !isPtr {
			t.tidOf(types.NewPointer(ty), true)
		}
		ji := &jsonInfo{ty, root}
		t.jsonKeys.set(ty, ji)
		t.jsonOrder = append(t.jsonOrder, ji)
	}
	switch u := under(ty).(type) {
	case *types.Pointer:
		t.jsonType(u.Elem(), root)
	case *types.Slice:
		t.jsonType(u.Elem(), root)
	case *types.Array:
		t.jsonType(u.Elem(), root)
	case *types.Map:
		t.jsonType(u.Key(), root)
		t.jsonType(u.Elem(), root)
	case *types.Struct:
		tagged := root
		for i := range u.NumFields() {
			tagged = tagged || strings.Contains(u.Tag(i), "json:")
		}
		if !tagged {
			return
		}
		for i := range u.NumFields() {
			if f := u.Field(i); f.Exported() || f.Embedded() {
				t.jsonType(f.Type(), true)
			}
		}
	}
}

type jsonInfo struct {
	typ  types.Type
	root bool
}

// sizeOf gives the size and alignment that a type has in Vx.
func (t *Tr) sizeOf(ty types.Type) (size, align int64) {
	switch u := under(ty).(type) {
	case *types.Basic:
		switch t.vt(ty) {
		case "bool", "i8", "u8":
			return 1, 1
		case "i16", "u16":
			return 2, 2
		case "i32", "u32", "f32":
			return 4, 4
		case "Str":
			return 16, 8
		}
		return 8, 8
	case *types.Slice:
		return 24, 8
	case *types.Interface, *types.Signature:
		return 16, 8
	case *types.Array:
		s, a := t.sizeOf(u.Elem())
		return s * u.Len(), a
	case *types.Struct:
		align = 1
		n := t.vt(ty)
		if n == "Unit" || len(t.structs[n].fields) == 0 {
			return 1, 1
		}
		for _, f := range t.structs[n].fields {
			s, a := t.sizeOf(f.typ)
			size = (size + a - 1) / a * a
			size += s
			align = max(align, a)
		}
		return (size + align - 1) / align * align, align
	}
	return 8, 8
}

func kindOf(ty types.Type) int {
	switch u := under(ty).(type) {
	case *types.Basic:
		if u.Kind() == types.UnsafePointer {
			return 26
		}
		if u.Kind() == types.String {
			return 24
		}
		return int(u.Kind()) // reflect numbers the other basic kinds as go/types does
	case *types.Array:
		return 17
	case *types.Chan:
		return 18
	case *types.Signature:
		return 19
	case *types.Interface:
		return 20
	case *types.Map:
		return 21
	case *types.Pointer:
		return 22
	case *types.Slice:
		return 23
	case *types.Struct:
		return 25
	}
	return 0
}

func (t *Tr) idOf(ty types.Type) int {
	v, _ := t.tids.get(t.subst(ty, nil))
	if v == nil {
		return 0
	}
	return v.(*tidInfo).id
}

// writeReflect adds the functions that describe types to the JSON package.
func (t *Tr) writeReflect(add func(name, params, ret, body string)) {
	var kinds, info, fields, entry, put strings.Builder
	for _, b := range []*strings.Builder{&info, &entry, &put} {
		b.WriteString("  match t {\n")
	}
	kinds.WriteString("  match a.t {\n")
	fields.WriteString("  match t * 1000i64 + i {\n")
	for _, ti := range t.convs {
		fmt.Fprintf(&kinds, "    %di64 => { return %di64; },\n", ti.id, kindOf(ti.typ))
	}
	for _, ji := range t.jsonOrder {
		id := t.idOf(ji.typ)
		size, _ := t.sizeOf(ji.typ)
		elem, key, n := 0, 0, int64(0)
		switch u := under(ji.typ).(type) {
		case *types.Pointer:
			elem = t.idOf(u.Elem())
		case *types.Slice:
			elem = t.idOf(u.Elem())
			n, _ = t.sizeOf(u.Elem())
		case *types.Array:
			elem = t.idOf(u.Elem())
			n = u.Len()
		case *types.Map:
			elem, key = t.idOf(u.Elem()), t.idOf(u.Key())
			k, v := t.kt(u.Key()), t.vt(u.Elem())
			fmt.Fprintf(&entry, `    %di64 => {
      let m%d = pcast<i8, Map<%s, %s>>(m);
      let k%d = map_next(m%d, i);
      if k%d < 0i64 { return (-1i64, null_mut<i8>(), null_mut<i8>()); }
      let e%d = map_entry(m%d, k%d);
      return (k%d + 1i64, pcast<%s, i8>(&mut (*e%d).key as *mut %s), pcast<%s, i8>(&mut (*e%d).value as *mut %s));
    },
`, id, id, k, v, id, id, id, id, id, id, id, k, id, k, v, id, v)
			fmt.Fprintf(&put, `    %di64 => {
      let m%d = pcast<i8, *mut Map<%s, %s>>(m);
      if nil(*m%d) { *m%d = map_new<%s, %s>(0i64); }
      if nil(k) { return; }
      map_set(*m%d, *pcast<i8, %s>(k), *pcast<i8, %s>(v));
      return;
    },
`, id, id, k, v, id, id, k, v, id, k, v)
		case *types.Struct:
			name := t.vt(ji.typ)
			if name == "Unit" {
				break
			}
			off := int64(0)
			offsets := map[string]int64{}
			for _, f := range t.structs[name].fields {
				s, a := t.sizeOf(f.typ)
				off = (off + a - 1) / a * a
				offsets[f.name] = off
				off += s
			}
			for i := range u.NumFields() {
				f := u.Field(i)
				if !f.Exported() && !f.Embedded() {
					continue
				}
				if id2 := t.idOf(t.subst(f.Type(), nil)); id2 != 0 {
					fmt.Fprintf(&fields, "    %di64 => { return (%s, %s, %di64, %di64, %t); },\n", int64(id)*1000+n, strLit(f.Name()), strLit(u.Tag(i)), offsets[ident(f.Name())], id2, f.Embedded())
					n++
				}
			}
		}
		ptr := t.idOf(types.NewPointer(ji.typ))
		fmt.Fprintf(&info, "    %di64 => { return (%di64, %di64, %di64, %di64, %di64, %di64); },\n", id, kindOf(ji.typ), size, elem, key, n, ptr)
	}
	for _, ti := range t.tidOrder {
		if _, ok := t.jsonKeys.get(ti.typ); !ok && isIface(ti.typ) {
			fmt.Fprintf(&info, "    %di64 => { return (20i64, 16i64, 0i64, 0i64, %di64, 0i64); },\n", ti.id, under(ti.typ).(*types.Interface).NumMethods())
		}
	}
	const end = "    _ => { }\n  }\n"
	add("sys_kind", "a : Iface", "i64", kinds.String()+end+"  return 0i64;\n")
	add("sys_type_info", "t : i64", "(i64, i64, i64, i64, i64, i64)", info.String()+end+"  return (0i64, 0i64, 0i64, 0i64, 0i64, 0i64);\n")
	add("sys_type_field", "t : i64, i : i64", "(Str, Str, i64, i64, bool)", fields.String()+end+"  return (zero<Str>(), zero<Str>(), 0i64, 0i64, false);\n")
	add("sys_map_entry", "t : i64, m : *mut i8, i : i64", "(i64, *mut i8, *mut i8)", entry.String()+end+"  return (-1i64, null_mut<i8>(), null_mut<i8>());\n")
	add("sys_map_put", "t : i64, m : *mut i8, k : *mut i8, v : *mut i8", "void", put.String()+end)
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
