// Command tsvx is the entry point of the Vx port of the TypeScript compiler.
//
// It is the command line of `tsc` without the parts that are not a compiler: no language
// server, no API server, no watch mode and no `--build` orchestration.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/microsoft/TypeScript/tsc/internal/ast"
	"github.com/microsoft/TypeScript/tsc/internal/bundled"
	"github.com/microsoft/TypeScript/tsc/internal/collections"
	"github.com/microsoft/TypeScript/tsc/internal/compiler"
	"github.com/microsoft/TypeScript/tsc/internal/diagnostics"
	"github.com/microsoft/TypeScript/tsc/internal/execute/tsc"
	"github.com/microsoft/TypeScript/tsc/internal/tsoptions"
	"github.com/microsoft/TypeScript/tsc/internal/tspath"
	"github.com/microsoft/TypeScript/tsc/internal/vfs"
	"github.com/microsoft/TypeScript/tsc/internal/vfs/osvfs"
)

type system struct {
	fs    vfs.FS
	lib   tspath.RootedDirectoryPath
	cwd   tspath.RootedDirectoryPath
	start time.Time
}

func (s *system) Writer() io.Writer                                 { return os.Stdout }
func (s *system) ErrorWriter() io.Writer                            { return os.Stderr }
func (s *system) FS() vfs.FS                                        { return s.fs }
func (s *system) DefaultLibraryPath() tspath.RootedDirectoryPath    { return s.lib }
func (s *system) GetCurrentDirectory() tspath.RootedDirectoryPath   { return s.cwd }
func (s *system) WriteOutputIsTTY() bool                            { return false }
func (s *system) GetWidthOfTerminal() int                           { return 0 }
func (s *system) GetEnvironmentVariable(name string) (string, bool) { return os.LookupEnv(name) }
func (s *system) Now() time.Time                                    { return time.Now() }
func (s *system) SinceStart() time.Duration                         { return time.Since(s.start) }
func (s *system) Spawn(command []string, dir string, stderr io.Writer) (io.ReadWriteCloser, error) {
	return nil, fmt.Errorf("spawning processes is not supported")
}

func main() {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error getting current directory")
		os.Exit(int(tsc.ExitStatusInvalidProject_OutputsSkipped))
	}
	sys := &system{
		fs:    bundled.WrapFS(osvfs.FS()),
		lib:   bundled.LibPath(),
		cwd:   tspath.RootedDirectoryPathFromAbsolute(cwd),
		start: time.Now(),
	}
	os.Exit(int(run(context.Background(), sys, os.Args[1:])))
}

func run(ctx context.Context, sys *system, args []string) tsc.ExitStatus {
	commandLine := tsoptions.ParseCommandLine(args, sys.FS(), sys.GetCurrentDirectory())
	locale := commandLine.Locale()
	options := commandLine.CompilerOptions()
	report := tsc.CreateDiagnosticReporter(sys, sys.Writer(), locale, options)

	if len(commandLine.Errors) > 0 {
		for _, e := range commandLine.Errors {
			report(e)
		}
		return tsc.ExitStatusDiagnosticsPresent_OutputsSkipped
	}
	if options.Version.IsTrue() {
		tsc.PrintVersion(sys, locale)
		return tsc.ExitStatusSuccess
	}
	if options.Help.IsTrue() || options.All.IsTrue() {
		tsc.PrintHelp(sys, locale, commandLine)
		return tsc.ExitStatusSuccess
	}
	if options.Watch.IsTrue() {
		fmt.Fprintln(sys.Writer(), "error: tsvx does not support --watch.")
		return tsc.ExitStatusNotImplemented
	}

	configFileName, status, ok := findConfig(sys, commandLine, report)
	if !ok {
		return status
	}

	config := commandLine
	extendedConfigCache := &tsc.ExtendedConfigCache{}
	var compileTimes tsc.CompileTimes
	if configFileName != "" {
		var commandLineRaw *collections.OrderedMap[string, any]
		if raw, ok := commandLine.Raw.(*collections.OrderedMap[string, any]); ok {
			wrapped := &collections.OrderedMap[string, any]{}
			wrapped.Set("compilerOptions", raw)
			commandLineRaw = wrapped
		}
		path := sys.FS().CaseSensitivity().PathKey(tspath.RootedPath(configFileName))
		parsed, errors := tsoptions.GetParsedCommandLineOfConfigFilePath(configFileName, path, options, commandLineRaw, tsoptions.NewDefaultParseConfigHost(sys.FS()), extendedConfigCache)
		if len(errors) != 0 {
			for _, e := range errors {
				report(e)
			}
			return tsc.ExitStatusDiagnosticsPresent_OutputsGenerated
		}
		config = parsed
		report = tsc.CreateDiagnosticReporter(sys, sys.Writer(), locale, options)
	}
	return compile(ctx, sys, config, report, extendedConfigCache, &compileTimes)
}

