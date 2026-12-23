#!/bin/bash
# Copies the overlay and the test programs of the translator into a copy of TypeScript's Go module.
ORIG=${ORIG:-/home/claude/work/ts712/tsc}
here=$(cd "$(dirname "$0")/.." && pwd)
# Files that are changed only in part come from the original plus a patch.
for f in $(grep '^+++ b/' "$here"/overlay.patch | cut -c7-); do cp "$ORIG/$f" "$1/$f"; done
(cd "$1" && patch -sp1 < "$here/overlay.patch")
cp -r "$here"/overlay/. "$1"/
for t in "$here"/tools/go2vx/testdata/*/; do
  mkdir -p "$1/cmd/gotest_$(basename "$t")" && cp "$t"*.go "$1/cmd/gotest_$(basename "$t")/"
done
