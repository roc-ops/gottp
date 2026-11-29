#!/usr/bin/env python3
"""Generate fuzz.json for jinja2_test.go: random templates, from a fixed
seed, rendered by Jinja2 3.1.6 with gen_cases.py's environment and
context.

    python -I internal/jinja2/testdata/gen_fuzz.py            # fuzz.json
    python -I internal/jinja2/testdata/gen_fuzz.py --seed 7 --n 2000 --out -

Each row is [template, expected, error], as in matrix.json: expected is
null where Jinja2 raises error (the exception class). The generators mix
expressions, tags, filters, tests, slices, literals, dict building,
tojson's Markup result, number literals, and the constants Jinja2's
compiler folds. A template Jinja2 takes more
than 2 seconds to render is left out.
"""
import argparse
import copy
import json
import os
import random
import re
import signal
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import gen_cases  # noqa: E402

SEED = 80
N = 1000  # templates per generator

def expressions(r, N):
    VARS = ["n","b","f","i","neg","s","e","l","nums","strs","d","t","big","fl","recs","u","quote"]
    CONSTS = ["1","0","-1","2","1.5","-0.0","'ab'","''","'b'","none","true","false","[1,2,3]","[]","(1,2)","()","(1,)","{'b':1,'a':2}","{}","{'a':[1,{'z':0,'y':1}]}","'x'","3","10","-2","'a'"]
    FILTERS0 = ["tojson","string","list","length","first","last","sort","unique","reverse","sum","min","max","dictsort","items","join","upper","lower","trim","title","capitalize","int","float","abs","wordcount","count"]
    FILTERS1 = ["default({a})","d({a},true)","join({a})","dictsort(true)","dictsort(by='value')","dictsort(reverse=true)","sort(reverse=true)","sort(attribute='name')","map(attribute='name')","map('string')","select('odd')","reject('none')","selectattr('v')","indent(2)","replace('a',{a})","round(1)","truncate(5)","center(6)","format({a})","max(attribute='v')","tojson(indent=2)"]
    TESTS = ["defined","undefined","none","string","mapping","iterable","sequence","number","integer","float","boolean","true","false","even","odd","divisibleby(2)","in(l)","in(d)","sameas(none)","eq(1)","lt(2)","lower","upper"]
    BIN = ["+","-","*","/","//","%","**","~","==","!=","<",">","<=",">=","in","not in","and","or"]
    def atom(dep):
        c=r.random()
        if c<0.4: return r.choice(CONSTS)
        if c<0.8: return r.choice(VARS)
        if c<0.9: return "dict(%s)"%r.choice(["d","a=1","d, z=1","{'z':1}, **d","d, a=9","b=1, a=2","**d"])
        return r.choice(["range(%d)"%r.randint(0,4), "namespace(a=1).a", "d.items()","d.keys()","d.values()","d.get('a')","d.copy()", "lipsum" , "loop"])
    def sl():
        p=lambda: r.choice(["","","0","1","-1","2","-2","10","none","i","n","true","'a'","1.0"])
        if r.random()<0.5: return "[%s:%s]"%(p(),p())
        return "[%s:%s:%s]"%(p(),p(),p())
    def expr(dep=0):
        if dep>3: return atom(dep)
        c=r.random()
        if c<0.25: return atom(dep)
        if c<0.4: return "(%s)%s"%(expr(dep+1), sl())
        if c<0.5: return "(%s)[%s]"%(expr(dep+1), r.choice(["0","-1","'a'","'b'","1","i","'items'","1.0","true","none"]))
        if c<0.62: return "(%s)|%s"%(expr(dep+1), r.choice(FILTERS0) if r.random()<0.6 else r.choice(FILTERS1).format(a=expr(dep+2)))
        if c<0.7: return "(%s) is %s%s"%(expr(dep+1), r.choice(["","not "]), r.choice(TESTS))
        if c<0.85: return "(%s) %s (%s)"%(expr(dep+1), r.choice(BIN), expr(dep+1))
        if c<0.9: return "(%s if %s else %s)"%(expr(dep+1),expr(dep+1),expr(dep+1)) if r.random()<0.8 else "(%s if %s)"%(expr(dep+1),expr(dep+1))
        if c<0.95: return "[%s]"%", ".join(expr(dep+1) for _ in range(r.randint(0,3)))
        if c<0.98: return "{%s}"%", ".join("%s: %s"%(r.choice(["'a'","'b'","'c'","'z'"]),expr(dep+1)) for _ in range(r.randint(0,3)))
        return "(not %s)"%expr(dep+1)
    def stmt(dep=0):
        c=r.random()
        e=expr()
        if c<0.4: return "{{ %s }}"%e
        if c<0.55: return "{%% set x = %s %%}{{ x }}|{{ x ~ '' }}|{{ [x] }}"%e
        if c<0.65: return "{%% for v in %s %%}{{ loop.index }}:{{ v }}{{ loop.previtem }};{%% else %%}E{%% endfor %%}"%e
        if c<0.72: return "{%% if %s %%}T{%% else %%}F{%% endif %%}"%e
        if c<0.8: return "{%% filter %s %%}{{ %s }}{%% endfilter %%}"%(r.choice(["upper","tojson","trim","list","string","length","default('q')","join('-')","indent(2)","title","first","replace('a','b')"]), e)
        if c<0.86: return "{%% macro m(a, b=%s) %%}{{ a }}/{{ b }}/{{ a ~ b }}{%% endmacro %%}{{ m(%s) }}"%(expr(2), e)
        if c<0.93: return "{%% set x = {'b': 1, 'a': 2} %%}{{ x.update(%s) }}{{ x }}{{ x|dictsort }}{{ x|tojson }}{{ x == d }}{{ 'a' in x }}{{ x|list }}"%e
        return "{%% set ns = namespace(v=%s) %%}{%% for q in [1,2] %%}{%% set ns.v = ns.v ~ q %%}{%% endfor %%}{{ ns.v }}"%e
    for _ in range(N):
        yield stmt()


