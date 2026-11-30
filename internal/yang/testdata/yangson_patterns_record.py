"""Records what yangson does with the patterns of yangson_patterns.json
(TestYangsonPatterns): python -I yangson_patterns_record.py

For each pattern, yangson's constraint.Pattern either raises (the last
line of the traceback) or compiles it, and then the result lists whether
each string matches."""
import json
import os
import traceback

from yangson.constraint import Pattern

here = os.path.dirname(os.path.abspath(__file__))
req = json.load(open(os.path.join(here, "yangson_patterns.json"), encoding="utf-8"))
out = []
for p in req["patterns"]:
    try:
        pat = Pattern(p)
    except Exception:
        out.append({"pattern": p, "error": traceback.format_exc().strip().splitlines()[-1]})
        continue
    out.append({"pattern": p, "matches": "".join(
        "1" if pat.regex.match(s) is not None else "0" for s in req["strings"])})
with open(os.path.join(here, "yangson_patterns_expected.json"), "w", encoding="utf-8") as f:
    json.dump(out, f, ensure_ascii=False, indent=1)
    f.write("\n")
