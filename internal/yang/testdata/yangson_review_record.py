"""Records yangson's verdicts for the cases of testdata/yangson-review
(TestYangsonReviewCases):

    python -I yangson_review_record.py DIR...

Each DIR holds YANG modules, an optional library.json (else the library is
Python TTP's _make_library of DIR) and cases.tsv: one case a line, the JSON
instance, the validation scope and the content type, separated by tabs. The
script writes yangson 1.6.7's outcome as a fourth column, a JSON string:
"valid", or the last line of the traceback. Objects are validated with
their members in name order, as gottp's results hold them."""
import json
import sys
import traceback

from yangson import DataModel
from yangson.enumerations import ContentType, ValidationScope


def last_line():
    return traceback.format_exc().strip().splitlines()[-1]


for d in sys.argv[1:]:
    try:
        lib = open(d + "/library.json", encoding="utf-8").read()
    except FileNotFoundError:
        from ttp.output import validate_yangson as vy
        vy.modmap.clear()
        vy.submodmap.clear()
        lib = vy._make_library(d)
    dm = DataModel(yltxt=lib, mod_path=[d])
    out = []
    for line in open(d + "/cases.tsv", encoding="utf-8"):
        line = line.rstrip("\n")
        if not line:
            continue
        data, scope, ctype = line.split("\t")[:3]
        try:
            inst = dm.from_raw(json.loads(data, object_pairs_hook=lambda p: dict(sorted(dict(p).items()))))
            inst.validate(scope=ValidationScope[scope], ctype=ContentType[ctype])
            want = "valid"
        except Exception:
            want = last_line()
        out.append("\t".join([data, scope, ctype, json.dumps(want, ensure_ascii=False)]))
    with open(d + "/cases.tsv", "w", encoding="utf-8") as f:
        f.write("\n".join(out) + "\n")
