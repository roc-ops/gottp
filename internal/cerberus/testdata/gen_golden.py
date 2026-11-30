#!/usr/bin/env python3
"""Write golden.json: Cerberus 1.3.8's verdicts and errors, for cerberus_test.go.

Each case is a random schema, document and allow_unknown, written as Python
literals (gottp reads them with its <vars> literal parser), validated as
Python TTP 0.10.1 validates: a Validator whose allow_unknown is set, then
validate(document=..., schema=...). "result" is {"valid", "errors"} (the
Validator.errors dict, int keys written as their digits), or {"exc",
"errors"} for a SchemaError with its errors dict, or {"exc", "msg"} for any
other exception.

A schema's dicts keep the random order they were built in: gottp's <vars>
loader keeps a dict's written order for Cerberus (variable.KeyOrder). A
document's dicts have their keys sorted, as gottp's records give them, so
that everything Cerberus does in document order happens in the same order
in gottp. A schema gottp rejects for its order (a rename chain, cerberus.
OrderError) is skipped by the test.
No tuples are written: gottp's <vars> read a tuple as a list.

Run with the venv that has Cerberus 1.3.8:

  /tmp/gottp-ttpsuite-venv/bin/python -I internal/cerberus/testdata/gen_golden.py

With --seed N --count M --out - it writes M cases from seed N to stdout,
which TestFuzzAgainstCerberus runs with a random seed.
"""
import argparse
import json
import os
import random
import sys
import warnings

import cerberus
from cerberus import SchemaError, Validator

assert cerberus.__version__ == "1.3.8", cerberus.__version__
warnings.simplefilter("ignore")

HERE = os.path.dirname(os.path.abspath(__file__))

FIELDS = ["a", "b", "c", "d", "x"]
STRINGS = ["", "a", "abc", "x", "y", "Gi1", "3.3.3.3", "1.2.3.4", "ab c", "A1", "dict"]
INTS = [0, 1, 2, 3, 5, -1, 200, 300]
FLOATS = [0.5, 2.0, -1.5, 250.5]
TYPES = ["string", "integer", "float", "number", "boolean", "dict", "list",
         "container", "binary", "date", "datetime", "set"]
REGEXES = ["a.*", "^[0-9]+$", r"\d+", "x|y", "(?i)A.*", "", "[a-c]+", ".*Gi.*", "ab c$",
           r"\w", "a", "."]


def sd(d):
    """A dict with its keys sorted, deeply."""
    if isinstance(d, dict):
        return {k: sd(d[k]) for k in sorted(d, key=lambda k: (not isinstance(k, str), str(k)))}
    if isinstance(d, list):
        return [sd(x) for x in d]
    return d


