"""Writes float powers and Python's results for expr_pow_test.go.

Usage: python -I powcases.py SEED N > pow_cases.txt

Each line is "x y result" (repr floats), with result ERR for an
OverflowError or ZeroDivisionError. Python's ** of floats calls the C
library's pow, so the file records this platform's results.
"""
import math
import random
import sys

random.seed(int(sys.argv[1]))
for _ in range(int(sys.argv[2])):
    k = random.random()
    if k < 0.25:
        x, y = random.uniform(0, 100), float(random.randint(-40, 40))
    elif k < 0.4:
        x, y = float(random.randint(1, 50)), float(random.randint(-30, 30))
    elif k < 0.6:
        x, y = random.uniform(0, 10), random.uniform(-10, 10)
    elif k < 0.7:
        x = float(random.randint(1, 100))
        y = random.choice([0.5, -0.5, 1 / 3, 0.25, 1.5, 2.5, -1.5, 0.1, 2.0, 3.0, -1.0, -2.0])
    elif k < 0.8:
        x, y = math.exp(random.uniform(-740, 709)), random.uniform(-3, 3)
    elif k < 0.9:
        x = random.choice([0.1, 0.2, 0.28, 0.5, 1.5, 2, 10, 15, 1e-5, 7.0])
        y = float(random.randint(-330, 330))
    else:
        x, y = 1 + random.uniform(-1e-6, 1e-6), random.uniform(-1e9, 1e9)
    if random.random() < 0.1:
        x, y = -x, float(round(y))
    try:
        r = x**y
    except (OverflowError, ZeroDivisionError):
        r = "ERR"
    if isinstance(r, complex):
        continue
    print(repr(x), repr(y), r if r == "ERR" else repr(r))
