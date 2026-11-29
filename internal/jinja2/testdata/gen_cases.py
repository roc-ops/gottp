#!/usr/bin/env python3
"""Generate cases.json for jinja2_test.go: templates rendered by Jinja2
3.1.6 with Python TTP's environment (trim_blocks=True, lstrip_blocks=True).

    python -I internal/jinja2/testdata/gen_cases.py

Each case is {"template", "ctx", "expected"} or {"template", "ctx",
"error"} (the Jinja2 exception class). The context's dicts are built with
sorted keys, the order gottp walks a result's dict in (a dict the template
builds keeps its order, as in Python). A case in UNSUPPORTED renders in
Jinja2 but is outside gottp's subset, so gottp must fail it.
"""
import copy
import json
import os
import random
import warnings

from jinja2 import Environment

HERE = os.path.dirname(os.path.abspath(__file__))

IFS = [
    {"description": "uplink to core", "interface": "Gi1", "ip": "10.0.0.1", "mask": "24", "mtu": 9000},
    {"interface": "Gi2", "ip": "10.0.1.1", "mask": "30"},
    {"description": "", "interface": "Lo0", "ip": "1.1.1.1", "mask": "32", "mtu": 1500, "vrf": "MGMT"},
]
CTX = {
    "_data_": [[{"interfaces": IFS}], [{"interfaces": IFS[1:]}]],
    "n": None, "b": True, "f": 1.0, "i": 3, "neg": -7, "s": "aBc dEf", "e": "",
    "l": ["a", 1, None, 2.5, True], "nums": [3, 1, 2, 10, -4], "strs": ["b", "A", "c", "a"],
    "d": {"a": 1, "b": "two", "c": [1, 2], "items": "key named items"},
    "t": ("x", 2), "ml": "line one\n  line two\n\nline four", "big": 2 ** 70,
    "fl": [0.5, 1.5, 2.5, 2.675, -0.5], "quote": "it's \"q\" \\ \t",
    "recs": [{"name": "b", "v": 2}, {"name": "A", "v": 1}, {"name": "a", "v": 3}],
}

