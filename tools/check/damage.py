#!/usr/bin/env python3
"""Makes damaged copies of source files, to compare how two compilers read bad source.

Use: damage.py <file with paths> <folder for the copies> <count>

It writes the paths of the copies to <folder>/files.txt. The same input gives the same copies.
"""
import os
import random
import sys

PIECES = [
    b'\\u{', b'\\u', b'\\x4', b'_', b'0x', b'0b1_', b'1e', b'08.5', b'017', b'"', b"'", b'`', b'${', b'}', b'{', b'(', b')',
    b'[', b']', b'<', b'>', b'/', b'/*', b'*/', b'\\', b'\r', b'\r\n', '\u2028'.encode(), '\x85'.encode(), b'\xff',
    '\U0001f600'.encode(), b'#', b'#!', b'<<<<<<< ', b'\n=======\n', b'\n>>>>>>> a\n', b'n', b'@', b'// @ts-ignore\n',
    b'/** @see */', b'\\ud83d\\ude00', b'\\u{d83d}\\u{de00}', b'\\8', b'\\777', '\u3000'.encode(), '\ufeff'.encode(),
    b'0_1', b'1__0', b'1_', b'.5n', b'1.n', b'1e3n', b'3in', b'0xFFFFFFFFFFFFFFFFF', b'1e400', b'0.0000001',
    b'123456789012345678901234567890', b'-010', b'0o17n', b'0b101n', b'|||||||', b'/[/]a/gu', b'/(a/', 'é'.encode(),
    b'\\u0061', b'a\\u{62}c', b' async ', b' await ', b' of ', b' in ', b' as ', b' => ', b' class ', b' function ', b' static ',
    b' readonly ', b' type ', b' yield ', b' new ', b' extends ', b' import ', b' export ', b' default ', b' get ', b' let ',
    b' enum ', b' case ', b' if ', b' else ', b'?', b':', b';', b',', b'.', b'...', b'=', b'!', b'?.', b'<<', b'>>', b'&', b'|',
]

paths = [line.rstrip('\n') for line in open(sys.argv[1])]
folder, count = sys.argv[2], int(sys.argv[3])
os.makedirs(folder, exist_ok=True)
random.seed(1)
made = []
for number in range(count):
    path = random.choice(paths)
    data = open(path, 'rb').read()[:3000]
    for _ in range(random.randint(1, 10)):
        at, choice = random.randint(0, len(data)), random.random()
        if choice < 0.7:
            data = data[:at] + random.choice(PIECES) + data[at:]
        elif choice < 0.95:
            data = data[:at] + data[at + random.randint(1, 20):]
        else:
            data = data[:at] + bytes([random.randint(0, 255)]) + data[at:]
    copy = os.path.join(folder, f'{number}{os.path.splitext(path)[1]}')
    open(copy, 'wb').write(data)
    made.append(copy)
open(os.path.join(folder, 'files.txt'), 'w').write('\n'.join(made) + '\n')