class Gen:
    def __init__(self, rnd):
        self.r = rnd

    def chance(self, p):
        return self.r.random() < p

    def pick(self, xs):
        return self.r.choice(xs)

    def scalar(self):
        k = self.r.random()
        if k < 0.45:
            return self.pick(STRINGS)
        if k < 0.7:
            return self.pick(INTS)
        if k < 0.8:
            return self.pick(FLOATS)
        if k < 0.92:
            return self.pick([True, False])
        return None

    def value(self, depth=0):
        k = self.r.random()
        if depth < 2 and k < 0.15:
            return [self.value(depth + 1) for _ in range(self.r.randint(0, 3))]
        if depth < 2 and k < 0.27:
            return {self.pick(FIELDS): self.value(depth + 1) for _ in range(self.r.randint(0, 3))}
        return self.scalar()

    def typed(self, t, depth):
        if t == "string":
            return self.pick(STRINGS)
        if t == "integer":
            return self.pick(INTS + [True])
        if t in ("float", "number"):
            return self.pick(FLOATS + INTS)
        if t == "boolean":
            return self.pick([True, False])
        if t == "dict":
            return {self.pick(FIELDS): self.value(depth + 1) for _ in range(self.r.randint(0, 3))}
        if t in ("list", "container"):
            return [self.value(depth + 1) for _ in range(self.r.randint(0, 3))]
        return self.value(depth)

    def types(self):
        if self.chance(0.03):
            return self.pick(["foo", 5, ["string", "nosuch"]])
        if self.chance(0.25):
            return self.r.sample(TYPES, 2)
        return self.pick(TYPES)

    def rules(self, depth, nrules=None):
        """A rules set: rule -> constraint."""
        rules = {}
        n = self.r.randint(0, 3) if nrules is None else nrules
        for _ in range(n):
            name, c = self.rule(depth)
            rules[name] = c
        return rules

    def schema(self, depth):
        return {f: self.rules(depth) for f in self.r.sample(FIELDS, self.r.randint(1, 3))}

    def rule(self, depth):
        r = self.r
        names = ["type", "type", "required", "required", "nullable", "empty", "readonly", "allowed",
                 "forbidden", "regex", "min", "max", "minlength", "maxlength", "contains",
                 "dependencies", "excludes", "default", "rename", "meta", "require_all"]
        if depth < 2:
            names += ["schema", "schema", "items", "keysrules", "valuesrules", "anyof", "allof", "oneof",
                      "noneof", "anyof_type", "oneof_regex", "allow_unknown", "purge_unknown"]
        if self.chance(0.03):
            names += ["check_with", "coerce", "default_setter", "rename_handler", "keyschema",
                      "valueschema", "validator", "foo", "max length"]
        name = self.pick(names)
        bad = self.chance(0.04)
        if name == "type":
            return name, self.types()
        if name in ("required", "nullable", "empty", "readonly", "require_all", "purge_unknown"):
            return name, (1 if bad else self.pick([True, False]))
        if name in ("allowed", "forbidden"):
            if bad:
                return name, self.pick(["abc", 5])
            vals = [self.scalar() for _ in range(r.randint(1, 3))]
            if name == "allowed" and self.chance(0.1):
                return name, {self.pick(STRINGS): 1}
            return name, vals
        if name == "regex":
            return name, (self.pick(["[", 5]) if bad else self.pick(REGEXES))
        if name in ("min", "max"):
            return name, (None if bad else self.pick(INTS + FLOATS + STRINGS[:4] + [[1, 2]]))
        if name in ("minlength", "maxlength"):
            return name, ("2" if bad else r.randint(0, 3))
        if name == "contains":
            if self.chance(0.5):
                return name, self.scalar()
            return name, [self.scalar() for _ in range(r.randint(1, 2))]
        if name == "dependencies":
            k = r.random()
            if k < 0.35:
                return name, self.pick(FIELDS + ["^a", "a.b", "^^a"])
            if k < 0.65:
                return name, r.sample(FIELDS, r.randint(1, 2))
            if bad:
                return name, [[1]]
            return name, {self.pick(FIELDS + ["a.b"]): (self.scalar() if self.chance(0.3) else
                                                      [self.scalar() for _ in range(2)])
                          for _ in range(r.randint(1, 2))}
        if name == "excludes":
            return name, (self.pick(FIELDS) if self.chance(0.5) else r.sample(FIELDS, 2))
        if name == "default":
            return name, self.value(1)
        if name == "rename":
            return name, ([1] if bad else self.pick(FIELDS + ["new"]))
        if name == "meta":
            return name, self.value(1)
        if name == "schema":
            if bad:
                return name, self.pick(["nosuch", 5])
            if self.chance(0.5):
                return name, self.schema(depth + 1)
            return name, self.rules(depth + 1, r.randint(1, 2))
        if name == "items":
            return name, [self.rules(depth + 1, r.randint(0, 2)) for _ in range(r.randint(1, 3))]
        if name in ("keysrules", "valuesrules", "keyschema", "valueschema"):
            if bad:
                return name, "nosuch"
            return name, self.rules(depth + 1, r.randint(1, 2))
        if name in ("anyof", "allof", "oneof", "noneof"):
            if bad:
                return name, self.pick(["string", ["string"], [{"foo": 1}]])
            return name, [self.rules(depth + 1, r.randint(1, 2)) for _ in range(r.randint(1, 3))]
        if name == "anyof_type":
            return name, r.sample(TYPES[:7], 2)
        if name == "oneof_regex":
            return name, r.sample(REGEXES, 2)
        if name == "allow_unknown":
            if self.chance(0.5):
                return name, self.pick([True, False])
            return name, self.rules(depth + 1, 1)
        if name in ("check_with", "coerce", "rename_handler"):
            return name, self.pick(["foo", [], ["foo"]])
        if name == "default_setter":
            return name, "foo"
        if name in ("validator", "foo", "max length"):
            return name, self.pick([True, "x", 1])
        raise AssertionError(name)

    def document(self, schema, depth=0):
        doc = {}
        if not isinstance(schema, dict):
            return doc
        for f, rules in schema.items():
            if self.chance(0.2):
                continue
            doc[f] = self.field_value(rules, depth)
        if self.chance(0.3):
            doc[self.pick(FIELDS + ["z"])] = self.value(depth + 1)
        return sd(doc)

    def field_value(self, rules, depth):
        if not isinstance(rules, dict) or self.chance(0.15):
            return self.value(depth)
        t = rules.get("type")
        if isinstance(t, list) and t:
            t = self.pick(t)
        sub = rules.get("schema")
        if isinstance(sub, dict) and depth < 3 and self.chance(0.8):
            if t == "list" or (t is None and self.chance(0.5)):
                return [self.field_value(sub, depth + 1) for _ in range(self.r.randint(0, 3))]
            if all(isinstance(x, dict) for x in sub.values()):
                return self.document(sub, depth + 1)
        if "items" in rules and isinstance(rules["items"], list) and self.chance(0.7):
            return [self.field_value(x, depth + 1) for x in rules["items"]]
        if "allowed" in rules and isinstance(rules["allowed"], list) and self.chance(0.4):
            return self.pick(rules["allowed"])
        if isinstance(t, str):
            return self.typed(t, depth)
        return self.value(depth)