TEMPLATES = r"""
{{ _data_ }}
{{ _data_[0][0].interfaces[0] }}
{% for i in _data_[0][0].interfaces %}
interface {{ i.interface }}
{% if i.description %}
 description {{ i.description }}
{% endif %}
 ip address {{ i.ip }}/{{ i.mask }}
{% endfor %}
{%- for item in _data_ -%}{%- for res in item -%}{% for i in res.interfaces %}{{ i.interface }}{% if not loop.last %},{% endif %}{% endfor %};{%- endfor -%}{%- endfor -%}
{{ n }}|{{ b }}|{{ f }}|{{ i }}|{{ s }}|{{ e }}|{{ big }}
{{ l }}|{{ d }}|{{ t }}|{{ nums }}|{{ fl }}
{{ quote }}|{{ [quote] }}|{{ (quote,) }}
{% for x in l %}{{ x }},{% endfor %}
{% for k, v in d.items() %}{{ k }}={{ v }};{% endfor %}
{% for k in d %}{{ k }} {% endfor %}
{% for x in l %}{{ loop.index }}/{{ loop.length }}/{{ loop.index0 }}/{{ loop.revindex }}/{{ loop.revindex0 }}{% if loop.first %}F{% endif %}{% if loop.last %}L{% endif %} {% endfor %}
{% for x in nums %}{{ loop.previtem }}<{{ x }}>{{ loop.nextitem }} {% endfor %}
{% for x in nums %}{{ loop.cycle('odd', 'even') }} {% endfor %}
{% for x in [] %}a{% else %}empty{% endfor %}
{% for x in nums if x > 1 %}{{ x }}:{{ loop.index }}/{{ loop.length }} {% else %}none{% endfor %}
{% for a, b in [(1, 2), (3, 4)] %}{{ a + b }} {% endfor %}
{% for c in s %}[{{ c }}]{% endfor %}
{% for i in range(3) %}{{ i }}{% endfor %}|{% for i in range(1, 10, 3) %}{{ i }}{% endfor %}|{{ range(5) }}|{{ range(2, 8, 2) }}
{% if i > 1 %}big{% elif i == 1 %}one{% else %}small{% endif %}
{% if n %}y{% elif e %}e{% else %}neither{% endif %}
{% if undefined_v %}x{% else %}undef is false{% endif %}
{{ l | join(', ') }}|{{ nums | join }}|{{ _data_[0][0].interfaces | join(',', attribute='interface') }}
{{ s | upper }} {{ s | lower }} {{ s | title }} {{ s | capitalize }} {{ "it's a-b (c) [d]" | title }}
{{ undef_v | default('dflt') }} {{ n | default('dflt') }} {{ n | default('dflt', true) }} {{ e | d('empty', boolean=True) }} {{ undef_v | d }}|
{{ l | length }} {{ s | length }} {{ d | length }} {{ s | count }} {{ undef_v | length }}
{{ l | first }} {{ l | last }} {{ s | first }} {{ [] | first }}|{{ d | first }}
{{ f | int }} {{ i | float }} {{ i | string }} {{ "42.7" | int }} {{ "x" | int }} {{ "x" | int(7) }} {{ "0x1A" | int(0, 16) }} {{ "ff" | int(base=16) }} {{ " 12 " | int }} {{ "3.5" | float }} {{ "q" | float }} {{ n | float(2.5) }} {{ true | int }}
{{ "_1" | int(9, 0) }} {{ "0x_1f" | int(0, 0) }} {{ "0x_1f" | int(0, 16) }} {{ "012" | int(9, 0) }} {{ "00" | int(9, 0) }} {{ "1_0" | int }} {{ "0b101" | int(0, 2) }} {{ "1e3" | int }} {{ "inf" | float }} {{ "-nan" | float }} {{ "1_000.5" | float }}
{{ '%s-%d' % ('a', 3) }}|{{ '%5s|%-5s|%.2s' % ('ab', 'cd', 'efgh') }}|{{ '%05.1f|%+d|% d|%x|%X|%#x|%o|%#o|%e|%g|%c' % (3.14159, 7, 7, 255, 255, 255, 8, 8, 12345.678, 0.0001, 65) }}
{{ '%(a)s and %(b)r' % {'a': 1, 'b': 'x'} }}|{{ '%s' % [1, 2] }}|{{ '%s' % n }}|{{ '100%%' % () }}|{{ "%d" % 3.9 }}|{{ "%s" % (1,) }}
{{ "%s %s"|format(1, 'two') }}|{{ "%(x)s"|format(x='kw') }}
{{ 'x' ~ i ~ n ~ undef_v }}|{{ s ~ ' ' ~ (i + 1) }}
{{ 7 / 2 }} {{ 7 // 2 }} {{ 7 % 3 }} {{ 2 ** 10 }} {{ -i }} {{ +i }} {{ 7 // -2 }} {{ -7 % 3 }} {{ 7.5 // 2 }} {{ 2 ** -1 }} {{ 1 + 2.0 }} {{ 10 / 5 }} {{ -7.5 % 2 }} {{ 2 ** 0.5 }}
{{ i + b }} {{ b * 3 }} {{ 'ab' * 3 }} {{ 3 * 'ab' }} {{ [1] * 2 }} {{ [1] + [2] }} {{ (1,) + (2,) }} {{ 'a' + 'b' }} {{ 2 ** 70 }} {{ big * big }}
{{ i if b else 'no' }}|{{ i if n else 'no' }}|{{ i if n }}|{{ 'yes' if 'a' in l }}
{{ 'a' in l }} {{ 3 not in l }} {{ 'B' in s }} {{ 'a' in d }} {{ 'zz' in d }} {{ 1 in [1.0] }} {{ true in [1] }} {{ 'x' in undef_v }}
{{ 1 == 1.0 }} {{ True == 1 }} {{ n is none }} {{ 'a' < 'b' }} {{ [1, 2] < [1, 3] }} {{ (1, 2) == (1, 2) }} {{ [1, 2] == (1, 2) }} {{ 1 < 2 < 3 }} {{ 3 > 2 > 2 }} {{ d == {'a': 1, 'b': 'two', 'c': [1, 2], 'items': 'key named items'} }}
{{ d.a }} {{ d['b'] }} {{ d.get('a') }} {{ d.get('zz') }} {{ d.get('zz', 'q') }} {{ d['items'] }} {{ d.c[1] }} {{ d.c.0 }}
{{ d.keys() | list }} {{ d.values() | list }} {{ d.items() | list }}
{{ s.split() }} {{ s.split('d') }} {{ s.replace('B', 'X') }} {{ s.startswith('aB') }} {{ s.upper() }} {{ s.strip('af') }} {{ s.find('c') }} {{ s.count('c') }} {{ s.title() }} {{ "{} and {}".format(1, 'x') }} {{ "a,b".partition(",") }} {{ s.zfill(10) }} {{ 'x'.join(['1', '2']) }} {{ '  pad '.rstrip() }}|
{{ l | list }} {{ l | reverse | list }} {{ s | reverse }} {{ (nums | reverse | list)[0] }}
{{ nums | sort }} {{ strs | sort }} {{ strs | sort(case_sensitive=true) }} {{ strs | sort(reverse=true) }} {{ _data_[0][0].interfaces | sort(attribute='mask') | map(attribute='interface') | join(',') }}
{{ d | dictsort }} {{ {'B': 1, 'a': 2} | dictsort }} {{ {'B': 1, 'a': 2} | dictsort(true) }} {{ {'x': 2, 'y': 1} | dictsort(by='value') }} {{ {'x': 2, 'y': 1} | dictsort(reverse=true) }}
{{ s | replace('B', 'Y') }} {{ "aaa" | replace('a', 'b', 2) }} {{ '  x  ' | trim }}| {{ 'xxhixx' | trim('x') }}
{{ l | unique | list }} {{ strs | unique | list }} {{ strs | unique(case_sensitive=true) | list }}
{{ 1.5 | round }} {{ 2.5 | round }} {{ 2.567 | round(2) }} {{ 2.675 | round(2) }} {{ -3 | abs }} {{ -2.5 | abs }} {{ 3 | round }} {{ 1234 | round(-2) }} {{ 2.1 | round(0, 'ceil') }} {{ 2.9 | round(method='floor') }} {{ fl | map('round') | list }}
{{ nums | sum }} {{ nums | max }} {{ nums | min }} {{ strs | max }} {{ strs | min }} {{ strs | min(case_sensitive=true) }} {{ [] | max }}| {{ fl | sum(start=10) }} {{ _data_[0][0].interfaces | sum(attribute='mtu', start=0) if false else 0 }}
{% set z = 5 %}{{ z }}{% set a, b2 = 1, 2 %}{{ a }}{{ b2 }}
{% set c = 0 %}{% for x in nums %}{% set c = c + x %}{{ c }},{% endfor %}{{ c }}
{% set ns = namespace(total=0, names=[]) %}{% for x in nums %}{% set ns.total = ns.total + x %}{% endfor %}{{ ns.total }}
{% set block %}inner {{ i }}{% endset %}[{{ block }}]
{% set upper_block | upper %}shout {{ s }}{% endset %}{{ upper_block }}
{% filter upper %}filtered {{ s }}{% endfilter %}
{% filter trim | title %}   spaced out   {% endfilter %}|
line1
{% if b %}
  yes
{% endif %}
end
  {% for x in [1,2] %}
  - {{ x }}
  {% endfor %}
done
a {%- if b %} B {% endif -%} c
a {%+ if b %}B{% endif +%}
c
  {%+ if b %}keep indent{% endif %}
x  {# comment #}  y
  {# own line comment #}
z
{#- trimmed -#}   after
{% raw %}{{ x }} {% if %}{% endraw %}
  {% raw %}
  {{ raw }}
  {% endraw %}
tail
{{ s | center(11) }}|{{ s | center }}|
{{ 'abc'[1:] }} {{ l[0] }} {{ l[-1] }} {{ l[1:3] }} {{ l[::-1] }} {{ 'abcdef'[::-2] }} {{ t[0] }} {{ l[9] }}|{{ s[100:] }}|{{ (1, 2, 3)[1:] }}
{{ ml | indent }}|{{ ml | indent(2, true) }}|{{ ml | indent(width='> ', blank=true) }}|{{ ml | indent(first=True) }}
{{ d | tojson }} {{ "<a href='x'>&</a>" | tojson }} {{ l | tojson }} {{ "é\n" | tojson }} {{ fl | tojson }} {{ t | tojson }}
{{ l | map('upper') | list }} {{ _data_[0][0].interfaces | map(attribute='mtu', default=0) | list }} {{ nums | map('string') | join('-') }}
{{ _data_[0][0].interfaces | selectattr('description') | map(attribute='interface') | list }} {{ _data_[0][0].interfaces | rejectattr('description') | map(attribute='interface') | list }} {{ _data_[0][0].interfaces | selectattr('mask', 'equalto', '30') | map(attribute='ip') | list }}
{{ nums | select('odd') | list }} {{ nums | reject('odd') | list }} {{ nums | select('>', 2) | list }} {{ nums | select | list }} {{ l | select('number') | list }} {{ nums | select('divisibleby', 2) | list }} {{ l | select('string') | list }}
{{ "the quick  brown\tfox" | wordcount }} {{ "hello world hello" | truncate(9) }} {{ "hello world hello" | truncate(11, True) }} {{ "hello world hello" | truncate(5, end='~', leeway=0) }} {{ "short" | truncate(3, leeway=10) }}
{{ undef_v is defined }} {{ undef_v is undefined }} {{ s is string }} {{ i is number }} {{ b is number }} {{ b is boolean }} {{ i is integer }} {{ b is integer }} {{ f is float }} {{ d is mapping }} {{ l is iterable }} {{ i is iterable }} {{ s is sequence }} {{ d is sequence }} {{ n is none }} {{ b is true }} {{ 1 is true }} {{ e is false }} {{ i is odd }} {{ i is even }} {{ 9 is divisibleby 3 }} {{ 'a' is in l }} {{ 'x' is lower }} {{ 'X' is upper }} {{ n is sameas none }} {{ b is sameas true }} {{ i is eq 3 }} {{ i is ne 3 }} {{ i is lt 4 }} {{ i is le 3 }} {{ i is gt 1 }} {{ i is ge 4 }} {{ i is greaterthan 2 }} {{ i is lessthan 2 }} {{ i is not none }}
{{ d.nope }}|{{ d[1] }}|{{ l[9] }}|{{ n.x }}|{{ s.nope }}|{{ undef_v }}|{{ loop }}|
{{ (1,) }} {{ () }} {{ (1, 2) }} {{ 1, 2 }} {{ [1, (2, 'a')] }} {{ {'k': (1,)} }}
{{ true }} {{ True }} {{ none }} {{ None }} {{ false and 'x' }} {{ 0 or 'y' }} {{ '' or 0 }} {{ 1 and 2 }} {{ not 0 }}
{{ "adjacent" " strings" 'joined' }}
{% raw %}
{{ 1_000 }} {{ 1.5e3 }} {{ 0x1F }} {{ 0b101 }} {{ 0o17 }} {{ 1e-5 }} {{ 3.0 }} {{ 1e16 }} {{ 0.1 + 0.2 }}
{{ "a\nb\tc\\d\x41é\101" }}|{{ 'q\'s' }}
{{ dict(a=1, b=2) }} {{ dict() }} {{ i | int(base='x') }}
{{ d | items | list }}
{{ s.isupper() }} {{ "12".isdigit() }} {{ i.real }} {{ f.is_integer() }} {{ 255.bit_length() if false else (255).bit_length() }}
{% for x in d.c %}{{ x }}{% endfor %}{% for x in undef_v %}never{% else %}undef loop{% endfor %}
{% for row in _data_ %}{% set outer = loop.index %}{% for r in row %}{% for i in r.interfaces %}{{ outer }}.{{ loop.index }}={{ i.interface }} {% endfor %}{% endfor %}{% endfor %}
{%- if true -%}
   trimmed both
{%- endif -%}
!
   {%- for x in [1] %}
   {{ x }}
   {%- endfor %}
{{- '  left' }}|{{ 'right  ' -}}   |
{{ 's' | indent(-5) }} {{ 'x' | int(base=1) }} {{ '10' | int(base=37) }} {{ -0.0 | round(1, 'ceil') }} {{ -0.4 | round(0, 'ceil') }} {{ missing is sequence }} {{ range(3)[0] }} {{ range(3)[-1] }} {{ range(3)[5] }}|
{{ d.items() == d.items() }} {{ d.keys() == d.keys() }} {{ d.values() == d.values() }} {{ d.keys() == ['a', 'b', 'c', 'items'] }} {{ d.items() != d.items() }} {{ {'a': 1}.items() == {'a': 2}.items() }}
{% set v = i if b else 'no' %}{{ v }}|{% set w = i if n else 'no' %}{{ w }}|{% set x2 = 'yes' if 'a' in l %}{{ x2 }}|{% set y, z = (1, 2) if b else (3, 4) %}{{ y }}{{ z }}
{{ l | truncate(3) }} {{ d | truncate(3) }} {{ t | truncate(3) }} {{ range(2) | truncate(3) }} {{ missing | truncate(3) }}|{{ 'abc' | truncate(3.5) }}
{{ false | map('upper') | list }} {{ e | map('upper') | list }} {{ n | select('odd') | list }} {{ 0 | reject | list }} {{ strs | sort(attribute='name') }} {{ fl | sum }} {{ fl | sum(start=1) }} {{ [missing, 1] }}
{{ ('c', [1, 2]) in d.items() }} {{ [1, 2] in d.items() }} {{ 'x' in d.items() }} {{ 0 / -2 }} {{ '%s|' % missing }} {{ 'x' % [] }}
{{ _data_[0][0].interfaces | sort(attribute='mtu,interface') | map(attribute='interface') | join(',') }} {{ _data_[0][0].interfaces | map(attribute='mtu', default=none) | list }}
{{ {'z': 1, 'a': [2]} }}|{% for k in {'b': 1, 'a': 2} %}{{ k }}{% endfor %}|{{ {'b': 1, 'a': 2, 'b': 3} | list }}|{{ dict(b=1, a=2) }}|{{ {'b': 1, 'a': 2}.items() | list }}|{{ {'b': 1, 'a': 2} | dictsort }}|{{ {'b': 1, 'a': 2} | tojson }}
{% set v = {'z': 1, 'a': [2]} %}{{ v }}|{{ v.keys() | list }}|{{ v.values() | list }}|{{ v | first }}|{{ v.copy() }}|{{ v | items | list }}|{{ v | string }}|{{ [v, d] }}|{{ '%(a)s' % v }}|{{ v == {'a': [2], 'z': 1} }}
{{ range(5)[1:3] }}|{{ range(3)[::-1] }}|{{ range(10)[2:8:3] }}|{{ range(1, 10, 2)[::-2] }}|{{ range(5, 0, -1)[1:3] }}|{{ range(0)[1:] }}|{{ range(3)[10 ** 30:] }}|{{ l[10 ** 30:] }}|{{ l[:-10 ** 30] }}|{{ l[true:] }}
{% for x in range(5)[1:3] %}{{ x }}{% endfor %}|{% if range(3)[1:] %}T{% endif %}|{{ (1)[1:] }}|{{ 'abc'[1.0:] }}|{{ {'a': 1}[1:] }}|{{ [(1)[1:], 2] }}|{% if (1)[1:] is defined %}T{% else %}F{% endif %}|{{ ((1)[::-1]) | default('dflt') }}
{{ 1|tojson }}|{{ [1|tojson, 'a'|tojson] }}|{{ (1, 'a'|tojson) }}|{{ {'a': 1|tojson} }}|{% set x = 'a'|tojson %}{{ x }}{{ [x] }}|{% set y | tojson %}a<{% endset %}{{ y }}{{ [y] }}|{{ [(1|tojson) | default('x')] }}|{{ (1|tojson) is defined }}|{{ (1|tojson) ~ '<' }}|{% if 1|tojson %}T{% endif %}
{% filter tojson %}a<{% endfilter %}|{% filter upper %}{% set y = 2 %}{{ y }}{% endfilter %}{{ y }}|{% set y = 1 %}{% filter replace('1', y) %}1{% set y = 'Q' %}{% endfilter %}|{% set y = 'R' %}{% filter replace('1', y) %}1{% if false %}{% set y = 'Q' %}{% endif %}{% endfilter %}|{% set q | replace('1', y) %}1{% set y = 'Q' %}{% endset %}{{ q }}
{{ 1_0 }}|{{ 0_0 }}|{{ 00 }}|{{ 0x_ff }}|{{ 01.5 }}|{{ 0_1.5 }}|{{ 1_0e1_0 }}|{{ 1e400 }}|{{ 0b1_1 }}|{{ 1E5 }}|{{ 1.e5 }}|{{ t.0.5 }}|{{ [[1, 2]].0.1 }}|{{ [1, 2].0x1 }}
{% set self = 1 %}{{ self }}|{% for self in [2] %}{{ self }}{% endfor %}|{% set loop = 3 %}{{ loop }}|{% set a, loop = 1, 2 %}{{ loop }}|{% set (a, c,) = 1, 2 %}{{ c }}|{% set () = [] %}|{% set ((a)) = 1 %}{{ a }}|{% for (a,) in [[1]] %}{{ a }}{% endfor %}|{% set ns = namespace() %}{% set a, ns.x = 1, 2 %}{{ ns.x }}
""".strip("\n").split("\n")

