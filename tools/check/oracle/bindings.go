// Prints the symbols, scopes and steps that TypeScript's own binder finds, in the format of
// tests/bindings.vx.
//
// Use: bindings <file with paths> [show]
package main

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"

	"github.com/microsoft/TypeScript/tsc/internal/ast"
	"github.com/microsoft/TypeScript/tsc/internal/binder"
	"github.com/microsoft/TypeScript/tsc/internal/core"
	"github.com/microsoft/TypeScript/tsc/internal/parser"
	"github.com/microsoft/TypeScript/tsc/internal/tspath"
)

type dumper struct {
	out         bytes.Buffer
	symbols     map[*ast.Symbol]int
	symbolQueue []*ast.Symbol
	flows       map[*ast.FlowNode]int
	flowQueue   []*ast.FlowNode
}

func (d *dumper) symbol(s *ast.Symbol) {
	if s == nil {
		d.out.WriteString("0 ")
		return
	}
	if d.symbols[s] == 0 {
		d.symbolQueue = append(d.symbolQueue, s)
		d.symbols[s] = len(d.symbolQueue)
	}
	fmt.Fprintf(&d.out, "%d ", d.symbols[s])
}

func (d *dumper) flow(f *ast.FlowNode) {
	if f == nil {
		d.out.WriteString("0 ")
		return
	}
	if d.flows[f] == 0 {
		d.flowQueue = append(d.flowQueue, f)
		d.flows[f] = len(d.flowQueue)
	}
	fmt.Fprintf(&d.out, "%d ", d.flows[f])
}

func (d *dumper) ref(n *ast.Node) {
	if n == nil {
		d.out.WriteString("- ")
		return
	}
	fmt.Fprintf(&d.out, "%d@%d ", n.Kind, n.Pos())
}

var private = regexp.MustCompile("^#[0-9]+@")
var pattern = regexp.MustCompile("(\"pattern@)[0-9]+$")

func (d *dumper) name(s string) {
	if rest, ok := strings.CutPrefix(s, "\xFE"); ok {
		s = "\xFE" + private.ReplaceAllString(rest, "#@")
		s = pattern.ReplaceAllString(s, "$1")
	}
	d.out.WriteString(strings.ReplaceAll(s, "\n", "\\n"))
	d.out.WriteByte(' ')
}

func (d *dumper) scope(label string, t ast.SymbolTable) {
	if t.Len() == 0 {
		return
	}
	d.out.WriteString(label + "{ ")
	for name, s := range t.All() {
		d.name(name)
		d.symbol(s)
	}
	d.out.WriteString("} ")
}

func (d *dumper) node(n *ast.Node, depth int) {
	place, flags := n, n.Flags
	if flags&ast.NodeFlagsReparsed != 0 && (n.Kind == ast.KindParameter || n.Kind == ast.KindPropertySignature) {
		// tsvx does not copy the comments of the tags that these are made of.
		flags &^= ast.NodeFlagsHasJSDoc
	}
	if n.Pos() < 0 && n.Parent != nil {
		// tsvx gives these nodes the place of what they are in.
		place, flags = n.Parent, n.Parent.Flags&^(ast.NodeFlagsHasJSDoc|ast.NodeFlagsThisNodeHasError|ast.NodeFlagsThisNodeOrAnySubNodesHasError)
	}
	fmt.Fprintf(&d.out, "%s%d %d %d ", strings.Repeat(" ", depth), n.Kind, place.Pos(), flags)
	if x := n.DeclarationData(); x != nil {
		d.symbol(x.Symbol)
	} else {
		d.symbol(nil)
	}
	if x := n.FlowNodeData(); x != nil {
		d.flow(x.FlowNode)
	} else {
		d.flow(nil)
	}
	if x := n.ExportableData(); x != nil && x.LocalSymbol != nil {
		d.out.WriteString("local ")
		d.symbol(x.LocalSymbol)
	}
	end := (*ast.FlowNode)(nil)
	if x := n.BodyData(); x != nil {
		end = x.EndFlowNode
	}
	if x := n.CaseOrDefaultClauseData(); x != nil {
		end = x.FallthroughFlowNode
	}
	if end != nil {
		d.out.WriteString("end ")
		d.flow(end)
	}
	ret := (*ast.FlowNode)(nil)
	switch n.Kind {
	case ast.KindConstructor:
		ret = n.AsConstructorDeclaration().ReturnFlowNode
	case ast.KindClassStaticBlockDeclaration:
		ret = n.AsClassStaticBlockDeclaration().ReturnFlowNode
	}
	if ret != nil {
		d.out.WriteString("return ")
		d.flow(ret)
	}
	if x := n.LocalsContainerData(); x != nil {
		d.scope("locals", x.Locals)
		if x.NextContainer != nil {
			d.out.WriteString("next ")
			d.ref(x.NextContainer)
		}
	}
	d.out.WriteByte('\n')
	n.ForEachChild(func(c *ast.Node) bool {
		d.node(c, depth+1)
		return false
	})
}

