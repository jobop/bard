"""Build frozen, read-only snapshots. Never accept paths from the network."""
import hashlib
import json
from pathlib import Path

from .providers import PROVIDERS
from .protocol import names, session_id, page
from .wire import Error


def snapshot(provider, path):
    source = Path(path).expanduser()
    if not source.is_file():
        raise ValueError("expected regular file")
    maximum = 64 * 1024 * 1024
    with source.open("rb") as stream:
        raw = stream.read(maximum + 1)
    if len(raw) > maximum:
        raise ValueError("session exceeds 64 MiB")
    records = []
    digest = hashlib.sha256(provider.encode())
    for index, (role, text) in enumerate(PROVIDERS[provider](raw)):
        if role not in ("user", "assistant") or not isinstance(text, str):
            continue
        for offset in range(0, len(text), 4096):
            item = dict(index=index, offset=offset, role=role, text=text[offset:offset + 4096])
            records.append(item)
            digest.update(json.dumps(item).encode())
            if len(records) > 100000:
                raise ValueError("too many records")
    if not records:
        raise ValueError("no complete conversation records")
    return digest.hexdigest(), records


class Library:
    def __init__(self, config):
        self.node = config["node"]
        self.catalog = {}
        self.records = {}
        for alias, spec in config.get("sessions", {}).items():
            sid = session_id(self.node, alias)
            version, data = snapshot(spec["provider"], spec["path"])
            self.catalog[sid] = dict(provider=spec["provider"], version=version,
                                     readers=names(spec.get("readers", [])), count=len(data))
            self.records[sid] = data

    def read(self, reader, request):
        sid, version, start, size = page(request)
        meta = self.catalog.get(sid)
        if not meta or (reader != self.node and reader not in meta["readers"]):
            raise Error("access denied")
        if version != meta["version"]:
            raise Error("stale version")
        records = self.records[sid]
        end = start + size
        return dict(session=sid, version=version, records=records[start:end],
                    next=end if end < len(records) else None)
