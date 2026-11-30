#!/usr/bin/env python3
"""Write golden.json: tables drawn by python-tabulate, for tabulate_test.go.

Each case is rows, headers and a format_attributes text, read as Python TTP
0.10.1 reads it (ttp.utils.get_attributes) and passed as TTP's tabulate
formatter passes it: tabulate(rows, headers=headers, *args, **kwargs).
"expected" is the text, or "error" the exception's class name.

Run with the venv that has TTP 0.10.1 and tabulate 0.9.0 (without wcwidth):

  /tmp/gottp-ttpsuite-venv/bin/python -I internal/tabulate/testdata/gen_golden.py
"""
import json
import os
import random

import tabulate as tabulate_module
from tabulate import tabulate
from ttp.utils.get_attributes import get_attributes

assert tabulate_module.__version__ == "0.9.0", tabulate_module.__version__
try:
    import wcwidth  # noqa: F401
    raise SystemExit("wcwidth is installed; gottp matches tabulate without it")
except ImportError:
    pass

HERE = os.path.dirname(os.path.abspath(__file__))

FORMATS = sorted(tabulate_module.tabulate_formats) + ["nosuchformat"]

STRINGS = [
    "a", "abc", "", " ", " x ", "1", "-1", "+3", "1.50", "1e3", "-2.5e-3", "007",
    "1_000", "1,000", "1,234.5", "inf", "nan", "-inf", "Infinity", "True", "False",
    "日本語", "ü", "a\nb", "multi\nline\ncell", "x\r\ny", "\x1b[31mred\x1b[0m",
    "\x1b[31m1.5\x1b[0m", "x|y", "<&>\"'", "50%", "_under_", "١٢", " 12 ", "12345678",
    "0.000012345", "3.14159265", "10.0.0.1", "Gi0/1", "-", ".5", "5.", "1e", "0x1f",
    "a\tb", "€", "tab\there", "\\back", "{x}", "~^$#&", "10.145.1.9", "192.168.101.1",
    "vic-mel-core1", "2001:db8::1", "None",
    "\x1b]8;;https://e.com\x1b\\link\x1b]8;;\x1b\\", "a\vb", "a\x85b", "a\u2028b",
    "\x1b[1m12\x1b[0m", "line\n", "\n", "\x1b[31mtwo\nlines\x1b[0m", "1,234,567",
    "-1,000.25", "1e+16", "  ", "\r", "a\fb",
]
NUMBERS = [0, 5, -12, 123456789, 10 ** 20, 1.0, 2.5, -0.001, 1e16, 1e-7, 3.14159265,
           1234.5678, -0.0, 100.0]
OTHERS = [True, False, None, ["a", 1], {"k": "v"}]
NUMSTRS = ["\x1b[32m-3.25\x1b[0m", "1", "-1", "1.50", "1e3", "-2.5e-3", "007", "12345678", "0.5", "10", "-0.25",
           "3.14159265", "1,000", "inf", "nan", ".5", "5."]

KWARGS = [
    "", "floatfmt='.2f'", "floatfmt='.3e'", "floatfmt=['.1f', 'g']", "floatfmt='08.3f'",
    "intfmt=','", "intfmt='+'", "numalign='right'", "numalign='center'", "numalign='left'",
    "numalign=None", "stralign='right'", "stralign='center'", "stralign=None",
    "missingval='?'", "missingval=['-', 'N/A']", "showindex=True", "showindex='always'",
    "showindex='never'", "disable_numparse=True", "disable_numparse=[0]",
    "colalign=('right', 'center')", "colalign=['decimal']", "rowalign='bottom'",
    "rowalign='center'", "rowalign=['bottom', 'center']", "numalign='right', stralign='center'",
    "floatfmt='.1f', numalign='left'", "tablefmt='grid'", "tablefmt=fancy_grid",
    "colalign='rc'", "showindex=[10, 20]", "bogus=1", "'grid'", "headers=['x']",
]