def dicts(r, N):
    K = ["'a'","'b'","'c'","'z'","'items'","'m'","'A'","'0'","'10'","'2'"]
    def lit(d=0):
        ks = r.sample(K, r.randint(0,4))
        return "{" + ", ".join("%s: %s"%(k, val(d+1)) for k in ks) + "}"
    def val(d=0):
        c=r.random()
        if d<2 and c<0.25: return lit(d+1)
        if c<0.4: return r.choice(["d","_data_[0][0].interfaces[0]","_data_[0][0]","recs[0]","x","y"])
        if c<0.5: return "[%s]"%", ".join(val(d+1) for _ in range(r.randint(0,2)))
        return r.choice(["1","2","'v'","none","true","[1,2]","1.5","'B'"])
    def dexpr(d=0):
        c=r.random()
        if d>2 or c<0.25: return r.choice([lit(), "d", "x", "y", "_data_[0][0].interfaces[0]", "_data_[0][0].interfaces[2]", "recs[1]", "_data_[0][0]"])
        if c<0.4: return "dict(%s, **%s)"%(dexpr(d+1), dexpr(d+1))
        if c<0.5: return "dict(%s, %s)"%(dexpr(d+1), r.choice(["z=1","a=0","b=lipsum","items=3","A=1"]))
        if c<0.6: return "dict(%s)"%r.choice(["z=1, a=2","b=1, a=2, c=3","**d","**x"])
        if c<0.7: return "(%s).copy()"%dexpr(d+1)
        if c<0.8: return "(%s)|default(%s)"%(dexpr(d+1), dexpr(d+1))
        if c<0.9: return "(%s if %s else %s)"%(dexpr(d+1), r.choice(["b","n","x","d"]), dexpr(d+1))
        return "namespace(q=%s).q"%dexpr(d+1)
    OPS = ["{{ %s }}", "{{ %s|dictsort }}", "{{ %s|dictsort(reverse=true) }}","{{ %s|dictsort(by='value') }}", "{{ %s|items|list }}", "{{ %s|tojson }}", "{{ %s|list }}", "{{ %s|first }}","{{ %s|last }}","{{ %s|join(',') }}", "{{ %s|sort }}", "{{ %s|length }}", "{{ %s|string }}", "{{ %s.keys()|list }}","{{ %s.values()|list }}","{{ %s.items()|list }}", "{{ %s|reverse|list }}", "{{ %s|unique|list }}","{{ %s|max }}","{{ %s|min }}","{{ %s ~ '' }}", "{{ [%s] }}", "{{ %s|map('upper')|list }}", "{{ %s|tojson(indent=1) }}", "{%% for k, v in %s.items() %%}{{ k }}={{ v }};{%% endfor %%}", "{%% for k in %s %%}{{ k }}{{ loop.index }}{%% endfor %%}", "{%% for k, v in %s|dictsort %%}{{ k }}{%% endfor %%}", "{{ %s|selectattr('a')|list }}", "{{ %s|sum }}", "{{ %s|format }}", "{{ '%%s'|format(%s) }}", "{{ '%%(a)s %%(b)s'|format(**%s) }}", "{{ %s|pprint }}", "{{ %s|batch(2)|list }}"]
    BIN = ["{{ %s == %s }}","{{ %s != %s }}","{{ %s in %s }}","{{ [%s] == [%s] }}","{{ (%s|tojson) == (%s|tojson) }}","{{ %s|list == %s|list }}","{{ %s is sameas %s }}","{{ %s|dictsort == %s|dictsort }}","{{ %s < %s }}"]
    SETS = ["{%% set x = %s %%}","{%% set y = %s %%}","{%% set x = dict(x, **%s) %%}","{{ x.update(%s) }}","{%% set ns = namespace(v=%s) %%}{%% set x = ns.v %%}","{%% for q in [1,2] %%}{%% set x = dict(x, **%s) %%}{%% endfor %%}","{%% set y = x %%}{{ y.update(%s) }}","{%% set x = %s %%}{%% set y = x.copy() %%}{{ y.update({'a': 9, 'q': 1}) }}"]
    for _ in range(N):
        pre = "{% set x = " + lit() + " %}{% set y = " + lit() + " %}" + "".join(r.choice(SETS)%dexpr() for _ in range(r.randint(0,3)))
        body = r.choice(OPS)%dexpr() if r.random()<0.7 else r.choice(BIN)%(dexpr(), dexpr())
        yield pre + body + "|{{ x }}|{{ y }}"


