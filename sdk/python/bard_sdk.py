"""Bard SDK with local daemon and direct HTTP transports."""
import base64
from contextlib import contextmanager
from uuid import uuid4
import importlib
import json
import subprocess
from typing import Callable, Optional, Protocol, TypedDict


class SessionSource(Protocol):
    def get(self, alias: str) -> tuple[int, object]:
        """Return the business revision and a JSON-serializable snapshot."""
        ...


class SourcePage(TypedDict):
    aliases: list[str]
    next: Optional[str]


class PagedSource(SessionSource, Protocol):
    def list(self, cursor: Optional[str]) -> SourcePage:
        ...


class ObservableSource(SessionSource, Protocol):
    def watch(self, on_change: Callable[[str], dict]) -> Callable[[], None]:
        ...


_CONTEXT = ("traceparent", "tracestate", "baggage")


def extract_headers(carrier):
    """Read HTTP headers, gRPC metadata or Kafka header pairs."""
    items = carrier.items() if hasattr(carrier, "items") else carrier
    headers = {}
    for name, value in items:
        key = name.lower()
        if key not in _CONTEXT:
            continue
        if isinstance(value, bytes):
            value = value.decode("ascii")
        if key in headers or not isinstance(value, str) or any(ord(c) < 32 or ord(c) > 126 for c in value):
            raise ValueError("invalid or duplicate trace header")
        headers[key] = value
    return headers


def http_headers(dispatch, base=None):
    """Copy a request without retaining stale W3C fields."""
    headers = {k: v for k, v in (base or {}).items() if k.lower() not in _CONTEXT}
    headers.update(extract_headers(dispatch["headers"]))
    return headers


def grpc_metadata(dispatch, base=()):
    return tuple((k, v) for k, v in base if k.lower() not in _CONTEXT) + tuple(
        extract_headers(dispatch["headers"]).items()
    )


def kafka_headers(dispatch, base=()):
    headers = [(k, v) for k, v in base if k.lower() not in _CONTEXT]
    headers.extend((k, v.encode("ascii")) for k, v in extract_headers(dispatch["headers"]).items())
    return headers


class Bard:
    def __init__(self, harness="x-app", *, socket=None, binary="bard", timeout=15,
                 server=None, store=None, publisher=None, namespace="default", readers=(),
                 tls=None, store_tls=None, store_auth=None, publish_sessions=True, load_upstream=True,
                 topology_cache_seconds=0, outbox_dir=None):
        self.direct = None
        if server is not None or store is not None:
            if not server or socket is not None:
                raise ValueError("direct mode requires server without socket")
            if publisher is None:
                if outbox_dir or store_auth:
                    raise ValueError("persistent outbox or Store credentials require an explicit publisher")
                publisher = "app-" + uuid4().hex
            from bard_direct import Direct
            self.direct = Direct(server, store, publisher, namespace, timeout, readers, tls,
                                 store_tls, store_auth, publish_sessions, load_upstream,
                                 harness, topology_cache_seconds, outbox_dir)
        elif outbox_dir or topology_cache_seconds or publisher or tls or store_tls or store_auth or readers or namespace != "default" or not publish_sessions or not load_upstream:
            raise ValueError("configure daemon settings on the daemon or specify server and store")
        self.harness = harness
        self.command = [binary] + (["--socket", str(socket)] if socket else []) + ["sdk"]
        self.timeout = timeout

    def flush(self):
        """Replay pending direct publications and return the confirmed count."""
        return self.direct.flush() if self.direct else 0

    def close(self):
        if self.direct:
            self.direct.close()

    def _request(self, op, **params):
        if self.direct:
            return self.direct.lifecycle(op, self.harness, params)
        body = json.dumps(dict(params, op=op, harness=self.harness)).encode()
        result = subprocess.run(self.command, input=body, capture_output=True, timeout=self.timeout)
        if result.returncode:
            raise RuntimeError(result.stderr.decode(errors="replace").strip())
        return json.loads(result.stdout)

    def open(self, alias, headers=None):
        return self._request("open", alias=alias, headers=extract_headers(headers or {}))

    @contextmanager
    def session(self, alias, headers=None):
        """Open one activation and finish it when the block exits."""
        active = self.open(alias, headers)
        try:
            yield active
        except BaseException:
            try:
                self.finish(alias, active)
            except Exception:
                pass  # Preserve the application exception.
            raise
        else:
            self.finish(alias, active)

    def dispatch(self, alias, activation, *, after="", resume=""):
        return self._request("dispatch", alias=alias, headers=activation["headers"],
                             after=after, resume=resume)

    def recover(self, alias, delivery):
        """Restore one registered activation after fencing the previous writer."""
        return self._request("recover", alias=alias, invocation=delivery["span"])

    def receive(self, alias, dispatch):
        return self._request("receive", alias=alias, headers=dispatch["headers"])

    def finish(self, alias, activation):
        return self._request("finish", alias=alias, headers=activation["headers"])

    def publish(self, alias, revision, snapshot, *, description="", metadata=None):
        return self._write("snapshot", alias, revision, snapshot, description, metadata)

    def append(self, alias, sequence, event, *, description="", metadata=None):
        """Append one event using a one-based sequence shared by all writers."""
        return self._write("append", alias, sequence, event, description, metadata)

    def _write(self, op, alias, revision, snapshot, description, metadata):
        data = json.dumps(snapshot, ensure_ascii=False, allow_nan=False, separators=(",", ":")).encode()
        if self.direct:
            return self.direct.write(op, self.harness, alias, revision, data, description, metadata or {})
        return self._request(op, alias=alias, revision=revision, description=description,
                             metadata=metadata or {}, data=base64.b64encode(data).decode())

    def publish_from(self, alias, source: SessionSource, **options):
        revision, snapshot = source.get(alias)
        return self.publish(alias, revision, snapshot, **options)

    def publish_page(self, source: PagedSource, cursor=None, **options):
        """Advance the source cursor only after every publication succeeds."""
        page = source.list(cursor)
        aliases, following = page["aliases"], page.get("next")
        if not isinstance(aliases, list) or any(not isinstance(a, str) or not a for a in aliases):
            raise ValueError("invalid source page")
        if following is not None and (not isinstance(following, str) or not following or following == cursor):
            raise ValueError("invalid source cursor")
        return {"publications": [self.publish_from(a, source, **options) for a in aliases],
                "next": following}

    def watch(self, source: ObservableSource, **options):
        """The host owns scheduling, retries and the unsubscribe handle."""
        return source.watch(lambda alias: self.publish_from(alias, source, **options))

    def upstream(self, activation):
        if self.direct:
            return self.direct.upstream(self.harness, activation)
        return self._request("upstream", invocation=activation["invocation"], headers=activation["headers"])

    def fetch(self, activation, session):
        if self.direct:
            return self.direct.fetch(self.harness, activation, session)
        return self._request("fetch", invocation=activation["invocation"],
                             headers=activation["headers"], session=session)

    def install(self, module, host):
        """Load a trusted locally installed integration selected by the host."""
        return importlib.import_module(module).install(host, self)
