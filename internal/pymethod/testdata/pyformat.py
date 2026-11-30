"""Runs str.format for pymethod's format differential test.

stdin: a JSON list of {"value": <Python expression>, "format": <format string>};
the expression is a literal or ip_address/ip_interface/ip_network of one.
stdout: a JSON list with, per case, {"out": <result>} or
{"type": <exception class>, "msg": <str(exception)>}. A result holding a lone
surrogate is {"surrogate": true}: a Go string can't hold one.
"""
import json
import sys
from ipaddress import ip_address, ip_interface, ip_network

NAMES = {"ip_address": ip_address, "ip_interface": ip_interface, "ip_network": ip_network}


def run(case):
    value = eval(case["value"], {"__builtins__": {}}, NAMES)
    try:
        out = case["format"].format(value)
    except Exception as e:
        return {"type": type(e).__name__, "msg": str(e)}
    try:
        out.encode("utf-8")
    except UnicodeEncodeError:
        return {"surrogate": True}
    return {"out": out}


json.dump([run(c) for c in json.load(sys.stdin)], sys.stdout)
