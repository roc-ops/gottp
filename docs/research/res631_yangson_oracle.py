"""yangson 1.6.7 oracle for the #631 research harness.

    RES631_OUT=/tmp/res631-out RES631_DIR=... go test -run Res631Yangson .
    python -I docs/research/res631_yangson_oracle.py /tmp/res631-out/*.json

Prints, per case, what yangson itself says, to compare with gottp's port.
"""
import json
import sys

from yangson import DataModel
from yangson.enumerations import ContentType, ValidationScope

CT = {"all": ContentType.all, "config": ContentType.config, "nonconfig": ContentType.nonconfig}

for path in sorted(sys.argv[1:]):
    with open(path) as f:
        c = json.load(f)
    try:
        dm = DataModel(c["library"], mod_path=[c["dir"]])
        inst = dm.from_raw(json.loads(c["doc"]))
        inst.validate(ValidationScope.all, CT[c["ctype"]])
        out = "None"
    except Exception as e:  # noqa: BLE001 - report every yangson outcome
        out = f"{type(e).__module__}.{type(e).__name__}: {e}"
    print(f"{c['label']}: {out}")
