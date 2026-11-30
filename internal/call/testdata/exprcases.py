"""Evaluates call options with Python TTP 0.10.1's get_attributes.

Reads a JSON list of option strings on stdin and writes, for each, either
{"error": true} (TTP logs the error and exits) or the arguments in the
normalized form expr_diff_test.go compares: each value as call.Repr writes
it (a tuple as a list, a dict's keys sorted) and the top-level tuple marks.
"""
import json
import logging
import sys

from ttp.utils.get_attributes import get_attributes

logging.disable(logging.CRITICAL)


def norm(v):
    if isinstance(v, bool) or v is None:
        return repr(v)
    if isinstance(v, (int, float)):
        return repr(v)
    if isinstance(v, str):
        return repr(v)
    if isinstance(v, (list, tuple)):
        return "[" + ", ".join(norm(i) for i in v) + "]"
    if isinstance(v, dict):
        if not all(isinstance(k, str) for k in v):
            return "<dict with non-str keys>"
        return "{" + ", ".join(repr(k) + ": " + norm(v[k]) for k in sorted(v)) + "}"
    return "<%s>" % type(v).__name__


out = []
for options in json.load(sys.stdin):
    try:
        res = get_attributes("f(" + options + ")")[0]
    except SystemExit:
        out.append({"error": True})
        continue
    out.append({
        "args": [norm(a) for a in res["args"]],
        "tuples": [isinstance(a, tuple) for a in res["args"]],
        "kwargs": [[k, norm(v)] for k, v in res["kwargs"].items()],
    })
json.dump(out, sys.stdout, indent=1, ensure_ascii=False)