def dict_literals(r, N):
    K = ["'a'","'b'","'c'","'z'","'items'","'m'","'A'","'0'","'10'","'2'"]
    def lit(d=0):
        ks = r.sample(K, r.randint(0,4))
        return "{" + ", ".join("%s: %s"%(k, val(d+1)) for k in ks) + "}"
    def val(d=0):
        c=r.random()
        if d<2 and c<0.25: return lit(d+1)
        if c<0.4: return r.choice(["d","_data_[0][0].interfaces[0]","_data_[0][0]","recs[0]","x","y"])
        if c<0.5: return "[%s]"%", ".join(val(d+1) for _ in range(r.randint(0,2)))
        return r.choice(["1","2","'v'","none","true","[1,2]","1.5","'B'"])
    def dexpr(d=0):
        c=r.random()
        if d>2 or c<0.25: return r.choice([lit(), "d", "x", "y", "_data_[0][0].interfaces[0]", "_data_[0][0].interfaces[2]", "recs[1]", "_data_[0][0]"])
        if c<0.6: return "dict(%s)"%r.choice(["z=1, a=2","b=1, a=2, c=3","c=d, a=x","items=1, a=y","A=x.a, B=d.c"])
        if c<0.7: return "(%s).copy()"%dexpr(d+1)
        if c<0.8: return "(%s)|default(%s)"%(dexpr(d+1), dexpr(d+1))
        if c<0.9: return "(%s if %s else %s)"%(dexpr(d+1), r.choice(["b","n","x","d"]), dexpr(d+1))
        return "namespace(q=%s).q"%dexpr(d+1)
    OPS = ["{{ %s }}", "{{ %s|dictsort }}", "{{ %s|dictsort(reverse=true) }}","{{ %s|dictsort(by='value') }}", "{{ %s|items|list }}", "{{ %s|tojson }}", "{{ %s|list }}", "{{ %s|first }}","{{ %s|last }}","{{ %s|join(',') }}", "{{ %s|sort }}", "{{ %s|length }}", "{{ %s|string }}", "{{ %s.keys()|list }}","{{ %s.values()|list }}","{{ %s.items()|list }}", "{{ %s|reverse|list }}", "{{ %s|unique|list }}","{{ %s|max }}","{{ %s|min }}","{{ %s ~ '' }}", "{{ [%s] }}", "{{ %s|map('upper')|list }}", "{%% for k, v in %s.items() %%}{{ k }}={{ v }};{%% endfor %%}", "{%% for k in %s %%}{{ k }}{{ loop.index }}{%% endfor %%}", "{%% for k, v in %s|dictsort %%}{{ k }}{%% endfor %%}", "{{ %s|selectattr('a')|list }}", "{{ %s|sum }}", "{{ %s|format }}", "{{ '%%s'|format(%s) }}", "{{ '%%(a)s %%(b)s' %% %s }}", "{{ %s|dictsort(true) }}", "{{ %s|items|map('first')|list }}", "{{ %s|map(attribute='a')|list }}", "{{ %s.get('a') }}{{ %s['b'] }}"]
    BIN = ["{{ %s == %s }}","{{ %s != %s }}","{{ %s in %s }}","{{ [%s] == [%s] }}","{{ (%s|tojson) == (%s|tojson) }}","{{ %s|list == %s|list }}","{{ %s is sameas %s }}","{{ %s|dictsort == %s|dictsort }}","{{ %s < %s }}"]
    SETS = ["{%% set x = %s %%}","{%% set y = %s %%}","{%% set x = {'z': %s, 'a': x} %%}","{%% set ns = namespace(v=%s) %%}{%% set x = ns.v %%}","{%% for q in [1,2] %%}{%% set x = {'b': q, 'q': %s} %%}{%% endfor %%}","{%% set y = [x, %s] %%}"]
    for _ in range(N):
        pre = "{% set x = " + lit() + " %}{% set y = " + lit() + " %}" + "".join(r.choice(SETS)%dexpr() for _ in range(r.randint(0,3)))
        o=r.choice(OPS); body = (o%tuple(dexpr() for _ in range(len(re.findall(r"(?<!%)%s", o))))) if r.random()<0.7 else r.choice(BIN)%(dexpr(), dexpr())
        yield pre + body + "|{{ x }}|{{ y }}"


