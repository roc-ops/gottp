"""yangson oracle for the validator tests (see TestYangsonOracle).

    python yangson_oracle.py MODDIR MODULE [FEATURES] < instances.json

instances.json is a list of instance documents (RFC 7951 JSON data trees).
For each, prints one line: "valid", or "invalid: " and yangson's error.
The module is implemented with the features FEATURES (comma-separated),
none by default. A document yangson doesn't finish within
YANGSON_ORACLE_TIMEOUT seconds (30 by default) prints "timeout: ...", so
one document yangson hangs on doesn't hang the test."""
import json
import os
import signal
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


class Timeout(Exception):
    pass


def expire(signum, frame):
    raise Timeout()


limit = int(os.environ.get("YANGSON_ORACLE_TIMEOUT", "30"))
signal.signal(signal.SIGALRM, expire)


def check(doc):
    try:
        dm.from_raw(doc).validate(ValidationScope.all, ContentType.all)
        return "valid"
    except Timeout:
        raise
    except Exception as e:  # yangson's SchemaError, SemanticError, RawDataError, ...
        return "invalid: %s: %s" % (type(e).__name__, str(e).replace("\n", " "))


for doc in docs:
    # One guarded place: an alarm anywhere in check, its handlers
    # included, is a timeout, and the verdict is printed once, after the
    # alarm is off, so one document never gives two lines.
    try:
        signal.alarm(limit)
        verdict = check(doc)
    except Timeout:
        verdict = "timeout: yangson didn't finish within %ds" % limit
    finally:
        signal.alarm(0)
    if verdict.startswith("timeout:"):
        # The interrupted validation may leave the model's state half
        # built: the next document gets a fresh one.
        dm = DataModel(json.dumps(library), [moddir])
    print(verdict)
    sys.stdout.flush()
