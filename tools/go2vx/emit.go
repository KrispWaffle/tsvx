package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// module is an output file.
type module struct {
	path  string // pkg/file
	text  strings.Builder
	decls []string
	types bool
}

func (t *Tr) write(out string) {
	t.writeDyn()
	mods := map[string]*module{}
	var order []*module
	mod := func(path string) *module {
		if m, ok := mods[path]; ok {
			return m
		}
		m := &module{path: path}
		mods[path] = m
		order = append(order, m)
		return m
	}
	where := map[string]string{} // symbol -> module path
	def := func(sym string, m *module) { where[sym] = m.path }

	// Types. Taking the type of a field can make more structs, so this loop looks at the length.
	for n := -1; n != len(t.structOrder)+len(t.eqs)+len(t.keyStruct); {
		n = len(t.structOrder) + len(t.eqs) + len(t.keyStruct)
		for i := 0; i < len(t.structOrder); i++ {
			t.eqFns(t.structOrder[i])
		}
	}
	docs := t.typeDocs()
	for _, si := range t.structOrder {
		m := mod(si.pkg + "/types")
		m.types = true
		b := &m.text
		b.WriteString("\n")
		if n, ok := si.typ.(*types.Named); ok {
			b.WriteString(docs[n.Origin().Obj()])
		}
		fmt.Fprintf(b, "pub struct %s {\n", si.name)
		for _, f := range si.fields {
			fmt.Fprintf(b, "  pub %s : %s,\n", f.name, f.vt)
		}
		if len(si.fields) == 0 {
			b.WriteString("  pub empty_ : i8,\n")
		}
		fmt.Fprintf(b, "}\nimpl Copy for %s {}\n", si.name)
		def(si.name, m)
		if t.eqs[si.name] != nil {
			b.WriteString(t.eqText(si))
			def("eq_"+si.name, m)
		}
		if t.keyStruct[si.name] {
			b.WriteString(t.hashText(si))
			def("hash_"+si.name, m)
		}
	}
	// Constants.
	for _, o := range t.constOrder {
		c := o.(*types.Const)
		m := mod(t.pkgName(c.Pkg().Path()) + "/types")
		m.types = true
		name := t.consts[c]
		fmt.Fprintf(&m.text, "pub const %s : %s = %s;\n", name, t.vt(t.subst(c.Type(), nil)), t.constOf(c.Val(), t.subst(c.Type(), nil), c.Pos()))
		def(name, m)
	}
	tm := mod("dyn/types")
	tm.types = true
	tm.text.WriteString(`
extern impl MapKey for Iface {
  fn key_hash(self : &Iface) -> u64 { return iface_hash(*self); }
  fn key_eq(self : &Iface, other : &Iface) -> bool { return iface_eq(*self, *other); }
}
`)
	where["Iface"] = tm.path
	for _, ti := range t.tidOrder {
		fmt.Fprintf(&tm.text, "pub const %s : i64 = %d;\n", ti.name, ti.id)
		def(ti.name, tm)
	}
	// Package variables.
	gp := map[string][]*globalInfo{}
	for _, g := range t.globals {
		gp[g.pkg] = append(gp[g.pkg], g)
	}
	var pk []string
	for p := range gp {
		pk = append(pk, p)
	}
	sort.Strings(pk)
	for i, p := range pk {
		m := mod(p + "/types")
		m.types = true
		sort.Slice(gp[p], func(a, b int) bool { return gp[p][a].name < gp[p][b].name })
		fmt.Fprintf(&m.text, "\n// The package variables.\npub struct %s_Globals {\n", p)
		for _, g := range gp[p] {
			fmt.Fprintf(&m.text, "  pub %s : %s,\n", g.name, t.vt(g.typ))
		}
		fmt.Fprintf(&m.text, "}\nimpl Copy for %s_Globals {}\n", p)
		fmt.Fprintf(&m.text, "pub fn g_%s() -> *mut %s_Globals { return unsafe { (RT_TABLES + %di64) as *mut %s_Globals }; }\n", p, p, i*(16<<20), p)
		def("g_"+p, m)
		def(p+"_Globals", m)
	}
	// Functions.
	pos := func(in *inst) token.Pos {
		if in.fn != nil {
			return in.fn.Pos()
		}
		return in.pos
	}
	fns := append([]*inst{}, t.order...)
	sort.SliceStable(fns, func(i, j int) bool {
		a, b := t.fset.Position(pos(fns[i])), t.fset.Position(pos(fns[j]))
		if a.Filename != b.Filename {
			return a.Filename < b.Filename
		}
		return a.Offset < b.Offset
	})
	decl := map[string]string{}
	bridges := map[string]*bridge{}
	sizes := map[string]int{}
	for _, in := range fns {
		if in.text == "" {
			continue
		}
		if in.name == "iface_eq" || in.name == "iface_hash" {
			// Every map with interfaces as keys needs these beside its type.
			tm.text.WriteString("\npub fn " + strings.TrimPrefix(in.text, "FN "))
			def(in.name, tm)
			continue
		}
		path := "dyn/dyn"
		if !in.isDyn {
			file := filepath.Base(t.fset.Position(pos(in)).Filename)
			file = strings.NewReplacer("-", "_", ".", "_").Replace(strings.TrimSuffix(file, ".go"))
			if file == "types" {
				file = "types_go"
			}
			if in.isInit {
				file += "_vars"
			}
			path = t.pkgName(in.pkg.PkgPath) + "/" + file
		}
		if t.extern {
			// A piece for each package, or more than one, so that most pieces stay as they are when
			// something changes.
			pkg := path[:strings.IndexByte(path, '/')]
			n := sizes[pkg]
			sizes[pkg] += len(in.text) + len(in.aux)
			path = fmt.Sprintf("s/%s_%02d", pkg, n/250_000)
		}
		m := mod(path)
		m.text.WriteString("\n")
		if in.aux != "" {
			m.text.WriteString(in.aux + "\n")
		}
		text := in.text
		if t.extern {
			if br := t.bridgeOf(in.declStr); br != nil {
				bridges[in.name] = br
				text = strings.Replace(text, "FN "+in.name+"(", "fn "+in.name+"(", 1) + br.export
			}
		}
		m.text.WriteString(text)
		def(in.name, m)
		decl[in.name] = in.declStr
	}
	mainMod := &module{path: "main"}
	order = append(order, mainMod)
	mainMod.text.WriteString(`
fn main(argc : i32, argv : *mut *mut i8) -> i32 { unsafe {
  rt_init(argc, argv);
  init_vars();
  ` + t.mainName + `();
  return 0;
} }
`)
	os.MkdirAll(out, 0o755)
	keep := map[string]bool{}
	for _, m := range order {
		imports := map[string]bool{}
		ext := map[string]bool{}
		body := m.text.String()
		scanIdents(body, func(id string) {
			p, ok := where[id]
			if !ok || p == m.path {
				return
			}
			if t.extern && decl[id] != "" {
				ext[id] = true
				return
			}
			imports[p] = true
		})
		var b strings.Builder
		b.WriteString("import core::ptr;\nimport core::marker;\nimport core::panic;\nimport rt::all;\n")
		for _, p := range sorted(imports) {
			b.WriteString("import tsvx::" + strings.ReplaceAll(p, "/", "::") + ";\n")
		}
		if len(ext) > 0 {
			b.WriteString("extern \"C\" {\n")
			for _, id := range sorted(ext) {
				d := decl[id]
				if br := bridges[id]; br != nil {
					d = br.decl
				}
				b.WriteString("  fn " + d + ";\n")
			}
			b.WriteString("}\n")
			for _, id := range sorted(ext) {
				if br := bridges[id]; br != nil {
					b.WriteString(br.local)
				}
			}
		}
		fn := "pub fn "
		if t.extern {
			fn = "extern fn "
		}
		body = strings.ReplaceAll(body, "\nFN ", "\n"+fn)
		b.WriteString(body)
		file := filepath.Join(out, m.path+".vx")
		keep[file] = true
		os.MkdirAll(filepath.Dir(file), 0o755)
		if old, err := os.ReadFile(file); err == nil && string(old) == b.String() {
			continue
		}
		if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	filepath.WalkDir(out, func(p string, d os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, ".vx") && !keep[p] {
			os.Remove(p)
		}
		return nil
	})
}