# Each item is one template; lines above are templates, except where a
# template spans lines: these join consecutive lines into one template.
MULTI = [
    ("line1", "end"), ("  {% for x in [1,2] %}", "done"), ("a {%+ if b %}B{% endif +%}", "c"),
    ("x  {# comment #}  y", "{% raw %}{{ x }} {% if %}{% endraw %}"), ("  {% raw %}", "tail"), ("{%- if true -%}", "!"),
    ("   {%- for x in [1] %}", "   {%- endfor %}"),
]

ERRORS = r"""
{{ x.y }}
{{ undef_v + 1 }}
{{ d.nope.deeper }}
{{ "a" < 1 }}
{{ 1 / 0 }}
{{ 1 // 0 }}
{{ 5 % 0 }}
{{ [1, 2] | sum(start='x') }}
{% for a, b in [1, 2] %}{% endfor %}
{% for a, b in [(1, 2, 3)] %}{% endfor %}
{{ i() }}
{{ undef_v() }}
{{ 'x' | nosuchfilter }}
{{ x is nosuchtest }}
{% nosuchtag %}
{% if %}
{% for %}
{% if b %}
{{ 'unclosed
{{ s.index('zz') }}
{{ '%d' % 'x' }}
{{ '%s %s' % (1,) }}
{{ '%s' % (1, 2) }}
{{ nums | select('select') | list }}
{{ i in 3 }}
{{ 1 in 'abc' }}
{{ [1, 2] | dictsort }}
{{ {} | first + 1 }}
{{ 3 | items | list }}
{{ x is defined(1) }}
{{ 'a' | round }}
{{ (nums | select('odd')) | length }}
{{ l | sort }}
{{ x is defined is string }}
{% raw %}x
{% endfor %}
{% else %}
{{ 1 if }}
{{ [1, 2][1 2] }}
{% set %}
{{ "x" | truncate(1) }}
{{ loop.index }}
{{ range(1, 2, 0) }}
{{ missing | int }}
{{ d.missing | float }}
{{ (i if false) | float }}
{{ missing | int(base=2) }}
{{ i | indent }}
{{ n | indent }}
{{ b | indent }}
{{ l | indent }}
{{ d | indent }}
{{ range(2) | indent }}
{{ missing | indent }}
{{ s | indent(2.0) }}
{{ i | truncate(3) }}
{{ f | truncate(3) }}
{{ n | truncate(3) }}
{{ ml | truncate(3, end=5) }}
{{ (10 ** 400) | float }}
{{ 10 ** 400 / 1 }}
{{ '%e' % 10 ** 400 }}
{{ '%f' % 10 ** 400 }}
{{ '%c' % 1114112 }}
{{ 10 ** 400 * 1.0 }}
{{ 2.0 ** 10000 }}
{{ 10 ** 400.0 }}
{{ 1 | round(1, 'up') }}
{{ 'x' | sum(start='') }}
{{ (nums | select('odd')) | tojson }}
{{ d.items() | unique | list }}
{{ d.keys() in d }}
{{ ([1], 2) in d.items() }}
{% set v = i if %}
{{ 01 }}
{{ 0_1 }}
{{ 007 }}
{{ 0b12 }}
{{ 1__0 }}
{{ 1_ }}
{{ 0x }}
{{ 1e }}
{{ "\U00110000" }}
{% for x in [1] %}{% set loop = 3 %}{% endfor %}
{% for loop in [1] %}{% endfor %}
{% for a, loop in [(1, 2)] %}{% endfor %}
{% for x in [1] %}{% for loop in [2] %}{% endfor %}{% endfor %}
{% for x in [1] %}{% if true %}{% set loop = 1 %}{% endif %}{% endfor %}
{% for x in [] %}{% else %}{% set loop = 1 %}{% endfor %}
{% for x in [1] %}{% filter upper %}{% set loop = 1 %}{% endfilter %}{% endfor %}
{% for x in [1] %}{% set loop %}a{% endset %}{% endfor %}
{% set true = 5 %}
{% set True = 1 %}
{% set none = 1 %}
{% set None = 1 %}
{% set false = 1 %}
{% set False = 1 %}
{% for true in [1] %}{% endfor %}
{% set a, true = 1, 2 %}
{% set a, = [1] %}
{% set a, b, = 1, 2 %}
{% for a, in [[1]] %}{% endfor %}
{% set ns = namespace() %}{% set (ns.x) = 1 %}
{% filter list %}ab{% endfilter %}
{% filter length %}ab{% endfilter %}
{% filter int %}12{% endfilter %}
{% filter first %}{% endfilter %}
{% filter map('upper') %}ab{% endfilter %}
{% filter float %}1{% endfilter %}
{% filter wordcount %}a b{% endfilter %}
{{ i[1:] }}
{{ f[::-1] }}
{{ b[1:2] }}
{{ n[1:] }}
{{ d[1:] }}
{{ d.keys()[1:] }}
{{ d.values()[1:] }}
{{ (l | select)[1:] }}
{{ missing[1:] }}
{{ range(5)[::0] }}
{{ 'abc'[missing:] }}
{{ namespace(a=1)[1:] }}
{{ d.get[1:] }}
{% for x in (1)[1:] %}{% endfor %}
{% set v = [[1e-7, 0], ({})[1:]] %}
""".strip("\n").split("\n")