def markup(r, N):
    SRC = ["d|tojson","'<a&\\'>'|tojson","s|tojson","l|tojson","n|tojson","1|tojson","''|tojson","[]|tojson","quote|tojson","{'b':'<'}|tojson"]
    def fill(t, f):
        parts=re.split(r"(?<!%)%s", t)
        o=parts[0]
        for p in parts[1:]: o+=f()+p
        return o.replace("%%","%")
    MS=[
          "(%s|default('x'))","(u|default(%s))","(n or %s)","(%s or 1)","(%s and 2)","(0 and %s)","(%s if b else 1)","(1 if n else %s)",
          "[%s][0]","(%s,)[0]","{'k': %s}['k']","{'k': %s}.k","{'k': %s}.get('k')","namespace(v=%s).v","(%s|d)","[%s]|first","[%s]|last",
          "[1, %s]|max","[%s]|join","[%s, 'z']|join('-')","(%s ~ 'q')","('q' ~ %s)","[%s]|list|first","([%s]|reverse|list)[0]","dict(k=%s).k","(%s|string)",
          "[%s]|sort|first","[%s,%s]|unique|list","[%s]|map('string')|first","x","[%s]|select|first","[%s]|reject('none')|first", "{'k': %s}|dictsort|first|last", "({'k': %s}|items|list)[0][1]","[%s][-1:][0]","[%s][:]","(%s if %s)","(%s is defined and %s)","[%s]|selectattr('real')|list","[%s]|sum(start='')","([%s]|min)",
    ]
    def m(d=0):
        c=r.random()
        if d>2 or c<0.3: return "(" + r.choice(SRC) + ")"
        return fill(r.choice(MS), lambda: m(d+1))
    USE = ["{{ %s }}","{{ [%s] }}","{{ %s ~ '' }}","{{ %s|upper }}","{{ %s|length }}","{{ %s == '\"x\"' }}","{{ %s is string }}","{{ %s|string|upper }}","{{ %s|e }}","{{ %s + 'x' }}","{{ %s * 2 }}","{{ '%%s'|format(%s) }}","{{ '%%s' %% %s }}","{{ %s %% 1 }}","{{ %s[0] }}","{{ %s[1:] }}","{{ %s.upper() }}","{{ 'a' in %s }}","{{ %s in ['x'] }}","{%% if %s %%}T{%% endif %%}","{%% for c in %s %%}{{ c }}{%% endfor %%}","{{ %s|first }}","{{ %s|list }}","{{ %s|join(',') }}","{{ %s|replace('a','b') }}","{{ %s|trim }}","{{ %s|int }}","{{ %s|tojson }}","{{ %s|default }}","{{ %s|lower }}","{{ %s|indent(2) }}","{{ %s|title }}","{{ %s|center(30) }}","{{ %s|truncate(5) }}","{{ %s|wordcount }}","{{ %s|count }}","{{ %s|reverse }}","{{ %s|sort }}","{{ %s|unique|list }}","{{ %s|max }}","{{ %s is lower }}","{{ %s is sameas none }}","{{ %s|dictsort }}","{{ %s|items }}","{{ %s|abs }}","{{ %s|float }}","{{ %s|round }}","{{ %s|sum }}","{{ %s|select|list }}","{{ %s|map('upper')|list }}","{{ %s is in('abc') }}","{{ %s is eq('a') }}","{{ %s < 'z' }}","{{ not %s }}","{{ -%s }}","{{ %s is number }}","{{ %s is iterable }}","{{ %s is mapping }}","{{ {%s: 1} }}","{{ %s.split() }}","{{ %s|capitalize }}","{{ loop }}","{{ %s|format }}","{{ (%s|list)[0] }}","{{ %s.__html__() }}","{{ %s.striptags() }}","{{ %s|striptags }}","{{ %s|safe }}","{{ %s|escape }}"]
    WRAP = ["%s","{%% set x = %s %%}{{ x }}{{ x|length if x is string }}","{%% macro f(a, b=%s) %%}{{ a }}{{ b }}{{ a ~ b }}{%% endmacro %%}{{ f(%s) }}","{%% for v in [%s, 1] %%}{{ v }}{{ loop.previtem }}{{ loop.nextitem }}{{ loop.cycle(%s, 2) }}{%% endfor %%}","{%% filter upper %%}%s{%% endfilter %%}","{%% set x %%}{{ %s }}{%% endset %%}{{ x|length }}{{ x[1:] }}","{%% set ns = namespace(v=1) %%}{%% set ns.v = %s %%}{{ ns.v }}{{ ns.v ~ 1 }}","{%% for v in [%s] if v %%}{{ v }}{%% endfor %%}","{%% if %s is defined %%}{{ %s }}{%% endif %%}"]
    for _ in range(N):
        body = fill(r.choice(USE), m)
        x = ("{%% set x = %s %%}"%m()) if r.random()<0.4 else ""
        w = r.choice(WRAP)
        if w=="%s": out=body
        elif "filter upper" in w: out=w.replace("%%","%").replace("%s", body)
        else: out=fill(w, m)
        yield x+out


