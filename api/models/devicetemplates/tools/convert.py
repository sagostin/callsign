#!/usr/bin/env python3
"""Convert FusionPBX Smarty provisioning templates to CallSign (Go text/template).

Usage:
    python3 -I convert.py <fusionpbx-checkout> <devicetemplates-dir>

Reads models.json (the list of imported models) from <devicetemplates-dir>,
copies each upstream file verbatim into upstream/, writes the converted
template into converted/, extracts the FusionPBX default provisioning
settings into fusionpbx_defaults.json and writes manifest.json.

The converter handles the subset of Smarty that the imported templates use:
{$var}, modifiers (upper, lower, replace), {if}/{elseif}/{else},
{foreach}, {for $x=a to b}, {assign}/{$x = expr}, {break}, {literal},
{strip}, {* comments *}, isset(), count(), substr(), filter_var(), array
literals and arithmetic/comparison/logic operators. Anything else raises,
so a new construct never slips through silently.

See ../NOTICE.md for the variable mapping.
"""
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys

# ---------------------------------------------------------------------------
# Variable mapping
# ---------------------------------------------------------------------------

# Fields of a line ($lines/$account/$user rows) -> models.LineVariables
LINE_FIELDS = {
    'line_number': 'LineNumber',
    'user_id': 'UserID',
    'auth_id': 'AuthUser',
    'password': 'Password',
    'user_password': 'Password',
    'display_name': 'DisplayName',
    'label': 'Label',
    'server_address': 'Server',
    'server_address_primary': 'Server',
    'server_address_secondary': 'SecondaryServer',
    'secondary_server_address': 'SecondaryServer',
    'outbound_proxy': 'OutboundProxy',
    'outbound_proxy_primary': 'OutboundProxy',
    'outbound_proxy_secondary': 'OutboundProxySecondary',
    'sip_port': 'Port',
    'sip_transport': 'Transport',
    'register_expires': 'RegisterExpires',
    'shared_line': 'SharedLine',
    'line_keys': 'LineKeys',
    'enabled': 'Enabled',
    'extension': 'Extension',
}

# Fields of a key ($keys[...] rows) -> models.KeyVariables
KEY_FIELDS = {
    'device_key_id': 'ID',
    'device_key_category': 'Category',
    'device_key_type': 'Type',
    'device_key_line': 'Line',
    'device_key_value': 'Value',
    'device_key_extension': 'Extension',
    'device_key_label': 'Label',
    'device_key_icon': 'Icon',
    'device_key_protected': 'Protected',
}

CONTACT_FIELDS = {
    'category': 'Category',
    'contact_name_given': 'GivenName',
    'contact_name_family': 'FamilyName',
    'contact_organization': 'Organization',
    'numbers': 'Numbers',
    'phone_number': 'PhoneNumber',
    'phone_extension': 'PhoneExtension',
    'contact_uuid': 'ID',
}

NUMBER_FIELDS = {
    'phone_number': 'PhoneNumber',
    'phone_extension': 'PhoneExtension',
    'phone_label': 'Label',
}

SETTING_FIELDS = {
    'device_setting_name': 'Name',
    'device_setting_value': 'Value',
}

# Top-level scalars that CallSign provides directly.
TOP_SCALARS = {
    'mac': '$.MAC',
    'address': '$.MAC',
    'device_address': '$.MAC',
    'domain_name': '$.Domain',
    'server1_address': '$.Server',
    'microtime': '$.Timestamp.Unix',
    'time': '$.Timestamp.Unix',
    'device_label': '$.DeviceName',
    'label': '$.DeviceName',
    'firmware_version': '$.FirmwareVersion',
    'template': '$.Template',
    'device_template': '$.Template',
    'device_vendor': '$.Manufacturer',
    'lines': '$.LineList',
    'account': '$.Lines',
    'user': '$.Lines',
    'keys': '$.Keys',
    'contacts': '$.Contacts',
    'settings': '$.CustomSettings',
    'proxy1_address': '(index $.Lines 1).OutboundProxy',
    'password': '(index $.Lines 1).Password',
}

# FusionPBX assigns these for line 1 without a suffix, and for line N with
# a _N suffix.
LINE_SHORTCUTS = {
    'server_address': 'Server',
    'outbound_proxy': 'OutboundProxy',
    'outbound_proxy_primary': 'OutboundProxy',
    'outbound_proxy_secondary': 'OutboundProxySecondary',
    'display_name': 'DisplayName',
    'auth_id': 'AuthUser',
    'user_id': 'UserID',
    'user_password': 'Password',
    'sip_transport': 'Transport',
    'sip_port': 'Port',
    'register_expires': 'RegisterExpires',
    'shared_line': 'SharedLine',
}

