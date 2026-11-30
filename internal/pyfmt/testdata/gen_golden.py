#!/usr/bin/env python3
"""Write golden.json: values written by Python TTP 0.10.1's pprint and yaml
formatters, for pyfmt_test.go.

Each case is a value of the types TTP results hold (None, bool, int, float,
str, list, dict), with "pprint" the text of TTP's pprint_formatter
(pprint.pformat(data, indent=4)) and "yaml" the text of its yaml_formatter
(yaml.dump(data, default_flow_style=False)). A float is written as
{"__float__": repr(f)}, so nan, inf and the int/float difference survive
JSON.

Run with the venv that has TTP 0.10.1, Python 3.12 and PyYAML 6.0.3:

  /tmp/gottp-ttpsuite-venv/bin/python -I internal/pyfmt/testdata/gen_golden.py
"""
import json
import os
import random
import sys

import yaml
from ttp.formatters.pprint_formatter import pprint_formatter
from ttp.formatters.yaml_formatter import yaml_formatter

assert sys.version_info[:2] == (3, 12), sys.version
assert yaml.__version__ == "6.0.3", yaml.__version__

HERE = os.path.dirname(os.path.abspath(__file__))

# Strings YAML 1.1 reads as another type, or that need quotes or escapes,
# and strings repr() escapes.
SPECIAL = [
    "", " ", "  ", "a", "abc", "yes", "Yes", "YES", "no", "No", "NO", "y", "Y", "n", "N",
    "true", "True", "TRUE", "false", "False", "on", "On", "ON", "off", "Off", "OFF",
    "yEs", "null", "Null", "NULL", "nUll", "~", "None", "=", "<<", "<", "!", "&", "*",
    "0", "1", "-1", "+1", "007", "017", "08", "09", "0o17", "0b101", "-0b1", "0x1F", "0xg",
    "1_000", "1:30", "190:20:30", "-1:20", "1.5", "1.", "-.5", ".5", "1e5", "1.0e+5",
    "1e+5", "1.5e5", "6.8523015e+5", "685.230_15e+03", ".inf", "-.Inf", "+.INF", ".nan",
    ".NaN", "inf", "nan", "2024-01-01", "2024-1-1", "2001-12-14t21:59:43.10-05:00",
    "2001-12-14 21:59:43.10 -5", "2002-12-14", "---", "...", "--- x", "... x", "----",
    "- a", "-a", "-", "--", "? a", "?a", "?", ":a", ":", ": a", "a:b", "a: b", "a :b",
    "a:", "a #b", "a#b", "#a", "#", "[a]", "a[b]", "a,b", "{a}", "a}", "&a", "*a",
    "!a", "|a", ">a", "'a", "\"a", "%a", "@a", "`a", " a", "a ", " a ", "\t", "a\tb",
    "a\nb", "a\n", "\na", "\n", "\n\n", "a \nb", "a\n b", "a\n\nb", "a\r\nb", "a\rb",
    "a\r", "\x85", "a\x85b", "a b", "a b", "café", "日本語", "😀", "a😀b",
    "﻿", "a﻿b", "\x00", "a\x07b", "\x08", "\x0b", "\x0c", "\x1b[0m", "\x7f",
    "\x9f", "\xa0", "a\xa0b", "\xff", "Ā", "a'b", "'", "a\"b", "\"", "a'b\"c",
    "\\", "a\\b", "​", "￾", "￿", "\U0010fffe", "\U0010ffff", "\U0001f600",
    "\x1c", "a\x1db", "\x1e", "Gi0/1", "10.0.0.1", "2001:db8::1", "a b", "a  b",
    "vic-mel-core1", "interface GigabitEthernet1/0/1", "description: uplink", "x=1",
    "50%", "a\x0bb", "a\x0cb", "　x", "x　", "a b", "\u0085x",
]
WORDS = ["a", "bb", "ccc", "interface", "GigabitEthernet0/0/1", "10.1.1.1", "x" * 30,
         "y" * 85, "z" * 40, "it's", "\"q\"", "日本", "é", "-", "#", ":", "a:", "#b",
         "'", "\\", "\t", "😀"]
