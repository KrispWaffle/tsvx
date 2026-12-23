// Prints source files again from their trees with TypeScript's own printer, in the format of
// tests/printed.vx.
//
// Use: printed <file with paths> [show]
package main

import (
	"bytes"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"

	"github.com/microsoft/TypeScript/tsc/internal/ast"
	"github.com/microsoft/TypeScript/tsc/internal/core"
	"github.com/microsoft/TypeScript/tsc/internal/parser"
	"github.com/microsoft/TypeScript/tsc/internal/printer"
	"github.com/microsoft/TypeScript/tsc/internal/sourcemap"
	"github.com/microsoft/TypeScript/tsc/internal/tspath"
)

func printAgain(out *bytes.Buffer, file *ast.SourceFile, options printer.PrinterOptions, withMap bool) {
	p := printer.NewPrinter(options, printer.PrintHandlers{}, nil)
	writer := printer.NewTextWriter("\n", 0)
	var gen *sourcemap.Generator
	if withMap {
		gen = sourcemap.NewGenerator("a.js", "", tspath.RootedDirectoryPath("/"), tspath.CaseSensitive)
	}
	p.Write(file.AsNode(), file, writer, gen)
	out.WriteString(writer.String())
	out.WriteByte('\n')
	if withMap {
		out.WriteString(gen.RawSourceMap().Mappings)
		out.WriteByte('\n')
	}
}

func dump(path string) (result []byte) {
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
	var out bytes.Buffer
	printAgain(&out, file, printer.PrinterOptions{NewLine: core.NewLineKindLF}, true)
	printAgain(&out, file, printer.PrinterOptions{NewLine: core.NewLineKindLF, RemoveComments: true, Target: core.ScriptTargetESNext}, false)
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
