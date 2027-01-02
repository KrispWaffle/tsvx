#!/usr/bin/env python3
"""Compares a compiler with Microsoft's on the test cases of TypeScript.

prepare <tests/cases> <out>                      split each case into its files and options
expect  <out> <tsc> [part/parts]                 run Microsoft's compiler and keep what it does
run     <out> <tsc> [part/parts] [every]         run another compiler and compare
compare <out>                                    compare again what the last runs kept

A case is the same when the exit code, the messages and every file written are the same.
"""
import hashlib, json, os, re, shutil, subprocess, sys, tempfile
from concurrent.futures import ThreadPoolExecutor

SKIP = {'filename', 'noimplicitreferences', 'currentdirectory', 'symlink', 'link', 'baselinefile', 'includebuiltfile',
        'libfiles', 'typescriptversion', 'fullemitpaths', 'usecasesensitivefilenames', 'emitthisfile',
        'allownontsextensions', 'suppressoutputpathcheck', 'capturesuggestions', 'notypesandsymbols', 'skip',
        'reporterrors', 'type', 'strictbuiltiniteratorreturn_', 'description', 'comments', 'testname', 'nocheckexternal'}
LINE = re.compile(r'^\s*//\s*@(\w+)\s*:\s*(.*?)\s*$')
SOURCE = re.compile(r'\.(ts|tsx|mts|cts|js|jsx|mjs|cjs)$')


def prepare(src, out):
    index = []
    for top in ('compiler', 'conformance'):
        for d, _, names in os.walk(os.path.join(src, top)):
            for n in sorted(names):
                if not SOURCE.search(n):
                    continue
                path = os.path.join(d, n)
                raw = open(path, 'rb').read()
                try:
                    text = raw.decode('utf-16' if raw[:2] in (b'\xff\xfe', b'\xfe\xff') else 'utf-8-sig')
                except UnicodeDecodeError:
                    text = raw.decode('latin-1')
                opts, files, cur, name = {}, [], [], None
                for line in text.split('\n'):
                    m = LINE.match(line.rstrip('\r'))
                    if m:
                        k, v = m[1].lower(), m[2]
                        if k == 'filename':
                            if name is not None:
                                files.append((name, '\n'.join(cur)))
                            cur, name = [], v
                        elif k not in SKIP:
                            opts[m[1]] = v.rstrip(';')
                        continue
                    cur.append(line)
                files.append((name or n, '\n'.join(cur)))
                rel = os.path.relpath(path, src)
                key = re.sub(r'[^\w.-]', '_', rel)
                base = os.path.join(out, 'cases', key)
                args, roots, config = [], [], False
                for k, v in opts.items():
                    v = v.split(',')[0].strip() if k.lower() not in ('lib', 'types', 'typeroots', 'rootdirs', 'customconditions', 'modulesuffixes') else v.replace(' ', '')
                    if v == '*' or v.startswith('-'):
                        continue
                    args += ['--' + k, v]
                for f, body in files:
                    f = os.path.normpath(f.replace('\\', '/').lstrip('/').replace(':', '_'))
                    if f.startswith('..'):
                        f = f.replace('../', '')
                    p = os.path.join(base, f)
                    try:
                        os.makedirs(os.path.dirname(p), exist_ok=True)
                        open(p, 'w', newline='').write(body)
                    except (OSError, UnicodeEncodeError):
                        continue
                    if os.path.basename(f) == 'tsconfig.json':
                        config = f
                    elif SOURCE.search(f) and 'node_modules/' not in f:
                        roots.append(f)
                args = args + ['-p', config] if config else args + roots
                index.append((key, args))
    json.dump(index, open(os.path.join(out, 'index.json'), 'w'))
    print(len(index), 'cases')