UNSUPPORTED = r"""
{% macro m() %}x{% endmacro %}
{% include 'x' %}
{% extends 'x' %}
{% with a = 1 %}{{ a }}{% endwith %}
{{ s | e }}
{{ s | safe }}
{{ l | batch(2) | list }}
{{ l | slice(2) | list }}
{{ IFS | groupby('mask') }}
{{ s | wordwrap(3) }}
{{ s | urlencode }}
{{ nums | map('upper') }}
{{ d.items() }}
{{ d.items }}
{{ loop.changed(1) }}
{% for x in l recursive %}{% endfor %}
{{ d.update({'x': 1}) }}
{{ l.append(1) }}
{{ cycler(1, 2) }}
{{ joiner(',') }}
{{ lipsum() }}
{{ {1: 'int key'} }}
{{ l[1, 2] }}
{{ s.encode() }}
{{ d.__class__ }}
{{ f(*l) }}
{{ "%a" % 'x' }}
{{ x is callable }}
{{ 'x' is sameas 'x' }}
{{ "%.3d" % 5 }}
{{ (1).to_bytes(1, 'big') }}
{{ nums | reverse }}
{{ d | map }}
{% if self %}y{% endif %}
{{ self }}
{{ self is defined }}
{{ [self] }}
{{ (1|tojson) + '<' }}
{{ '<' + (1|tojson) }}
{{ ('%s'|tojson) % '<' }}
{{ (s|tojson).replace('a', '<') }}
{{ ('{}'|tojson).format('<') }}
{{ ('a'|tojson).join(['<', '>']) }}
{{ ('%s'|tojson) | format('<') }}
{{ [('a'|tojson) | upper] }}
{{ [('a'|tojson)[0]] }}
{{ [('a'|tojson)[1:]] }}
{{ ['a'|tojson, 'b'] | sort }}
{{ '%s|%r' % ((1|tojson), (1|tojson)) }}
{{ '{}|{!r}'.format(1|tojson, 1|tojson) }}
{{ (1|tojson) == '1' }}
{% for c in 'ab'|tojson %}{{ c }}{% endfor %}
{{ ['\ud83d'] }}
{{ "\ud83d\ude00" | length }}
{{ dict[1:] }}
""".strip("\n").split("\n")


