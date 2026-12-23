// Command go2vx translates a Go program to Vx.
//
// It loads the program with full type information, starts at main, and translates each function,
// type, constant and package variable that main reaches. It knows the whole program, so it gives
// each generic function one body per set of type arguments, and turns each call through an
// interface into a match on the types that can be there.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

type Tr struct {
	fset   *token.FileSet
	pkgs   map[string]*packages.Package
	decls  map[*types.Func]*declInfo
	lits   map[*types.Func]string
	insts  map[string]*inst
	queue  []*inst
	order  []*inst
	short  map[string]string // package path -> prefix
	shorts map[string]string // prefix -> package path

	structs     map[string]*structInfo
	structOrder []*structInfo
	structKeys  typeMap
	names       typeMap

	consts     map[types.Object]string
	constOrder []types.Object
	globals    map[*types.Var]*globalInfo
	varInits   map[*types.Var]*varInit

	tids      typeMap
	tidOrder  []*tidInfo
	tidNames  map[string]bool
	convs     []*tidInfo
	jsonKeys  typeMap
	jsonOrder []*jsonInfo
	initQueue []*varInit
	inits     []initFn
	dyn       map[string]*dynMethod
	dynOrder  []*dynMethod
	impl      map[string]*implInfo
	implOrder []*implInfo
	implKeys  typeMap
	eqs       map[string]types.Type
	eqOrder   []string
	keyStruct map[string]bool

	heap    map[string]bool
	errs    []string
	errSet  map[string]int
	ctxt    *types.Context
	extern  bool
	replace map[string]string
	std     string
	hoisted map[types.Object]bool
	cur     string
	byName  map[string]*inst

	mainName string
}

type declInfo struct {
	decl *ast.FuncDecl
	pkg  *packages.Package
}

type inst struct {
	fn      *types.Func
	recvT   []types.Type
	args    []types.Type
	name    string
	decl    *ast.FuncDecl
	pkg     *packages.Package
	env     map[*types.TypeParam]types.Type
	text    string
	aux     string
	calls   map[string]bool
	via     string
	declStr string
	isInit  bool
	isDyn   bool
	pos     token.Pos
}

type varInit struct {
	lhs    []*types.Var
	rhs    ast.Expr
	pkg    *packages.Package
	seq    int
	done   bool
	in     *inst
	listed bool
}

type globalInfo struct {
	name string
	pkg  string
	typ  types.Type
}

var heapRe = regexp.MustCompile(`^(.*\.go):(\d+):(\d+): moved to heap: (.*)$`)

