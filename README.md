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

## Several cores

The work is split between Vx tasks:

- Reading: `src/program/loader.vx` reads and parses the files that the last ones import, all at once
- Checking: `src/checking/shares.vx` splits the files between four checkers, in the same way as
  TypeScript, and `src/checking/team.vx` runs each checker in a task of its own. They share the program,
  which does not change any more. Errors and declaration files come from them in the order of the files
- Writing: `src/program/emit.vx` has a queue of files, and one task for each core takes from it

`--checkers 8` changes the number of checkers. More of them are faster on large programs and need more
memory. `--singleThreaded` does everything in one task. All of these gave the same output for the programs
that were compared.

## Folders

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
- `tools/check/`: compares those programs, and the whole compiler, with Microsoft's
- `tools/tables.py`: writes the tables of kinds, messages and characters from TypeScript's source.
  The files that it writes say so in their first line. Everything else is written by hand

The branch `translated` has another version of the compiler: a program that translates Microsoft's
Go source to Vx, and the runtime for it. This branch uses it only to compare results.

## Building

You need `vxc` from the Vx repository.

    vxc -O2 --action emit-exe --package tsvx=src -o tsvx src/main.vx

This takes about 20 minutes and 3 GB of memory. The program needs the libraries of `vxc` where they were
when it was built.

The files with the types of the language (`lib.*.d.ts`) must be in the same folder as `tsvx`. They
are in TypeScript's repository, in `tsc/internal/bundled/libs`. For messages in other languages, copy the
folder `tsc/internal/diagnostics/loc` from there too. Then use it like `tsc`:

    ./tsvx --outDir out src/index.ts

`tools/check/cases.py` runs it on the test cases of TypeScript, and compares the messages and all
files with those of Microsoft's compiler.

The programs of `tests/` print what one part of the compiler does. Each has a partner in
`tools/check/oracle/`, which prints the same things as Microsoft's code finds them. To build one, copy
it to a folder of its own under `tsc/cmd/` in TypeScript's repository. Then compare the two over a list
of files:

    vxc -O2 --action emit-exe --package tsvx=src -o trees tests/trees.vx
    python3 tools/check/compare.py files.txt ./trees ./trees-of-typescript