// findConfig decides which tsconfig.json the command line asks for, if any.
func findConfig(sys *system, commandLine *tsoptions.ParsedCommandLine, report tsc.DiagnosticReporter) (tspath.RootedFilePath, tsc.ExitStatus, bool) {
	const failed = tsc.ExitStatusDiagnosticsPresent_OutputsSkipped
	options := commandLine.CompilerOptions()
	if options.Project != "" {
		if len(commandLine.FileNames()) != 0 {
			report(ast.NewCompilerDiagnostic(diagnostics.Option_project_cannot_be_mixed_with_source_files_on_a_command_line))
			return "", failed, false
		}
		directory := tspath.RootedDirectoryPathFromPath(options.Project)
		if sys.FS().DirectoryExists(directory) {
			name := directory.ResolveFile("tsconfig.json")
			if !sys.FS().FileExists(name) {
				report(ast.NewCompilerDiagnostic(diagnostics.Cannot_find_a_tsconfig_json_file_at_the_current_directory_Colon_0, name))
				return "", failed, false
			}
			return name, tsc.ExitStatusSuccess, true
		}
		name := tspath.RootedFilePathFromPath(options.Project)
		if !sys.FS().FileExists(name) {
			report(ast.NewCompilerDiagnostic(diagnostics.The_specified_path_does_not_exist_Colon_0, options.Project))
			return "", failed, false
		}
		return name, tsc.ExitStatusSuccess, true
	}
	if options.IgnoreConfig.IsTrue() && len(commandLine.FileNames()) != 0 {
		return "", tsc.ExitStatusSuccess, true
	}
	found, ok := sys.GetCurrentDirectory().ForEachAncestorDirectory(func(ancestor tspath.RootedDirectoryPath) (tspath.RootedFilePath, bool) {
		name := ancestor.ResolveFile("tsconfig.json")
		return name, sys.FS().FileExists(name)
	})
	if !ok {
		found = ""
	}
	if len(commandLine.FileNames()) != 0 {
		if found != "" {
			report(ast.NewCompilerDiagnostic(diagnostics.X_tsconfig_json_is_present_but_will_not_be_loaded_if_files_are_specified_on_commandline_Use_ignoreConfig_to_skip_this_error))
			return "", failed, false
		}
		return "", tsc.ExitStatusSuccess, true
	}
	if found == "" {
		tsc.PrintVersion(sys, commandLine.Locale())
		tsc.PrintHelp(sys, commandLine.Locale(), commandLine)
		return "", failed, false
	}
	return found, tsc.ExitStatusSuccess, true
}

func compile(ctx context.Context, sys *system, config *tsoptions.ParsedCommandLine, report tsc.DiagnosticReporter, cache tsoptions.ExtendedConfigCache, times *tsc.CompileTimes) tsc.ExitStatus {
	host := compiler.NewCachedFSCompilerHost(sys.FS(), sys.DefaultLibraryPath(), cache, tsc.GetTraceWithWriterFromSys(sys.Writer(), config.Locale(), nil), nil)
	program, err := compiler.NewProgram(ctx, compiler.ProgramOptions{Config: config, Host: host})
	if err != nil {
		return tsc.ExitStatusCancelled
	}
	result := tsc.EmitFilesAndReportErrors(ctx, tsc.EmitInput{
		Sys:                sys,
		ProgramLike:        program,
		Program:            program,
		Config:             config,
		ReportDiagnostic:   report,
		ReportErrorSummary: tsc.CreateReportErrorSummary(sys, config.Locale(), config.CompilerOptions()),
		Writer:             sys.Writer(),
		CompileTimes:       times,
	})
	if result.Status != tsc.ExitStatusSuccess {
		return result.Status
	}
	if len(result.Diagnostics) > 0 {
		if result.EmitResult.EmitSkipped {
			return tsc.ExitStatusDiagnosticsPresent_OutputsSkipped
		}
		return tsc.ExitStatusDiagnosticsPresent_OutputsGenerated
	}
	return tsc.ExitStatusSuccess
}