KEY_SHORTCUT_FIELDS = {
    'id': 'ID', 'type': 'Type', 'line': 'Line', 'value': 'Value',
    'extension': 'Extension', 'label': 'Label', 'icon': 'Icon',
}


class ConvertError(Exception):
    pass


# ---------------------------------------------------------------------------
# Expression tokenizer / parser
# ---------------------------------------------------------------------------

TOKEN_RE = re.compile(r'''
    (?P<ws>\s+)
  | (?P<str>'(?:[^'\\]|\\.)*'|"(?:[^"\\]|\\.)*")
  | (?P<num>\d+(?:\.\d+)?)
  | (?P<var>\$[A-Za-z_][A-Za-z0-9_]*)
  | (?P<op>===|!==|==|!=|<=|>=|=>|&&|\|\||[-+*/%<>!=()\[\],.|:@?])
  | (?P<ident>[A-Za-z_][A-Za-z0-9_]*)
''', re.X)


def tokenize(s):
    pos = 0
    out = []
    while pos < len(s):
        m = TOKEN_RE.match(s, pos)
        if not m:
            raise ConvertError('cannot tokenize %r at %d' % (s, pos))
        pos = m.end()
        kind = m.lastgroup
        if kind == 'ws':
            continue
        out.append((kind, m.group(kind)))
    return out


BINARY_PREC = {
    '||': 1, 'or': 1,
    '&&': 2, 'and': 2,
    '==': 3, '!=': 3, '===': 3, '!==': 3, 'eq': 3, 'ne': 3, 'neq': 3,
    '<': 4, '<=': 4, '>': 4, '>=': 4, 'lt': 4, 'le': 4, 'gt': 4, 'ge': 4,
    'lte': 4, 'gte': 4,
    '+': 5, '-': 5,
    '*': 6, '/': 6, '%': 6,
}


class Parser:
    """Parses a Smarty expression into a small AST."""

    def __init__(self, tokens):
        self.t = tokens
        self.i = 0

    def peek(self, k=0):
        j = self.i + k
        return self.t[j] if j < len(self.t) else (None, None)

    def next(self):
        tok = self.peek()
        self.i += 1
        return tok

    def expect(self, val):
        tok = self.next()
        if tok[1] != val:
            raise ConvertError('expected %r got %r' % (val, tok))

    def at_end(self):
        return self.i >= len(self.t)

    def parse_expr(self, min_prec=0):
        left = self.parse_unary()
        while True:
            kind, val = self.peek()
            if val == '?' and min_prec == 0:
                self.next()
                a = self.parse_expr()
                self.expect(':')
                b = self.parse_expr()
                left = ('ternary', left, a, b)
                continue
            if val not in BINARY_PREC or (kind == 'ident' and val not in BINARY_PREC):
                return left
            prec = BINARY_PREC[val]
            if prec < min_prec:
                return left
            self.next()
            right = self.parse_expr(prec + 1)
            left = ('bin', val, left, right)

    def parse_unary(self):
        kind, val = self.peek()
        if val in ('!', 'not'):
            self.next()
            return ('not', self.parse_unary())
        if val == '-' and self.peek(1)[0] == 'num':
            self.next()
            return ('num', '-' + self.next()[1])
        return self.parse_postfix(self.parse_primary())

    def parse_primary(self):
        kind, val = self.next()
        if kind == 'num':
            return ('num', val)
        if kind == 'str':
            return ('str', val[1:-1].replace("\\'", "'").replace('\\"', '"'))
        if val == '(':
            e = self.parse_expr()
            self.expect(')')
            return e
        if val == '[':
            items = []
            while self.peek()[1] != ']':
                k = self.parse_expr()
                if self.peek()[1] == '=>':
                    self.next()
                    v = self.parse_expr()
                    items.append((k, v))
                else:
                    items.append((None, k))
                if self.peek()[1] == ',':
                    self.next()
            self.expect(']')
            return ('array', items)
        if kind == 'var':
            return ('var', [('name', val[1:])])
        if kind == 'ident':
            if val in ('true', 'false'):
                return ('bool', val)
            if val in ('null', 'NULL'):
                return ('str', '')
            if self.peek()[1] == '(':
                self.next()
                args = []
                while self.peek()[1] != ')':
                    args.append(self.parse_expr())
                    if self.peek()[1] == ',':
                        self.next()
                self.expect(')')
                return ('call', val, args)
            return ('const', val)
        raise ConvertError('unexpected token %r' % ((kind, val),))

    def parse_postfix(self, node):
        while True:
            kind, val = self.peek()
            if node[0] == 'var' and val == '.':
                nk, nv = self.peek(1)
                if nk in ('ident', 'num', 'var'):
                    self.next()
                    self.next()
                    node = ('var', node[1] + [('name' if nk == 'ident' else 'num' if nk == 'num' else 'dyn', nv)])
                    continue
                return node
            if node[0] == 'var' and val == '[':
                self.next()
                e = self.parse_expr()
                self.expect(']')
                node = ('var', node[1] + [('expr', e)])
                continue
            if node[0] == 'var' and val == '@':
                self.next()
                node = ('var', node[1] + [('at', self.next()[1])])
                continue
            if val == '|':
                self.next()
                name = self.next()[1]
                args = []
                while self.peek()[1] == ':':
                    self.next()
                    args.append(self.parse_primary())
                node = ('mod', name, node, args)
                continue
            return node