func sorted(m map[string]bool) []string {
	var r []string
	for k := range m {
		r = append(r, k)
	}
	sort.Strings(r)
	return r
}

func scanIdents(s string, f func(string)) {
	seen := map[string]bool{}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			j := i
			for j < len(s) && (s[j] == '_' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] >= '0' && s[j] <= '9') {
				j++
			}
			if id := s[i:j]; !seen[id] {
				seen[id] = true
				f(id)
			}
			i = j
		case c >= '0' && c <= '9':
			for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] >= 'a' && s[i] <= 'z' || s[i] == '.') {
				i++
			}
		default:
			i++
		}
	}
}

// typeDocs gives the doc comments of the types.
func (t *Tr) typeDocs() map[*types.TypeName]string {
	r := map[*types.TypeName]string{}
	for _, p := range t.pkgs {
		for _, f := range p.Syntax {
			for _, d := range f.Decls {
				g, ok := d.(*ast.GenDecl)
				if !ok || g.Tok != token.TYPE {
					continue
				}
				for _, s := range g.Specs {
					ts := s.(*ast.TypeSpec)
					doc := ts.Doc
					if doc == nil {
						doc = g.Doc
					}
					tn, ok := p.TypesInfo.Defs[ts.Name].(*types.TypeName)
					if doc == nil || !ok {
						continue
					}
					var b strings.Builder
					for _, l := range strings.Split(strings.TrimRight(doc.Text(), "\n"), "\n") {
						b.WriteString(strings.TrimRight("/// "+l, " ") + "\n")
					}
					r[tn] = b.String()
				}
			}
		}
	}
	return r
}

