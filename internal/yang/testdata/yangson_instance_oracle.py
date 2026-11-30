"""yangson oracle for validate_yangson's port (TestYangsonInstanceOracle).

    python -I yangson_instance_oracle.py < request.json

request.json is {"dir": MODDIR, "library": TEXT or null, "cases": [{"data":
..., "scope": "all", "ctype": "all", "xml": bool}]}. With no library, the
library is Python TTP's _make_library of the directory. For each case it
prints one JSON line: {"valid": true, "xml": ...} or {"valid": false,
"error": the last line of the traceback}."""
import json
import sys
import traceback

from yangson import DataModel
from yangson.enumerations import ContentType, ValidationScope
from xml.etree import ElementTree as ET

req = json.load(sys.stdin)
lib = req.get("library")
try:
    if lib is None:
        from ttp.output import validate_yangson as vy
        vy.modmap.clear()
        vy.submodmap.clear()
        lib = vy._make_library(req["dir"])
    dm = DataModel(yltxt=lib, mod_path=[req["dir"]])
except Exception:
    print(json.dumps({"model": traceback.format_exc().strip().splitlines()[-1]}))
    sys.exit(0)
for c in req["cases"]:
    try:
        inst = dm.from_raw(c["data"])
        inst.validate(scope=ValidationScope[c.get("scope", "all")], ctype=ContentType[c.get("ctype", "all")])
        out = {"valid": True}
        if c.get("xml"):
            out["xml"] = ET.tostring(inst.to_xml(), encoding="unicode")
        print(json.dumps(out))
    except Exception:
        print(json.dumps({"valid": False, "error": traceback.format_exc().strip().splitlines()[-1]}))
