// Prints what TypeScript itself reads from arguments and from tsconfig.json, in the format of
// tests/configs.vx.
//
// Use: configs <file with lines of arguments, with tabs between them>
package main

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/microsoft/TypeScript/tsc/internal/ast"
	"github.com/microsoft/TypeScript/tsc/internal/bundled"
	"github.com/microsoft/TypeScript/tsc/internal/collections"
	"github.com/microsoft/TypeScript/tsc/internal/core"
	"github.com/microsoft/TypeScript/tsc/internal/tsoptions"
	"github.com/microsoft/TypeScript/tsc/internal/tspath"
	"github.com/microsoft/TypeScript/tsc/internal/vfs/osvfs"
)

func printSettings(options *core.CompilerOptions) {
	value := reflect.ValueOf(options).Elem()
	fields := map[string]reflect.Value{}
	for i := range value.NumField() {
		name, _, _ := strings.Cut(value.Type().Field(i).Tag.Get("json"), ",")
		fields[name] = value.Field(i)
	}
	lines := []string{}
	for _, option := range tsoptions.OptionsDeclarations {
		field, ok := fields[option.Name]
		if !ok || field.IsZero() || option.Name == "paths" {
			continue
		}
		line := "  " + option.Name
		switch v := field.Interface().(type) {
		case core.Tristate:
			line += fmt.Sprint(" ", int(v)-1)
		case core.ScriptTarget:
			year := int(v)
			if v == core.ScriptTargetES5 {
				year = 2009
			} else if v == core.ScriptTargetESNext {
				year = 9999
			} else {
				year += 2013
			}
			line += fmt.Sprint(" ", year)
		case *int:
			line += fmt.Sprint(" ", *v)
		default:
			switch field.Kind() {
			case reflect.String:
				line += " " + field.String()
			case reflect.Slice:
				for i := range field.Len() {
					if field.Index(i).Kind() == reflect.String {
						line += " " + field.Index(i).String()
					}
				}
			default:
				line += fmt.Sprint(" ", field.Int())
			}
		}
		lines = append(lines, line)
	}
	slices.Sort(lines)
	lines = slices.Compact(lines)
	for _, line := range lines {
		fmt.Println(line)
	}
	for pattern, targets := range options.Paths.Entries() {
		fmt.Println("  path " + strings.Join(append([]string{pattern}, targets...), " "))
	}
}

func printErrors(errors []*ast.Diagnostic) {
	lines := []string{}
	for _, e := range errors {
		line := fmt.Sprint("error ", e.Code())
		if e.File() != nil {
			line += fmt.Sprint(" ", e.File().FileName(), " ", e.Pos(), " ", e.Len())
		}
		for _, argument := range e.MessageArgs() {
			line += " | " + argument
		}
		lines = append(lines, line)
	}
	slices.Sort(lines)
	lines = slices.Compact(lines)
	for _, line := range lines {
		fmt.Println(line)
	}
}

func main() {
	list, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	current, _ := os.Getwd()
	folder := tspath.ToRootedDirectoryPath(current, "/")
	fs := bundled.WrapFS(osvfs.FS())
	for line := range strings.SplitSeq(string(list), "\n") {
		if line == "" {
			continue
		}
		fmt.Println("== " + line)
		command := tsoptions.ParseCommandLine(strings.Split(line, "\t"), fs, folder)
		printSettings(command.CompilerOptions())
		for _, file := range command.FileNames() {
			fmt.Println("root " + file)
		}
		printErrors(command.Errors)
		project := command.CompilerOptions().Project
		if project == "" {
			continue
		}
		raw := &collections.OrderedMap[string, any]{}
		raw.Set("compilerOptions", command.Raw)
		config, errors := tsoptions.GetParsedCommandLineOfConfigFile(tspath.RootedFilePathFromPath(project), command.CompilerOptions(), raw, tsoptions.NewDefaultParseConfigHost(fs), nil)
		if config != nil {
			printSettings(config.CompilerOptions())
			for _, file := range config.FileNames() {
				fmt.Println("file " + file)
			}
			for _, reference := range config.ProjectReferences() {
				fmt.Println("reference " + reference.Path)
			}
			errors = append(errors, config.GetConfigFileParsingDiagnostics()...)
		}
		printErrors(errors)
	}
}
