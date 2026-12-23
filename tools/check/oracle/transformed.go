// Changes source files into JavaScript with some of TypeScript's own transforms, in the format of
// tests/transformed.vx.
//
// Use: transformed <file with paths> <steps> [show]
package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"

	"github.com/microsoft/TypeScript/tsc/internal/ast"
	"github.com/microsoft/TypeScript/tsc/internal/binder"
	"github.com/microsoft/TypeScript/tsc/internal/compiler"
	"github.com/microsoft/TypeScript/tsc/internal/core"
	"github.com/microsoft/TypeScript/tsc/internal/parser"
	"github.com/microsoft/TypeScript/tsc/internal/printer"
	"github.com/microsoft/TypeScript/tsc/internal/sourcemap"
	"github.com/microsoft/TypeScript/tsc/internal/transformers"
	"github.com/microsoft/TypeScript/tsc/internal/transformers/estransforms"
	"github.com/microsoft/TypeScript/tsc/internal/transformers/inliners"
	"github.com/microsoft/TypeScript/tsc/internal/transformers/jsxtransforms"
	"github.com/microsoft/TypeScript/tsc/internal/transformers/moduletransforms"
	"github.com/microsoft/TypeScript/tsc/internal/transformers/tstransforms"
	"github.com/microsoft/TypeScript/tsc/internal/tsoptions"
	"github.com/microsoft/TypeScript/tsc/internal/tspath"
	"github.com/microsoft/TypeScript/tsc/internal/vfs"
)

// oneFile is a file system with only one file in it.
type oneFile struct {
	vfs.FS
	path tspath.RootedFilePath
	text string
}

func (fs *oneFile) CaseSensitivity() tspath.CaseSensitivity { return tspath.CaseSensitive }

func (fs *oneFile) FileExists(path tspath.RootedFilePath) bool { return path == fs.path }

func (fs *oneFile) ReadFile(path tspath.RootedFilePath) (string, bool) {
	return fs.text, path == fs.path
}

// load makes a program of one file, which sees neither its imports nor the library.
func load(path string, text string, options *core.CompilerOptions, context_ *printer.EmitContext) (*ast.SourceFile, printer.EmitResolver, *compiler.Program) {
	options.AllowNonTsExtensions = core.TSTrue
	options.NoResolve = core.TSTrue
	options.NoLib = core.TSTrue
	options.NoCheck = core.TSTrue
	name := tspath.RootedFilePath(path)
	directory := tspath.RootedDirectoryPath("/")
	fs := &oneFile{path: name, text: text}
	program, err := compiler.NewProgram(context.Background(), compiler.ProgramOptions{
		Config:               tsoptions.NewParsedCommandLine(options, []tspath.RootedFilePath{name}, nil, directory, tspath.CaseSensitive),
		Host:                 compiler.NewCompilerHost(fs, directory, nil, nil, nil),
		SingleThreaded:       core.TSTrue,
		SkipModuleResolution: true,
	})
	if err != nil {
		panic(err)
	}
	file := program.GetSourceFile(name)
	checker, _ := program.GetTypeCheckerForFile(context.Background(), file)
	return file, checker.NewEmitResolver(context_), program
}