# ---------------------------------------------------------------------------
# Translation to Go template expressions
# ---------------------------------------------------------------------------

def go_str(s):
    return json.dumps(s)


def is_ident(s):
    return re.match(r'^[A-Za-z_][A-Za-z0-9_]*$', s) is not None


class Translator:
    def __init__(self, name):
        self.name = name
        self.loops = {}        # var name -> kind (line, key, contact, number, setting, scalar, string)
        self.loop_index = {}   # loop var name / foreach name -> index var
        self.scopes = [set()]  # declared Go template variables per block
        self.arrays = set()    # variables assigned an array literal
        self.settings = set()  # FusionPBX settings referenced
        self.counter = 0

    # -- variables ----------------------------------------------------------
    def declared(self, name):
        return any(name in s for s in self.scopes)

    def setting(self, name):
        self.settings.add(name)
        if is_ident(name):
            return '$.Settings.' + name
        return '(index $.Settings %s)' % go_str(name)

    def fields(self, base, segs, table, what):
        """Apply .field accessors using a field table."""
        out = base
        i = 0
        while i < len(segs):
            kind, val = segs[i]
            if kind == 'name' and what == 'line' and val == 'server':
                # $row.server.N.address
                if i + 2 < len(segs) and segs[i + 2] == ('name', 'address'):
                    idx = self.seg_index(segs[i + 1])
                    out = '(index %s.Servers %s)' % (self.paren(out), idx)
                    i += 3
                    continue
                raise ConvertError('unsupported server accessor in %s' % self.name)
            if kind == 'name':
                if val not in table:
                    raise ConvertError('%s: unknown %s field %r' % (self.name, what, val))
                out = '%s.%s' % (self.paren(out), table[val])
                if table[val] == 'Numbers':
                    what, table = 'number', NUMBER_FIELDS
                i += 1
                continue
            raise ConvertError('%s: unsupported accessor %r on %s' % (self.name, segs[i], what))
        return out

    @staticmethod
    def paren(expr):
        if expr.startswith('$') or expr.startswith('('):
            return expr
        return '(%s)' % expr

    def seg_index(self, seg):
        kind, val = seg
        if kind == 'num':
            return val
        if kind == 'dyn':
            return self.var([('name', val[1:])])
        if kind == 'expr':
            return self.expr(val)
        if kind == 'name':
            return go_str(val)
        raise ConvertError('bad index %r' % (seg,))

    def line_at(self, idx):
        return '(index $.Lines %s)' % idx

    def var(self, segs):
        root = segs[0][1]
        rest = segs[1:]

        if root == 'smarty':
            # $smarty.foreach.NAME.iteration / index
            if len(rest) == 3 and rest[0] == ('name', 'foreach'):
                idx = self.loop_index.get(rest[1][1])
                if not idx:
                    raise ConvertError('unknown foreach name %r' % rest[1][1])
                if rest[2][1] == 'iteration':
                    return '(add %s 1)' % idx
                if rest[2][1] == 'index':
                    return idx
            raise ConvertError('unsupported $smarty accessor')

        if rest and rest[-1][0] == 'at':
            idx = self.loop_index.get(root)
            if not idx:
                raise ConvertError('@ on non-loop var %r' % root)
            at = rest[-1][1]
            if at == 'index':
                return idx
            if at == 'iteration':
                return '(add %s 1)' % idx
            if at == 'first':
                return '(eq %s 0)' % idx
            raise ConvertError('unsupported @%s' % at)

        if root in self.loops:
            kind = self.loops[root]
            base = '$' + root
            if kind == 'line':
                return self.fields(base, rest, LINE_FIELDS, 'line')
            if kind == 'key':
                return self.fields(base, rest, KEY_FIELDS, 'key')
            if kind == 'contact':
                return self.fields(base, rest, CONTACT_FIELDS, 'contact')
            if kind == 'number':
                return self.fields(base, rest, NUMBER_FIELDS, 'number')
            if kind == 'setting':
                return self.fields(base, rest, SETTING_FIELDS, 'setting')
            if rest:
                raise ConvertError('%s: accessor on scalar loop var %r' % (self.name, root))
            return base

        if self.declared(root):
            out = '$' + root
            for seg in rest:
                out = '(index %s %s)' % (out, self.seg_index(seg))
            return out

        if root in ('account', 'user', 'lines') and rest:
            idx = self.seg_index(rest[0])
            return self.fields(self.line_at(idx), rest[1:], LINE_FIELDS, 'line')

        if root == 'keys' and rest:
            cat = rest[0]
            if cat[0] == 'expr' and cat[1][0] == 'str':
                cat = ('name', cat[1][1])
            if cat[0] != 'name':
                raise ConvertError('dynamic key category')
            if len(rest) == 1:
                return '(index $.Keys %s)' % go_str(cat[1])
            idx = self.seg_index(rest[1])
            return self.fields('($.Key %s %s)' % (go_str(cat[1]), idx), rest[2:], KEY_FIELDS, 'key')

        if root in TOP_SCALARS and not rest:
            return TOP_SCALARS[root]

        if not rest:
            m = re.match(r'^(.*)_(\d+)$', root)
            if root in LINE_SHORTCUTS:
                return '%s.%s' % (self.line_at(1), LINE_SHORTCUTS[root])
            if m and m.group(1) in LINE_SHORTCUTS:
                return '%s.%s' % (self.line_at(m.group(2)), LINE_SHORTCUTS[m.group(1)])
            m = re.match(r'^(?:(line|memory|programmable|expansion(?:-\d+)?)_)?key_(id|type|line|value|extension|label|icon)_(\d+)$', root)
            if m:
                return '($.Key %s %s).%s' % (go_str(m.group(1) or ''), m.group(3), KEY_SHORTCUT_FIELDS[m.group(2)])
            return self.setting(root)

        raise ConvertError('%s: unsupported variable $%s with accessors %r' % (self.name, root, rest))

    # -- expressions --------------------------------------------------------
    def expr(self, node, cond=False):
        t = node[0]
        if t == 'num':
            return node[1]
        if t == 'str':
            return go_str(node[1])
        if t == 'bool':
            return node[1]
        if t == 'var':
            v = self.var(node[1])
            return '(truthy %s)' % v if cond else v
        if t == 'not':
            return '(not %s)' % self.expr(node[1], True)
        if t == 'ternary':
            return '(ternary %s %s %s)' % (self.expr(node[1], True), self.expr(node[2]), self.expr(node[3]))
        if t == 'mod':
            name, inner, args = node[1], self.expr(node[2]), node[3]
            if name == 'upper':
                return '(upper %s)' % inner
            if name == 'lower':
                return '(lower %s)' % inner
            if name == 'replace':
                return '(replace %s %s %s)' % (inner, self.expr(args[0]), self.expr(args[1]))
            if name == 'default':
                return '(or %s %s)' % (inner, self.expr(args[0]))
            if name == 'escape':
                return inner
            raise ConvertError('unsupported modifier %r' % name)
        if t == 'call':
            fn, args = node[1], node[2]
            if fn == 'isset':
                return '(isset %s)' % self.expr(args[0])
            if fn == 'empty':
                return '(not (isset %s))' % self.expr(args[0])
            if fn == 'count':
                return '(len %s)' % self.expr(args[0])
            if fn == 'substr':
                return '(substr %s)' % ' '.join(self.expr(a) for a in args)
            if fn == 'filter_var':
                return '(truthy %s)' % self.expr(args[0])
            if fn in ('strtoupper',):
                return '(upper %s)' % self.expr(args[0])
            if fn in ('strtolower',):
                return '(lower %s)' % self.expr(args[0])
            raise ConvertError('unsupported function %r' % fn)
        if t == 'const':
            raise ConvertError('unsupported constant %r' % node[1])
        if t == 'array':
            parts = []
            if all(k is not None for k, _ in node[1]):
                for k, v in node[1]:
                    parts.append('%s %s' % (self.expr(k), self.expr(v)))
                return '(dict %s)' % ' '.join(parts)
            return '(list %s)' % ' '.join(self.expr(v) for _, v in node[1])
        if t == 'bin':
            op, a, b = node[1], node[2], node[3]
            if op in ('&&', 'and'):
                return '(and %s %s)' % (self.expr(a, True), self.expr(b, True))
            if op in ('||', 'or'):
                return '(or %s %s)' % (self.expr(a, True), self.expr(b, True))
            if op in ('==', '===', 'eq'):
                return '(eqs %s %s)' % (self.expr(a), self.expr(b))
            if op in ('!=', '!==', 'ne', 'neq'):
                return '(not (eqs %s %s))' % (self.expr(a), self.expr(b))
            cmp = {'<': 'numlt', 'lt': 'numlt', '<=': 'numle', 'le': 'numle', 'lte': 'numle',
                   '>': 'numgt', 'gt': 'numgt', '>=': 'numge', 'ge': 'numge', 'gte': 'numge'}
            if op in cmp:
                return '(%s %s %s)' % (cmp[op], self.expr(a), self.expr(b))
            arith = {'+': 'add', '-': 'sub', '*': 'mul', '/': 'div', '%': 'mod'}
            if op in arith:
                return '(%s %s %s)' % (arith[op], self.expr(a), self.expr(b))
        raise ConvertError('cannot translate %r' % (node,))

    def top(self, s, cond=False):
        p = Parser(tokenize(s))
        e = p.parse_expr()
        if not p.at_end():
            raise ConvertError('%s: trailing tokens in %r' % (self.name, s))
        out = self.expr(e, cond)
        # strip one level of outer parens for readability
        if out.startswith('(') and out.endswith(')') and balanced(out[1:-1]):
            out = out[1:-1]
        return out

    def loop_kind(self, src_node):
        """Kind of rows produced by iterating over src_node."""
        if src_node[0] != 'var':
            return 'scalar'
        segs = src_node[1]
        root = segs[0][1]
        if root == 'lines' and len(segs) == 1:
            return 'line'
        if root == 'keys':
            return 'key'
        if root == 'contacts':
            return 'contact'
        if root == 'settings':
            return 'setting'
        if root in self.loops and segs[-1] == ('name', 'numbers'):
            return 'number'
        return 'string'


