// Prints the syntax trees that TypeScript's own parser makes, in the format of tests/tree.vx.
//
// Use: trees <file with paths> [show]
package main

import (
	"bytes"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/microsoft/TypeScript/tsc/internal/ast"
	"github.com/microsoft/TypeScript/tsc/internal/core"
	"github.com/microsoft/TypeScript/tsc/internal/parser"
	"github.com/microsoft/TypeScript/tsc/internal/tspath"
)

type dumper struct {
	out        bytes.Buffer
	file       *ast.SourceFile
	javascript bool
}

func value(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] < 32 {
			fmt.Fprintf(&out, "\\%02x", s[i])
		} else {
			out.WriteByte(s[i])
		}
	}
	return out.String()
}

func bit(on bool, n int) int {
	if on {
		return n
	}
	return 0
}

// What a node holds besides other nodes.
func details(n *ast.Node) (text string, token ast.Kind, d int) {
	switch n.Kind {
	case ast.KindIdentifier, ast.KindPrivateIdentifier:
		text = n.Text()
	case ast.KindStringLiteral:
		text, d = n.Text(), int(n.AsStringLiteral().TokenFlags)
	case ast.KindNumericLiteral:
		text, d = n.Text(), int(n.AsNumericLiteral().TokenFlags)
	case ast.KindBigIntLiteral:
		text, d = n.Text(), int(n.AsBigIntLiteral().TokenFlags)
	case ast.KindRegularExpressionLiteral:
		text, d = n.Text(), int(n.AsRegularExpressionLiteral().TokenFlags)
	case ast.KindNoSubstitutionTemplateLiteral:
		text, d = n.Text(), int(n.AsNoSubstitutionTemplateLiteral().TemplateFlags)
	case ast.KindTemplateHead:
		text, d = n.Text(), int(n.AsTemplateHead().TemplateFlags)
	case ast.KindTemplateMiddle:
		text, d = n.Text(), int(n.AsTemplateMiddle().TemplateFlags)
	case ast.KindTemplateTail:
		text, d = n.Text(), int(n.AsTemplateTail().TemplateFlags)
	case ast.KindJsxText:
		text, d = n.AsJsxText().Text, bit(n.AsJsxText().ContainsOnlyTriviaWhiteSpaces, 16)
	case ast.KindPrefixUnaryExpression:
		token = n.AsPrefixUnaryExpression().Operator
	case ast.KindPostfixUnaryExpression:
		token = n.AsPostfixUnaryExpression().Operator
	case ast.KindTypeOperator:
		token = n.AsTypeOperatorNode().Operator
	case ast.KindMetaProperty:
		token = n.AsMetaProperty().KeywordToken
	case ast.KindHeritageClause:
		token = n.AsHeritageClause().Token
	case ast.KindModuleDeclaration:
		token = n.AsModuleDeclaration().Keyword
	case ast.KindImportClause:
		token = n.AsImportClause().PhaseModifier
	case ast.KindImportAttributes:
		token, d = n.AsImportAttributes().Token, bit(n.AsImportAttributes().MultiLine, 1)
	case ast.KindBlock:
		d = bit(n.AsBlock().MultiLine, 1)
	case ast.KindArrayLiteralExpression:
		d = bit(n.AsArrayLiteralExpression().MultiLine, 1)
	case ast.KindObjectLiteralExpression:
		d = bit(n.AsObjectLiteralExpression().MultiLine, 1)
	case ast.KindImportSpecifier, ast.KindExportSpecifier, ast.KindExportDeclaration, ast.KindImportEqualsDeclaration:
		d = bit(n.IsTypeOnly(), 2)
	case ast.KindExportAssignment:
		d = bit(n.AsExportAssignment().IsExportEquals, 4)
	case ast.KindJSDocParameterTag, ast.KindJSDocPropertyTag:
		d = bit(n.AsJSDocParameterOrPropertyTag().IsBracketed, 32) | bit(n.AsJSDocParameterOrPropertyTag().IsNameFirst, 64)
	case ast.KindJSDocTypeLiteral:
		d = bit(n.AsJSDocTypeLiteral().IsArrayType, 128)
	case ast.KindImportType:
		d = bit(n.AsImportTypeNode().IsTypeOf, 8)
	}
	return
}

