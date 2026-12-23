// Lists the files of the programs that TypeScript itself makes, in the format of tests/programs.vx.
//
// Use: programs <list> <folder with the library>
package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/microsoft/TypeScript/tsc/internal/ast"
	"github.com/microsoft/TypeScript/tsc/internal/collections"
	"github.com/microsoft/TypeScript/tsc/internal/compiler"
	"github.com/microsoft/TypeScript/tsc/internal/core"
	"github.com/microsoft/TypeScript/tsc/internal/diagnostics"
	"github.com/microsoft/TypeScript/tsc/internal/tsoptions"
	"github.com/microsoft/TypeScript/tsc/internal/tspath"
	"github.com/microsoft/TypeScript/tsc/internal/vfs/osvfs"
)

var out = bufio.NewWriter(os.Stdout)

func trace(message *diagnostics.Message, arguments ...any) {
	fmt.Fprint(out, "  ", message.Code())
	for _, argument := range arguments {
		fmt.Fprint(out, " | ", argument)
	}
	fmt.Fprintln(out)
}

func part(text string) string {
	if text == "" {
		return " -"
	}
	return " " + text
}

func modeName(mode core.ResolutionMode) string {
	switch mode {
	case core.ResolutionModeCommonJS:
		return "cjs"
	case core.ResolutionModeESM:
		return "esm"
	}
	return "-"
}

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

func show(folder tspath.RootedDirectoryPath, arguments []string, library string) {
	host := compiler.NewCachedFSCompilerHost(osvfs.FS(), tspath.ToRootedDirectoryPath(library, "/"), nil, trace, nil)
	program, err := compiler.NewProgram(context.Background(), compiler.ProgramOptions{
		ProgramConfig: compiler.ProgramConfig{Config: configFor(folder, arguments), SingleThreaded: core.TSTrue},
		ProgramHosts:  compiler.ProgramHosts{Host: host},
	})
	if err != nil {
		panic(err)
	}
	for _, file := range program.SourceFiles() {
		if program.IsSourceFileDefaultLibrary(file.PathKey()) {
			fmt.Fprint(out, "library ", file.FileName().BaseName())
		} else {
			fmt.Fprint(out, "file ", file.FileName())
		}
		if program.IsSourceFileFromExternalLibrary(file) {
			fmt.Fprint(out, " package")
		}
		fmt.Fprint(out, " ", len(program.GetIncludeReasons()[file.PathKey()]))
		if ast.IsExternalOrCommonJSModule(file) {
			fmt.Fprint(out, " module")
		}
		fmt.Fprintln(out)
		var lines []string
		for key, answer := range program.GetResolvedModules()[file.PathKey()] {
			lines = append(lines, "  import"+part(key.Name)+" "+modeName(key.Mode)+part(string(answer.ResolvedFileName)))
		}
		slices.Sort(lines)
		for _, line := range lines {
			fmt.Fprintln(out, line)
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
