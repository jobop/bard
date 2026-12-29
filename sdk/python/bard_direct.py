"""HTTP transport for hosts without a Bard executable or daemon."""
from bard_lifecycle import Lifecycle
from bard_resilience import Hints, HTTPFailure, Outbox
import hashlib
import http.client
import json
import re
import ssl
import tempfile
from pathlib import Path
from urllib.parse import urlsplit

_NAME = re.compile(r"[a-z0-9][a-z0-9_-]{0,47}")
_MAX = 64 << 20


class _TLS(http.client.HTTPSConnection):
    def connect(self):
        http.client.HTTPConnection.connect(self)
        self.sock = self._context.wrap_socket(self.sock, server_hostname=self.identity)


class _Endpoint:
    def __init__(self, url, publisher, namespace, timeout, tls, auth=None):
        match = re.fullmatch(r"https?://([^/?#@%\\\s]+)((?:/[a-zA-Z0-9._~-]+)*)/?", url)
        if not match or match[1].endswith(":") or any(s in (".", "..") for s in match[2].split("/")):
            raise ValueError("expected an HTTP(S) base URL")
        u = urlsplit(url)
        if not u.hostname or u.port == 0:
            raise ValueError("invalid HTTP endpoint")
        host = f"[{u.hostname}]" if ":" in u.hostname else u.hostname
        port = u.port or (443 if u.scheme == "https" else 80)
        self.authority = f"{host}:{port}"
        self.prefix = match[2]
        self.address = self.authority + self.prefix
        self.url = u.scheme + "://" + self.address
        self.timeout = timeout
        self.headers = {"Bard-Node": publisher, "Bard-Namespace": namespace}
        self.context = None
        if u.scheme == "https":
            tls = tls or {}
            if set(tls) - {"ca", "server_name"}:
                raise ValueError("unsupported TLS option")
            self.context = ssl.create_default_context(cafile=tls.get("ca"))
            self.identity = tls.get("server_name", u.hostname)
        elif tls or (auth and u.hostname not in ("127.0.0.1", "::1")):
            raise ValueError("TLS is required for credentials")
        if auth:
            name, value = auth
            if name.lower() != "authorization" and not re.fullmatch(r"x-[a-z0-9-]+", name.lower()):
                raise ValueError("expected Authorization or X-* Store credential header")
            self.headers[name] = value

    def request(self, path, data=None, *, method="POST", headers=None, size=None):
        if self.context:
            conn = _TLS(self.authority, timeout=self.timeout, context=self.context)
            conn.identity = self.identity
        else:
            conn = http.client.HTTPConnection(self.authority, timeout=self.timeout)
        try:
            conn.request(method, self.prefix + path, data, {**self.headers, **(headers or {})})
            res = conn.getresponse()
            if res.status != 200:
                try:
                    detail = res.read(512).decode(errors="replace")
                except (http.client.HTTPException, OSError):
                    detail = "incomplete error response"
                raise HTTPFailure(res.status, f"{path}: HTTP {res.status}: {detail}")
            limit = size if size is not None else _MAX
            body = res.read(limit + 1)
            if len(body) > limit:
                raise HTTPFailure(200, "oversized Bard response")
            if res.length:
                raise HTTPFailure(200, "incomplete Bard response")
            if size is not None:
                if len(body) != size or res.getheader("ETag") != '"' + hashlib.sha256(body).hexdigest() + '"':
                    raise RuntimeError("invalid snapshot size or ETag")
                return body
            try:
                return json.loads(body)
            except ValueError as error:
                raise HTTPFailure(200, "invalid Bard response") from error
        finally:
            conn.close()

    def post(self, path, obj):
        return self.request(path, json.dumps(obj).encode(), headers={"Content-Type": "application/json"})