# Text for maxcolwidths and maxheadercolwidths (#270): words, hyphens,
# em-dashes, long words, tabs, ANSI codes and wide characters.
WRAP_STRINGS = [
    "one two three", "Look, goof-ball -- use the -b option!", "supercalifragilistic",
    "a b c d e f g", "GigabitEthernet0/0/0/1 to core", "well-known self-explanatory",
    "x--y", "--flag", "a---b", "co-op re-entry", "tab\tseparated\ttext", "  leading",
    "trailing  ", "line one\nline two", "\x1b[31mred text here\x1b[0m done",
    "\x1b[1mbold long words\x1b[0m", "日本語のテキスト です", "naïve café-crème",
    "abc-def-ghi", "a-b", "ab-cd", "1-2-3", "x" * 25, "", " ", "hello, world. again?",
    "10.0.0.1/24 via 192.168.1.1", "vic-mel-core1 uplink", "a\u00a0b c", "a\x85b c",
    "word1 word2-word3 word4", "é-é é-é-é", "end.--Start", "_a_b_ c",
]
WRAP_VALUES = WRAP_STRINGS + ["12", "3.5", "True", "-7", "\x1b[31m42\x1b[0m", 5, 2.5, None, True,
                              ["a", "b c"], 123456789]
WRAP_KWARGS = [
    "maxcolwidths=5", "maxcolwidths=1", "maxcolwidths=3", "maxcolwidths=10", "maxcolwidths=[4]",
    "maxcolwidths=[None, 6]", "maxcolwidths=[3, 4, 5, 6]", "maxcolwidths=[2, None, 8, 1, 9]",
    "maxcolwidths=0", "maxcolwidths=-1", "maxcolwidths=True", "maxcolwidths=2.5",
    "maxcolwidths=[2.5, 4]", "maxcolwidths='5'", "maxcolwidths=['5']", "maxcolwidths=None",
    "maxheadercolwidths=4", "maxheadercolwidths=[None, 3]", "maxheadercolwidths=1",
    "maxcolwidths=6, maxheadercolwidths=3", "maxcolwidths=4, disable_numparse=True",
    "maxcolwidths=4, disable_numparse=[0]", "maxcolwidths=4, disable_numparse=[5]",
    "maxcolwidths=5, showindex=True", "maxcolwidths=[1, 4], showindex='always'",
    "maxcolwidths=7, tablefmt='grid'", "maxcolwidths=4, tablefmt='pipe'",
    "maxcolwidths=5, tablefmt='html'", "maxcolwidths=6, tablefmt='plain'",
    "maxheadercolwidths=3, tablefmt='fancy_grid'", "maxcolwidths=4, tablefmt='pretty'",
    "maxcolwidths=8, tablefmt='rst'", "maxcolwidths={'a': 1}",
]


def wrap_table(rng):
    ncols = rng.choice([1, 2, 2, 3, 4])
    nrows = rng.choice([0, 1, 1, 2, 3, 4])
    pool = WRAP_STRINGS if rng.random() < 0.6 else WRAP_VALUES
    rows = [[rng.choice(pool) for _ in range(rng.choice([ncols, ncols, ncols, max(1, ncols - 1), ncols + 1]))]
            for _ in range(nrows)]
    headers = [rng.choice(["h", "name", "long header text", "a-b-c", "x" * 9, "",
                           "two words", "日本 語", "12", "True"]) for _ in range(rng.choice([ncols, ncols, ncols + 1]))]
    return rows, headers


def value(rng, kind):
    if kind == "num":
        return rng.choice(NUMBERS + NUMSTRS + [None])
    if kind == "int":
        return rng.choice([0, 1, -5, 1234, 1000000, "12", "-7", "1000", None])
    if kind == "str":
        return rng.choice(STRINGS)
    return rng.choice(STRINGS + NUMBERS + OTHERS + NUMSTRS)