def balanced(s):
    depth = 0
    in_str = None
    for c in s:
        if in_str:
            if c == in_str:
                in_str = None
            continue
        if c == '"':
            in_str = c
        elif c == '(':
            depth += 1
        elif c == ')':
            depth -= 1
            if depth < 0:
                return False
    return depth == 0


# ---------------------------------------------------------------------------
# Template scanner
# ---------------------------------------------------------------------------

def find_tag_end(src, start):
    """Return index of the closing } for a tag opened at start (src[start]=='{')."""
    i = start + 1
    depth = 0
    quote = None
    while i < len(src):
        c = src[i]
        if quote:
            if c == '\\':
                i += 2
                continue
            if c == quote:
                quote = None
        elif c in '\'"':
            quote = c
        elif c in '([{':
            depth += 1
        elif c in ')]}' and depth > 0:
            depth -= 1
        elif c == '}' and depth <= 0:
            return i
        elif c == '\n' and depth <= 0:
            return -1
        i += 1
    return -1


def escape_text(text):
    # Raw text must not contain Go template delimiters.
    return text.replace('{{', '{{"{{"}}').replace('}}', '{{"}}"}}')


CONTROL_RE = re.compile(r'^(if|elseif|else|/if|foreach|foreachelse|/foreach|for|/for|assign|break|continue|/strip|strip|\$[A-Za-z_][\w.\[\]$"\']*\s*=[^=])')