// eqFns makes sure that what a comparison or a hash of a struct calls exists too.
func (t *Tr) eqFns(si *structInfo) {
	if t.eqs[si.name] != nil {
		t.eqText(si)
	}
	if t.keyStruct[si.name] {
		t.needEq(si.typ)
		t.hashText(si)
	}
}

func (t *Tr) eqText(si *structInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "pub fn eq_%s(a : %s, b : %s) -> bool {\n", si.name, si.name, si.name)
	for _, f := range si.fields {
		fmt.Fprintf(&b, "  if !%s { return false; }\n", t.eqExpr("a."+f.name, "b."+f.name, f.typ))
	}
	b.WriteString("  return true;\n}\n")
	return b.String()
}

func (t *Tr) hashText(si *structInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "pub fn hash_%s(a : %s) -> u64 {\n  let mut h = 0u64;\n", si.name, si.name)
	for _, f := range si.fields {
		fmt.Fprintf(&b, "  h = mix2(h, %s);\n", t.hashExpr("a."+f.name, f.typ))
	}
	fmt.Fprintf(&b, "  return h;\n}\n")
	fmt.Fprintf(&b, "impl MapKey for %s {\n  fn key_hash(self : &%s) -> u64 { return hash_%s(*self); }\n  fn key_eq(self : &%s, other : &%s) -> bool { return eq_%s(*self, *other); }\n}\n", si.name, si.name, si.name, si.name, si.name, si.name)
	return b.String()
}

// zeroSize reports whether Go gives values of the type no space.
func zeroSize(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Struct:
		for i := range u.NumFields() {
			if !zeroSize(u.Field(i).Type()) {
				return false
			}
		}
		return true
	case *types.Array:
		return u.Len() == 0 || zeroSize(u.Elem())
	}
	return false
}

// A bridge carries a call from one piece to a function in another when a struct in it is too big for
// registers. vxc 0.0.7 marks such a struct as passed by value on the function but not on the call,
// and LLVM's optimizer then takes the call for one that cannot happen. So these structs go by address.
type bridge struct {
	decl   string // what the calling piece declares
	local  string // the function that the calling piece calls
	export string // the function that the other piece gives it
}

