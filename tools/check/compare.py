#!/usr/bin/env python3
"""Compares what a program of tests/ prints with what Microsoft's code gives for the same files.

Use: compare.py <list of files> <ours> <theirs> [mode]

Both programs take the list, and print a line for each file with a number that depends on all that
they found, and then the path. `mode` is the first argument of tests/tokens.vx. This prints the
files where the numbers differ. Run both programs with `show` after the list to see how.
"""
import os
import subprocess
import sys
import tempfile
from concurrent.futures import ThreadPoolExecutor


def results(program, mode, paths):
    parts = [paths[i::os.cpu_count()] for i in range(os.cpu_count())]

    def run(part):
        with tempfile.NamedTemporaryFile('w', suffix='.txt') as names:
            names.write(''.join(path + '\n' for path in part))
            names.flush()
            done = subprocess.run([program, *mode, names.name], capture_output=True, text=True, errors='replace')
        if done.returncode != 0:
            print(f'{program} ended with {done.returncode}: {done.stderr[-500:]}')
        # The number of the scanner's program comes after a 0.
        lines = (line.split(' ') for line in done.stdout.splitlines())
        return {line[-1]: line[:-1] for line in lines}

    found = {}
    with ThreadPoolExecutor() as pool:
        for part in pool.map(run, parts):
            found.update(part)
    return found


def main():
    listing, ours, theirs, *mode = sys.argv[1:]
    paths = open(listing).read().splitlines()
    left, right = results(ours, mode, paths), results(theirs, mode, paths)
    different = [path for path in paths if left.get(path) != right.get(path) or path not in left]
    print(''.join(path + '\n' for path in different), end='')
    print(f'{len(paths)} files, {len(different)} different')
    return 1 if different else 0


if __name__ == '__main__':
    sys.exit(main())
