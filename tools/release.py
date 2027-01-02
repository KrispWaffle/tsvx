#!/usr/bin/env python3
"""Builds the fast version of the compiler in a folder of its own, with all files that it needs.

release.py <vxc> <TypeScript> <out> [project]...

<vxc>         the Vx compiler
<TypeScript>  a checkout of TypeScript's repository, for the types of the language and the messages
<out>         the folder for the compiler. It must not exist yet, or be empty
[project]     TypeScript projects (a folder or a tsconfig.json). The compiler is built once to count what
              it does with them, and then again with these counts. The programs do not change what the
              compiler does, only how fast it is. Without projects it is built once, which is about 10%
              slower for large programs

The projects need the packages that they use (`npm install`). Nothing is written into them. To count, `clang`
needs its runtime (the package `libclang-rt-dev`). If that is in another place, the variable
PROFILE_RUNTIME has the path of `libclang_rt.profile*.a`.
"""
import glob, os, shutil, subprocess, sys, tempfile, time

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
LIBRARY = 'tsc/internal/bundled/libs'
MESSAGES = 'tsc/internal/diagnostics/loc'
RUNTIME = 'libvx_std_core.a'


def run(what, args, **more):
    start = time.time()
    print(what + ' ...', end='', flush=True)
    done = subprocess.run(args, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, errors='replace', **more)
    print(f' {time.time() - start:.0f} s')
    return done


def must(what, args, **more):
    done = run(what, args, **more)
    if done.returncode != 0:
        sys.exit(f'{what} failed:\n{done.stdout[-4000:]}')


def counting_flags():
    """What the linker needs for a program that counts."""
    runtime = os.environ.get('PROFILE_RUNTIME')
    return [runtime, '-u', '__llvm_profile_runtime'] if runtime else ['-fprofile-generate']


def check_counting(work):
    """Tries this with a small program, because the real one takes minutes."""
    source = os.path.join(work, 'try.c')
    with open(source, 'w') as file:
        file.write('int main(void) { return 0; }\n')
    must('try to count', ['clang', '-fuse-ld=lld', source, *counting_flags(), '-o', os.path.join(work, 'try')])
    must('look for llvm-profdata', ['llvm-profdata', '--version'])


def build(vxc, out, work, flags, counts):
    """Compiles and links. With the static runtime of Vx, the program needs nothing from where it was built."""
    runtime = os.path.join(os.path.dirname(os.path.realpath(vxc)), RUNTIME)
    common = [vxc, '-O3', *flags, '--package', 'tsvx=src']
    if not os.path.exists(runtime):
        must('build', [*common, '--action', 'emit-exe', '-o', out, 'src/main.vx'], cwd=ROOT)
        return
    made = os.path.join(work, 'tsvx.o')
    must('build', [*common, '--action', 'emit-obj', '-o', made, 'src/main.vx'], cwd=ROOT)
    link = ['clang', '-fuse-ld=lld', made, runtime, *(counting_flags() if counts else [])]
    must('link', [*link, '-lm', '-lpthread', '-ldl', '-Wl,--gc-sections', '-Wl,--build-id', '-o', out])


def train(program, projects, work):
    """Runs the program on the projects, and gives the file with what it did how often."""
    environment = {**os.environ, 'LLVM_PROFILE_FILE': os.path.join(work, '%p_%m.profraw'), 'TSVX_CACHE': ''}
    small = os.path.join(work, 'small.ts')
    with open(small, 'w') as file:
        file.write('const greeting: string = "hello";\nconsole.log(greeting);\n')
    for project in projects:
        # With few checkers, as counting is slow when many cores do it. A project may have errors.
        run(f'check {project}', [program, '-p', project, '--noEmit', '--checkers', '2'], env=environment)
        emit = ['--composite', 'false', '--incremental', 'false', '--noEmit', 'false', '--declaration', '--sourceMap']
        run(f'compile {project}', [program, '-p', project, *emit, '--outDir', os.path.join(work, 'out')], env=environment)
    for _ in range(20):
        subprocess.run([program, '--noEmit', small], env=environment, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    counts = os.path.join(work, 'tsvx.profdata')
    parts = glob.glob(os.path.join(work, '*.profraw'))
    if not parts:
        sys.exit('the program did not write what it counted')
    must('merge', ['llvm-profdata', 'merge', '-o', counts, *parts])
    return counts


def main():
    if len(sys.argv) < 4:
        sys.exit(__doc__)
    vxc, typescript, out = (os.path.abspath(path) for path in sys.argv[1:4])
    projects = [os.path.abspath(path) for path in sys.argv[4:]]
    libraries = glob.glob(os.path.join(typescript, LIBRARY, 'lib*.d.ts'))
    if not libraries:
        sys.exit(f'{typescript} has no {LIBRARY}')
    if os.path.exists(out) and os.listdir(out):
        sys.exit(f'{out} is not empty')
    missing = [project for project in projects if not os.path.exists(project)]
    if missing:
        sys.exit(f'{missing[0]} does not exist')
    os.makedirs(out, exist_ok=True)
    for path in libraries:
        shutil.copy(path, out)
    shutil.copytree(os.path.join(typescript, MESSAGES), os.path.join(out, 'loc'))
    program = os.path.join(out, 'tsvx')
    with tempfile.TemporaryDirectory() as work:
        flags = []
        if projects:
            check_counting(work)
            build(vxc, program, work, ['--profile-generate'], True)
            quiet = {**os.environ, 'LLVM_PROFILE_FILE': '/dev/null'}
            must('prepare the library for counting', [program, '--prepareLibrary', '--noCheck'], env=quiet)
            flags = ['--profile-use=' + train(program, projects, work)]
            os.remove(program)
        build(vxc, program, work, flags, False)
    must('prepare the library', [program, '--prepareLibrary'])
    must('try it', [program, '--version'])
    print(program)


main()
