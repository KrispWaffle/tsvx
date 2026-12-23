# tsvx

The TypeScript compiler, written by hand in [Vx](https://github.com/vx-lang/Vx). It follows
TypeScript 7.1.2. Work in progress: it compiles programs and finds errors in their syntax, names and
options, but it does not check types yet.

| Part | State |
| --- | --- |
| Scanner | Done. It gives the same tokens and errors as TypeScript on every test file |
| Parser | Done, with the same trees and errors as TypeScript. In JavaScript files it also reads the types in JSDoc comments |
| Binder | Done, with the same symbols, scopes, code flow and errors as TypeScript |
| JavaScript output | The printer, the removal of types, the code for enums, namespaces and parameter properties, the CommonJS and ES module formats, and the removal of unused imports are done, with the same text and source maps as TypeScript. So is newer syntax for older versions of JavaScript, down to ES2015: `using`, `async`, `for await`, object rest and spread, `?.`, `??`, class fields, private names, static blocks, `accessor`, decorators and more. `experimentalDecorators`, `emitDecoratorMetadata`, JSX and the values of `const enum` members are done too, and all of it works for JavaScript files |
| Options | The command line and `tsconfig.json` are done, with the same values, files and errors as TypeScript |
| Finding modules | Done. It finds the same files as TypeScript, with the same `--traceResolution` steps: `exports`, `imports`, `typesVersions`, `paths`, `rootDirs`, `typeRoots` and more |
| Programs | Done, with the same files, order and reasons as TypeScript, the same checks of the options and the same messages. `--build`, `--watch`, `--init`, `--help`, `--showConfig` and `.tsbuildinfo` files are not there yet |
| Checker | In progress: all files of a program are put together, with the names, imports and exports of each. No other part uses it yet |
| Declaration files | Not started |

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
- `<a {...{}} />`, for targets before ES2018. TypeScript writes `Object.assign()`, which throws an error
- `E.A` where `E` is a variable or parameter of the type `any`, in a file that also has a `const enum E`.
  TypeScript writes the value of the member of the enum
- A name that is missing in a JavaScript file, as in `a = , b`. TypeScript writes `exports.` for it
- `export { T }` in a JavaScript file where a comment declares the type `T`. TypeScript never
  finishes

In `tsconfig.json`, an error about an element of a list that also has a `null` points to the element
itself. TypeScript points to one that comes before it.

File systems that do not tell `a.ts` and `A.ts` apart, and the content mappers of TypeScript 7, are not
supported.

## Folders

- `src/text/`: characters, names and numbers
- `src/diagnostics/`: the messages of the compiler, and lists of errors
- `src/syntax/`: from text to a syntax tree
- `src/binding/`: which declaration each name belongs to, and the ways through the code
- `src/options/`: the options, from the command line and `tsconfig.json`
- `src/modules/`: which file an `import` means, and reading `package.json`
- `src/program/`: all files of a program, why each of them belongs to it, and writing the output
- `src/command/`: what the program `tsvx` does with its arguments, and showing messages
- `src/checking/`: what each name stands for, and the values of constants. The type checker is here
- `src/types/`: the tables of the type checker for types, signatures and what is known about symbols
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

The files with the types of the language (`lib.*.d.ts`) must be in the same folder as `tsvx`. They
are in TypeScript's repository. Then use it like `tsc`:

    ./tsvx --outDir out src/index.ts

`tools/check/cases.py` runs it on the test cases of TypeScript, and compares the messages and all
files with those of Microsoft's compiler.

The programs of `tests/` print what one part of the compiler does. Each has a partner in
`tools/check/oracle/`, which prints the same things as Microsoft's code finds them. To build one, copy
it to a folder of its own under `tsc/cmd/` in TypeScript's repository. Then compare the two over a list
of files:

    vxc -O2 --action emit-exe --package tsvx=src -o trees tests/trees.vx
    python3 tools/check/compare.py files.txt ./trees ./trees-of-typescript
