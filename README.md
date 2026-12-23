# tsvx

The TypeScript compiler in [Vx](https://github.com/vx-lang/Vx). Work in progress.

- `runtime/` is the hand-written base in Vx: memory, strings, slices, hash maps, function values.
- `tools/go2vx/` translates TypeScript 7.1.2, which Microsoft wrote in Go, to Vx.
- `overlay/` has the Go files that replace or add to TypeScript's own before the translation: the
  command line without the language service, and standard packages without reflection.
