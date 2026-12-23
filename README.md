# tsvx

The TypeScript compiler, written by hand in [Vx](https://github.com/vx-lang/Vx). It follows
TypeScript 7.1.2. Work in progress: it does not compile a program yet.

| Part | State |
| --- | --- |
| Scanner | Done. It gives the same tokens and errors as TypeScript on every test file |
| Parser | Next |
| Binder, checker, JavaScript output, declaration files | Not started |

## Folders

- `src/text/`: characters, names and numbers
- `src/diagnostics/`: the messages of the compiler, and lists of errors
- `src/syntax/`: from text to a syntax tree
- `src/files/`: reading files
- `tests/`: programs that print what one part of the compiler does
- `tools/check/`: compares those programs, and the whole compiler, with Microsoft's
- `tools/tables.py`: writes the tables of kinds, messages and characters from TypeScript's source.
  The files that it writes say so in their first line. Everything else is written by hand

The branch `translated` has another version of the compiler: a program that translates Microsoft's
Go source to Vx, and the runtime for it. This branch uses it only to compare results.

## Building

You need `vxc` from the Vx repository.

    vxc -O2 --action emit-exe --package tsvx=src -o tokens tests/tokens.vx
