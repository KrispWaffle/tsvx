// Writes the types that TypeScript itself finds for the types in the files of programs, in the format of
// tests/types.vx.
//
// Use: types <list> <folder with the library>
package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/microsoft/TypeScript/tsc/internal/ast"
	"github.com/microsoft/TypeScript/tsc/internal/checker"
	"github.com/microsoft/TypeScript/tsc/internal/collections"
	"github.com/microsoft/TypeScript/tsc/internal/compiler"
	"github.com/microsoft/TypeScript/tsc/internal/core"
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
	showsLibrary := len(os.Args) > 3
	for _, file := range program.SourceFiles() {
		if program.IsSourceFileDefaultLibrary(file.PathKey()) == showsLibrary {
			fmt.Fprintln(out, "file", file.FileName())
			visit(c, file.AsNode())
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
