// Prints which files TypeScript itself finds for the names of modules, in the format of
// tests/modules.vx.
//
// Use: modules <list>
package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/microsoft/TypeScript/tsc/internal/ast"
	"github.com/microsoft/TypeScript/tsc/internal/bundled"
	"github.com/microsoft/TypeScript/tsc/internal/collections"
	"github.com/microsoft/TypeScript/tsc/internal/core"
	"github.com/microsoft/TypeScript/tsc/internal/module"
	"github.com/microsoft/TypeScript/tsc/internal/packagejson"
	"github.com/microsoft/TypeScript/tsc/internal/tsoptions"
	"github.com/microsoft/TypeScript/tsc/internal/tspath"
	"github.com/microsoft/TypeScript/tsc/internal/vfs"
	"github.com/microsoft/TypeScript/tsc/internal/vfs/osvfs"
)

type host struct {
	fs     vfs.FS
	folder tspath.RootedDirectoryPath
}

func (h *host) FS() vfs.FS                                      { return h.fs }
func (h *host) GetCurrentDirectory() tspath.RootedDirectoryPath { return h.folder }

func part(text string) string {
	if text == "" {
		return " -"
	}
	return " " + text
}

func printTraces(traces []module.DiagAndArgs) {
	for _, trace := range traces {
		fmt.Fprint(out, "  ", trace.Message.Code())
		for _, argument := range trace.Args {
			fmt.Fprint(out, " | ", argument)
		}
		fmt.Fprintln(out)
	}
}

func printErrors(errors []*ast.Diagnostic) {
	for _, e := range errors {
		fmt.Fprint(out, "error ", e.Code())
		for _, argument := range e.MessageArgs() {
			fmt.Fprint(out, " | ", argument)
		}
		fmt.Fprintln(out)
	}
}

func optionsFor(fs vfs.FS, folder tspath.RootedDirectoryPath, arguments []string) *core.CompilerOptions {
	command := tsoptions.ParseCommandLine(arguments, fs, folder)
	project := command.CompilerOptions().Project
	if project == "" {
		return command.CompilerOptions()
	}
	raw := &collections.OrderedMap[string, any]{}
	raw.Set("compilerOptions", command.Raw)
	config, _ := tsoptions.GetParsedCommandLineOfConfigFile(tspath.RootedFilePathFromPath(project), command.CompilerOptions(), raw, tsoptions.NewDefaultParseConfigHost(fs), nil)
	if config == nil {
		return command.CompilerOptions()
	}
	return config.CompilerOptions()
}

var out = bufio.NewWriter(os.Stdout)

func answerTypes(resolver *module.DefaultResolver, name string, from tspath.RootedFilePath, mode core.ResolutionMode) {
	answer, traces := resolver.ResolveTypeReferenceDirective(name, from, mode, nil)
	printTraces(traces)
	fmt.Fprint(out, "="+part(string(answer.ResolvedFileName))+part(string(answer.OriginalPath))+" -")
	if answer.PackageId.Name != "" {
		fmt.Fprint(out, part(answer.PackageId.String()))
	}
	if answer.IsResolved() {
		if answer.IsExternalLibraryImport {
			fmt.Fprint(out, " package")
		}
		if answer.Primary {
			fmt.Fprint(out, " primary")
		}
	}
	fmt.Fprintln(out)
	printErrors(answer.ResolutionDiagnostics)
}

func answerModule(resolver *module.DefaultResolver, name string, from tspath.RootedFilePath, mode core.ResolutionMode) {
	answer, traces, _ := resolver.ResolveModuleName(name, from, mode, nil)
	printTraces(traces)
	fmt.Fprint(out, "="+part(string(answer.ResolvedFileName))+part(string(answer.OriginalPath))+part(string(answer.AlternateResult)))
	if answer.PackageId.Name != "" {
		fmt.Fprint(out, part(answer.PackageId.String()))
	}
	if answer.IsResolved() {
		fmt.Fprint(out, " "+answer.Extension)
		if answer.ResolvedUsingTsExtension {
			fmt.Fprint(out, " ts")
		}
		if answer.IsExternalLibraryImport {
			fmt.Fprint(out, " package")
		}
	}
	fmt.Fprintln(out)
	printErrors(answer.ResolutionDiagnostics)
}

// answer prints the answer for one name. TypeScript itself stops at some odd names.
func answer(resolver *module.DefaultResolver, parts []string) {
	defer func() {
		if recover() != nil {
			fmt.Fprintln(out, "stopped")
		}
	}()
	mode := core.ResolutionModeNone
	switch parts[2] {
	case "cjs":
		mode = core.ResolutionModeCommonJS
	case "esm":
		mode = core.ResolutionModeESM
	}
	from := tspath.ToRootedFilePath(parts[1], "/")
	if parts[0] == "types" {
		answerTypes(resolver, parts[3], from, mode)
		return
	}
	answerModule(resolver, parts[3], from, mode)
}

func main() {
	defer out.Flush()
	list, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	fs := bundled.WrapFS(osvfs.FS())
	var resolver *module.DefaultResolver
	for line := range strings.SplitSeq(string(list), "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		fmt.Fprintln(out, "== "+line)
		if parts[0] == "case" {
			folder := tspath.ToRootedDirectoryPath(parts[1], "/")
			options := optionsFor(fs, folder, parts[2:])
			options.TraceResolution = core.TSTrue
			resolver = module.NewResolver(module.ResolverOptions{
				Host:             &host{fs, folder},
				CompilerOptions:  options,
				ContentMappers:   &module.ContentMapperResolution{},
				PackageJsonCache: packagejson.NewInfoCache(fs.CaseSensitivity()),
			})
			continue
		}
		answer(resolver, parts)
	}
}
