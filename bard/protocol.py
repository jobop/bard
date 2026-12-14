"""Validate IDs and construct a strict allowlist of routing fields."""
import re

from .providers import PROVIDERS
from .wire import Error


def name(value):
    if not isinstance(value, str) or not re.fullmatch(r"[A-Za-z0-9_-]{1,64}", value):
        raise Error("invalid name")
    return value


def names(values):
    if not isinstance(values, list):
        raise Error("expected list")
    return [name(v) for v in values]


def session_id(owner, alias):
    return f"{name(owner)}/{name(alias)}"


def version_id(value):
    if not isinstance(value, str) or not re.fullmatch("[a-f0-9]{64}", value):
        raise Error("invalid version")
    return value


def catalog(node, entries):
    if not isinstance(entries, dict) or len(entries) > 128:
        raise Error("invalid catalog")
    result = {}
    for key, meta in entries.items():
        if key != session_id(node, key.split("/")[-1]) or meta["provider"] not in PROVIDERS:
            raise Error("invalid publication")
        if type(meta["count"]) is not int or not 1 <= meta["count"] <= 100000:
            raise Error("invalid count")
        result[key] = dict(provider=meta["provider"], version=version_id(meta["version"]),
                           readers=names(meta["readers"]), count=meta["count"])
    return result


def page(request):
    key = request["session"]
    if not isinstance(key, str) or len(key.split("/")) != 2:
        raise Error("invalid session")
    start, size = request.get("start", 0), request.get("size", 8)
    if type(start) is not int or type(size) is not int or not (0 <= start <= 100000 and 1 <= size <= 16):
        raise Error("invalid page")
    return session_id(*key.split("/")), version_id(request["version"]), start, size
