# tsvx

The TypeScript compiler, written by hand in [Vx](https://github.com/vx-lang/Vx). It follows
TypeScript 7.1.2: it checks types, writes JavaScript, source maps and declaration files, builds projects
that depend on each other, and waits for changes. It is used like `tsc`.

| Part | State |
| --- | --- |
| Scanner, parser and binder | Done, with the same tokens, trees, symbols and errors as TypeScript. In JavaScript files they also read the types in JSDoc comments |
| Checker | Done, with the same errors and types as TypeScript in all but 8 of its 13,215 test cases. 40 more are about content mappers, which are not supported |
| JavaScript output | Done, with the same text and source maps as TypeScript: all module formats, newer syntax for older versions of JavaScript down to ES2015, both kinds of decorators, JSX and `const enum` |
| Declaration files | Done, with the same text as TypeScript, also for the 50 packages from npm that were compared, such as zod, effect and viem |
| Options | Done: the command line, `tsconfig.json`, `--init`, `--help` and `--showConfig` |
| Finding modules | Done, with the same files and `--traceResolution` steps as TypeScript |
| Incremental builds | Done: `.tsbuildinfo` files are the same as those of TypeScript, and `--build` builds projects in order |
| Several cores | Done: files are read, parsed, checked and written at the same time |
| Watching | Done for Linux: `--watch`, alone and with `--build` |
| Messages in other languages | Done: `--locale` |

## Where the output is not the same

TypeScript 7.1.2 has a few bugs in its JavaScript output. For these the output here works instead:

- `await` in the computed name of a method, inside an `async` generator. TypeScript leaves the `await`
  in a function that is not `async` any more
- `arguments` in several `async` arrow functions of one function, for targets before ES2017. TypeScript
  declares the variable for it in only the first one
- A function with `{ ...rest }` in its parameters, or a loop with it, directly in the body of a
  `for (let { ...rest } of ..)`, for targets before ES2018. TypeScript loses the names of the inner one
- `super.a` in the default value of a parameter of an `async` generator, for targets before ES2018
- With `experimentalDecorators`, a decorated class that uses its own name, inside a method of a class
  with decorators. TypeScript has one variable for all the classes that the method makes
- With `experimentalDecorators`, a method with a computed name whose parameters have decorators, but not
  the method itself. TypeScript uses a variable that it does not declare
- A static field with the same name as its class, as in `class A { static A = this }`, when the output needs
  a variable for the class. TypeScript gives the field the name of the variable
- `<a {...{}} />`, for targets before ES2018. TypeScript writes `Object.assign()`, which throws an error
- `E.A` where `E` is a variable or parameter of the type `any`, in a file that also has a `const enum E`.
  TypeScript writes the value of the member of the enum
- A name that is missing in a JavaScript file, as in `a = , b`. TypeScript writes `exports.` for it
- `export { T }` in a JavaScript file where a comment declares the type `T`. TypeScript never
  finishes

Some of what TypeScript writes depends on which of its parallel checkers comes first, or on which errors it
found before. A few errors are different in such programs.

In `tsconfig.json`, an error about an element of a list that also has a `null` points to the element
itself. TypeScript points to one that comes before it.

File systems that do not tell `a.ts` and `A.ts` apart, and the content mappers of TypeScript 7, are not
supported.

## Speed

Measured on an i7-12700 with 20 threads, with the build of `tools/release.py`. `tsc` is TypeScript 7.1.2. Both use
their own number of checkers, which is 8 here and 4 for `tsc`. These are medians in milliseconds:

| | tsvx | tsc |
| --- | --- | --- |
| A file with one line, `--noEmit` | 4 | 107 |
| The compiler of TypeScript 5.9 (156 files), `--noEmit` | 252 | 511 |
| The same with JavaScript, declarations and source maps | 250 | 517 |
| VS Code (5,204 files), `--noEmit` | 1,415 | 2,561 |
| VS Code, `--noEmit --checkers 8` | 1,415 | 1,868 |
| VS Code, `--incremental` when nothing has changed | 6 | 720 |
| VS Code, `--watch`, after a change inside of a function | 187 | 246 |
| VS Code, `--watch`, after a new export in a file that many others use | 1,258 | 2,334 |

It needs more memory than `tsc`: 7.4 GB for VS Code with 8 checkers, and 5.0 GB with 4, where `tsc` needs
2.1 GB. When the computer or the container has less, a large program gets fewer checkers.

## Several cores

The work is split between Vx tasks:

- Reading: `src/program/crawl.vx` reads and parses files as soon as another one imports them. Then
  `src/program/loader.vx` puts them in the same order as TypeScript
- One set of tables: `src/checking/whole_program.vx` puts the trees and symbols of all files into the
  same tables, a part of the files in each task
- Checking: `src/checking/shares.vx` splits the files between the checkers, in the same way as
  TypeScript, and `src/checking/team.vx` runs each checker in a task of its own. They share the tables of
  the program. When a checker writes to them, it gets a copy of only the pages that it changes. The
  functions of very large files are split between the checkers too: see `src/checking/file_parts.vx`.
  Errors and declaration files come from the checkers in the order of the files
- Writing: `src/program/emit.vx` has a queue of files, and one task for each core takes from it

There are up to eight checkers, fewer for small programs. `--checkers 4` changes the number.
`--singleThreaded` does everything in one task. All of these gave the same output for the programs that
were compared.

A few errors depend on what a checker did before: types that need themselves, and code that is too much
work. When there is one of these, the compiler checks the files again with as many checkers as TypeScript
has, and with the same files for each. So a program with such an error takes up to twice as long.

Each task has a stack of 1 GB, of which the system only gives what is used: see
`src/memory/large_stack.vx`. So code can be nested deeply, such as an expression with 200,000 terms.
Tables take such parts of the address space too. When that is limited, for example with `ulimit -v`, all of
them take less: see `src/memory/limits.vx`. The shared tables are in a file in memory. When `ulimit -f` does
not allow one of that size, each checker has a copy of them, which takes more memory.

## Waiting for changes

With `--watch`, the compiler keeps the program of the last run:

- When only the texts of some files changed and their imports are the same, it reads just these files:
  see `src/program/next_program.vx`. The system does not tell about all changes, such as those behind links
  and in the hidden folders in `node_modules`. So the compiler looks at all places that the last run has
  seen before it does so: see `src/watching/last_look.vx`
- After all other changes it finds the files of the program again, but it only parses those with another
  text: see `src/program/known_files.vx`
- Then it only checks the files that can see the change, as TypeScript does, but with all checkers

## What it keeps on the disk

- `library.tables`, beside the compiler, has the types of the language as they are after the parser and
  the binder, and says which of these files have no errors. `tsvx --prepareLibrary` writes it once, and
  it only fits the build that wrote it. Without it the compiler does the same, but small programs take
  about 100 ms more. Large ones take as long as with it. When you copy the folder, keep the times of the
  files, as `cp -a` and `tar` do. With other times each run has to read these files to see whether they
  are right, which takes about 8 ms
- Notes about the last run, in `$XDG_CACHE_HOME/tsvx` or `~/.cache/tsvx`. Runs with `--incremental`,
  `composite` or `--build` leave the state of each file and folder that they looked at, and their messages.
  When nothing has changed, the next run with the same arguments shows the same messages without reading
  the program. The variable `TSVX_CACHE` names another folder for them. Then runs with `--noEmit` leave
  notes too. When `TSVX_CACHE` is empty, there are no notes. The folder can be deleted at any time

## Folders

- `src/memory/`: tables that tasks share, and how memory comes from the system
- `src/text/`: characters, names and numbers
- `src/diagnostics/`: the messages of the compiler, and lists of errors
- `src/syntax/`: from text to a syntax tree
- `src/binding/`: which declaration each name belongs to, and the ways through the code
- `src/options/`: the options, from the command line and `tsconfig.json`
- `src/modules/`: which file an `import` means, and reading `package.json`
- `src/program/`: all files of a program, why each of them belongs to it, and writing the output
- `src/command/`: what the program `tsvx` does with its arguments, and showing messages
- `src/checking/`: the type checker, and the text of types in messages
- `src/types/`: the tables of the type checker for types, signatures and what is known about symbols
- `src/declaring/`: the changes that turn a file into its declarations
- `src/incremental/`: what is known from the last run, in `.tsbuildinfo` files
- `src/building/`: `--build`, which builds projects that need each other
- `src/watching/`: `--watch`, which waits for changes
- `src/output/`: the changes that turn TypeScript into JavaScript, and the text of the result with its comments and source map
- `src/files/`: reading files and folders, the parts of their paths, and patterns such as `src/**/*.ts`
- `tests/`: programs that print what one part of the compiler does
- `tools/release.py`: builds the compiler for use
- `tools/check/`: compares those programs, and the whole compiler, with Microsoft's
- `tools/tables.py`: writes the tables of kinds, messages and characters from TypeScript's source.
  The files that it writes say so in their first line. Everything else is written by hand

The branch `translated` has another version of the compiler: a program that translates Microsoft's
Go source to Vx, and the runtime for it. This branch uses it only to compare results.

## Building

You need `vxc` from the Vx repository, and the types of the language and the messages from TypeScript's
repository. This makes a folder with the compiler and all files that it needs:

    python3 tools/release.py path/to/vxc path/to/TypeScript out path/to/project

The project is any large TypeScript project with its packages installed, or several of them. The compiler is
built once to count what it does with them, and then again with these counts. This makes it about 10%
faster, and takes about 15 minutes. It needs the runtime of `clang` (`libclang-rt-dev`). Without a project the
compiler is built once. Then use it like `tsc`:

    out/tsvx --outDir dist src/index.ts

While you work on the compiler, this is enough:

    vxc -O2 --action emit-exe --package tsvx=src -o tsvx src/main.vx

This program needs the libraries of `vxc` where they were when it was built. The files with the types of
the language (`lib.*.d.ts`, from `tsc/internal/bundled/libs`) must be in the same folder as `tsvx`, and the
folder `tsc/internal/diagnostics/loc` for messages in other languages. `./tsvx --prepareLibrary` is
optional: see above.

`tools/check/cases.py` runs it on the test cases of TypeScript, and compares the messages and all
files with those of Microsoft's compiler.

`tools/check/runs.py` checks what those cases do not reach: notes of the last run, `--watch`, the prepared
library, files that are split between checkers, and limits such as `ulimit -f`. It takes some seconds:

    python3 tools/check/runs.py out/tsvx

The programs of `tests/` print what one part of the compiler does. Each has a partner in
`tools/check/oracle/`, which prints the same things as Microsoft's code finds them. To build one, copy
it to a folder of its own under `tsc/cmd/` in TypeScript's repository. Then compare the two over a list
of files:

    vxc -O2 --action emit-exe --package tsvx=src -o trees tests/trees.vx
    python3 tools/check/compare.py files.txt ./trees ./trees-of-typescript
