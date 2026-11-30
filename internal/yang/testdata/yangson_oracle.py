"""yangson oracle for the validator tests (see TestYangsonOracle).

    python yangson_oracle.py MODDIR MODULE < instances.json

instances.json is a list of instance documents (RFC 7951 JSON data trees).
For each, prints one line: "valid", or "invalid: " and yangson's error.
The module is implemented with no features."""
import json
import sys

from yangson import DataModel
from yangson.enumerations import ContentType, ValidationScope

moddir, module = sys.argv[1], sys.argv[2]
library = {"ietf-yang-library:modules-state": {"module-set-id": "t", "module": [
    {"name": module, "revision": "", "namespace": "urn:t:" + module, "conformance-type": "implement"}]}}
dm = DataModel(json.dumps(library), [moddir])
for doc in json.load(sys.stdin):
    try:
        dm.from_raw(doc).validate(ValidationScope.all, ContentType.all)
        print("valid")
    except Exception as e:  # yangson's SchemaError, SemanticError, RawDataError, ...
        print("invalid: %s: %s" % (type(e).__name__, str(e).replace("\n", " ")))