def jsonable(x):
    if isinstance(x, dict):
        out = {}
        for k, v in x.items():
            if isinstance(k, str):
                key = k
            elif isinstance(k, int) and not isinstance(k, bool):
                key = str(k)
            else:
                key = repr(k)
            out[key] = jsonable(v)
        return out
    if isinstance(x, (list, tuple)):
        return [jsonable(v) for v in x]
    return x


def run(schema, doc, allow_unknown):
    Validator.clear_caches()
    v = Validator()
    try:
        v.allow_unknown = allow_unknown
        ok = v.validate(document=doc, schema=schema)
        return {"valid": ok, "errors": jsonable(v.errors)}
    except SchemaError as e:
        arg = e.args[0] if e.args else ""
        if isinstance(arg, dict):
            return {"exc": "SchemaError", "errors": jsonable(arg)}
        return {"exc": "SchemaError", "msg": str(arg)}
    except Exception as e:  # noqa: BLE001
        return {"exc": type(e).__name__, "msg": str(e)}


FIXED = [
    # TTP's documented examples and test-suite schemas.
    ({"description": {"required": True, "type": "string"}}, {"interface": "Lo0"}, True),
    ({"description": {"required": True, "type": "string"}}, {"interface": "Lo1", "description": "d"}, True),
    ({"ntp_peers": {"type": "list", "schema": {"type": "dict", "schema": {
        "peer": {"type": "string", "allowed": ["1.2.3.4", "1.2.3.5"]}}}}},
     {"ntp_peers": [{"peer": "1.2.3.4"}, {"peer": "3.3.3.3"}]}, True),
    ({"interface": {"regex": ".*Gigabit.*"}, "vrf": {"allowed": ["Data", "Management"]},
      "description": {"regex": ".*Customer.*"}, "vid": {"min": 200, "max": 300}},
     {"interface": "GigabitEthernet1/3.321", "description": "Customer #151678", "vid": 321, "vrf": "Voice"}, True),
    ({"a": {"type": "integer"}}, {"a": "x", "b": 1}, False),
    ({"a": {"schema": {"type": "string"}}}, {"a": {"type": "x"}}, True),
    ({"a": {"schema": {"type": "string"}}}, {"a": {"b": 1}}, True),
    ({"a": {"type": "list", "schema": {"type": "string"}}}, {"a": {"x": 1}}, True),
    ({"a": {"anyof": [{"type": "string"}, {"type": "integer", "min": 5}]}}, {"a": 2.5}, True),
    ({"a": {"oneof": [{"schema": {"b": {"type": "string"}}}, {"schema": {"b": {"type": "integer"}}}]}},
     {"a": {"b": 1.5}}, True),
    ({"a": {"dependencies": ["b", "c"]}}, {"a": 1}, True),
    ({"a": {"dependencies": ["b", "c", "d"]}}, {"a": 1}, True),
    ({"a": {"excludes": "b", "required": True}, "b": {"excludes": "a", "required": True}}, {}, True),
    ({"a": {"keysrules": {"type": "string", "regex": "[a-z]+"}}}, {"a": {"A": 1, "b": 2}}, True),
    ({"a": {"valuesrules": {"type": "integer"}}}, {"a": {"x": "1", "y": 2}}, True),
    ({"a": {"items": [{"type": "string"}, {"type": "integer"}]}}, {"a": ["x", "y"]}, True),
    ({"a": {"items": [{"type": "string"}]}}, {"a": ["x", "y"]}, True),
    ({"a": {"type": "foo"}}, {"a": 1}, True),
    ({"a": {"coerce": "int"}}, {"a": "1"}, True),
    ({"a": {"check_with": "foo"}}, {"a": "1"}, True),
    ({"a": {"anyof_type": ["string", "integer"]}}, {"a": 1.5}, True),
    ({"a": {"readonly": True, "type": "string"}}, {"a": 1}, True),
    ({"a": {"schema": {"b": {"readonly": True, "type": "string"}}}}, {"a": {"b": 1}}, True),
    ({"a": {"default": 5, "type": "string"}}, {}, True),
    ({"a": {"rename": "b"}, "b": {"type": "string"}}, {"a": 1}, True),
    ({"a": {"allowed": [1, 2]}}, {"a": True}, True),
    ({"a": {"forbidden": ["x"]}}, {"a": ["x", "y"]}, True),
    ({"a": {"contains": "x"}}, {"a": "xyz"}, True),
    ({"a": {"contains": ["x"]}}, {"a": [{"b": 1}]}, True),
    ({"a": {"required": True}}, "notadict", True),
    ([["a", {"type": "string"}]], {"a": 1}, True),
    ("abc", {"a": 1}, True),
    ({"a": 5}, {"a": 1}, True),
    ({"a": {"type": "string"}}, {"a": 1}, "False"),
    ({"a": {"type": "string"}}, {"a": 1, "b": 2}, {"type": "integer"}),
    ({"a": {"allow_unknown": {"type": "integer"}, "schema": {}}}, {"a": {"x": "y"}}, False),
    ({"a": {"allowed": [[1, 2]]}}, {"a": 1}, True),
    ({"a": {"regex": "["}}, {"a": "x"}, True),
    ({"a": {"min": 5}}, {"a": "x"}, True),
    ({"a": {"max": "b"}}, {"a": "c"}, True),
    ({"a": {"nullable": True, "type": "string"}}, {"a": None}, True),
    ({"a": {"type": "string"}}, {"a": None}, True),
    ({"a": {"empty": False, "minlength": 2}}, {"a": ""}, True),
    ({"a": {"keyschema": {"type": "string"}}}, {"a": {"b": 1}}, True),
    ({"a": {"keyschema": {"type": "string"}, "keysrules": {"type": "string"}}}, {"a": {"b": 1}}, True),
]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--seed", type=int, default=1)
    ap.add_argument("--count", type=int, default=2000)
    ap.add_argument("--out", default=os.path.join(HERE, "golden.json"))
    a = ap.parse_args()

    g = Gen(random.Random(a.seed))
    cases = []
    inputs = [] if a.out == "-" else list(FIXED)
    for _ in range(a.count):
        schema = g.schema(0)
        doc = g.document(schema)
        # allow_unknown is a call argument, which gottp reads as a map:
        # its dicts' keys are sorted.
        au = g.pick([True, True, False]) if not g.chance(0.05) else sd(g.rules(1, 1))
        inputs.append((schema, doc, au))
    for schema, doc, au in inputs:
        # repr() before validating: Cerberus expands the schema in place.
        case = {"schema": repr(schema), "doc": repr(doc), "allow_unknown": repr(au)}
        case["result"] = run(schema, doc, au)
        cases.append(case)
    text = json.dumps(cases, indent=1, ensure_ascii=False) + "\n"
    if a.out == "-":
        sys.stdout.write(text)
    else:
        with open(a.out, "w", encoding="utf-8") as f:
            f.write(text)
        print("wrote %d cases to %s" % (len(cases), a.out))


if __name__ == "__main__":
    main()
