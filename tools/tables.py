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
ends, letters = [], ''
for k in kinds[:last + 1]:
    letters += texts.get(k, '')
    ends.append(str(len(letters)))
numbers = [str(ord(c)) for c in letters]
lines += ['', '// The texts of all tokens up to the last keyword, one after the other, and where each one ends. The', '// printer copies them from here, because that makes no `String`.',
          f'pub const TOKEN_LETTERS : Tensor<i8, [{len(numbers)}]> = ['] + ['  ' + ', '.join(numbers[i:i + 24]) + (',' if i + 24 < len(numbers) else '') for i in range(0, len(numbers), 24)] + \
         ['];', f'pub const TOKEN_ENDS : Tensor<i32, [{len(ends)}]> = ['] + ['  ' + ', '.join(ends[i:i + 24]) + (',' if i + 24 < len(ends) else '') for i in range(0, len(ends), 24)] + ['];']
lines += ['', f'pub const KEYWORD_COUNT : i32 = {last - first + 1};', '', '/// The keywords by number, from 0 to `KEYWORD_COUNT`, without the last.',
          'pub fn keyword_at(number : i32) -> SyntaxKind {', '  return match number {'] + \
         [f'    {i - first} => {{ SyntaxKind::{kinds[i]} }},' for i in range(first, last + 1)] + ['    _ => { SyntaxKind::Unknown }', '  };', '}']
write('syntax/kind.vx', lines)

# Fields: what each kind of node holds, in the order in which TypeScript visits it.
nodes = read('ast/ast_generated.go')
kinds_of = {'ForInOrOfStatement': ['ForInStatement', 'ForOfStatement'], 'BindingPattern': ['ObjectBindingPattern', 'ArrayBindingPattern'],
            'JSDocParameterOrPropertyTag': ['JSDocParameterTag', 'JSDocPropertyTag']}
for m in re.finditer(r'^func \(f \*NodeFactory\) New(\w+)\(.*?\) \*Node \{\n(.*?)^\}', nodes, re.M | re.S):
    if k := re.search(r'newNode\(Kind(\w+)', m[2]):
        kinds_of[m[1]] = [k[1]]
visits = {m[1]: m[2] for m in re.finditer(r'^func \(node \*(\w+)\) ForEachChild\(v Visitor\) bool \{\n(.*?)^\}', nodes, re.M | re.S)}
visits['JSDocParameterOrPropertyTag'] = 'visit(v, node.TagName) visit(v, node.TypeExpression) visit(v, node.name) visitNodeList(v, node.Comment)'
visits['SourceFile'] = 'visitNodeList(v, node.Statements) visit(v, node.EndOfFileToken)'
kinds_of['SourceFile'] = ['SourceFile']
# What the parser makes of `@typedef` and `@import` in a comment has a kind of its own.
kinds_of['TypeAliasDeclaration'].append('JSTypeAliasDeclaration')
kinds_of['ImportDeclaration'].append('JSImportDeclaration')
layout, fields = {}, {}
for node, body in visits.items():
    found = [(f[0].upper() + f[1:], bool(l)) for l, f in re.findall(r'visit(NodeList|Nodes|Modifiers)?\(v, node\.(\w+)\)', body)]
    # `ImportAttributes` has a list by the name that other nodes give to a node.
    found = [('AttributeList' if (f, l) == ('Attributes', True) else f, l) for f, l in found]
    for f, is_list in found:
        assert fields.setdefault(f, is_list) == is_list, f
    for k in kinds_of[node]:
        layout[k] = [f for f, _ in found]
order = {f: i for i, f in enumerate(fields)}
first = index['QualifiedName']
assert min(index[k] for k in layout) == first
lines = [NOTE + '//', '// What each kind of node holds.', 'import core::marker;', '',
         '/// A part of a node: another node, or a list of nodes.', 'pub enum Field {'] + [f'  {f},' for f in fields] + ['}', '',
         'impl Copy for Field {}', '', 'impl Field {', '  /// The number of the field, which is its column in `FIELD_SLOTS`.', '  pub fn code(self: Field) -> i32 {', '    return match self {'] + \
        [f'      Field::{f} => {{ {i} }},' for f, i in order.items()] + ['    };', '  }', '}', '',
         '/// The kind of the first row of the tables. Kinds before it hold no other nodes.', f'pub const FIRST_LAYOUT_KIND : i32 = {first};',
         f'pub const FIELD_COUNT : i32 = {len(fields)};', '', '/// How many fields each kind has.',
         f'pub const SLOT_COUNTS : Tensor<i32, [{len(kinds) - first}]> = [']
counts = [str(len(layout.get(k, []))) for k in kinds[first:]]
lines += ['  ' + ', '.join(counts[i:i + 24]) + ',' for i in range(0, len(counts), 24)]
lines[-1] = lines[-1].rstrip(',')
lines += ['];', '', '/// Where each kind keeps each field, one row for each kind: its place among the fields of the node, or', '/// -1 when the kind does not have the field.',
          f'pub const FIELD_SLOTS : Tensor<i8, [{(len(kinds) - first) * len(fields)}]> = [']
