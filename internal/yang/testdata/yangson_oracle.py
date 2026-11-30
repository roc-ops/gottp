"""yangson oracle for the validator tests (see TestYangsonOracle).

    python yangson_oracle.py MODDIR MODULE [FEATURES] < instances.json

instances.json is a list of instance documents (RFC 7951 JSON data trees).
For each, prints one line: "valid", or "invalid: " and yangson's error.
The module is implemented with the features FEATURES (comma-separated),
none by default."""
import json
import sys

from yangson import DataModel
from yangson.enumerations import ContentType, ValidationScope

moddir, module = sys.argv[1], sys.argv[2]
entry = {"name": module, "revision": "", "namespace": "urn:t:" + module, "conformance-type": "implement"}
if len(sys.argv) > 3 and sys.argv[3]:
    entry["feature"] = sys.argv[3].split(",")
library = {"ietf-yang-library:modules-state": {"module-set-id": "t", "module": [entry]}}
docs = json.load(sys.stdin)
try:
    dm = DataModel(json.dumps(library), [moddir])
except Exception as e:  # the data model doesn't load: every document fails
    for doc in docs:
        print("invalid: %s: %s" % (type(e).__name__, str(e).replace("\n", " ")))
    sys.exit(0)
for doc in docs:
    try:
        dm.from_raw(doc).validate(ValidationScope.all, ContentType.all)
        print("valid")
    except Exception as e:  # yangson's SchemaError, SemanticError, RawDataError, ...
        print("invalid: %s: %s" % (type(e).__name__, str(e).replace("\n", " ")))
