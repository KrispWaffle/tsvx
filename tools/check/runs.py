#!/usr/bin/env python3
"""Checks what the compiler keeps between runs, and that it says the same in each way of running.

runs.py <tsvx> [name]...

<tsvx>  the compiler, with the files of the library beside it. It is copied, so nothing is written there
[name]  only these checks. Without names, all of them run, at the same time

The checks are about notes of the last run, `--watch`, the prepared library, files that are split between
checkers, and limits of the system. The test cases of TypeScript do not reach these: see `cases.py` for them.
"""
import glob, os, re, select, shutil, signal, subprocess, sys, tempfile, time
from concurrent.futures import ThreadPoolExecutor

# The compiler leaves no notes about a file that is almost as new as the run. Some disks only know the second.
PAUSE = 3
WAYS = ([], ['--checkers', '2'], ['--checkers', '4'], ['--checkers', '8'], ['--singleThreaded'])


class Place:
    """A folder for one check, with the compiler to run in it."""

    def __init__(self, program, folder):
        self.program, self.folder = program, folder

    def path(self, *names):
        return os.path.join(self.folder, *names)

    def write(self, name, text):
        os.makedirs(os.path.dirname(self.path(name)), exist_ok=True)
        with open(self.path(name), 'w') as file:
            file.write(text)

    def run(self, *args, cache='', limit=None, program=None):
        """The exit code and the text. `limit` is for `ulimit`, and has a soft and a hard part."""
        command = [program or self.program, '--pretty', 'false', *args]
        if args[:1] == ('--prepareLibrary',):
            command = [program or self.program, *args]
        if limit:
            command = ['bash', '-c', f'ulimit -c 0; ulimit {limit}; exec "$@"', 'bash', *command]
        done = subprocess.run(command, cwd=self.folder, env={**os.environ, 'TSVX_CACHE': cache}, timeout=120,
                              stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, errors='replace')
        return done.returncode, done.stdout

    def own_compiler(self):
        """A copy of the compiler that the check can damage."""
        out = self.path('compiler')
        shutil.copytree(os.path.dirname(self.program), out)
        return os.path.join(out, os.path.basename(self.program))


def same(what, got, wanted):
    if got != wanted:
        raise AssertionError(f'{what}:\n  got    {str(got)[:600]}\n  wanted {str(wanted)[:600]}')


def codes(text):
    return sorted(re.findall(r'error (TS\d+)', text))


def project(place, options=''):
    place.write('p/tsconfig.json', '{"compilerOptions": {%s}, "include": ["src"]}' % options)
    place.write('p/src/a.ts', 'export const a: number = 1;\n')


# Notes of the last run.

def notes_repeat(place):
    """A second run says the same from its notes, and a changed file is seen."""
    project(place)
    place.write('p/src/b.ts', 'export const b: number = "";\n')
    time.sleep(PAUSE)
    cache = place.path('cache')
    first = place.run('-p', 'p', '--noEmit', cache=cache)
    same('errors', (first[0], codes(first[1])), (2, ['TS2322']))
    same('files with notes', len(glob.glob(cache + '/*.notes')), 1)
    same('second run', place.run('-p', 'p', '--noEmit', cache=cache), first)
    place.write('p/src/b.ts', 'export const b: number = 2;\n')
    same('after the change', place.run('-p', 'p', '--noEmit', cache=cache), (0, ''))


def notes_keep_other_files(place):
    """Old files with notes go away, and all other files in the folder stay."""
    project(place)
    others = [f'user_{i}.txt' for i in range(105)] + ['my.notes', 'z' * 32 + '.notes', '0' * 31 + '.notes']
    notes = [f'{i:032x}.notes' for i in range(105)]
    for i, name in enumerate(others + notes):
        place.write('cache/' + name, 'x')
        os.utime(place.path('cache', name), (1e9 + i, 1e9 + i))
    time.sleep(PAUSE)
    place.run('-p', 'p', '--noEmit', cache=place.path('cache'))
    left = set(os.listdir(place.path('cache')))
    same('other files that are gone', sorted(set(others) - left), [])
    same('files with notes', len(left - set(others)), 50)


def notes_see_links(place):
    """A link that led to nothing is looked at again, be it to a file or to a folder."""
    project(place)
    os.symlink(place.path('outside.ts'), place.path('p/src/b.ts'))
    os.symlink(place.path('outside'), place.path('p/src/c'))
    time.sleep(PAUSE)
    cache = place.path('cache')
    same('with links to nothing', place.run('-p', 'p', '--noEmit', cache=cache), (0, ''))
    same('files with notes', len(glob.glob(cache + '/*.notes')), 1)
    place.write('outside.ts', 'export const b: number = "";\n')
    time.sleep(PAUSE)
    got = place.run('-p', 'p', '--noEmit', cache=cache)
    same('with a file', (got[0], codes(got[1])), (2, ['TS2322']))
    os.remove(place.path('outside.ts'))
    time.sleep(PAUSE)
    same('without the file', place.run('-p', 'p', '--noEmit', cache=cache), (0, ''))
    place.write('outside/d.ts', 'export const d: string = 1;\n')
    got = place.run('-p', 'p', '--noEmit', cache=cache)
    same('with a folder', (got[0], codes(got[1])), (2, ['TS2322']))


