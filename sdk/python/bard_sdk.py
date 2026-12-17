"""Thin host bindings. Only the local daemon can publish or read snapshots."""
import base64
import importlib
import json
import subprocess
from typing import Protocol


class SessionSource(Protocol):
    def get(self, alias: str) -> tuple[int, object]:
        """Return the business revision and a JSON-serializable snapshot."""
        ...


class Bard:
    def __init__(self, harness, *, socket=None, binary="bard", timeout=15):
        self.harness = harness
        self.command = [binary] + (["--socket", str(socket)] if socket else []) + ["sdk"]
        self.timeout = timeout

    def _request(self, op, **params):
        body = json.dumps(dict(params, op=op, harness=self.harness)).encode()
        result = subprocess.run(self.command, input=body, capture_output=True, timeout=self.timeout)
        if result.returncode:
            raise RuntimeError(result.stderr.decode(errors="replace").strip())
        return json.loads(result.stdout)

    def open(self, alias, headers=None):
        return self._request("open", alias=alias, headers=headers or {})

    def dispatch(self, alias, activation, *, after="", resume=""):
        return self._request("dispatch", alias=alias, headers=activation["headers"],
                             after=after, resume=resume)

    def receive(self, alias, dispatch):
        return self._request("receive", alias=alias, headers=dispatch["headers"])

    def finish(self, alias, activation):
        return self._request("finish", alias=alias, headers=activation["headers"])

    def publish(self, alias, revision, snapshot, *, description="", metadata=None):
        data = json.dumps(snapshot, ensure_ascii=False, allow_nan=False, separators=(",", ":")).encode()
        return self._request("snapshot", alias=alias, revision=revision, description=description,
                             metadata=metadata or {}, data=base64.b64encode(data).decode())

    def publish_from(self, alias, source: SessionSource, **options):
        revision, snapshot = source.get(alias)
        return self.publish(alias, revision, snapshot, **options)

    def upstream(self, activation):
        return self._request("upstream", invocation=activation["invocation"], headers=activation["headers"])

    def fetch(self, activation, session):
        return self._request("fetch", invocation=activation["invocation"],
                             headers=activation["headers"], session=session)

    def install(self, module, host):
        """Load a trusted locally installed integration selected by the host."""
        return importlib.import_module(module).install(host, self)
