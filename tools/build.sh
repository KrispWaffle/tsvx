#!/bin/bash
# Translates a Go program to Vx in pieces, and compiles the pieces at the same time.
# Use: tools/build.sh <Go module> <package> <build directory>
set -e
here=$(cd "$(dirname "$0")/.." && pwd)
gomod=$1 pkg=$2 out=$3
mkdir -p "$out/obj"
(cd "$here/tools/go2vx" && go build -o "$out/go2vx" .)
"$out/go2vx" -dir "$gomod" -entry "$pkg" -std github.com/microsoft/TypeScript/tsc/internal/vxstd -shards -o "$out/src" ${ESCAPES:+-escapes "$ESCAPES"}
types=$(cat $(find "$out/src" -name types.vx | sort) "$here"/runtime/*.vx | sha256sum | cut -c1-16)
export here out types
one() {
  f=$1
  h=$( (echo "$types $OPT"; cat "$f") | sha256sum | cut -c1-24)
  o=$out/obj/$h.o
  if [ ! -f "$o" ]; then
    if ! vxc --package tsvx="$out/src" --package rt="$here/runtime" $OPT -c "$f" -o "$o.tmp" >"$o.log" 2>&1; then
      echo "FAILED $f"; grep -v '^Warning\|^  help\|dominate this\|no terminator' "$o.log" | head -${ERRLINES:-12}; exit 1
    fi
    keep=$(grep -ohE '^extern fn [A-Za-z0-9_]+' "$f" | sed 's/extern fn //' | sort -u)
    { echo main; echo "$keep"; } > "$o.keep"
    llvm-objcopy --keep-global-symbols="$o.keep" "$o.tmp"
    mv "$o.tmp" "$o"
  fi
  echo "$o" > "$out/obj/$(echo "${f#$out/}" | tr / _).path"
}
export -f one
rm -f "$out"/obj/*.path "$out"/obj/*.log
{ echo "$out/src/main.vx"; ls "$out"/src/s/*.vx; } | xargs -P "$(nproc)" -I{} bash -c 'one {}'
clang $(cat "$out"/obj/*.path) -L"${VXLIB:-/home/claude/vx-lang/vx/target/release}" -lvx_std_core -Wl,-rpath,"${VXLIB:-/home/claude/vx-lang/vx/target/release}" -lm -o "$out/prog"
echo "built $out/prog"