SEPS = [" ", " ", " ", " ", "  ", "   ", "\n", " \n", "\n ", "\t", ", ", "\r\n", "\n\n"]
KEYS = ["a", "b", "c", "name", "ip", "interface", "description", "x" * 20, "", " ", "k y",
        "yes", "no", "n", "1", "1.5", "null", "~", "a:b", "a: b", "#k", "-", "- k",
        "日本", "é", "a\nb", "'k'", "\"k\"", "k" * 121, "k" * 122, "k" * 123, "k" * 124,
        "k" * 127, "k" * 128, "é" * 123, "a" * 60 + " " + "b" * 60, "y" * 85, "?", ":"]
INTS = [0, 1, -1, 42, 65535, -32768, 2 ** 31, 2 ** 63, -(2 ** 64), 10 ** 30, 7]
FLOATS = [0.0, -0.0, 1.0, 1.5, -2.25, 0.1, 1e-5, 1e-4, 1e15, 1e16, 1e17, 1.5e17,
          123456789.123, 3.141592653589793, float("inf"), float("-inf"), float("nan"),
          1e300, 5e-324, 2.5e-10, 100.0]


def long_string(rng):
    n = rng.choice([1, 2, 3, 5, 8, 12, 20, 30])
    parts = []
    for i in range(n):
        if i:
            parts.append(rng.choice(SEPS))
        parts.append(rng.choice(WORDS))
    return "".join(parts)


def string(rng):
    r = rng.random()
    if r < 0.45:
        return rng.choice(SPECIAL)
    if r < 0.9:
        return long_string(rng)
    return rng.choice(SPECIAL) + rng.choice(SEPS + ["", "x"]) + rng.choice(SPECIAL)


def scalar(rng):
    r = rng.random()
    if r < 0.6:
        return string(rng)
    if r < 0.75:
        return rng.choice(INTS)
    if r < 0.87:
        return rng.choice(FLOATS)
    return rng.choice([True, False, None])


def value(rng, depth):
    r = rng.random()
    if depth <= 0 or r < 0.35:
        return scalar(rng)
    if r < 0.65:
        return [value(rng, depth - 1) for _ in range(rng.choice([0, 1, 1, 2, 3, 4, 6]))]
    keys = rng.sample(KEYS, rng.choice([0, 1, 1, 2, 3, 4, 5]))
    d = {}
    for k in keys:  # insertion order is random; both formatters sort
        d[k] = value(rng, depth - 1)
    return d


def deep(n, leaf, kind):
    v = leaf
    for i in range(n):
        if kind == "list" or (kind == "mix" and i % 2):
            v = [v]
        else:
            v = {"key%d" % i: v}
    return v


def shared_ids(v):
    """The ids of the lists and dicts v holds more than once."""
    seen, shared = set(), set()

    def walk(x):
        if isinstance(x, (list, dict)):
            if id(x) in seen:
                shared.add(id(x))
                return
            seen.add(id(x))
            for item in (x.values() if isinstance(x, dict) else x):
                walk(item)
    walk(v)
    return shared


def encode(v, shared=frozenset(), memo=None):
    """JSON for v. A list or dict v holds more than once (#293) is
    {"__id__": n, "__value__": ...} the first time and {"__ref__": n}
    after, so the Go test can share it too."""
    if memo is None:
        memo = {}
    if isinstance(v, float):
        return {"__float__": repr(v)}
    if isinstance(v, (list, dict)) and id(v) in shared:
        if id(v) in memo:
            return {"__ref__": memo[id(v)]}
        memo[id(v)] = len(memo)
        n = memo[id(v)]
        return {"__id__": n, "__value__": encode_items(v, shared, memo)}
    if isinstance(v, (list, dict)):
        return encode_items(v, shared, memo)
    return v


def encode_items(v, shared, memo):
    if isinstance(v, list):
        return [encode(x, shared, memo) for x in v]
    return {k: encode(x, shared, memo) for k, x in v.items()}


def case(v):
    return {"data": encode(v, shared_ids(v)), "pprint": pprint_formatter(v), "yaml": yaml_formatter(v)}


