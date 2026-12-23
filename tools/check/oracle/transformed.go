// Changes source files into JavaScript with some of TypeScript's own transforms, in the format of
// tests/transformed.vx.
//
// Use: transformed <file with paths> <steps> [show]
package main

import (
	"bytes"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"

	"github.com/microsoft/TypeScript/tsc/internal/ast"
	"github.com/microsoft/TypeScript/tsc/internal/binder"
	"github.com/microsoft/TypeScript/tsc/internal/core"
	"github.com/microsoft/TypeScript/tsc/internal/parser"
	"github.com/microsoft/TypeScript/tsc/internal/printer"
	"github.com/microsoft/TypeScript/tsc/internal/sourcemap"
	"github.com/microsoft/TypeScript/tsc/internal/transformers"
	"github.com/microsoft/TypeScript/tsc/internal/transformers/tstransforms"
	"github.com/microsoft/TypeScript/tsc/internal/tspath"
)

func readSteps(text string) (*core.CompilerOptions, []transformers.TransformerFactory) {
	options := &core.CompilerOptions{Target: core.ScriptTargetESNext}
	var steps []transformers.TransformerFactory
	for _, name := range strings.Split(text, ",") {
		switch name {
		case "types":
			steps = append(steps, tstransforms.NewTypeEraserTransformer)
		case "keep-const-enums":
			options.PreserveConstEnums = core.TSTrue
		case "old-decorators":
			options.ExperimentalDecorators = core.TSTrue
		case "keep-imports":
			options.VerbatimModuleSyntax = core.TSTrue
		default:
			panic("unknown step " + name)
		}
	}
	return options, steps
}

func dump(path string, stepNames string) (result []byte) {
	text, err := os.ReadFile(path)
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
	defer func() {
		if e := recover(); e != nil {
			result = []byte(fmt.Sprintf("panic %v\n", e))
		}
	}()
	file := parser.ParseSourceFile(ast.SourceFileParseOptions{FileName: tspath.RootedFilePath(path)}, string(text), kind)
	options, steps := readSteps(stepNames)
	binder.BindSourceFile(file)
	context := printer.NewEmitContext()
	transformOptions := &transformers.TransformOptions{
		Context:         context,
		CompilerOptions: options,
		Resolver:        binder.NewReferenceResolver(options, binder.ReferenceResolverHooks{}),
	}
	changed := file
	for _, step := range steps {
		if t := step(transformOptions); t != nil {
			changed = t.TransformSourceFile(changed)
		}
	}
	p := printer.NewPrinter(printer.PrinterOptions{NewLine: core.NewLineKindLF}, printer.PrintHandlers{}, context)
	writer := printer.NewTextWriter("\n", 0)
	gen := sourcemap.NewGenerator("a.js", "", tspath.RootedDirectoryPath("/"), tspath.CaseSensitive)
	p.Write(changed.AsNode(), changed, writer, gen)
	var out bytes.Buffer
	out.WriteString(writer.String())
	out.WriteByte('\n')
	out.WriteString(gen.RawSourceMap().Mappings)
	out.WriteByte('\n')
	return out.Bytes()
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
				t := dump(paths[i], os.Args[2])
				hash := uint32(2166136261)
				for _, b := range t {
					hash = (hash ^ uint32(b)) * 16777619
				}
				outs[i] = fmt.Sprintf("%d %s\n", hash, paths[i])
				if len(os.Args) > 3 {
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