func (t *Tr) bridgeOf(decl string) *bridge {
	open := strings.IndexByte(decl, '(')
	arrow := strings.LastIndex(decl, ") -> ")
	name, ret := decl[:open], decl[arrow+5:]
	needed := t.big(ret)
	var types []string
	var memory []bool
	// Six registers hold numbers and addresses. A struct of two words that finds fewer than two free
	// goes in memory as well.
	free := 6
	for _, p := range splitTop(decl[open+1 : arrow]) {
		ty := p[strings.Index(p, " : ")+3:]
		words := 1
		if t.isStruct(ty) {
			words = 2
		}
		big := t.big(ty) || words == 2 && free < 2
		if big {
			words = 1
		}
		free -= words
		types = append(types, ty)
		memory = append(memory, big)
		needed = needed || big
	}
	if !needed {
		return nil
	}
	var params, foreign, spill, there, here []string
	for i, ty := range types {
		p := fmt.Sprintf("p%d", i)
		params = append(params, p+" : "+ty)
		if memory[i] {
			foreign = append(foreign, p+" : *mut "+ty)
			spill = append(spill, fmt.Sprintf("  let mut a%d = p%d;\n", i, i))
			there = append(there, fmt.Sprintf("(&mut a%d as *mut %s)", i, ty))
			here = append(here, "*"+p)
		} else {
			foreign = append(foreign, p+" : "+ty)
			there = append(there, p)
			here = append(here, p)
		}
	}
	call := func(name string, args []string) string { return name + "(" + strings.Join(args, ", ") + ")" }
	br := &bridge{}
	if t.big(ret) {
		br.decl = call(name+"__x", append(foreign, "out : *mut "+ret)) + " -> void"
		br.export = "extern fn " + br.decl + " { unsafe {\n  let r = " + call(name, here) + ";\n  *out = r;\n} }\n"
		br.local = "fn " + call(name, params) + " -> " + ret + " { unsafe {\n" + strings.Join(spill, "") +
			"  let mut r = zero<" + ret + ">();\n  " + call(name+"__x", append(there, "(&mut r as *mut "+ret+")")) + ";\n  return r;\n} }\n"
		return br
	}
	back := "return "
	if ret == "void" || ret == "!" {
		back = ""
	}
	br.decl = call(name+"__x", foreign) + " -> " + ret
	br.export = "extern fn " + br.decl + " { unsafe {\n  " + back + call(name, here) + ";\n} }\n"
	br.local = "fn " + call(name, params) + " -> " + ret + " { unsafe {\n" + strings.Join(spill, "") + "  " + back + call(name+"__x", there) + ";\n} }\n"
	return br
}

func (t *Tr) isStruct(ty string) bool {
	return ty == "Str" || ty == "Iface" || strings.HasPrefix(ty, "Fn") || strings.HasPrefix(ty, "Do") || t.structs[ty] != nil || t.big(ty)
}

// big reports whether a Vx type is a struct that a C function takes in memory.
func (t *Tr) big(ty string) bool {
	switch {
	case ty == "void", ty == "!", ty == "Str", ty == "Iface", ty == "Unit", strings.HasPrefix(ty, "*"):
		return false
	case strings.HasPrefix(ty, "Fn"), strings.HasPrefix(ty, "Do"):
		return !(ty[2] >= '0' && ty[2] <= '9')
	case ty[0] == '(', strings.ContainsRune(ty, '<'):
		return true
	}
	if si := t.structs[ty]; si != nil {
		size, _ := t.sizeOf(si.typ)
		return size > 16
	}
	return false
}

// splitTop splits a list at the commas that are not inside brackets.
func splitTop(s string) []string {
	var r []string
	depth, from := 0, 0
	for i := range len(s) {
		switch s[i] {
		case '(', '<', '[':
			depth++
		case ')', ']':
			depth--
		case '>':
			if i == 0 || s[i-1] != '-' {
				depth--
			}
		case ',':
			if depth == 0 {
				r = append(r, strings.TrimSpace(s[from:i]))
				from = i + 1
			}
		}
	}
	if last := strings.TrimSpace(s[from:]); last != "" {
		r = append(r, last)
	}
	return r
}