def table(rng):
    ncols = rng.choice([1, 1, 2, 2, 3, 3, 4])
    nrows = rng.choice([0, 1, 2, 2, 3, 3, 4, 5])
    kinds = [rng.choice(["num", "int", "str", "any", "any"]) for _ in range(ncols)]
    rows = [[value(rng, k) for k in kinds] for _ in range(nrows)]
    headers = [rng.choice(["h", "name", "value", "ip", "", "description", "日本",
                           "two\nlines", "a b", "x" * 12]) for _ in range(ncols)]
    return rows, headers


def run(rows, headers, attrs):
    fa = get_attributes("format_attributes({})".format(attrs))[0]
    try:
        out = tabulate(rows, headers=headers, *fa["args"], **fa["kwargs"])
        return {"expected": str(out)}
    except Exception as e:  # noqa: BLE001
        return {"error": type(e).__name__}


def main():
    rng = random.Random(int(os.environ.get("GOLDEN_SEED", "102255")))
    cases = []
    # Fixed cases: the issues' examples and an empty table.
    fixed = [
        ([[1], [2]], ["v"], ""),
        ([["vic-mel-core1", "10.145.1.9"], ["qld-bri-core1", "192.168.101.1"]],
         ["description", "peer"], "tablefmt='fancy_grid'"),
        ([], [], ""),
        ([], ["a", "b"], ""),
        ([], ["a", "b"], "tablefmt='html'"),
        ([], ["a", "b"], "tablefmt='pipe'"),
        ([[{"ip": "1.1.1.1"}]], ["peer"], ""),
    ]
    for rows, headers, attrs in fixed:
        cases.append({"rows": rows, "headers": headers, "attrs": attrs, **run(rows, headers, attrs)})
    # Every format with plain data, with line breaks, and with numbers.
    for fmt in FORMATS:
        for _ in range(6):
            rows, headers = table(rng)
            attrs = "tablefmt='{}'".format(fmt)
            cases.append({"rows": rows, "headers": headers, "attrs": attrs, **run(rows, headers, attrs)})
    # Random formats and keyword arguments.
    for _ in range(int(os.environ.get("GOLDEN_RANDOM", "900"))):
        rows, headers = table(rng)
        parts = []
        if rng.random() < 0.8:
            parts.append("tablefmt='{}'".format(rng.choice(FORMATS)))
        for _ in range(rng.choice([0, 1, 1, 2])):
            kw = rng.choice(KWARGS)
            keys = {p.split("=")[0] for p in ", ".join(parts).split(", ")}
            if kw and not keys & {p.split("=")[0] for p in kw.split(", ")}:
                parts.append(kw)
        # A positional argument goes first.
        parts.sort(key=lambda p: "=" in p)
        attrs = ", ".join(parts)
        cases.append({"rows": rows, "headers": headers, "attrs": attrs, **run(rows, headers, attrs)})
    # Text wrapping (#270), with its own generator so the cases above
    # stay as they were.
    wrng = random.Random(int(os.environ.get("GOLDEN_WRAP_SEED", "270")))
    wrap_fixed = [
        ([["one two three"]], ["v"], "maxcolwidths=6"),
        ([["Look, goof-ball -- use the -b option!", "x"]], ["a", "b"], "maxcolwidths=[5, None]"),
        ([["a"]], ["long header text"], "maxheadercolwidths=4"),
        ([], ["a"], "maxcolwidths=3"),
    ]
    for rows, headers, attrs in wrap_fixed:
        cases.append({"rows": rows, "headers": headers, "attrs": attrs, **run(rows, headers, attrs)})
    for _ in range(int(os.environ.get("GOLDEN_WRAP_RANDOM", "500"))):
        rows, headers = wrap_table(wrng)
        attrs = wrng.choice(WRAP_KWARGS)
        cases.append({"rows": rows, "headers": headers, "attrs": attrs, **run(rows, headers, attrs)})
    with open(os.environ.get("GOLDEN_OUT", os.path.join(HERE, "golden.json")), "w", encoding="utf-8") as f:
        json.dump(cases, f, ensure_ascii=False, indent=0)
        f.write("\n")
    print(len(cases), "cases,", sum("error" in c for c in cases), "errors")


if __name__ == "__main__":
    main()