def convert(src, name):
    tr = Translator(name)
    out = []          # list of (kind, text); kind = 'text' | 'ctrl' | 'out'
    stack = []        # block types
    i = 0
    n = len(src)
    while i < n:
        j = src.find('{', i)
        if j < 0:
            out.append(('text', escape_text(src[i:])))
            break
        if j > i:
            out.append(('text', escape_text(src[i:j])))
        # comment
        if src.startswith('{*', j):
            k = src.find('*}', j)
            if k < 0:
                raise ConvertError('unterminated comment')
            out.append(('ctrl', ''))
            i = k + 2
            continue
        nxt = src[j + 1] if j + 1 < n else ''
        if nxt == '' or nxt.isspace() or nxt in '{}"\'(|:,;' or not (nxt.isalnum() or nxt in '$/_'):
            out.append(('text', '{'))
            i = j + 1
            continue
        k = find_tag_end(src, j)
        if k < 0:
            out.append(('text', '{'))
            i = j + 1
            continue
        tag = src[j + 1:k].strip()
        i = k + 1
        # Smarty allows {$var} inside a tag: $a.{$b}.c means $a[$b].c
        tag = re.sub(r'\.\{(\$[^{}]+)\}', r'[\1]', tag)
        tag = re.sub(r'\{(\$[^{}]+)\}', r'(\1)', tag)

        if tag == 'literal':
            e = src.find('{/literal}', i)
            if e < 0:
                raise ConvertError('unterminated literal')
            out.append(('text', escape_text(src[i:e])))
            i = e + len('{/literal}')
            continue
        if tag in ('strip', '/strip'):
            out.append(('ctrl', ''))
            continue
        if re.match(r'^-?\d+$', tag):
            out.append(('out', tag))
            continue
        if tag in ('ldelim', 'rdelim'):
            out.append(('text', '{' if tag == 'ldelim' else '}'))
            continue

        word = re.match(r'^(/?[A-Za-z_]+)', tag)
        word = word.group(1) if word else ''

        if word == 'if':
            stack.append('if')
            tr.scopes.append(set())
            out.append(('ctrl', '{{if %s}}' % tr.top(tag[2:], True)))
        elif word == 'elseif':
            tr.scopes[-1] = set()
            out.append(('ctrl', '{{else if %s}}' % tr.top(tag[6:], True)))
        elif word == 'else':
            tr.scopes[-1] = set()
            out.append(('ctrl', '{{else}}'))
        elif word in ('/if', '/foreach', '/for'):
            if not stack:
                raise ConvertError('%s: unbalanced %s' % (name, word))
            kind = stack.pop()
            tr.scopes.pop()
            if kind[0] == 'loop':
                for v in kind[1]:
                    tr.loops.pop(v, None)
            out.append(('ctrl', '{{end}}'))
        elif word == 'foreachelse':
            out.append(('ctrl', '{{else}}'))
        elif word == 'foreach':
            body = tag[len('foreach'):].strip()
            fname = None
            m = re.match(r'^(.*?)\s+as\s+\$(\w+)(?:\s*=>\s*\$(\w+))?(?:\s+name=(\w+))?$', body)
            if m:
                src_expr, v1, v2, fname = m.group(1), m.group(2), m.group(3), m.group(4)
                key_var, row_var = (v1, v2) if v2 else (None, v1)
            else:
                m = re.match(r'^from=(\S+)\s+item=(\w+)(?:\s+key=(\w+))?(?:\s+name=(\w+))?$', body)
                if not m:
                    raise ConvertError('%s: unsupported foreach %r' % (name, tag))
                src_expr, row_var, key_var, fname = m.group(1), m.group(2), m.group(3), m.group(4)
            p = Parser(tokenize(src_expr))
            node = p.parse_expr()
            kind = tr.loop_kind(node)
            go_src = tr.expr(node)
            if kind == 'string':
                go_src = '(split %s)' % go_src
            tr.counter += 1
            idx = key_var or ('i%d' % tr.counter)
            tr.loop_index[row_var] = '$' + idx
            if fname:
                tr.loop_index[fname] = '$' + idx
            tr.loops[row_var] = kind
            if key_var:
                tr.loops[key_var] = 'scalar'
            stack.append(('loop', [row_var] + ([key_var] if key_var else [])))
            tr.scopes.append(set())
            out.append(('ctrl', '{{range $%s, $%s := %s}}' % (idx, row_var, go_src)))
        elif word == 'for':
            m = re.match(r'^for\s+\$(\w+)\s*=\s*(.+?)\s+to\s+(.+)$', tag)
            if not m:
                raise ConvertError('%s: unsupported for %r' % (name, tag))
            v = m.group(1)
            tr.loops[v] = 'scalar'
            stack.append(('loop', [v]))
            tr.scopes.append(set())
            out.append(('ctrl', '{{range $%s := seq %s %s}}' % (v, tr.top(m.group(2)), tr.top(m.group(3)))))
        elif word in ('break', 'continue'):
            out.append(('ctrl', '{{%s}}' % word))
        elif word == 'assign':
            m = re.match(r'^assign\s+var=["\']?(\w+)["\']?\s+value=(.+)$', tag)
            if not m:
                raise ConvertError('%s: unsupported assign %r' % (name, tag))
            out.append(('ctrl', assign(tr, m.group(1), [], m.group(2))))
        elif tag.startswith('$') and re.match(r'^\$[\w.\[\]$"\']+\s*=[^=]', tag):
            m = re.match(r'^\$(\w+)((?:\.\w+|\[[^\]]+\])*)\s*=(.+)$', tag, re.S)
            if not m:
                raise ConvertError('%s: unsupported assignment %r' % (name, tag))
            out.append(('ctrl', assign(tr, m.group(1), m.group(2), m.group(3))))
        elif tag.startswith('$') or tag.startswith('(') or word in ('substr', 'count', 'isset'):
            out.append(('out', '{{%s}}' % tr.top(tag)))
        else:
            raise ConvertError('%s: unsupported tag {%s}' % (name, tag))

    if stack:
        raise ConvertError('%s: unclosed blocks %r' % (name, stack))
    return trim_control_lines(out), tr.settings


