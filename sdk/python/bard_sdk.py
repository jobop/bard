"""Bard SDK with local daemon and direct HTTP transports."""
import base64
from contextlib import contextmanager
from uuid import uuid4
import importlib
import json
import http.client
import os
import socket
import subprocess
import threading
import time
from pathlib import Path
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


class _DaemonConnection(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(self.timeout)
        self.sock.connect(self.path)


class Session(dict):
    """A scoped delivery. Failed operations return None unless strict."""
    def __init__(self, client, alias):
        super().__init__()
        self.client, self.alias = client, alias
        self.error = None
        self.active = None

    def _attempt(self, op, action):
        try:
            return action()
        except Exception as exc:
            if self.client.strict:
                raise
            self.error = exc
            if self.client.on_error:
                try:
                    self.client.on_error(op, exc)
                except Exception:
                    pass
            return None

    def publish(self, snapshot, *, revision=None, **options):
        if self.active is None:
            return None
        def send():
            if revision is not None:
                return self.client.publish(self.alias, revision, snapshot, **options)
            with self.client._locks[hash(self.alias) % len(self.client._locks)]:
                with self.client._clock:
                    number = max(time.time_ns() // 1000, self.client._last + 1)
                    self.client._last = number
                return self.client.publish(self.alias, number, snapshot, **options)
        return self._attempt("publish", send)

    def upstream(self):
        if self.active is not None:
            return self._attempt("upstream", lambda: self.client.upstream(self.active))

    def fetch(self, session):
        if self.active is not None:
            return self._attempt("fetch", lambda: self.client.fetch(self.active, session))

    def dispatch(self, **links):
        if self.active is not None:
            return self._attempt("dispatch", lambda: self.client.dispatch(self.alias, self.active, **links))

    def receive(self, delivery):
        if self.active is not None and delivery is not None:
            return self._attempt("receive", lambda: self.client.receive(self.alias, delivery))


class Bard:
    def __init__(self, harness="x-app", *, socket=None, binary="bard", timeout=15,
                 server=None, store=None, publisher=None, namespace="default", readers=(),
                 tls=None, store_tls=None, store_auth=None, publish_sessions=True, load_upstream=True,
                 topology_cache_seconds=0, outbox_dir=None, strict=False, on_error=None):
        self.strict, self.on_error = strict, on_error
        self._last, self._clock = 0, threading.Lock()
        self._locks = [threading.Lock() for _ in range(32)]
        self._socket = socket
        self._bridge = None
        self._bridge_lock = threading.Lock()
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

        with self._bridge_lock:
            self._stop_bridge()

    def _stop_bridge(self):
        proc, self._bridge = self._bridge, None
        if proc is not None:
            proc.kill()
            proc.wait()
            proc.stdin.close()
            proc.stdout.close()

    def _exchange(self, body):
        with self._bridge_lock:
            if self._bridge is None:
                self._bridge = subprocess.Popen(self.command + ["--stream"], stdin=subprocess.PIPE,
                                                stdout=subprocess.PIPE)
            proc = self._bridge
            timer = threading.Timer(self.timeout, proc.kill)
            timer.start()
            try:
                proc.stdin.write(body + b"\n")
                proc.stdin.flush()
                reply = json.loads(proc.stdout.readline((8 << 20) + 1))
            except (OSError, ValueError) as exc:
                self._stop_bridge()
                raise RuntimeError("daemon bridge unavailable") from exc
            finally:
                timer.cancel()
            if "error" in reply:
                raise RuntimeError(reply["error"])
            return reply["result"]

    def _request(self, op, **params):
        if self.direct:
            return self.direct.lifecycle(op, self.harness, params)
        body = json.dumps(dict(params, op=op, harness=self.harness)).encode()
        if any(os.getenv(key) for key in ("BARD_INVOCATION", "BARD_TRACEPARENT",
                                          "DSH_BARD_INVOCATION", "DSH_BARD_TRACEPARENT")):
            raise RuntimeError("SDK calls require a host integration")
        if not hasattr(socket, "AF_UNIX"):
            return self._exchange(body)
        conn = _DaemonConnection("localhost", timeout=self.timeout)
        conn.path = str(self._socket or os.getenv("BARD_SOCKET") or Path.home() / ".bard" / "agent.sock")
        try:
            conn.request("POST", "/v1/sdk", body, {"Content-Type": "application/json"})
            with conn.getresponse() as response:
                if response.status != 200:
                    raise RuntimeError("daemon: " + response.read(512).decode(errors="replace").strip())
                data = response.read((8 << 20) + 1)
                if len(data) > 8 << 20:
                    raise RuntimeError("oversized daemon response")
                return json.loads(data)
        except (OSError, http.client.HTTPException) as exc:
            raise RuntimeError("daemon unavailable") from exc
        finally:
            conn.close()

    def open(self, alias, headers=None):
        return self._request("open", alias=alias, headers=extract_headers(headers or {}))

    @contextmanager
    def session(self, alias, headers=None):
        """Open one activation and finish it when the block exits."""
        scope = Session(self, alias)
        scope.active = scope._attempt("open", lambda: self.open(alias, headers))
        if scope.active is not None:
            scope.update(scope.active)
        try:
            yield scope
        except BaseException:
            if scope.active is not None:
                try:
                    self.finish(alias, scope.active)
                except Exception:
                    pass  # Preserve the application exception.
            raise
        else:
            if scope.active is not None:
                scope._attempt("finish", lambda: self.finish(alias, scope.active))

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