def numbers(r, N):
    CH = "0123456789_.eExXoObBjJlL+-aif "
    seen=set()
    while len(seen)<N:
        L=r.randint(1,7)
        t="".join(r.choice("0000111_.._eE+-9xXoObB" if r.random()<0.7 else CH) for _ in range(L))
        if r.random()<0.5: t=r.choice(["1","0","12","1.","1.5",".5","0x","0b","0o","1e"])+t
        w=r.choice(["{{ %s }}","{{ [%s] }}","{{ (%s) }}","{{ x|default(%s) }}","{{ %s~'' }}","{%% set q = %s %%}{{ q }}","{{ l[%s] }}","{{ %s.real }}","{{ %s|string }}"])
        seen.add(w%t)
    yield from sorted(seen)


def consts(r, N):
    C = ["1","0","-1","2","1.5","0.0","'ab'","''","'a'","none","true","false","[1,2,3]","[]","(1,2)","()","{'b':1,'a':2}","{}","{'a':{'z':0,'y':1}}","'abc'","3","2**64","[none]","['b','a']","[{'n':'b','v':2},{'n':'a','v':1}]", "'%s'", "{'a':1}|tojson"]
    F0 = ["tojson","string","list","length","first","last","sort","unique","reverse","sum","min","max","dictsort","items","join","upper","lower","trim","title","int","float","abs","count","d","default"]
    F1 = ["default({a})","default({a},true)","join({a})","dictsort(by='value')","map(attribute='n')","map('string')","select('odd')","reject('none')","selectattr('v')","replace('a',{a})","round({a})","truncate({a})","center({a})","format({a})","max(attribute='v')","sort(attribute='v')","indent({a})","int({a})","first({a})","attr('a')","sum(start={a})"]
    T = ["defined","undefined","none","string","mapping","iterable","sequence","number","integer","even","odd","divisibleby({a})","in({a})","sameas({a})","eq({a})","lt({a})","lower","true"]
    B = ["+","-","*","/","//","%","**","~","==","!=","<",">","<=",">=","in","not in","and","or"]
    def p():
        return r.choice(["","","0","1","-1","2","10","none","true","'a'","1.0","2**70","[]","0","0", "(1)[1:]", "{}['x']"])
    def e(d=0):
        if d>3: return r.choice(C)
        c=r.random()
        if c<0.2: return r.choice(C)
        if c<0.35:
            return "(%s)[%s:%s%s]"%(e(d+1),p(),p(), (":"+p()) if r.random()<0.5 else "")
        if c<0.45: return "(%s)[%s]"%(e(d+1), e(d+2))
        if c<0.5: return "(%s).%s"%(e(d+1), r.choice(["a","b","n","real","items","keys","upper","0","foo","__class__"]))
        if c<0.62: return "(%s)|%s"%(e(d+1), r.choice(F0) if r.random()<0.5 else r.choice(F1).format(a=e(d+2)))
        if c<0.7: return "(%s) is %s"%(e(d+1), r.choice(T).format(a=e(d+2)))
        if c<0.85: return "(%s) %s (%s)"%(e(d+1), r.choice(B), e(d+1))
        if c<0.9: return "(%s if %s else %s)"%(e(d+1),e(d+1),e(d+1)) if r.random()<0.7 else "(%s if %s)"%(e(d+1),e(d+1))
        if c<0.94: return "[%s]"%", ".join(e(d+1) for _ in range(r.randint(0,3)))
        if c<0.97: return "{%s}"%", ".join("%s: %s"%(r.choice(["'a'","'b'","'c'"]),e(d+1)) for _ in range(r.randint(0,3)))
        return "(not %s)"%e(d+1)
    W = ["{{ %s }}","{{ %s }}","{{ %s }}","{%% set x = %s %%}{{ x }}","{%% if %s %%}T{%% else %%}F{%% endif %%}","{%% for v in %s %%}{{ v }},{%% endfor %%}","{{ (%s) ~ '' }}","{{ [%s] }}","{%% filter upper %%}{{ %s }}{%% endfilter %%}","{{ %s }}{{ x }}"]
    for _ in range(N):
        yield r.choice(W)%e()


