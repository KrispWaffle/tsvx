#!/usr/bin/env python3
"""Writes the tables of tsvx from the source of TypeScript.

Use: tools/tables.py <TypeScript checkout>/tsc

These files are data, not code: the kinds of tokens and nodes, the diagnostic messages, and the
Unicode ranges of identifiers. Everything else in src/ is written by hand.
"""
import os, re, sys

ts = os.path.join(sys.argv[1], 'internal')
out = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), 'src')
NOTE = '// Written by tools/tables.py from the source of TypeScript. Do not change it by hand.\n'


def read(p):
    return open(os.path.join(ts, p), encoding='utf-8').read()


def write(p, lines):
    open(os.path.join(out, p), 'w', encoding='utf-8').write('\n'.join(lines) + '\n')


def method(doc, name, result, arms):
    return ['', f'  /// {doc}', f'  pub fn {name}(self : {arms[0]}) -> {result} {{', '    return match self {'] + \
        [f'      {arms[0]}::{k} => {{ {v} }},' for k, v in arms[1]] + ['    };', '  }']


# Kinds.
body = re.search(r'const \(\n(.*?)\n\)', read('ast/kind_generated.go'), re.S)[1]
kinds, aliases = [], []
for line in body.split('\n'):
    m = re.match(r'\tKind(\w+)(?: Kind = iota)?\s*(?://.*)?$', line)
    if m and m[1] != 'Count':
        kinds.append(m[1])
    elif m := re.match(r'\tKind(\w+)\s*= Kind(\w+)', line):
        aliases.append((m[1], m[2]))
scanner = read('scanner/scanner.go')
texts = {k: t for t, k in re.findall(r'"([^"]+)":\s*ast\.Kind(\w+),', scanner)}
lines = [NOTE + '//', '// What each token and node is.', 'import core::cmp;', 'import core::marker;', 'import std::string;', '',
         '/// What a token or a node is.', 'pub enum SyntaxKind {'] + [f'  {k},' for k in kinds] + ['}', '', 'impl Copy for SyntaxKind {}', '',
         'impl PartialEq for SyntaxKind {', '  fn eq(self : &SyntaxKind, other : &SyntaxKind) -> bool {',
         '    return self.code() == other.code();', '  }', '}', '', 'impl Eq for SyntaxKind {}', '', 'impl SyntaxKind {']
lines += method('The number of the kind. The kinds of one group follow each other.', 'code', 'i32',
                ('SyntaxKind', [(k, i) for i, k in enumerate(kinds)]))[1:]
lines += ['', '  /// The text of a token that is always written the same, or an empty text.', '  pub fn text(self : SyntaxKind) -> String {',
          '    return match self {'] + [f'      SyntaxKind::{k} => {{ String::from_literal("{texts[k]}") }},' for k in kinds if k in texts] + \
         ['      _ => { String::new() },', '    };', '  }']
lines += method('The name of the kind, for tests and for messages about bugs.', 'name', 'String', ('SyntaxKind', [(k, f'String::from_literal("{k}")') for k in kinds]))
lines += ['}', '']
index = {k: i for i, k in enumerate(kinds)}
snake = lambda s: re.sub(r'(?<=[a-z0-9])(?=[A-Z])', '_', s).upper()
for a, k in aliases:
    if k in index:
        lines.append(f'pub const {snake(a)} : i32 = {index[k]};')
first, last = index['BreakKeyword'], max(i for k, i in index.items() if k.endswith('Keyword'))
lines += ['', f'pub const KEYWORD_COUNT : i32 = {last - first + 1};', '', '/// The keywords by number, from 0 to `KEYWORD_COUNT`, without the last.',
          'pub fn keyword_at(number : i32) -> SyntaxKind {', '  return match number {'] + \
         [f'    {i - first} => {{ SyntaxKind::{kinds[i]} }},' for i in range(first, last + 1)] + ['    _ => { SyntaxKind::Unknown }', '  };', '}']
write('syntax/kind.vx', lines)

# Messages.
found = re.findall(r'^var (\w+) = &Message\{code: (\d+), category: Category(\w+), key: "([^\n]*?)", text: ("(?:[^"\\]|\\.)*")(.*)\}$',
                   read('diagnostics/diagnostics_generated.go'), re.M)
lines = [NOTE + '//', '// The messages of the compiler. A `{0}` in a text stands for the first argument.', 'import core::marker;', 'import std::string;', '',
         '/// How serious a message is.', 'pub enum Category {', '  Warning,', '  Error,', '  Suggestion,', '  Message,', '}', '',
         'impl Copy for Category {}', '', '/// A message, without its arguments.', 'pub enum Message {'] + \
        [f'  {m[0]},' for m in found] + ['}', '', 'impl Copy for Message {}', '', 'impl Message {']
lines += method('The number that the user sees, as in `TS1005`.', 'code', 'i32', ('Message', [(m[0], m[1]) for m in found]))[1:]
lines += ['', '  /// How serious the message is.', '  pub fn category(self : Message) -> Category {', '    return match self {'] + \
         [f'      Message::{m[0]} => {{ Category::{m[2]} }},' for m in found if m[2] != 'Error'] + ['      _ => { Category::Error },', '    };', '  }']


def quoted(s):
    assert re.sub(r'\\["\\nt]', '', s[1:-1]).count('\\') == 0, s
    return s


lines += method('The text, with `{0}` for the first argument.', 'text', 'String', ('Message', [(m[0], f'String::from_literal({quoted(m[4])})') for m in found]))
lines += ['}']
write('diagnostics/messages.vx', lines)

# Identifiers.
src = read('stringutil/identifier_parts_generated.go')
lines = [NOTE + '//', '// The characters outside ASCII that an identifier can hold.', '']
for go, name, doc in (('Start', 'IDENTIFIER_START', 'start'), ('Part', 'IDENTIFIER_PART', 'continue')):
    t = re.search(r'unicodeESNextIdentifier%s = &unicode\.RangeTable\{(.*?)\n\}' % go, src, re.S)[1]
    points = set()
    for a, b, s in re.findall(r'\{0x([0-9A-Fa-f]+), 0x([0-9A-Fa-f]+), (\d+)\}', t):
        points.update(range(int(a, 16), int(b, 16) + 1, int(s)))
    runs, points = [], sorted(p for p in points if p > 127)
    for p in points:
        if runs and runs[-1][1] == p - 1:
            runs[-1][1] = p
        else:
            runs.append([p, p])
    for side, col, what in (('FIRST', 0, 'first'), ('LAST', 1, 'last')):
        lines.append(f'/// The {what} character of each run that can {doc} an identifier.')
        lines.append(f'pub const {name}_{side} : Tensor<i32, [{len(runs)}]> = [')
        vals = [str(r[col]) for r in runs]
        lines += ['  ' + ', '.join(vals[i:i + 12]) + ',' for i in range(0, len(vals), 12)]
        lines[-1] = lines[-1].rstrip(',')
        lines += ['];', '']
    lines += [f'pub const {name}_RUNS : i32 = {len(runs)};', '']
write('text/identifier_tables.vx', lines[:-1])
print(len(kinds), 'kinds,', len(found), 'messages')
