#!/bin/bash
# Copies the overlay and the test programs of the translator into a copy of TypeScript's Go module.
here=$(cd "$(dirname "$0")/.." && pwd)
cp -r "$here"/overlay/. "$1"/
for t in "$here"/tools/go2vx/testdata/*/; do
  mkdir -p "$1/cmd/gotest_$(basename "$t")" && cp "$t"*.go "$1/cmd/gotest_$(basename "$t")/"
done