func (d *dumper) describe() {
	s, f := 0, 0
	for s < len(d.symbolQueue) || f < len(d.flowQueue) {
		if s < len(d.symbolQueue) {
			x := d.symbolQueue[s]
			s++
			fmt.Fprintf(&d.out, "symbol %d %d ", s, x.Flags())
			d.name(x.Name())
			d.symbol(x.Parent())
			d.symbol(x.ExportSymbol())
			d.ref(x.ValueDeclaration())
			d.out.WriteString("in ")
			for _, n := range x.Declarations() {
				d.ref(n)
			}
			d.scope("members", x.Members())
			d.scope("exports", x.Exports())
			d.out.WriteByte('\n')
			continue
		}
		x := d.flowQueue[f]
		f++
		fmt.Fprintf(&d.out, "flow %d %d ", f, x.Flags)
		switch {
		case x.Flags&ast.FlowFlagsSwitchClause != 0:
			data := x.Node.AsFlowSwitchClauseData()
			d.ref(data.SwitchStatement)
			fmt.Fprintf(&d.out, "%d %d ", data.ClauseStart, data.ClauseEnd)
		case x.Flags&ast.FlowFlagsReduceLabel != 0:
			data := x.Node.AsFlowReduceLabelData()
			d.flow(data.Target)
			for l := data.Antecedents; l != nil; l = l.Next {
				d.flow(l.Flow)
			}
		default:
			d.ref(x.Node)
		}
		d.flow(x.Antecedent)
		for l := x.Antecedents; l != nil; l = l.Next {
			d.flow(l.Flow)
		}
		d.out.WriteByte('\n')
	}
}

func (d *dumper) diagnostic(x *ast.Diagnostic) {
	fmt.Fprintf(&d.out, "%d %d %d", x.Code(), x.Pos(), x.End()-x.Pos())
	for _, a := range x.MessageArgs() {
		d.out.WriteString(" " + a)
	}
	d.out.WriteByte('\n')
	for _, r := range x.RelatedInformation() {
		d.out.WriteString("+")
		d.diagnostic(r)
	}
}

func dump(path string) []byte {
	bytes, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	kind := core.ScriptKindTS
	switch path[strings.LastIndexByte(path, '.'):] {
	case ".tsx":
		kind = core.ScriptKindTSX
	case ".js", ".jsx", ".mjs", ".cjs":
		kind = core.ScriptKindJS
	case ".json":
		kind = core.ScriptKindJSON
	}
	file := parser.ParseSourceFile(ast.SourceFileParseOptions{FileName: tspath.RootedFilePath(path)}, string(bytes), kind)
	binder.BindSourceFile(file)
	d := &dumper{symbols: map[*ast.Symbol]int{}, flows: map[*ast.FlowNode]int{}}
	d.node(file.AsNode(), 0)
	d.scope("global", file.GlobalExports)
	for _, p := range file.PatternAmbientModules {
		d.out.WriteString("pattern " + p.Pattern.Text + " ")
		d.symbol(p.Symbol)
	}
	d.out.WriteByte('\n')
	d.describe()
	for _, x := range file.BindDiagnostics() {
		d.diagnostic(x)
	}
	return d.out.Bytes()
}

func main() {
	list, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	paths := strings.Split(strings.TrimSuffix(string(list), "\n"), "\n")
	outs := make([]string, len(paths))
	var wg sync.WaitGroup
	next := make(chan int)
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				t := dump(paths[i])
				hash := uint32(2166136261)
				for _, b := range t {
					hash = (hash ^ uint32(b)) * 16777619
				}
				outs[i] = fmt.Sprintf("%d %s\n", hash, paths[i])
				if len(os.Args) > 2 {
					outs[i] += string(t)
				}
			}
		}()
	}
	for i := range paths {
		next <- i
	}
	close(next)
	wg.Wait()
	for _, o := range outs {
		os.Stdout.WriteString(o)
	}
}