def folding(r, N):
    LEAF = ["(1)[1:]", "{}[1:]", "1e1000", "-1e1000", "('nan'|float)", "('inf'|float)", "10**5000", "10**4299", "2**70", "i", "x", "n",
            "1", "'a'", "[]", "none", "(l[1.0::0])", "([][::'a'])", "range(3)[::2]", "range(10)[::2**61]", "s", "u", "(1 if false)",
            "[1,2]|select", "(1)|map('upper')", "b|items", "[3,1,3]|unique", "nums|reverse", "d|items", "l[]", "{'a': 1}", "(1, 2)"]
    def e(d=0):
        c = r.random()
        if d > 3 or c < 0.3: return r.choice(LEAF)
        if c < 0.4: return "[%s]" % ", ".join(e(d+1) for _ in range(r.randint(0, 3)))
        if c < 0.45: return "(%s,)" % e(d+1)
        if c < 0.5: return "{%s}" % ", ".join("%s: %s" % (r.choice(["'a'", "'b'"]), e(d+1)) for _ in range(r.randint(0, 2)))
        if c < 0.62: return "(%s)|%s" % (e(d+1), r.choice(["list", "first", "string", "length", "default(%s)" % e(d+2), "join", "tojson", "sum", "last", "select|list", "map('string')|list", "unique|list", "items|list", "reverse|list", "int", "float", "abs"]))
        if c < 0.7: return "(%s) is %s" % (e(d+1), r.choice(["defined", "number", "iterable", "string", "none", "odd"]))
        if c < 0.8: return "(%s) %s (%s)" % (e(d+1), r.choice(["+", "*", "~", "==", "<", "in", "and", "or", "-", "//", "%"]), e(d+1))
        if c < 0.86: return "(%s if %s else %s)" % (e(d+1), e(d+1), e(d+1)) if r.random() < 0.7 else "(%s if %s)" % (e(d+1), e(d+1))
        if c < 0.92: return "(%s)[%s]" % (e(d+1), r.choice(["0", "1:", "::-1", "'a'", "-1", "1.0:", "::0"]))
        if c < 0.96: return "namespace(v=%s).v" % e(d+1)
        return "(not %s)" % e(d+1)
    W = ["{{ %s }}", "{%% set x = %s %%}{{ x }}", "{%% set x = %s %%}T", "{%% if %s %%}T{%% else %%}F{%% endif %%}", "{%% if false %%}{{ %s }}{%% endif %%}",
         "{%% for v in %s %%}{{ v }},{%% endfor %%}", "{%% for v in [1] if %s %%}{{ v }}{%% endfor %%}", "{%% filter replace('a', (%s)|string) %%}a{%% endfilter %%}",
         "{%% set y | replace('a', (%s)|string) %%}a{%% endset %%}{{ y }}", "{%% set g = %s %%}{{ g|list }}{{ g|list }}",
         "{%% set g = %s %%}{%% for v in g %%}{{ v }}{%% endfor %%}{{ g|first }}", "{{ x|default(%s) }}", "{{ [%s, i] }}", "{%% set ns = namespace(v=%s) %%}{{ ns.v }}"]
    for _ in range(N):
        yield r.choice(W) % e()