# The matrix (matrix.json): every filter and test of gottp's subset, with a few argument
# sets, on every value below. A case where Jinja2 raises must fail in gottp;
# one Jinja2 renders must render the same, or fail as unsupported.
MX_VALUES = [
    "missing", "d.missing", "(i if false)", "n", "b", "false", "0", "i", "neg", "f", "-0.0", "2.5", "-2.5", "big",
    "-big", "e", "s", "'12'", "' 3.5 '", "'0x1f'", "'ab cd ef gh'", "ml", "'\u00c4\u00d6 \u00fc'", "l", "nums", "strs",
    "fl", "[]", "d", "{}", "t", "()", "range(3)", "range(0)", "recs", "[[1, 2], [3]]", "nums | select('odd')",
    "d.items()", "d.keys()", "d.values()", "[n, missing, 1]", "['B', 'a', 'b']", "[1, 1.0, true, 0]",
    "{'B': 1, 'a': 2}", "0.1", "'nan'", "'-inf'", "1e300", "10 ** 400", "'1_000'", "[[3, 'b'], [1, 'a']]",
]
MX_FILTERS = """
abs|capitalize|lower|upper|center|center(9)|length|count|default('x')|default('x', true)|d
dictsort|dictsort(by='value')|dictsort(true)|first|last|float|float(9.5)|int|int(7)|int(base=16)|int(0, 0)|int(base=1)|int(base=37)
items|join|join(',')|join(',', attribute='name')|list|map('upper')|map('string')|map('int')|map(attribute='name')|map(attribute='name', default='-')
max|min|max(attribute='name')|min(case_sensitive=true)|replace('a', 'b')|replace('a', 'b', 1)|reverse
round|round(1)|round(1, 'ceil')|round(1, 'floor')|round(-1)|round(0, 'ceil')
select|select('odd')|select('>', 1)|select('string')|reject('none')|selectattr('name')|rejectattr('name')|selectattr('name', 'equalto', 'a')
sort|sort(reverse=true)|sort(attribute='name')|sort(case_sensitive=true)|string|sum|sum(start=1)|sum(attribute='name')
title|trim|trim('a')|truncate(3)|truncate(5, true)|truncate(4, end='~', leeway=0)|truncate(20)|unique|unique(attribute='name')|wordcount|tojson
indent|indent(2, true)|indent(-5)|indent('> ', blank=true)|indent(0)|format|format(1)|format(x=1)
center(-3)|center('x')|join(1)|replace(1, 2)|sum(attribute='v')|max(attribute='v')|min(attribute='v')|sort(attribute='v,name')
sort(attribute='0')|map(attribute='0')|map(attribute='name', default=none)|truncate(none)|round(none)|round(1.5, 'ceil')
round(1, 'up')|indent(none)|indent(true)|unique(case_sensitive=true)|dictsort(by='x')|selectattr('v', '>', 1)|rejectattr('v', 'odd')
default(none)|int(none)|float(none)|trim(none)|join(attribute='v')|first(1)|sum(start='')|sum(start=[])|reverse|truncate(3, leeway=-1)
""".split()
MX_FILTERS = [f for line in MX_FILTERS for f in line.split("|")]
# Filters that return a generator: the case lists it.
MX_GEN = ("map", "select", "reject", "selectattr", "rejectattr", "unique", "reverse", "items")
MX_TESTS = """
defined|undefined|none|boolean|false|true|integer|float|number|string|mapping|iterable|sequence|lower|upper|even|odd
divisibleby(2)|divisibleby 3|in(l)|in('abc')|in(d)|sameas(none)|sameas(true)|sameas(false)|eq(3)|ne(3)|lt(3)|le(3)|gt(3)|ge(3)
equalto('a')|lessthan(2.5)|greaterthan('a')|eq(none)|lt(none)|==(1)|!=(1)|<(3)|<=(3)|>(3)|>=(3)
""".split()
MX_TESTS = [t for line in MX_TESTS for t in line.split("|")]