func (d *dumper) node(n *ast.Node, depth int) {
	text, token, bits := details(n)
	var lists []core.TextRange
	var children []*ast.Node
	visitor := ast.NewNodeVisitor(func(c *ast.Node) *ast.Node { return c }, nil, ast.NodeVisitorHooks{
		VisitNode: func(c *ast.Node, v *ast.NodeVisitor) *ast.Node {
			if c != nil {
				children = append(children, c)
			}
			return c
		},
		VisitToken: func(c *ast.Node, v *ast.NodeVisitor) *ast.Node {
			if c != nil {
				children = append(children, c)
			}
			return c
		},
		VisitNodes: func(l *ast.NodeList, v *ast.NodeVisitor) *ast.NodeList {
			if l != nil {
				lists = append(lists, l.Loc)
				children = append(children, l.Nodes...)
			}
			return l
		},
		VisitModifiers: func(l *ast.ModifierList, v *ast.NodeVisitor) *ast.ModifierList {
			if l != nil {
				lists = append(lists, l.Loc)
				children = append(children, l.Nodes...)
			}
			return l
		},
	})
	n.VisitEachChild(visitor)
	// The parser of tsvx does not keep the text of comments.
	children = slices.DeleteFunc(children, func(c *ast.Node) bool { return c.Kind == ast.KindJSDocText })
	flags := n.Flags
	if flags&ast.NodeFlagsReparsed != 0 && (n.Kind == ast.KindParameter || n.Kind == ast.KindPropertySignature) {
		flags &^= ast.NodeFlagsHasJSDoc
	}
	if n.Kind >= ast.KindJSDocTypeExpression && n.Kind <= ast.KindJSDocImportTag {
		lists = nil
		slices.SortStableFunc(children, func(a, b *ast.Node) int { return a.Pos() - b.Pos() })
	}
	sum := 0
	for _, l := range lists {
		sum += l.Pos() + l.End()*3 + 1
	}
	parent := 1
	for _, c := range children {
		if c.Parent != n {
			parent = 0
		}
	}
	place := n
	if n.Pos() < 0 && n.Parent != nil {
		// tsvx gives these nodes the place of what they are in.
		place, flags = n.Parent, n.Parent.Flags
	}
	fmt.Fprintf(&d.out, "%s%d %d %d %d %d %d %d %d %s\n", strings.Repeat(" ", depth), n.Kind, place.Pos(), place.End(), flags, token, bits, sum, parent, value(text))
	for _, c := range children {
		d.node(c, depth+1)
	}
	if d.javascript {
		for _, c := range n.JSDoc(d.file) {
			// These copies are only for editors.
			if c.Flags&ast.NodeFlagsReparsed == 0 {
				d.node(c, depth+1)
			}
		}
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
	d := &dumper{file: file, javascript: kind == core.ScriptKindJS}
	d.node(file.AsNode(), 0)
	for _, x := range file.Diagnostics() {
		d.diagnostic(x)
	}
	for _, x := range file.JSDiagnostics() {
		d.out.WriteString("js ")
		d.diagnostic(x)
	}
	for _, x := range file.JSDocDiagnostics() {
		d.out.WriteString("jsdoc ")
		d.diagnostic(x)
	}
	if file.CommonJSModuleIndicator != nil {
		d.out.WriteString("commonjs\n")
	}
	if m := file.ExternalModuleIndicator; m != nil {
		fmt.Fprintf(&d.out, "module %d %d\n", m.Kind, m.Pos())
	}
	refs := func(name string, list []*ast.FileReference) {
		for _, r := range list {
			fmt.Fprintf(&d.out, "%s %d %d %d %d\n", name, r.Pos(), r.End(), r.ResolutionMode, bit(r.Preserve, 1))
		}
	}
	refs("path", file.ReferencedFiles)
	refs("types", file.TypeReferenceDirectives)
	refs("lib", file.LibReferenceDirectives)
	if c := file.CheckJsDirective; c != nil {
		fmt.Fprintf(&d.out, "check %d %d\n", bit(c.Enabled, 1), c.Range.Pos())
	}
	for _, p := range file.Pragmas {
		if strings.HasPrefix(p.Name, "jsx") {
			fmt.Fprintf(&d.out, "%s %d %d\n", p.Name, p.Args["factory"].Pos(), p.Args["factory"].End())
		}
	}
	fmt.Fprintf(&d.out, "directives %d\n", len(file.CommentDirectives))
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
