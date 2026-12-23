#!/bin/bash
# Translates a Go program to Vx in pieces, and compiles the pieces at the same time.
# Use: tools/build.sh <Go module> <package> <build directory>
# With LIMIT=<seconds> it stops starting new pieces after that time and exits with 3, and a second
# run goes on from there.
here=$(cd "$(dirname "$0")/.." && pwd)
gomod=$1 pkg=$2 out=$3
mkdir -p "$out/obj"
if [ -z "$SKIPGEN" ]; then
  (cd "$here/tools/go2vx" && go build -o "$out/go2vx" .) || exit 1
  "$out/go2vx" -dir "$gomod" -entry "$pkg" -std github.com/microsoft/TypeScript/tsc/internal/vxstd -shards -o "$out/src" ${ESCAPES:+-escapes "$ESCAPES"} >"$out/translate.log" 2>&1
  tail -1 "$out/translate.log"
fi
OPT=${OPT--O2}
types=$(cat $(find "$out/src" -name types.vx | sort) "$here"/runtime/*.vx | sha256sum | cut -c1-16)
export here out types OPT ERRLINES STOP=$((SECONDS + ${LIMIT:-100000}))
export START=$(date +%s)
export VX_NO_AST_FALLBACK=1
one() {
  f=$1
  h=$( (echo "$types $OPT"; cat "$f") | sha256sum | cut -c1-24)
  o=$out/obj/$h.o
  name=$(basename "$f" .vx)
  if [ -f "$o.failed" ]; then echo "FAILED before $name"; exit 1; fi
  if [ ! -f "$o" ]; then
    if [ $(( $(date +%s) - START )) -ge "${LIMIT:-100000}" ]; then echo "LATER $name"; exit 3; fi
    if ! vxc --package tsvx="$out/src" --package rt="$here/runtime" $OPT -c "$f" -o "$o.tmp" >"$out/log/$name.log" 2>&1; then
      echo "FAILED $name"; touch "$o.failed"; exit 1
    fi
    keep=$(grep -ohE '^extern fn [A-Za-z0-9_]+' "$f" | sed 's/extern fn //' | sort -u)
    { echo main; echo "$keep"; } > "$o.keep"
    llvm-objcopy --keep-global-symbols="$o.keep" "$o.tmp"
    mv "$o.tmp" "$o"
    rm -f "$out/log/$name.log"
  fi
  echo "$o" > "$out/obj/$name.path"
}
export -f one
mkdir -p "$out/log"
rm -f "$out"/obj/*.path
ls -S "$out"/src/s/*.vx "$out/src/main.vx" | xargs -P "$(nproc)" -I{} bash -c 'one {}' | sort > "$out/result"
if [ -s "$out/result" ]; then
  echo "$(ls "$out"/obj/*.path | wc -l) compiled, $(grep -c FAILED "$out/result") failed, $(grep -c LATER "$out/result") later"
  grep -q LATER "$out/result" && exit 3
  exit 1
fi
VXLIB=${VXLIB:-/home/claude/vx-lang/vx/target/release}
clang $(cat "$out"/obj/*.path) -L"$VXLIB" -lvx_std_core -Wl,-rpath,"$VXLIB" -lm -o "$out/prog" 2>"$out/link.log" || { head -20 "$out/link.log"; exit 1; }
echo "built $out/prog"