# Operators on each pair of these operands.
MX_OPERANDS = ["missing", "n", "b", "0", "i", "-2", "f", "-0.0", "2.5", "big", "10 ** 400", "e", "s", "'3'", "l", "[]", "d", "t", "range(2)", "d.keys()", "1e308"]
MX_OPS = ["+", "-", "*", "/", "//", "%", "**", "~", "==", "!=", "<", ">=", "in", "and", "or"]


# Slices of each value: in a {{ }} (where Jinja2 folds a constant
# expression, and a failed slice of a constant is undefined), in a set and
# in a test (where a slice runs, and fails as Python's obj[a:b] does).
MX_SLICES = ["[1:]", "[::-1]", "[1:2]", "[:-1]", "[::2]", "[-2::-2]", "[10 ** 30:]", "[none:none:none]", "['a':]", "[::0]"]
# Operands for tojson's result (a Markup string, which escapes the other
# operand of its operators and methods).
MX_MARKUP = ["1 | tojson", "'a<' | tojson", "'%s' | tojson", "'{}' | tojson", "{'a': [1]} | tojson"]
MX_MARKUP_ARGS = ["'<'", "('<',)", "{'a': '<'}", "['<', '>']", "1", "missing"]
MX_STR_METHODS = sorted(m for m in dir(str) if not m.startswith("_"))
MX_METHOD_ARGS = ["", "'<'", "'a', '<'", "['<', '>']", "2", "5, '<'"]
# Names Jinja2 doesn't let a template assign, or that mean a global.
MX_NAMES = ["loop", "true", "false", "none", "True", "False", "None", "self", "range", "dict", "namespace", "cycler", "x"]
MX_ASSIGN = [
    "{%% set %s = 1 %%}{{ %s }}", "{%% for %s in [1] %%}{{ %s }}{%% endfor %%}", "{%% set a, %s = 1, 2 %%}{{ %s }}",
    "{%% set %s %%}b{%% endset %%}{{ %s }}", "{%% for x in [1] %%}{%% set %s = 1 %%}{%% endfor %%}{{ %s }}",
    "{%% for x in [1] %%}{%% for %s in [2] %%}{%% endfor %%}{%% endfor %%}{{ %s }}",
    "{%% filter upper %%}{%% set %s = 1 %%}{%% endfilter %%}{{ %s }}", "{%% if %s %%}T{%% else %%}F{%% endif %%}|{{ %s is defined }}",
    "{%% set (%s,) = [1] %%}{{ %s }}",
]
MX_FILTER_BODIES = ["ab", "", " 3 ", "<a> b"]