def execute(tsc, base, args, limit):
    tmp = tempfile.mkdtemp(prefix='c', dir='/dev/shm')
    work = tmp + '/w'
    try:
        shutil.copytree(base, work)
        before = {}
        for d, _, names in os.walk(work):
            for n in names:
                before[os.path.join(d, n)] = open(os.path.join(d, n), 'rb').read()
        try:
            r = subprocess.run([tsc, '--pretty', 'false'] + args, cwd=work, env={**os.environ, 'TSVX_CACHE': ''}, stdin=subprocess.DEVNULL, capture_output=True, timeout=limit)
            code, text = r.returncode, r.stdout.decode('utf-8', 'replace')
            err = r.stderr.decode('utf-8', 'replace')[:2000]
        except subprocess.TimeoutExpired:
            code, text, err = 'timeout', '', ''
        files = {}
        for d, _, names in os.walk(work):
            for n in names:
                p = os.path.join(d, n)
                b = open(p, 'rb').read()
                if before.get(p) != b:
                    files[os.path.relpath(p, work)] = b.decode('utf-8', 'backslashreplace')
        return {'code': code, 'text': text.replace(work, '/CASE'), 'files': files, 'err': err}
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


def clean(text):
    """The text without the places of the test and of the compiler's libraries."""
    text = re.sub(r'/dev/shm/c\w{8}\b', '/TMP', text)
    # Which of two parallel lookups comes first differs between two runs of Microsoft's compiler.
    text = text.replace(' according to earlier cached lookups.', '.')
    return re.sub(r'[\w./-]*/(lib(\.\w+)*\.d\.ts)', r'/LIB/\1', text)


def verdict(r, w):
    if r['code'] == 'timeout':
        return 'timeout'
    if r['code'] not in range(7):
        return 'crash'
    if r['code'] != w['code'] or clean(r['text']) != clean(w['text']):
        return 'messages'
    if {k: clean(v) for k, v in r['files'].items()} != {k: clean(v) for k, v in w['files'].items()}:
        return 'output'
    return 'same'


def part_of(index, spec, every=1):
    i, n = map(int, spec.split('/'))
    return [c for k, c in enumerate(index[::every]) if k % n == i - 1]


def main():
    cmd, out = sys.argv[1], sys.argv[3 if sys.argv[1] == 'prepare' else 2]
    if cmd == 'prepare':
        return prepare(sys.argv[2], out)
    if cmd == 'compare':
        tally = {}
        for n in sorted(os.listdir(out + '/got')):
            v = verdict(json.load(open(f'{out}/got/{n}')), json.load(open(f'{out}/want/{n}')))
            tally[v] = tally.get(v, 0) + 1
            if v != 'same':
                print(v, n[:-5])
        print(sum(tally.values()), 'cases', tally)
        return
    tsc = sys.argv[3]
    index = json.load(open(os.path.join(out, 'index.json')))
    todo = part_of(index, sys.argv[4] if len(sys.argv) > 4 else '1/1', int(sys.argv[5]) if len(sys.argv) > 5 else 1)
    if os.environ.get('ONLY'):
        want = set(open(os.environ['ONLY']).read().split())
        todo = [c for c in index if c[0] in want]
    os.makedirs(out + '/want', exist_ok=True)
    os.makedirs(out + '/got', exist_ok=True)
    if cmd == 'expect':
        todo = [c for c in todo if not os.path.exists(f'{out}/want/{c[0]}.json')]
    else:
        todo = [c for c in todo if os.path.exists(f'{out}/want/{c[0]}.json')]

    def one(c):
        r = execute(tsc, os.path.join(out, 'cases', c[0]), c[1], 60)
        if cmd == 'expect':
            json.dump(r, open(f'{out}/want/{c[0]}.json', 'w'))
            return c[0], 'ok'
        json.dump(r, open(f'{out}/got/{c[0]}.json', 'w'))
        w = json.load(open(f'{out}/want/{c[0]}.json'))
        return c[0], verdict(r, w)

    with ThreadPoolExecutor(int(os.environ.get('JOBS', os.cpu_count()))) as ex:
        res = list(ex.map(one, todo))
    tally = {}
    for _, k in res:
        tally[k] = tally.get(k, 0) + 1
    if cmd == 'run':
        name = os.environ.get('RESULT', 'result')
        with open(f'{out}/{name}.txt', 'w') as f:
            for k, v in res:
                f.write(f'{v} {k}\n')
    print(len(res), 'cases', tally)


main()
