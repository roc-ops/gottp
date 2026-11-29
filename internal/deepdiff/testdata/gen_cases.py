#!/usr/bin/env python3
"""Generate cases.json: random DeepDiff comparisons of TTP-shaped data,
with DeepDiff's results, for deepdiff_test.go.

Needs deepdiff 8.6.2 (test/ttpsuite/requirements.txt). Run from anywhere:

    python -I internal/deepdiff/testdata/gen_cases.py

Dicts are built with their keys in sorted order, the order gottp walks a
dict in. In the results, a set of paths is a list and a Python type is its
str() text, as gottp holds them.
"""
import json
import os
import random

import deepdiff
from deepdiff import DeepDiff

HERE = os.path.dirname(os.path.abspath(__file__))
KEYS = ["a", "b", "c", "ip", "mask", "x y", "it's", 'q"t', "__p", "_u", "new_path", "1"]
STRS = ["", "Foo", "Bar", "foo", "1", "1.0", "NONE", "True", "a\nb\nc", "a\nB\nc\nd",
        "line1\nline2\n", "Gi1", "Gi2", "10.0.0.1", "255.255.255.0", " 5 ", "x" * 3]
NUMS = [0, 1, 2, 3, -1, 5, 24, 2 ** 70, 0.5, 1.0, 2.5, -2.0, 0.0, 1e20, 3.25]
BASIC = STRS + NUMS + [True, False, None]


def leaf(r):
    return r.choice(BASIC)


def value(r, depth):
    k = r.random()
    if depth <= 0 or k < 0.45:
        return leaf(r)
    if k < 0.75:
        keys = sorted(r.sample(KEYS, r.randint(0, 4)))
        return {key: value(r, depth - 1) for key in keys}
    if r.random() < 0.5:
        return [leaf(r) for _ in range(r.randint(0, 6))]
    return [value(r, depth - 1) for _ in range(r.randint(0, 4))]


def mutate(r, v, depth=0):
    k = r.random()
    if k < 0.1:
        return value(r, 2)
    if isinstance(v, dict):
        out = {key: (mutate(r, x, depth + 1) if r.random() < 0.5 else x) for key, x in v.items()}
        if r.random() < 0.3 and out:
            del out[r.choice(list(out))]
        if r.random() < 0.3:
            out[r.choice(KEYS)] = value(r, 1)
        return {key: out[key] for key in sorted(out)}
    if isinstance(v, list):
        out = [mutate(r, x, depth + 1) if r.random() < 0.4 else x for x in v]
        if r.random() < 0.3 and out:
            out.pop(r.randrange(len(out)))
        if r.random() < 0.3:
            out.insert(r.randint(0, len(out)), value(r, 1))
        if r.random() < 0.2:
            r.shuffle(out)
        return out
    if k < 0.6:
        return leaf(r)
    return v


def kwargs(r):
    kw = {}
    if r.random() < 0.5:
        kw["ignore_order"] = r.random() < 0.7
    if r.random() < 0.6:
        kw["verbose_level"] = r.choice([0, 1, 2])
    if r.random() < 0.1:
        kw["threshold_to_diff_deeper"] = r.choice([0, 0.5])
    if r.random() < 0.05:
        kw["cutoff_distance_for_pairs"] = 0.6
    return kw


def interfaces(r):
    """TTP-like results: a list of interface records."""
    out = []
    for i in range(r.randint(0, 5)):
        rec = {"interface": "Gi%d" % r.randint(1, 4)}
        if r.random() < 0.7:
            rec["ip"] = "10.0.0.%d" % r.randint(1, 4)
        if r.random() < 0.5:
            rec["mask"] = r.choice(["24", "32", 24, 32])
        if r.random() < 0.3:
            rec["description"] = r.choice(["Foo", "Bar", "uplink to\nspine"])
        out.append({k: rec[k] for k in sorted(rec)})
    return out


def jsonable(o):
    if isinstance(o, type):
        return str(o)
    if isinstance(o, (deepdiff.helper.SetOrdered,)):
        return list(o)
    raise TypeError(repr(o))


def main():
    r = random.Random(80)
    cases = []
    while len(cases) < 4000:
        n = len(cases)
        if n % 4 == 3:
            t1 = [interfaces(r)]
            t2 = [mutate(r, t1[0])] if r.random() < 0.8 else [interfaces(r)]
        else:
            t1 = value(r, 3)
            t2 = mutate(r, t1)
        kw = kwargs(r)
        try:
            got = DeepDiff(t1, t2, **kw)
        except Exception as e:  # noqa: BLE001
            got = {"__error__": type(e).__name__}
        cases.append({"t1": t1, "t2": t2, "kwargs": kw,
                      "expected": json.loads(json.dumps(got, default=jsonable))})
    with open(os.path.join(HERE, "cases.json"), "w", encoding="utf-8") as f:
        json.dump(cases, f, ensure_ascii=False, separators=(",", ":"))
        f.write("\n")
    print(len(cases), "cases,", sum(1 for c in cases if c["expected"]), "with differences")


if __name__ == "__main__":
    main()
