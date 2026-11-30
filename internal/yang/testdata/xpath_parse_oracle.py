"""yangson oracle for gottp's XPath parser (TestParseXPathOracle).

    python -I xpath_parse_oracle.py < expressions.json

For each expression (a JSON list of strings) it prints one line: "ok" when
yangson's XPathParser parses the whole expression, as a when or must
statement's argument, else "error". Prefixes are t-ys's
(testdata/yangson)."""
import json
import os
import sys

from yangson import DataModel
from yangson.schemadata import SchemaContext
from yangson.xpathparser import XPathParser

d = os.path.join(os.path.dirname(os.path.abspath(__file__)), "yangson")
dm = DataModel(yltxt=open(os.path.join(d, "t-ys-lib.json")).read(), mod_path=[d])
sctx = SchemaContext(dm.schema_data, "t-ys", ("t-ys", "2024-01-01"))
for e in json.load(sys.stdin):
    try:
        p = XPathParser(e, sctx)
        p.parse()
        print("ok" if p.at_end() else "error")
    except Exception:
        print("error")