func main() {
	dir := flag.String("dir", ".", "directory of the Go module")
	entry := flag.String("entry", "./cmd/tsvx", "package to translate")
	tags := flag.String("tags", "noembed,purego,math_big_pure_go", "build tags")
	out := flag.String("o", "src", "output directory")
	escapes := flag.String("escapes", "", "output of go build -gcflags='-m -l'")
	extern := flag.Bool("shards", false, "make each file a compilation unit of its own")
	std := flag.String("std", "", "import path prefix of the replacements of standard packages")
	flag.Parse()

	cfg := &packages.Config{
		Mode:       packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedImports | packages.NeedDeps | packages.NeedTypesSizes | packages.NeedCompiledGoFiles,
		Dir:        *dir,
		BuildFlags: []string{"-tags=" + *tags},
		Env:        append(os.Environ(), "CGO_ENABLED=0"),
	}
	patterns := []string{*entry}
	if *std != "" {
		patterns = append(patterns, *std+"/...")
	}
	roots, err := packages.Load(cfg, patterns...)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if n := packages.PrintErrors(roots); n > 0 {
		os.Exit(1)
	}
	t := &Tr{
		fset: roots[0].Fset, pkgs: map[string]*packages.Package{}, decls: map[*types.Func]*declInfo{},
		insts: map[string]*inst{}, short: map[string]string{}, shorts: map[string]string{},
		structs: map[string]*structInfo{}, consts: map[types.Object]string{}, globals: map[*types.Var]*globalInfo{},
		varInits: map[*types.Var]*varInit{}, dyn: map[string]*dynMethod{}, impl: map[string]*implInfo{},
		eqs: map[string]types.Type{}, keyStruct: map[string]bool{}, tidNames: map[string]bool{}, heap: map[string]bool{}, errSet: map[string]int{},
		ctxt: types.NewContext(), extern: *extern, replace: map[string]string{}, lits: map[*types.Func]string{}, std: *std, hoisted: map[types.Object]bool{}, byName: map[string]*inst{},
	}
	packages.Visit(roots, nil, func(p *packages.Package) {
		t.pkgs[p.PkgPath] = p
		t.index(p)
	})
	if *std != "" {
		for path := range t.pkgs {
			if rest, ok := strings.CutPrefix(path, *std+"/"); ok {
				t.replace[rest] = path
			}
		}
	}
	if *escapes != "" {
		t.loadEscapes(*escapes, *dir)
	}
	var mainPkg *packages.Package
	for _, r := range roots {
		if r.Name == "main" {
			mainPkg = r
		}
	}
	t.run(mainPkg)
	t.write(*out)
	if len(t.errs) > 0 {
		sort.SliceStable(t.errs, func(i, j int) bool { return t.errSet[t.errs[i]] > t.errSet[t.errs[j]] })
		for i, e := range t.errs {
			if i > 200 {
				break
			}
			fmt.Fprintf(os.Stderr, "%4d %s\n", t.errSet[e], e)
		}
		fmt.Fprintf(os.Stderr, "%d kinds of unsupported code\n", len(t.errs))
	}
	fmt.Fprintf(os.Stderr, "%d functions, %d structs, %d interface methods, %d dynamic types\n", len(t.order), len(t.structOrder), len(t.dynOrder), len(t.tidOrder))
}

func (t *Tr) index(p *packages.Package) {
	for _, f := range p.Syntax {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok {
				if fn, ok := p.TypesInfo.Defs[fd.Name].(*types.Func); ok {
					t.decls[fn] = &declInfo{fd, p}
				}
			}
		}
	}
	if p.TypesInfo == nil {
		return
	}
	for i, in := range p.TypesInfo.InitOrder {
		vi := &varInit{lhs: in.Lhs, rhs: in.Rhs, pkg: p, seq: i}
		for _, v := range in.Lhs {
			t.varInits[v] = vi
		}
	}
}

// loadEscapes reads which variables the Go compiler moved to the heap. The others can stay in the
// frame of their function, also when their address is taken.
func (t *Tr) loadEscapes(file, dir string) {
	f, err := os.Open(file)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer f.Close()
	abs, _ := filepath.Abs(dir)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		if m := heapRe.FindStringSubmatch(sc.Text()); m != nil {
			name := m[1]
			if !filepath.IsAbs(name) {
				name = filepath.Join(abs, name)
			}
			t.heap[name+":"+m[2]+":"+m[4]] = true
		}
	}
}

func (t *Tr) fail(pos token.Pos, format string, a ...any) string {
	msg := fmt.Sprintf(format, a...)
	if _, ok := t.errSet[msg]; !ok {
		full := msg
		t.errs = append(t.errs, full)
		p := t.fset.Position(pos)
		fmt.Fprintf(os.Stderr, "%s:%d: %s (in %s)\n", p.Filename, p.Line, msg, t.chain(t.cur))
	}
	t.errSet[msg]++
	return "unsupported_()"
}

func (t *Tr) run(mainPkg *packages.Package) {
	t.mainName = t.need(mainPkg.Types.Scope().Lookup("main").(*types.Func), nil, nil, "")
	t.needInits(mainPkg)
	for {
		if len(t.initQueue) > 0 {
			vi := t.initQueue[0]
			t.initQueue = t.initQueue[1:]
			t.translateInit(vi)
			continue
		}
		if len(t.queue) > 0 {
			in := t.queue[0]
			t.queue = t.queue[1:]
			t.translate(in)
			continue
		}
		if !t.growDyn() && len(t.initQueue) == 0 {
			break
		}
	}
	t.finishInit(mainPkg)
}