class Direct:
    def __init__(self, server, store, publisher, namespace, timeout, readers,
                 tls, store_tls, store_auth, publish_sessions, load_upstream, harness, topology_cache_seconds, outbox_dir):
        if not all(_NAME.fullmatch(x or "") for x in (publisher, namespace)):
            raise ValueError("invalid publisher or namespace")
        self.publisher = publisher
        self.server = _Endpoint(server, publisher, namespace, timeout, tls)
        self.clock = Lifecycle(self.server, publisher)
        self.readers = list(readers) or ([publisher] if store_auth else [])
        self.s3 = isinstance(store, dict)
        self.namespace = namespace
        if store is None:
            if store_auth or store_tls or outbox_dir:
                raise ValueError("Store credentials, TLS overrides and outbox require a Store")
            self.store = None
        elif self.s3:
            from bard_s3 import S3
            if store_auth or store_tls:
                raise ValueError("Store TLS and HTTP credentials cannot be used with S3")
            self.store = S3(store, namespace, timeout)
        else:
            self.store = _Endpoint(store, publisher, namespace, timeout,
                                   tls if store_tls is None else store_tls,
                                   store_auth)
        if self.readers and not store_auth:
            raise ValueError("reader restrictions require Store authentication")
        self.publish_sessions, self.load_upstream = publish_sessions, load_upstream
        self.cache = None
        self.hints = Hints(topology_cache_seconds)
        scope = [server, self.store.address if self.store else None, "s3" if self.s3 else store, namespace, publisher, harness, self.readers]
        self.outbox = Outbox(outbox_dir, scope) if outbox_dir and publish_sessions else None

    def flush(self):
        return self.outbox.flush(self._send) if self.outbox else 0

    def close(self):
        if self.outbox:
            self.outbox.close()
        if self.s3:
            self.store.close()
        if self.cache:
            self.cache.cleanup()
            self.cache = None

    def lifecycle(self, op, harness, params):
        return self.clock.send(op, harness, params)

    def write(self, op, harness, alias, revision, body, description, metadata):
        if not self.store or not self.publish_sessions:
            raise RuntimeError("session publication disabled")
        if self.outbox:
            if not _NAME.fullmatch(alias):
                raise ValueError("invalid alias")
            return self.outbox.enqueue(self._send, op, harness, alias, revision, body, description, metadata)
        return self._send(op, harness, alias, revision, body, description, metadata)

    def _send(self, op, harness, alias, revision, body, description, metadata, cap=None, created=None):
        digest = hashlib.sha256(body).hexdigest()
        descriptor = dict(
            harness=harness, alias=alias, revision=revision, version=digest,
            size=len(body), description=description, metadata=metadata, readers=self.readers)
        if created:
            descriptor["queued_at"] = created
        if self.s3:
            descriptor["s3"] = self.store.address
        else:
            descriptor["address"] = self.store.url
        ticket = self.server.post("/sdk/prepare", descriptor)
        if not isinstance(ticket, dict) or not isinstance(ticket.get("meta"), dict):
            raise HTTPFailure(200, "invalid upload descriptor")
        session, meta = ticket.get("session"), ticket["meta"]
        if (ticket.get("store") != ("s3" if self.s3 else self.store.url) or session != f"{self.publisher}/{alias}"
                or not _NAME.fullmatch(alias) or meta.get("version") != digest or meta.get("revision") != revision
                or meta.get("size") != len(body) or type(ticket.get("max_bytes")) is not int
                or type(meta.get("started_at")) is not int or type(meta.get("expires_at")) is not int
                or not 0 < meta["started_at"] < meta["expires_at"]):
            raise HTTPFailure(200, "untrusted Store or invalid upload descriptor")
        if cap:
            cap(meta["expires_at"])
        append = op == "append"
        if self.s3:
            receipt = self.store.write(ticket, body, append)
        else:
            receipt = self.store.request("/v2/sessions/" + session, body, method="POST" if append else "PUT",
                                         headers={"Content-Type": "application/octet-stream",
                                                  "Bard-Meta": json.dumps(meta, separators=(",", ":")),
                                                  "Bard-Base-Version": ticket.get("base_version", ""),
                                                  "Bard-Base-Revision": str(ticket.get("base_revision", "")),
                                                  "Bard-Max-Bytes": str(ticket["max_bytes"])})
        if (not isinstance(receipt, dict) or not isinstance(receipt.get("version"), str)
                or not re.fullmatch("[0-9a-f]{64}", receipt["version"])
                or (not append and receipt["version"] != digest) or receipt.get("revision") != revision
                or (append and type(receipt.get("size")) is not int)
                or not 0 < (receipt["size"] if append else meta["size"]) <= ticket["max_bytes"]
                or type(receipt.get("started_at")) is not int or type(receipt.get("expires_at")) is not int
                or not 0 < receipt["started_at"] <= meta["started_at"]
                or receipt["expires_at"] <= receipt["started_at"]):
            raise HTTPFailure(200, "invalid Store receipt")
        if append:
            meta.update(version=receipt["version"], count=revision, size=receipt["size"])
        meta.update(started_at=receipt["started_at"], expires_at=min(receipt["started_at"] + meta["expires_at"] - meta["started_at"], receipt["expires_at"]),
                    retrieval="s3" if self.s3 else "http", address=self.store.address if self.s3 else self.store.url)
        pub = dict(session=session, meta=meta)
        if self.server.post("/publish", pub) is not True:
            raise HTTPFailure(200, "publication not acknowledged")
        return pub

    def upstream(self, harness, active):
        if not self.load_upstream:
            return {"upstream_status": "disabled"}
        if not active.get("invocation"):
            raise ValueError("expected a dispatched activation")
        params = dict(harness=harness, session=active["session"], invocation=active["invocation"],
                      baggage=active["headers"].get("baggage", ""))
        return self.hints.lookup(params, lambda: self.server.post("/sdk/upstream", params))

    def fetch(self, harness, active, session):
        view = self.upstream(harness, active)
        if view.get("stale"):
            raise RuntimeError("stale topology cannot authorize fetch")
        meta = (view.get("sessions") or {}).get(session)
        if not meta or not meta.get("readable"):
            raise RuntimeError("session outside readable upstream")
        version = meta["version"]
        address = meta.get("address")
        if (meta.get("retrieval") not in ("http", "s3") or not isinstance(address, str) or not address
                or (meta["retrieval"] == "s3" and (not self.s3 or address != self.store.address))
                or not re.fullmatch("[0-9a-f]{64}", version) or not 0 < meta["size"] <= _MAX
                or len(session.split("/")) != 2 or not all(_NAME.fullmatch(x) for x in session.split("/"))):
            raise RuntimeError("untrusted Store or invalid descriptor")
        if meta["retrieval"] == "s3":
            body = self.store.read(session, meta)
        else:
            endpoint = self.store
            if self.s3 or not endpoint or address not in (endpoint.url, endpoint.address):
                endpoint = _Endpoint(address, self.publisher, self.namespace, self.server.timeout, None)
            body = endpoint.request(f"/v2/sessions/{session}?version={version}", method="GET", size=meta["size"])
        if hashlib.sha256(body).hexdigest() != version:
            raise RuntimeError("snapshot digest mismatch")
        if self.cache is None:
            self.cache = tempfile.TemporaryDirectory(prefix="bard-sdk-")
        with tempfile.NamedTemporaryFile(dir=self.cache.name, suffix=".json", delete=False) as out:
            out.write(body)
        return dict(path=str(Path(out.name).absolute()), session=session, version=version,
                    size=len(body), cached=False, harness=meta["harness"], format=meta["format"])