def notes_see_incremental_links(place):
    """The same with `incremental`, which leaves notes without `TSVX_CACHE`, here for an import of a missing file."""
    project(place, '"incremental": true, "rootDir": ".", "outDir": "out"')
    place.write('p/src/a.ts', 'import { b } from "./b";\nexport const a: number = b;\n')
    os.symlink(place.path('outside.ts'), place.path('p/src/b.ts'))
    time.sleep(PAUSE)
    cache = place.path('cache')
    for _ in range(2):
        same('with a link to nothing', codes(place.run('-p', 'p', cache=cache)[1]), ['TS2307'])
        # The state of the program that the first run writes is new too.
        time.sleep(PAUSE)
    same('files with notes', len(glob.glob(cache + '/*.notes')), 1)
    place.write('outside.ts', 'export const b = 1;\n')
    same('with the file', place.run('-p', 'p', cache=cache), (0, ''))


def notes_through_file(place):
    """Paths that go through a file, where a folder would have to be, do not keep a run from being repeated."""
    place.write('p/tsconfig.json', '{"files": ["a.ts", "b/c.ts"]}')
    place.write('p/a.ts', 'export const a = 1;\n')
    place.write('p/b', 'not a folder\n')
    time.sleep(PAUSE)
    cache = place.path('cache')
    first = place.run('-p', 'p', '--noEmit', cache=cache)
    same('errors', codes(first[1]), ['TS6053'])
    traced = place.path('trace')
    if shutil.which('strace'):
        environment = {**os.environ, 'TSVX_CACHE': cache}
        subprocess.run(['strace', '-f', '-e', 'trace=openat,open', '-o', traced, place.program, '--pretty', 'false', '-p', 'p', '--noEmit'],
                       cwd=place.folder, env=environment, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        same('the second run read a file', 'a.ts"' in open(traced).read(), False)
    os.remove(place.path('p/b'))
    place.write('p/b/c.ts', 'export const b = 1;\n')
    same('with a folder', place.run('-p', 'p', '--noEmit', cache=cache), (0, ''))


# Waiting for changes.

def watch(place):
    """After each change, `--watch` says the same as a new run."""
    project(place)
    place.write('p/src/b.ts', 'import { a } from "./a";\nexport function b(): number { return a; }\n')
    os.symlink(place.path('outside.ts'), place.path('p/src/c.ts'))
    steps = [
        ('p/src/b.ts', 'import { a } from "./a";\nexport function b(): string { return a; }\n'),
        ('p/src/b.ts', 'import { a } from "./a";\nexport function b(): number { return a; }\n'),
        ('p/src/a.ts', 'export const a: string = "";\n'),
        ('p/src/a.ts', 'export const a: number = 1;\n'),
        ('p/src/d.ts', 'export const d: number = missing;\n'),
        ('p/src/d.ts', None),
        ('outside.ts', 'export const c: number = "";\n'),
        ('p/src/b.ts', 'export const b = 1;\n'),
    ]
    waiting = subprocess.Popen([place.program, '--pretty', 'false', '-p', 'p', '--noEmit', '--watch'], cwd=place.folder,
                               env={**os.environ, 'TSVX_CACHE': ''}, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    try:
        found(waiting)
        for name, text in steps:
            time.sleep(0.3)
            if text is None:
                os.remove(place.path(name))
            else:
                place.write(name, text)
            # The system does not tell about the file behind the link, so the next step finds it.
            if name != 'outside.ts':
                same(f'after {name}', found(waiting), sorted(codes(place.run('-p', 'p', '--noEmit')[1])))
    finally:
        waiting.send_signal(signal.SIGKILL)
        waiting.wait()


def found(waiting):
    """What the next run of `--watch` finds."""
    text, end = '', time.time() + 20
    while not re.search(r'Found \d+ errors?\. Watching', text):
        ready, _, _ = select.select([waiting.stdout], [], [], max(0, end - time.time()))
        more = os.read(waiting.stdout.fileno(), 65536) if ready else b''
        if not more:
            raise AssertionError('`--watch` did not say what it found:\n' + text)
        text += more.decode('utf-8', 'replace')
    return codes(text)


# The prepared library.

PROGRAM = 'const a: Array<number> = [1];\nconst b: string = a.map((x) => x + 1);\nnew Map<string, number>().get(1);\n'


def library_damaged(place):
    """The compiler says the same with a damaged file, a cut one, and one that another program has made."""
    program = place.own_compiler()
    tables = os.path.join(os.path.dirname(program), 'library.tables')
    place.write('a.ts', PROGRAM)
    same('prepare', place.run('--prepareLibrary', '--noCheck', program=program)[0], 0)
    good = open(tables, 'rb').read()
    wanted = place.run('--noEmit', 'a.ts', program=program)
    same('errors', codes(wanted[1]), ['TS2322', 'TS2345'])
    size = len(good)
    for start in [0, 8, 16, 24, 40, 56, 72, 200, 4096, size // 7, size // 3, size // 2, size // 5 * 4, size - 5000]:
        for bytes in (b'\xff', b'\x00' * 4096, b'\x7f' * 300000):
            damaged = (good[:start] + bytes + good[start + len(bytes):])[:size]
            with open(tables, 'wb') as file:
                file.write(damaged)
            same(f'{len(bytes)} other bytes at {start}', place.run('--noEmit', 'a.ts', program=program), wanted)
    for count in (0, 100, 4096, size // 2, size - 1):
        with open(tables, 'wb') as file:
            file.write(good[:count])
        same(f'the first {count} bytes', place.run('--noEmit', 'a.ts', program=program), wanted)


def uses_library(place, program):
    """Whether the compiler takes the library from the prepared file: then it does not read the text."""
    traced = place.path('trace')
    subprocess.run(['strace', '-f', '-e', 'trace=openat,open', '-o', traced, program, '--noEmit', 'a.ts'], cwd=place.folder,
                   env={**os.environ, 'TSVX_CACHE': ''}, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    return 'lib.es5.d.ts"' not in open(traced).read()


def library_of_build(place):
    """The file fits copies of the program that wrote it, but no other program, even one of the same size."""
    if not shutil.which('strace'):
        return 'needs strace'
    program = place.own_compiler()
    place.write('a.ts', PROGRAM)
    same('prepare', place.run('--prepareLibrary', '--noCheck', program=program)[0], 0)
    same('the program uses it', uses_library(place, program), True)
    for how in (['cp', '-a'], ['cp', '-r']):
        other = place.path('copy' + how[1])
        subprocess.run([*how, os.path.dirname(program), other], check=True)
        other = os.path.join(other, os.path.basename(program))
        if how[1] == '-a':
            same('a copy uses it', uses_library(place, other), True)
        same('what a copy says', place.run('--noEmit', 'a.ts', program=other), place.run('--noEmit', 'a.ts', program=program))
    data = bytearray(open(program, 'rb').read())
    at = data.find(b'\x03\0\0\0GNU\0')
    same('the program has a number from the linker', 0 < at < 4096, True)
    data[at + 8] ^= 1
    os.remove(program)
    with open(program, 'wb') as file:
        file.write(data)
    os.chmod(program, 0o755)
    same('another program uses it', uses_library(place, program), False)


def library_changed(place):
    """A file of the library that changed is read again."""
    program = place.own_compiler()
    place.write('a.ts', 'parseInt(1);\n')
    same('prepare', place.run('--prepareLibrary', '--noCheck', program=program)[0], 0)
    same('before', codes(place.run('--noEmit', 'a.ts', program=program)[1]), ['TS2345'])
    library = os.path.join(os.path.dirname(program), 'lib.es5.d.ts')
    text = open(library).read()
    changed = text.replace('declare function parseInt(string: string,', 'declare function parseInt(string: number,')
    same('the library has the function', text != changed, True)
    with open(library, 'w') as file:
        file.write(changed)
    same('after', codes(place.run('--noEmit', 'a.ts', program=program)[1]), [])


def library_with_errors(place):
    """`--prepareLibrary` says when its checks fail."""
    program = place.own_compiler()
    with open(os.path.join(os.path.dirname(program), 'lib.es5.d.ts'), 'a') as file:
        file.write('declare var wrong: NoSuchType;\n')
    got = place.run('--prepareLibrary', program=program)
    same('exit code', got[0] != 0, True)
    same('message', 'the library has errors' in got[1], True)


# Files that are split between checkers.

def large(before, inside='', after=''):
    """A file that is split, with a text before the functions, in one of them and after them."""
    filler = ''.join(f'export function f{i}(a: number, b: string) {{\n' + ''.join(f'  const c{j} = a * {j} + b.length;\n  if (c{j} > {j}) {{ return c{j}; }}\n' for j in range(40)) + '  return 0;\n}\n' for i in range(450))
    middle = len(filler) // 2
    middle = filler.index('export function', middle)
    return before + filler[:middle] + inside + filler[middle:] + after


def split(place, text, wanted):
    """The errors are these in each way of running."""
    place.write('big.ts', text)
    with ThreadPoolExecutor(2) as pool:
        # With `--noEmit` nothing needs a helper.
        results = list(pool.map(lambda way: place.run('--outDir', 'out' + ''.join(way), '--target', 'es2020', *way, 'big.ts'), WAYS))
    same('errors', codes(results[-1][1]), wanted)
    for way, result in zip(WAYS, results):
        same(f'with {way}', result, results[-1])


def split_private(place):
    """A name for a helper is outside of the function that needs the helper."""
    split(place, large('export {};\nconst WeakMap = 1;\n', 'function uses() {\n  class A { #a = 1; get() { return this.#a; } }\n  return new A();\n}\nuses();\n'), ['TS18027'])


def split_private_inside(place):
    """The function that needs the helper is the one with its name, and a class outside needs it too."""
    split(place, large('export {};\nexport class A { #a = 1; get() { return this.#a; } }\n', 'function WeakSet() { return 1; }\nWeakSet();\n', 'export function last() { const WeakMap = 1; return WeakMap; }\n'), ['TS18027'])


def split_super(place):
    """`super` in a static field of a class in another function than the name."""
    split(place, large('export {};\nconst Reflect = 1;\n', 'function uses() {\n  class A { static a = 1; }\n  class B extends A { static b = super.a; }\n  return new B();\n}\nuses();\n'), ['TS2818'])


def split_harmless(place):
    """The same names without a helper are no errors."""
    split(place, large('export {};\nconst WeakMap = 1;\nconst Reflect = 1;\n', 'function uses() { const WeakSet = 1; return WeakSet; }\nuses();\n'), [])


# Limits of the system.

def file_limit(place):
    """A limit for the size of files only stops what the program writes, and not the check."""
    place.write('a.ts', 'export const a: number = "";\n')
    names = []
    for i in range(300):
        names.append(f'many/m{i}.ts')
        place.write(names[-1], ''.join(f'export const c{i}_{j}: number = {j};\n' for j in range(60)))
    place.write(names[-1], f'import {{ c0_1 }} from "./m0";\nexport const last: string = c0_1;\n')
    for args in (['a.ts'], names):
        wanted = place.run('--noEmit', *args)
        same('errors', codes(wanted[1]), ['TS2322'])
        for limit in ('-f 0', '-f 10', '-f 1000', '-f 4000', '-f 20000'):
            for way in ([], ['--checkers', '8'], ['--singleThreaded']):
                same(f'ulimit {limit} {way}', place.run('--noEmit', *way, *args, limit=limit), wanted)


def file_limit_notes(place):
    """Notes that would be too large are left out."""
    project(place)
    time.sleep(PAUSE)
    cache = place.path('cache')
    same('run', place.run('-p', 'p', '--noEmit', cache=cache, limit='-f 1'), (0, ''))
    same('files', glob.glob(cache + '/*'), [])


CHECKS = [notes_repeat, notes_keep_other_files, notes_see_links, notes_see_incremental_links, notes_through_file, watch,
          library_damaged, library_of_build, library_changed, library_with_errors,
          split_private, split_private_inside, split_super, split_harmless, file_limit, file_limit_notes]


def main():
    if len(sys.argv) < 2:
        sys.exit(__doc__)
    program = os.path.realpath(sys.argv[1])
    names = sys.argv[2:] or [check.__name__ for check in CHECKS]
    unknown = set(names) - {check.__name__ for check in CHECKS}
    if unknown:
        sys.exit(f'there is no check {sorted(unknown)[0]}')

    def one(check):
        start = time.time()
        try:
            skipped = check(Place(program, os.path.join(top, check.__name__)))
            result = f'skipped: {skipped}' if skipped else 'ok'
        except (AssertionError, OSError, subprocess.SubprocessError) as error:
            result = f'FAILED\n{error}'
        print(f'{check.__name__} ({time.time() - start:.0f} s): {result}', flush=True)
        return not result.startswith('FAILED')

    with tempfile.TemporaryDirectory(prefix='tsvx-runs-') as top:
        top = os.path.realpath(top)
        # All folders are there before the first check starts: the compiler leaves no notes while the folders around a
        # project change.
        for name in names:
            os.mkdir(os.path.join(top, name))
        with ThreadPoolExecutor(4) as pool:
            results = list(pool.map(one, [check for check in CHECKS if check.__name__ in names]))
    print(f'{results.count(True)} of {len(results)} checks are fine')
    sys.exit(0 if all(results) else 1)


main()