def assign(tr, var, accessors, value):
    if accessors:
        # $keys.line[$line] = [...]: mutating upstream arrays is not supported.
        raise ConvertError('%s: unsupported array mutation $%s%s' % (tr.name, var, accessors))
    p = Parser(tokenize(value.strip()))
    node = p.parse_expr()
    expr = tr.expr(node)
    if node[0] == 'var' and len(node[1]) > 0 and var in tr.loops:
        pass
    if expr.startswith('(') and expr.endswith(')') and balanced(expr[1:-1]):
        expr = expr[1:-1]
    if tr.declared(var):
        return '{{$%s = %s}}' % (var, expr)
    tr.scopes[-1].add(var)
    return '{{$%s := %s}}' % (var, expr)


def trim_control_lines(parts):
    """Lines that contain only control tags are removed from the output."""
    text = ''.join(p[1] if p[0] != 'ctrl' else '\x00' + p[1] + '\x01' for p in parts)
    lines = text.split('\n')
    result = []
    for idx, line in enumerate(lines):
        stripped = re.sub(r'\x00[^\x01]*\x01', '', line)
        is_last = idx == len(lines) - 1
        if '\x00' in line and stripped.strip() == '':
            tags = re.findall(r'\x00([^\x01]*)\x01', line)
            tags = [t for t in tags if t]
            if not tags:
                continue  # comment/strip only line
            joined = ''.join(tags)
            # Trim the newline that ends this line.
            joined = joined[:-2] + ' -}}' if not is_last else joined
            result.append(('glue', joined))
            continue
        result.append(('line', re.sub(r'\x00([^\x01]*)\x01', lambda m: m.group(1), line)))
    out = []
    for i, (kind, text) in enumerate(result):
        if kind == 'glue':
            out.append(text)
        else:
            out.append(text + ('\n' if i < len(result) - 1 else ''))
    s = ''.join(out)
    # A `-}}` also eats the next line's indentation; harmless for these formats.
    return s


