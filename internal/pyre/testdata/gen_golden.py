#!/usr/bin/env python3
"""Write golden.json: what Python 3.12's re does, for parity_test.go.

Three kinds of cases (#215, #216, #225):

- "fold": a case-insensitive pattern and the characters of "pool" it
  matches ("m"), or when it matches most, the ones it doesn't ("x"). Every
  character with a case is tried as (?i)c, (?i)[^c] and (?ai)c, and random
  classes of literals, ranges and categories under (?i) and (?ai).
- "find": a pattern, a text and re.finditer's spans and groups, for word
  boundaries on Unicode text and for patterns that can match empty.
- "sub": re.subn(pattern, repl, text, count): the text and the count.

A pattern Python rejects has "error": true.

Run with Python 3.12:

  /tmp/gottp-venv/bin/python -I internal/pyre/testdata/gen_golden.py

parity_test.go runs it again with --seed and --scale for a larger random
set when GOTTP_PYTHON is set (--out - writes to stdout).
"""
import argparse
import json
import os
import random
import re
import sys
import warnings

if sys.version_info[:2] != (3, 12):
    sys.exit("run with Python 3.12, whose re module gottp follows")
warnings.simplefilter("ignore")

ap = argparse.ArgumentParser()
ap.add_argument("--seed", type=int, default=151)
ap.add_argument("--scale", type=int, default=1)
ap.add_argument("--out", default=os.path.join(os.path.dirname(os.path.abspath(__file__)), "golden.json"))
args = ap.parse_args()
rnd = random.Random(args.seed)


def cased(c):
    return c.lower() != c or c.upper() != c or c.casefold() != c or c.swapcase() != c


POOL_CHARS = sorted(
    {chr(i) for i in range(0x110000) if not 0xD800 <= i <= 0xDFFF and cased(chr(i))}
    | {chr(i) for i in range(0x80)}
    | set("\u0345\u00b5\u00df\u1e9e\u0130\u0131\u017f\u212a\u212b\u2126\u03c2\u1fbe"
          "\u00aa\u00ba\u02b0\u2160\u24b6\u0660\u00b2\u00a0\u3000\u0085\U0001f600")
)
POOL = "".join(POOL_CHARS)
CASED = [c for c in POOL_CHARS if cased(c)]


def esc(c):
    if c.isalnum() and ord(c) < 0x80:
        return c
    return "\\U%08x" % ord(c)


fold = []


LEADING_FLAGS = re.compile(r"(?:\(\?[aiLmsux]+\))*")
GUARDED_POOL = "".join("\x00" + c for c in POOL_CHARS)
pybug = []


def add_fold(pattern):
    try:
        rx = re.compile(pattern)
    except re.error:
        fold.append({"p": pattern, "error": True})
        return
    # re.search skips ahead with a set of first characters that ignores a
    # scoped (?a:...) for a category ((?a:[\D]) never finds "\u0660",
    # though it matches it), so each character is searched for after a
    # NUL: the regex engine's own answer.
    n = LEADING_FLAGS.match(pattern).end()
    guarded = re.compile(pattern[:n] + "\x00(" + pattern[n:] + ")")
    got = "".join(guarded.findall(GUARDED_POOL))
    if got != "".join(rx.findall(POOL)):
        pybug.append(pattern)
    if len(got) > len(POOL) // 2:
        hit = set(got)
        fold.append({"p": pattern, "x": "".join(c for c in POOL_CHARS if c not in hit)})
    else:
        fold.append({"p": pattern, "m": got})


for c in CASED:
    add_fold("(?i)" + esc(c))
    add_fold("(?i)[^" + esc(c) + "]")
    add_fold("(?ai)" + esc(c))
    add_fold("(?i)[" + esc(c) + "0]")

CATS = ["\\d", "\\D", "\\s", "\\S", "\\w", "\\W"]
FIXED_RANGES = ["a-z", "A-Z", "0-9", "\\x00-\\x7f", "\\x80-\\uffff", "\\u0100-\\U0001ffff",
                "\\x00-\\U0010ffff", "\\U00010000-\\U0001ffff", "h-j", "H-J", "j-t", "\\u0130-\\u0131"]


WRAPS = ["(?i)B", "(?i)B", "(?ai)B", "(?iu)B", "(?a)(?i)B", "(?i)(?a)B", "(?i:B)", "(?ai:B)", "(?i)(?a:B)",
         "(?a)(?u:(?i:B))", "(?ai)(?-i:B)", "(?i)(?-i:B)", "(?i)(?:B)"]


def item():
    k = rnd.random()
    if k < 0.3:
        return esc(rnd.choice(CASED))
    if k < 0.5:
        a, b = sorted((rnd.choice(POOL_CHARS), rnd.choice(POOL_CHARS)))
        return esc(a) + "-" + esc(b)
    if k < 0.7:
        return rnd.choice(CATS)
    if k < 0.9:
        return rnd.choice(FIXED_RANGES)
    return rnd.choice("ikKsSß") if rnd.random() < 0.5 else esc(rnd.choice("\u0130\u0131\u017f\u212a\u1e9e\u0345\u03b9"))


for _ in range(400 * args.scale):
    items = "".join(item() for _ in range(rnd.randint(1, 3)))
    neg = rnd.random() < 0.5
    body = "[" + ("^" if neg else "") + items + "]"
    wrap = rnd.choice(WRAPS)
    add_fold(wrap.replace("B", body))