func readSteps(text string) (*core.CompilerOptions, []transformers.TransformerFactory) {
	options := &core.CompilerOptions{Target: core.ScriptTargetESNext}
	var steps []transformers.TransformerFactory
	for _, name := range strings.Split(text, ",") {
		switch name {
		case "metadata":
			options.EmitDecoratorMetadata = core.TSTrue
			steps = append(steps, tstransforms.NewMetadataTransformer)
		case "types":
			steps = append(steps, tstransforms.NewTypeEraserTransformer)
		case "imports":
			steps = append(steps, tstransforms.NewImportElisionTransformer)
		case "enums":
			steps = append(steps, tstransforms.NewRuntimeSyntaxTransformer)
		case "legacy-decorators":
			steps = append(steps, tstransforms.NewLegacyDecoratorsTransformer)
		case "jsx":
			steps = append(steps, jsxtransforms.NewJSXTransformer)
		case "using":
			steps = append(steps, estransforms.OnlyUsing)
		case "decorators":
			steps = append(steps, estransforms.OnlyDecorators)
		case "class-fields":
			steps = append(steps, estransforms.OnlyClassFields)
		case "logical-assignment":
			steps = append(steps, estransforms.OnlyLogicalAssignment)
		case "nullish":
			steps = append(steps, estransforms.OnlyNullish)
		case "optional-chain":
			steps = append(steps, estransforms.OnlyOptionalChain)
		case "optional-catch":
			steps = append(steps, estransforms.OnlyOptionalCatch)
		case "rest-spread":
			steps = append(steps, estransforms.OnlyRestSpread)
		case "for-await":
			steps = append(steps, estransforms.OnlyForAwait)
		case "tagged-template":
			steps = append(steps, estransforms.OnlyTaggedTemplate)
		case "async":
			steps = append(steps, estransforms.OnlyAsync)
		case "power":
			steps = append(steps, estransforms.OnlyPower)
		case "strict":
			steps = append(steps, estransforms.NewUseStrictTransformer)
		case "modules":
			steps = append(steps, func(o *transformers.TransformOptions) *transformers.Transformer {
				if o.CompilerOptions.GetEmitModuleKind() == core.ModuleKindPreserve {
					return moduletransforms.NewESModuleTransformer(o)
				}
				return moduletransforms.NewImpliedModuleTransformer(o)
			})
		case "jsx-react":
			options.Jsx = core.JsxEmitReact
		case "jsx-automatic":
			options.Jsx = core.JsxEmitReactJSX
		case "jsx-development":
			options.Jsx = core.JsxEmitReactJSXDev
		case "own-jsx":
			options.JsxFactory = "Own.h.element"
			options.JsxFragmentFactory = "Own.fragment"
		case "own-react":
			options.ReactNamespace = "Own"
		case "own-source":
			options.JsxImportSource = "own/package"
		case "const-enums":
			steps = append(steps, inliners.NewConstEnumInliningTransformer)
		case "target-2017":
			options.Target = core.ScriptTargetES2017
		case "target-2021":
			options.Target = core.ScriptTargetES2021
		case "target-2022":
			options.Target = core.ScriptTargetES2022
		case "define-fields":
			options.UseDefineForClassFields = core.TSTrue
		case "loose-nulls":
			options.StrictNullChecks = core.TSFalse
		case "set-fields":
			options.UseDefineForClassFields = core.TSFalse
		case "commonjs":
			options.Module = core.ModuleKindCommonJS
		case "es2015":
			options.Module = core.ModuleKindES2015
		case "esnext":
			options.Module = core.ModuleKindESNext
		case "node-next":
			options.Module = core.ModuleKindNodeNext
		case "preserve":
			options.Module = core.ModuleKindPreserve
		case "isolated":
			options.IsolatedModules = core.TSTrue
		case "import-helpers":
			options.ImportHelpers = core.TSTrue
		case "rewrite-extensions":
			options.RewriteRelativeImportExtensions = core.TSTrue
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
	options, steps := readSteps(stepNames)
	context := printer.NewEmitContext()
	var file *ast.SourceFile
	var resolver printer.EmitResolver
	var references binder.ReferenceResolver = binder.NewReferenceResolver(options, binder.ReferenceResolverHooks{})
	format := func(ast.HasFileName) core.ModuleKind { return options.GetEmitModuleKind() }
	if kind == core.ScriptKindJSON || stepNames == "types" {
		file = parser.ParseSourceFile(ast.SourceFileParseOptions{FileName: tspath.RootedFilePath(path)}, string(text), kind)
		binder.BindSourceFile(file)
	} else {
		var program *compiler.Program
		file, resolver, program = load(path, string(text), options, context)
		references = resolver
		format = program.GetEmitModuleFormatOfFile
	}
	transformOptions := &transformers.TransformOptions{
		Context:                   context,
		CompilerOptions:           options,
		EmitResolver:              resolver,
		Resolver:                  references,
		GetEmitModuleFormatOfFile: format,
	}
	changed := file
	for _, step := range steps {
		if t := step(transformOptions); t != nil {
			changed = t.TransformSourceFile(changed)
		}
	}
	context.AddEmitHelper(changed.AsNode(), context.ReadEmitHelpers()...)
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