GENERATORS = [expressions, dicts, dict_literals, markup, numbers, consts, folding]


class Timeout(BaseException):
    pass


def _alarm(*_):
    raise Timeout()


def rows(seed, n):
    signal.signal(signal.SIGALRM, _alarm)
    out = []
    for i, g in enumerate(GENERATORS):
        for t in g(random.Random(seed * 100 + i), n):
            signal.alarm(2)
            try:
                r = {"expected": gen_cases.env().from_string(t).render(**copy.deepcopy(gen_cases.CTX))}
            except Timeout:
                continue
            except Exception as e:  # noqa: BLE001
                r = {"error": type(e).__name__}
            finally:
                signal.alarm(0)
            out.append([t, r.get("expected"), r.get("error", "")])
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--seed", type=int, default=SEED)
    ap.add_argument("--n", type=int, default=N)
    ap.add_argument("--out", default=os.path.join(HERE, "fuzz.json"))
    a = ap.parse_args()
    lines = [json.dumps(r, ensure_ascii=False) for r in rows(a.seed, a.n)]
    text = "[\n" + ",\n".join(lines) + "\n]\n"
    if a.out == "-":
        sys.stdout.write(text)
    else:
        with open(a.out, "w", encoding="utf-8") as f:
            f.write(text)
        print(len(lines), "fuzz cases")


if __name__ == "__main__":
    main()