for k in kinds[first:]:
    row = [str(layout[k].index(f)) if f in layout.get(k, []) else '-1' for f in fields]
    lines.append('  ' + ', '.join(row) + ',')
lines[-1] = lines[-1].rstrip(',')
lines += ['];']
write('syntax/fields.vx', lines)

# Messages.
found = re.findall(r'^var (\w+) = &Message\{code: (\d+), category: Category(\w+), key: "([^\n]*?)", text: ("(?:[^"\\]|\\.)*")(.*)\}$',
                   read('diagnostics/diagnostics_generated.go'), re.M)
lines = [NOTE + '//', '// The messages of the compiler. A `{0}` in a text stands for the first argument.', 'import core::marker;', 'import core::option;', 'import std::string;', '',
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
lines += ['', '  /// The message with a number, or none.', '  pub fn with_code(code: i32) -> Option<Message> {', '    return match code {'] + \
         [f'      {m[1]} => {{ Option<Message>::Some(Message::{m[0]}) }},' for m in found] + ['      _ => { Option<Message>::None },', '    };', '  }']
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

# Upper and lower case.
src = read('stringutil/js_case_generated.go')
cases = {}
for m in re.finditer(r'0x([0-9A-F]+):\s*\{lower: "([^"]*)", upper: "([^"]*)"', src):
    cases[int(m[1], 16)] = [[int(h, 16) for h in re.findall(r'\\[uU]([0-9A-Fa-f]+)', s)] for s in (m[2], m[3])]
runs, special = [], []
for p in sorted(p for p in cases if p > 127):
    low, up = cases[p]
    if len(low) != 1 or len(up) != 1:
        special.append((p, [low + [0] * (3 - len(low)), up + [0] * (3 - len(up))]))
        continue
    change = (low[0] - p, up[0] - p)
    if runs and runs[-1][3:] == list(change) and (runs[-1][0] == runs[-1][1] and p - runs[-1][1] < 3 or runs[-1][2] == p - runs[-1][1]):
        runs[-1][2] = p - runs[-1][1]
        runs[-1][1] = p
    else:
        runs.append([p, p, 1, *change])


def table(doc, name, numbers):
    rows = ['  ' + ', '.join(map(str, numbers[i:i + 12])) + (',' if i + 12 < len(numbers) else '') for i in range(0, len(numbers), 12)]
    return [f'/// {doc}', f'pub const {name} : Tensor<i32, [{len(numbers)}]> = ['] + rows + ['];', '']


# The runs of one letter in upper and one in lower case are not sorted by their ends, but by their starts.
lines = [NOTE + '//', '// The upper and lower case of letters outside ASCII.', '', f'pub const LETTER_RUNS : i32 = {len(runs)};', '']
for i, (name, doc) in enumerate((('FIRST', 'The first letter of each run.'), ('LAST', 'The last letter of each run.'), ('STEP', 'How far the letters of the run are apart.'),
                                 ('TO_LOWER', 'What to add to a letter of the run to get the small one.'), ('TO_UPPER', 'What to add to a letter of the run to get the capital one.'))):
    lines += table(doc, 'LETTER_' + name, [r[i] for r in runs])
lines += [f'pub const LONG_LETTERS : i32 = {len(special)};', '']
lines += table('Letters that become more than one character.', 'LONG_LETTER_CODES', [p for p, _ in special])
lines += table('Three characters for each of them, or fewer and zeros.', 'LONG_LETTER_LOWER', [x for _, (low, _) in special for x in low])
lines += table('Three characters for each of them, or fewer and zeros.', 'LONG_LETTER_UPPER', [x for _, (_, up) in special for x in up])
for go, name, doc in (('unicodeCasedRanges', 'CASED', 'have an upper or a lower case'), ('unicodeCaseIgnorableRanges', 'IGNORED', 'do not count when the case of a letter depends on the ones around it')):
    t = re.search(r'%s = &unicode\.RangeTable\{(.*?)\n\}' % go, src, re.S)[1]
    points, ranges = set(), []
    for a, b, s in re.findall(r'\{0x([0-9A-Fa-f]+), 0x([0-9A-Fa-f]+), (\d+)\}', t):
        points.update(range(int(a, 16), int(b, 16) + 1, int(s)))
    for p in sorted(points):
        if ranges and ranges[-1][1] == p - 1:
            ranges[-1][1] = p
        else:
            ranges.append([p, p])
    lines += [f'pub const {name}_RUNS : i32 = {len(ranges)};', '']
    lines += table(f'The first character of each run of those that {doc}.', f'{name}_FIRST', [r[0] for r in ranges])
    lines += table('The last character of each run.', f'{name}_LAST', [r[1] for r in ranges])
write('text/letter_tables.vx', lines[:-1])
print(len(runs), len(special))