# Where Jinja2's compiler folds constants and writes them with repr(), and
# Python's rules it relies on: a slice's step is read first, ranges slice
# with big ints, generators are lazy and single-use, and an int converts
# to or from str only up to 4300 digits.
MX_FOLD = [
    # The slice step first: a zero step is a ValueError before a bad start.
    "{{ [][1.0::0] }}", "{{ 'ab'[1.0:0:0] }}", "{{ range(3)['a'::0] }}", "{% set x = l['a':none:0] %}", "{{ [][::'a'] }}",
    "{{ (1)[1.0::0] }}", "{{ ('')[0:[]:0] }}", "{{ {}[1:2:0] }}", "{{ (l[1:0:'a']) is defined }}",
    # Only the compiler's @optimizeconst nodes and {{ }} fold.
    "{% set x = {'a': (1)[1:], 'a': 1} %}{{ x }}", "{% set x = [(1)[1:]] %}{{ x }}", "{% if [(1)[1:]] %}T{% endif %}",
    "{% for y in [(1)[1:]] %}{{ y }}{% endfor %}", "{% set x = ((1)[1:], 2) %}{{ x }}", "{{ x|default([(1)[1:]]) }}",
    "{% set x = [[(1)[1:]]] %}{{ x }}", "{{ [(1)[1:], i] }}", "{% set x = {'a': [(1)[1:]]}|length %}{{ x }}",
    "{% filter replace('a', [(1)[1:]]|string) %}a{% endfilter %}", "{% set x = [(1)[1:]] ~ '' %}{{ x }}",
    "{% set x = [(1)[1:] is defined] %}{{ x }}", "{{ [(1)[1:]] }}", "{{ {'a': (1)[1:]} }}", "{% set x = {'a': (1)[1:]}['a'] %}{{ x }}",
    "{{ (0)[(2)[1.0:0:'a']] }}", "{{ ([1,2,3])[1:0:'a'] ~ ((1,2) is sameas(none)) }}", "{{ {(1)[1:]: 1} }}",
    "{{ (1 if i else (1)[1:])|string }}", "{% set x = (1)[1:] if false %}{{ x }}", "{{ [1 if false] }}",
    # Ranges slice with big ints.
    "{{ range(10)[::2**62+1] }}", "{{ range(0,10,4)[::2**61] }}", "{{ range(0,10,4)[::2**50] }}", "{{ range(10)[-100:100:3] }}",
    "{{ range(10)[5:-100:-2] }}", "{{ range(3,-7,-2)[1::-1] }}", "{{ range(10)[2**70:] }}", "{{ range(-5, 9, 3)[2**70::-1] }}",
    "{{ range(2**70) }}", "{{ range(2**59)|length }}", "{{ range(10)[::-2**70] }}",
    # inf and nan, written into the code as names.
    "{% set q = 'inf'|float %}{{ q }}", "{{ x|default(1e308*10) }}", "{{ [1e1000, i] }}", "{{ 1e1000 }}", "{{ [1e1000] }}",
    "{% set x = 1e1000 %}{{ x }}", "{% for z in [1e1000] %}{{ z }}{% endfor %}", "{{ x if true else 1e1000 }}",
    "{{ namespace(a=1e1000).a }}", "{{ ('nan'|float) is number }}", "{{ [1, 'nan'|float] }}", "{{ [i, 'nan'|float] }}",
    "{% if -1e1000 %}T{% endif %}", "{% if false %}{{ [i, 1e1000] }}{% endif %}", "{{ (i, {'a': 'nan'|float}) }}",
    # Python 3.12's limit on an int's digits.
    "{{ 10**5000 }}", "{{ (10**5000) > 1 }}", "{% set x = 10**5000 %}", "{{ [10**5000] }}", "{{ (10**5000)|tojson }}",
    "{{ '%d' % 10**5000 }}", "{{ '%x' % 10**5000 > 'a' }}", "{% if false %}{{ 10**5000 }}{% endif %}", "{{ x ~ 10**5000 }}",
    "{% set n = 5000 %}{{ (10**n) > 1 }}{{ 10**n }}", "{% set n = 5000 %}{{ (10**n)|string }}", "{{ 10**4299 > 1 }}{{ (10**4299)|string|length }}",
    "{{ -10**4299 < 0 }}{{ (-10**4299)|string|length }}", "{{ ('1'*5000)|int }}", "{{ ('0'*5000 ~ '12')|int }}",
    "{{ ('1'*4300)|int > 0 }}", "{{ ('f'*5000)|int(base=16) > 0 }}", "{{ ('1_'*4300 ~ '1')|int }}",
    "{{ " + "1" * 4301 + " }}", "{{ " + "1" * 4300 + " > 0 }}", "{{ 0x" + "f" * 5000 + " > 0 }}",
    # Generators: lazy and single-use.
    "{{ (-1)|reject('none') is iterable }}", "{{ (1)|select('odd') is iterable }}", "{% set g = (1)|map('upper') %}T",
    "{% set g = 1|unique %}T", "{% set g = b|items %}T", "{% set g = 1|unique %}{{ g|list }}",
    "{% set g = [1,2]|map('string') %}{{ g|list }}{{ g|list }}", "{% set g = [1,2]|select %}{{ g|first }}{{ g|list }}",
    "{% set g = [3,1,3]|unique %}{{ 1 in g }}{{ g|list }}", "{% set g = [1,2]|reverse %}{{ g|list }}{{ g|list }}",
    "{% set g = [1,2,3]|select %}{% for x in g %}{{ x }}{% endfor %}{{ g|list }}",
    "{% set g = [1,2,3]|select %}{% for x in g %}{{ g|first }}{% endfor %}", "{{ []|map('bogus')|list }}",
    "{{ [1]|map('bogus')|list }}", "{{ [1,2]|map(attribute=none)|list }}", "{{ [1, none]|map('upper')|first }}",
    "{% set g = [1,2]|map('string') %}{% set h = g|select %}{{ g|list }}{{ h|list }}",
    "{% set a, b = [1,2]|map('string') %}{{ a }}{{ b }}", "{{ (['a', 1]|map('upper')|list) }}",
    "{{ [1,'a']|select('odd')|first }}", "{{ [1,'a']|select('odd')|list }}", "{{ d|items|first }}",
    # Python's printf with a mapping, and x[] (x[()]).
    "{{ '%s' % {} }}", "{{ '%s %s' % {} }}", "{{ '%(a)s %s' % {'a': 1} }}", "{{ '%s %(a)s' % {'a': 1} }}", "{{ '' % {} }}",
    "{{ '%s' is divisibleby({}) }}", "{{ 'x' % 1 }}", "{{ l[] }}", "{{ d[] }}", "{{ t[] is defined }}",
    "{{ ((1)[1:]).__class__ }}", "{{ none.__class__ }}",
    # A block set's filter arguments are looked up in the block's frame.
    "{% set y | replace('a', n) %}a{% endset %}{{ y }}", "{% set y | replace('a', 'b' ~ 1) %}a{% endset %}{{ y }}",
    "{% set y | replace('a', n) %}{{ n }}{% endset %}{{ y }}", "{% set y | replace('a', (n if false else 'q')) %}a{% endset %}{{ y }}",
    "{% filter replace('a', n|string) %}a{% endfilter %}",
    # A for loop's else body is its own scope.
    "{% set st = 'some' %}{% for p in [] %}{% else %}{% set st = 'none' %}{% endfor %}{{ st }}",
    "{% for p in l if p == 'x' %}{% else %}{% set st = 1 %}{{ st }}{% endfor %}{{ st is defined }}",
    # A "0" before the width sets the fill, even with an alignment.
    "{{ '{:>04}'.format('10') }}", "{{ '{:<08}'.format(42) }}", "{{ '{:04}'.format('10') }}", "{{ '{:^07}'.format(-2.5) }}",
    "{{ '{:x>04}'.format(7) }}", "{{ '{:=08}'.format(-3) }}", "{{ '{:08.2f}'.format(f) }}", "{{ '{:08,d}'.format(12345) }}",
    # Assigning a variable the template is rendered with is unsupported.
    "{% set i = 5 %}{{ i }}", "{% for q in [1] %}{{ i }}{% endfor %}{% set i = 5 %}{{ i }}",
]