for cat in CATS:
    for flags in ["(?i)", "(?ai)"]:
        add_fold(flags + cat)
        add_fold(flags + "[" + cat + "]")
        add_fold(flags + "[" + cat + "a]")

find = []
sub = []

WORD_ALPHA = ["a", "x", "_", "1", " ", "-", "\n", "é", "日", "١", "²", "ß", "\u212a", "\u0301", "\u0345", "Ⅷ", "\u00a0", "🙂"]
WORD_PATTERNS = [
    "\\b", "\\B", "\\b\\w+\\b", "\\B\\w", "\\w\\B", "\\b.", ".\\b", "\\b\\w", "\\w\\b", "(\\w+)\\b", "\\b(\\W+)",
    "(?a)\\b", "(?a)\\B", "(?a)\\b\\w+", "(?a:\\b)\\w", "\\b(?a:\\b)", "(?u)\\b\\w+\\b", "x\\b", "\\bx",
    "\\B.\\B", "\\b|x", "\\b\\B", "(?a)\\b\\w+\\b", "\\w+\\b(?a:\\B)", "\\b\\d+\\b", "(?i)\\bé", "\\b$", "^\\b",
]
EMPTY_ALPHA = ["a", "b", "x", " ", "\n", "é", "_"]
EMPTY_PATTERNS = [
    "x*", "x?", "a|", "|a", "a*?", "(a*)", "(?:)", "()", "(a)|b*", "\\s*", "x*|b", "b|x*", "a?b?",
    "$", "^", "(?m)^", "(?m)$", "\\Z", "\\A", "$|\\n", "\\n|$", "a*$", "\\n?$", "(?:a|$)", "$\\n?",
    "\\b", "\\B", "(?=a)", "(?<=a)", "(?!a)", "a{0}", "(?:x|)*", "\\w*", "[^a]*", "(?s).?",
]


def run_find(pattern, text):
    try:
        rx = re.compile(pattern)
    except re.error:
        find.append({"p": pattern, "s": text, "error": True})
        return
    ms = [[list(m.span()), [None if m.span(i)[0] < 0 else list(m.span(i)) for i in range(1, rx.groups + 1)]]
          for m in rx.finditer(text)]
    find.append({"p": pattern, "s": text, "m": ms})


def run_sub(pattern, repl, text, count):
    try:
        out, n = re.subn(pattern, repl, text, count=count)
    except re.error:
        sub.append({"p": pattern, "r": repl, "s": text, "c": count, "error": True})
        return
    sub.append({"p": pattern, "r": repl, "s": text, "c": count, "out": out, "n": n})


def rand_text(alpha, n):
    return "".join(rnd.choice(alpha) for _ in range(rnd.randint(0, n)))


for p in WORD_PATTERNS:
    texts = {"", "a", "é", " é ", "été x", "x日本 a"} | {rand_text(WORD_ALPHA, 6) for _ in range(12 * args.scale)}
    for t in sorted(texts):
        run_find(p, t)
        run_sub(p, "<\\g<0>>", t, 0)
for p in EMPTY_PATTERNS:
    texts = {"", "a", "abxd", "a\n", "\n", "xx", "ab\n"} | {rand_text(EMPTY_ALPHA, 6) for _ in range(12 * args.scale)}
    for t in sorted(texts):
        run_find(p, t)
        for c in (0, 1, 2):
            run_sub(p, "-", t, c)
        run_sub(p, "<\\g<0>>", t, 0)

# Random patterns of atoms that may match empty, and of word boundaries.
ATOMS = ["a", "b", "x*", "\\b", "\\B", "$", "^", "(a|)", "(?:x|)", "\\w", ".", "é", "\\s?", "(?m)$", "a+?",
         "\\W*", "(?a:\\b)", "[ab]*", "(?i)é", "\\n"]
for _ in range(300 * args.scale):
    atoms = [rnd.choice(ATOMS) for _ in range(rnd.randint(1, 3))]
    p = "".join(a for a in atoms if not a.startswith("(?m)") and not a.startswith("(?i)"))
    if any(a.startswith("(?m)") for a in atoms):
        p = "(?m)" + p
    if any(a.startswith("(?i)") for a in atoms):
        p = "(?i)" + p
    if rnd.random() < 0.3:
        p = p + "|" + rnd.choice(ATOMS).replace("(?m)", "").replace("(?i)", "")
    t = rand_text(EMPTY_ALPHA + ["日", "1"], 7)
    run_find(p, t)
    run_sub(p, "<\\g<0>>", t, rnd.choice([0, 0, 1, 2]))

out = {"python": "%d.%d.%d" % sys.version_info[:3], "seed": args.seed, "pool": POOL, "fold": fold,
       "find": find, "sub": sub}
text = json.dumps(out, ensure_ascii=False, separators=(",", ":"))
if args.out == "-":
    sys.stdout.write(text)
else:
    with open(args.out, "w", encoding="utf-8") as f:
        f.write(text)
        f.write("\n")
    print("wrote %s: %d fold, %d find, %d sub" % (args.out, len(fold), len(find), len(sub)), file=sys.stderr)
if pybug:
    print("%d fold patterns re.search finds differently from the regex engine, such as %r" % (len(pybug), pybug[0]),
          file=sys.stderr)