def shared_values(rng):
    """Values that hold one list or dict more than once, which PyYAML
    writes with anchors and aliases (#293). A shared empty list is left
    out: gottp's empty slices have no identity."""
    d = {"a": 1}
    info = {"site": "x", "r": 1}
    l = ["x", "y"]
    e = {}
    d1, d2 = {"k": "one"}, {"k": "two"}
    inner = {"z": [1]}
    outer = {"i": inner, "j": inner}
    out = [
        {"x": d, "y": d},
        [d, d, d],
        [{"g": [{"info": info, "n": "a"}, {"info": info, "n": "a"}, {"n": "b"}]}],
        {"a": l, "b": l, "c": [l]},
        {"a": d1, "b": d2, "c": d2, "d": d1},
        {"a": e, "b": e},
        [e, [e]],
        {"o": outer, "p": outer, "q": inner},
        [{"k" * 130: d}, {"m": d}],
        {"a": [d], "b": "s", "c": {"d": d}},
    ]
    for _ in range(int(os.environ.get("GOLDEN_SHARED", "60"))):
        pool = []

        def build(depth):
            r = rng.random()
            if pool and r < 0.3:
                return rng.choice(pool)
            if depth <= 0 or r < 0.45:
                return scalar(rng)
            if r < 0.7:
                v = [build(depth - 1) for _ in range(rng.choice([1, 1, 2, 3, 4]))]
            else:
                v = {k: build(depth - 1) for k in rng.sample(KEYS, rng.choice([0, 1, 2, 3, 4]))}
            pool.append(v)
            return v
        out.append(build(rng.choice([2, 3, 4])))
    return [v for v in out if not any(isinstance(x, list) and not x for x in collections_in(v))]


def collections_in(v):
    if isinstance(v, (list, dict)):
        yield v
        for item in (v.values() if isinstance(v, dict) else v):
            yield from collections_in(item)


def main():
    rng = random.Random(int(os.environ.get("GOLDEN_SEED", "279263")))
    values = []
    # The issues' examples.
    values.append([{"g": {"x": "a" * 30, "y": "b" * 41, "z": "c" * 24}}])
    values.append([{"g": {"n": "a"}}])
    values.append('[\n    {\n        "g": {\n            "x": "a"\n        }\n    }\n]')
    # Every scalar alone, in a list, as a dict value and as a key.
    for s in SPECIAL + INTS + FLOATS + [True, False, None]:
        values.append(s)
        values.append([s])
        values.append({"k": s})
        values.append([{"k": s, "l": [s, s]}])
    for k in KEYS:
        values.append({k: "v"})
        values.append([{k: [1, {k: k}]}])
    # Empty and nested collections, and nesting deep enough that pprint's
    # width runs out.
    values += [[], {}, [[]], [{}], {"a": []}, {"a": {}}, [[[]]], [[{"a": [[]]}]],
               [[{"a": 1, "b": [{"c": 2}]}]], {"a": [{"b": [{"c": [1, 2]}]}]}]
    for n in (5, 10, 18, 19, 20, 21, 25, 30):
        for kind in ("list", "dict", "mix"):
            for leaf in ([], {}, "x", "a b " * 10, 1):
                values.append(deep(n, leaf, kind))
    # Long strings at several indents.
    for _ in range(150):
        s = long_string(rng)
        values.append(rng.choice([s, [s], {"key": s}, [{"k": [s]}], {"k" * rng.randint(1, 60): s}]))
    # Random values.
    # Random values, kept small (GOLDEN_MAX_REPR) so golden.json stays small.
    limit = int(os.environ.get("GOLDEN_MAX_REPR", "1500"))
    for _ in range(int(os.environ.get("GOLDEN_RANDOM", "600"))):
        v = value(rng, rng.choice([1, 2, 3, 4, 5]))
        while len(repr(v)) > limit:
            v = value(rng, rng.choice([1, 2, 3, 4, 5]))
        values.append(v)
    # Shared lists and dicts (#293), with their own generator so the
    # cases above stay as they were.
    values += shared_values(random.Random(int(os.environ.get("GOLDEN_SHARED_SEED", "293"))))
    cases = [case(v) for v in values]
    with open(os.environ.get("GOLDEN_OUT", os.path.join(HERE, "golden.json")), "w", encoding="utf-8") as f:
        json.dump(cases, f, ensure_ascii=True, indent=0)
        f.write("\n")
    print(len(cases), "cases")


if __name__ == "__main__":
    main()