def matrix_extra():
    out = []
    for v in MX_VALUES:
        for sl in MX_SLICES:
            out.append("{{ (%s)%s }}" % (v, sl))
            out.append("{%% set x = (%s)%s %%}{{ x }}" % (v, sl))
            out.append("{{ (%s)%s is defined }}" % (v, sl))
            out.append("{%% for y in (%s)%s %%}{{ y }},{%% endfor %%}" % (v, sl))
    for m in MX_MARKUP:
        for o in MX_OPERANDS + MX_MARKUP_ARGS:
            for op in MX_OPS:
                out.append("{{ (%s) %s (%s) }}" % (m, op, o))
                out.append("{{ (%s) %s (%s) }}" % (o, op, m))
        for meth in MX_STR_METHODS:
            for a in MX_METHOD_ARGS:
                out.append("{{ (%s).%s(%s) }}" % (m, meth, a))
                out.append("{{ [(%s).%s(%s)] }}" % (m, meth, a))
        for f in MX_FILTERS:
            suffix = " | list" if f.split("(")[0] in MX_GEN else ""
            out.append("{{ (%s) | %s%s }}" % (m, f, suffix))
            out.append("{{ [(%s) | %s%s] }}" % (m, f, suffix))
        for t in MX_TESTS:
            out.append("{{ (%s) is %s }}" % (m, t))
        for sl in MX_SLICES[:3] + ["[0]", "['a']", ".a"]:
            out.append("{{ [(%s)%s] }}" % (m, sl))
        out.append("{{ [%s] }}|{{ (%s,) }}|{{ {'k': %s} }}|{%% set x = %s %%}{{ x }}{{ [x] }}" % (m, m, m, m))
        out.append("{%% for c in %s %%}{{ c }},{%% endfor %%}|{{ %s ~ '<' }}|{%% if %s %%}T{%% endif %%}" % (m, m, m))
    for f in MX_FILTERS:
        for body in MX_FILTER_BODIES:
            out.append("{%% filter %s %%}%s{%% endfilter %%}" % (f, body))
        suffix = " | list" if f.split("(")[0] in MX_GEN else ""
        out.append("{%% set x | %s %%}ab{%% endset %%}{{ x%s }}" % (f, suffix))
    for name in MX_NAMES:
        for a in MX_ASSIGN:
            out.append(a % (name, name))
    out += MX_FOLD
    return out


def matrix():
    out = matrix_extra()
    for a in MX_OPERANDS:
        for b in MX_OPERANDS:
            for op in MX_OPS:
                if op == "**" and b in ("big", "10 ** 400", "1e308", "i", "2.5", "f"):
                    continue  # too large for Python to compute
                out.append("{{ (%s) %s (%s) }}" % (a, op, b))
    for v in MX_VALUES:
        for f in MX_FILTERS:
            suffix = " | list" if f.split("(")[0] in MX_GEN else ""
            out.append("{{ (%s) | %s%s }}" % (v, f, suffix))
        for t in MX_TESTS:
            out.append("{{ (%s) is %s }}" % (v, t))
            out.append("{{ (%s) is not %s }}" % (v, t))
    return out


# Jinja2's compiled code for a slice of a constant, like (1)[1:], makes
# Python warn that the subscript fails.
warnings.filterwarnings("ignore", category=SyntaxWarning)


def env():
    return Environment(loader="BaseLoader", trim_blocks=True, lstrip_blocks=True)


def render(template, ctx):
    try:
        return {"expected": env().from_string(template).render(**copy.deepcopy(ctx))}
    except Exception as e:  # noqa: BLE001
        return {"error": type(e).__name__, "message": str(e)[:200]}


def ws_templates(r, n):
    """Random mixes of text, spaces, newlines and tags with whitespace
    control, to check the lexer's trim_blocks and lstrip_blocks."""
    parts = ["x", " ", "  ", "\t", "\n", "\n\n", "{{ i }}", "{{- i }}", "{{ i -}}", "{{- i -}}",
             "{% if b %}", "{%- if b %}", "{% if b -%}", "{%+ if b %}", "{% if b +%}", "{% endif %}", "{%- endif -%}",
             "{# c #}", "{#- c -#}", "{#+ c #}", "{# c +#}", "{% set q = 1 %}", "{%- set q = 2 -%}", "{%+ set q = 3 +%}",
             "{% raw %}r{% endraw %}", "{%- raw -%} r {%- endraw -%}"]
    out = []
    for _ in range(n):
        toks = [r.choice(parts) for _ in range(r.randint(1, 12))]
        opens = sum(1 for t in toks if "if b" in t) - sum(1 for t in toks if "endif" in t)
        if opens < 0:
            continue
        toks += ["{% endif %}"] * opens
        if r.random() < 0.3:
            toks.append("\n")
        out.append("".join(toks))
    return out


def main():
    lines = TEMPLATES
    templates = []
    i = 0
    while i < len(lines):
        for start, end in MULTI:
            if lines[i] == start:
                j = lines.index(end, i)
                templates.append("\n".join(lines[i:j + 1]) + "\n")
                i = j + 1
                break
        else:
            templates.append(lines[i])
            i += 1
    r = random.Random(80)
    cases = []
    for t in templates + ws_templates(r, 600):
        cases.append(dict(template=t, ctx="main", **render(t, CTX)))
    for t in ERRORS:
        c = dict(template=t, ctx="main", **render(t, CTX))
        assert "error" in c, t
        cases.append(c)
    for t in UNSUPPORTED:
        c = dict(template=t, ctx="main", unsupported=True, **render(t, CTX))
        cases.append(c)
    ctx = json.loads(json.dumps({k: (list(v) if isinstance(v, tuple) else v) for k, v in CTX.items()}))
    with open(os.path.join(HERE, "cases.json"), "w", encoding="utf-8") as f:
        json.dump({"contexts": {"main": ctx}, "tuples": ["t"], "cases": cases}, f, ensure_ascii=False, indent=0)
        f.write("\n")
    # matrix.json: one [template, expected, error] per line, rendered with
    # the same context; expected is null where Jinja2 raises error.
    rows = []
    for t in matrix():
        r = render(t, CTX)
        rows.append(json.dumps([t, r.get("expected"), r.get("error", "")], ensure_ascii=False))
    with open(os.path.join(HERE, "matrix.json"), "w", encoding="utf-8") as f:
        f.write("[\n" + ",\n".join(rows) + "\n]\n")
    print(len(cases), "cases,", len(rows), "matrix cases")


if __name__ == "__main__":
    main()