# ---------------------------------------------------------------------------
# FusionPBX default settings
# ---------------------------------------------------------------------------

SENSITIVE = re.compile(r'password|secret|token|auth', re.I)


def extract_defaults(root, apps):
    defaults = {}
    for app in apps:
        path = os.path.join(root, 'app', app, 'app_config.php')
        if not os.path.exists(path):
            continue
        src = open(path, encoding='utf-8', errors='replace').read()
        blocks = re.split(r"\$y\+\+;", src)
        for b in blocks:
            def get(field):
                m = re.search(r"\['default_setting_%s'\]\s*=\s*(\"(?:[^\"\\]|\\.)*\"|'(?:[^'\\]|\\.)*')" % field, b)
                return m.group(1)[1:-1] if m else None
            cat, sub, val, en = get('category'), get('subcategory'), get('value'), get('enabled')
            if cat != 'provision' or not sub or en != 'true' or val is None:
                continue
            if SENSITIVE.search(sub):
                continue  # never ship default credentials
            if sub in defaults:
                defaults[sub] = defaults[sub] + ',' + val
            else:
                defaults[sub] = val
    return dict(sorted(defaults.items()))


# ---------------------------------------------------------------------------
# Main
# ---------------------------------------------------------------------------

def sha(s):
    return hashlib.sha256(s.encode('utf-8')).hexdigest()


