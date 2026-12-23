// Writes the types that TypeScript itself finds for the types in the files of programs, in the format of
// tests/types.vx.
//
// Use: types <list> <folder with the library> [library | relations]
//
// It needs checker_export.go in internal/checker.
package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/microsoft/TypeScript/tsc/internal/ast"
	"github.com/microsoft/TypeScript/tsc/internal/checker"
	"github.com/microsoft/TypeScript/tsc/internal/collections"
	"github.com/microsoft/TypeScript/tsc/internal/compiler"
	"github.com/microsoft/TypeScript/tsc/internal/core"
	"github.com/microsoft/TypeScript/tsc/internal/locale"
	"github.com/microsoft/TypeScript/tsc/internal/tsoptions"
	"github.com/microsoft/TypeScript/tsc/internal/tspath"
	"github.com/microsoft/TypeScript/tsc/internal/vfs/osvfs"
)

var out = bufio.NewWriter(os.Stdout)

func configFor(folder tspath.RootedDirectoryPath, arguments []string) *tsoptions.ParsedCommandLine {
	fs := osvfs.FS()
	command := tsoptions.ParseCommandLine(arguments, fs, folder)
	project := command.CompilerOptions().Project
	if project == "" {
		return command
	}
	raw := &collections.OrderedMap[string, any]{}
	raw.Set("compilerOptions", command.Raw)
	config, _ := tsoptions.GetParsedCommandLineOfConfigFile(tspath.RootedFilePathFromPath(project), command.CompilerOptions(), raw, tsoptions.NewDefaultParseConfigHost(fs), nil)
	return config
}

// Whether the type of the property is written, or comes from no declaration. The others come from
// expressions.
func hasWrittenType(property *ast.Symbol) bool {
	node := property.ValueDeclaration()
	return node == nil || node.Type() != nil
}

func showDeclared(c *checker.Checker, node *ast.Node) {
	symbol := c.GetSymbolOfDeclaration(node)
	if symbol == nil {
		return
	}
	t := c.GetDeclaredTypeOfSymbol(symbol)
	fmt.Fprintf(out, "%d %d declares %s\n", node.Pos(), node.End(), c.TypeToString(t))
	for _, property := range c.GetPropertiesOfType(t) {
		if hasWrittenType(property) {
			fmt.Fprintf(out, "  %s\n", c.TypeToString(c.GetTypeOfSymbol(property)))
		}
	}
}

func visit(c *checker.Checker, node *ast.Node) bool {
	switch node.Kind {
	case ast.KindInterfaceDeclaration, ast.KindClassDeclaration, ast.KindTypeAliasDeclaration, ast.KindJSTypeAliasDeclaration, ast.KindEnumDeclaration, ast.KindTypeParameter:
		showDeclared(c, node)
	}
	if ast.IsTypeNode(node) && node.Kind != ast.KindExpressionWithTypeArguments {
		fmt.Fprintf(out, "%d %d %s\n", node.Pos(), node.End(), c.TypeToString(c.GetTypeFromTypeNode(node)))
	}
	return node.ForEachChild(func(child *ast.Node) bool { return visit(c, child) })
}

// showExpressions writes the types of all expressions.
func showExpressions(c *checker.Checker, node *ast.Node) bool {
	if ast.IsExpressionNode(node) {
		fmt.Fprintf(out, "%d %d %s\n", node.Pos(), node.End(), c.TypeToString(c.TypeOfExpression(node)))
	}
	return node.ForEachChild(func(child *ast.Node) bool { return showExpressions(c, child) })
}

const mostCompared = 14

// The types that are declared or written in a file, without those that are there already.
func collect(c *checker.Checker, node *ast.Node, types []*checker.Type) []*checker.Type {
	var t *checker.Type
	switch node.Kind {
	case ast.KindInterfaceDeclaration, ast.KindClassDeclaration, ast.KindTypeAliasDeclaration, ast.KindEnumDeclaration:
		if symbol := c.GetSymbolOfDeclaration(node); symbol != nil {
			t = c.GetDeclaredTypeOfSymbol(symbol)
		}
	default:
		if ast.IsTypeNode(node) && node.Kind != ast.KindExpressionWithTypeArguments {
			t = c.GetTypeFromTypeNode(node)
		}
	}
	if t != nil && len(types) < mostCompared && !slices.Contains(types, t) {
		types = append(types, t)
	}
	node.ForEachChild(func(child *ast.Node) bool {
		types = collect(c, child, types)
		return false
	})
	return types
}

func showError(problem *ast.Diagnostic, depth int) {
	fmt.Fprintf(out, "%s%d %s\n", strings.Repeat("  ", depth), problem.Code(), problem.Localize(locale.Default))
	for _, detail := range problem.MessageChain() {
		showError(detail, depth+1)
	}
	if depth > 0 {
		return // They are the same as those of the whole.
	}
	for _, related := range problem.RelatedInformation() {
		fmt.Fprintf(out, "@%d ", related.Pos())
		showError(related, 0)
	}
}

func showRelations(c *checker.Checker, file *ast.Node) {
	types := collect(c, file, nil)
	for i, source := range types {
		for j, target := range types {
			if i == j {
				continue
			}
			answers, errors := c.Relations(source, target, file)
			fmt.Fprintf(out, "%d %d %s\n", i, j, answers)
			for _, problem := range errors {
				showError(problem, 1)
			}
		}
	}
}

func show(folder tspath.RootedDirectoryPath, arguments []string, library string) {
	defer func() {
		if problem := recover(); problem != nil {
			fmt.Fprintln(out, "stopped")
		}
	}()
	host := compiler.NewCachedFSCompilerHost(osvfs.FS(), tspath.ToRootedDirectoryPath(library, "/"), nil, nil, nil)
	program, err := compiler.NewProgram(context.Background(), compiler.ProgramOptions{
		ProgramConfig: compiler.ProgramConfig{Config: configFor(folder, arguments), SingleThreaded: core.TSTrue},
		ProgramHosts:  compiler.ProgramHosts{Host: host},
	})
	if err != nil {
		panic(err)
	}
	c, done := program.GetTypeChecker(context.Background())
	defer done()
	mode := ""
	if len(os.Args) > 3 {
		mode = os.Args[3]
	}
	for _, file := range program.SourceFiles() {
		if program.IsSourceFileDefaultLibrary(file.PathKey()) == (mode == "library") {
			fmt.Fprintln(out, "file", file.FileName())
			if mode == "relations" {
				showRelations(c, file.AsNode())
			} else if mode == "errors" {
				problems := c.GetDiagnostics(context.Background(), file)
				for _, problem := range compiler.FilterNoEmitSemanticDiagnostics(problems, program.Options()) {
					fmt.Fprintf(out, "%d %d ", problem.Pos(), problem.Len())
					showError(problem, 0)
				}
			} else if mode == "expressions" {
				showExpressions(c, file.AsNode())
			} else {
				visit(c, file.AsNode())
			}
		}
	}
	if problems := c.GetGlobalDiagnostics(); mode == "errors" && len(problems) != 0 {
		fmt.Fprintln(out, "file (none)")
		for _, problem := range problems {
			fmt.Fprint(out, "0 0 ")
			showError(problem, 0)
		}
	}
}

func main() {
	defer out.Flush()
	list, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	for line := range strings.SplitSeq(string(list), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		fmt.Fprintln(out, "== "+line)
		show(tspath.ToRootedDirectoryPath(parts[0], "/"), parts[1:], os.Args[2])
	}
}