def main():
    root, dest = sys.argv[1], sys.argv[2]
    commit = subprocess.check_output(['git', '-C', root, 'rev-parse', 'HEAD']).decode().strip()
    spec = json.load(open(os.path.join(dest, 'models.json')))
    tdir = os.path.join(root, 'resources', 'templates', 'provision')

    for sub in ('upstream', 'converted'):
        shutil.rmtree(os.path.join(dest, sub), ignore_errors=True)
        os.makedirs(os.path.join(dest, sub))

    entries = []
    failures = []
    for m in spec['models']:
        raw_parts = []
        conv_parts = []
        settings = set()
        upstream_files = []
        try:
            for f in m['files']:
                rel = os.path.join(m['vendor'], m['dir'], f)
                raw = open(os.path.join(tdir, rel), encoding='utf-8', newline='').read()
                fixed = raw
                for fx in m.get('fixups', []):
                    if fx.get('file', f) != f:
                        continue
                    fixed, cnt = re.subn(fx['find'], fx['replace'], fixed)
                    if cnt == 0:
                        raise ConvertError('fixup %r matched nothing' % fx['find'])
                os.makedirs(os.path.join(dest, 'upstream', m['vendor'], m['dir']), exist_ok=True)
                shutil.copyfile(os.path.join(tdir, rel), os.path.join(dest, 'upstream', rel))
                conv, used = convert(fixed, rel)
                settings |= used
                upstream_files.append('upstream/' + rel)
                if len(m['files']) > 1:
                    sep = m.get('comment', '#')
                    label = f.replace('{$mac}', '{mac}')
                    raw_parts.append('%s ---- FusionPBX file: %s ----\n%s' % (sep, label, raw))
                    conv_parts.append('%s ---- FusionPBX file: %s ----\n%s' % (sep, label, conv))
                else:
                    raw_parts.append(raw)
                    conv_parts.append(conv)
        except ConvertError as e:
            failures.append('%s: %s' % (m['key'], e))
            continue
        raw_all = ''.join(p if p.endswith('\n') else p + '\n' for p in raw_parts)
        conv_all = ''.join(p if p.endswith('\n') else p + '\n' for p in conv_parts)
        # The first line of a multi-file template must still be the file header.
        if len(m['files']) > 1 and m.get('header'):
            conv_all = m['header'] + '\n' + conv_all
            raw_all = m['header'] + '\n' + raw_all
        key = m['key']
        conv_name = 'converted/%s.tmpl' % key.replace('/', '_')
        open(os.path.join(dest, conv_name), 'w', encoding='utf-8', newline='').write(conv_all)
        entries.append({
            'key': key,
            'name': m['name'],
            'description': m.get('description', ''),
            'manufacturer': m['manufacturer'],
            'model': m['model'],
            'family': m.get('family', ''),
            'config_type': m['config_type'],
            'mac_pattern': m.get('mac_pattern', ''),
            'version': m.get('version', 1),
            'upstream_paths': upstream_files,
            'converted': conv_name,
            'header': m.get('header', '') if len(m['files']) > 1 else '',
            'separator_comment': m.get('comment', '#') if len(m['files']) > 1 else '',
            'raw_sha256': sha(raw_all),
            'converted_sha256': sha(conv_all),
            'settings_used': sorted(settings),
            'fixups': list(dict.fromkeys(fx['why'] for fx in m.get('fixups', []))),
        })

    defaults = extract_defaults(root, ['provision', 'yealink', 'polycom', 'poly', 'grandstream', 'cisco', 'snom', 'fanvil'])
    json.dump(defaults, open(os.path.join(dest, 'fusionpbx_defaults.json'), 'w'), indent=1, sort_keys=True)
    manifest = {
        'upstream_repo': 'https://github.com/fusionpbx/fusionpbx',
        'upstream_commit': commit,
        'license': 'MPL-1.1',
        'templates': entries,
    }
    json.dump(manifest, open(os.path.join(dest, 'manifest.json'), 'w'), indent=1)
    for f in failures:
        print('FAILED', f, file=sys.stderr)
    print('converted %d templates, %d failed, %d default settings' % (len(entries), len(failures), len(defaults)))
    return 1 if failures else 0


if __name__ == '__main__':
    sys.exit(main())
