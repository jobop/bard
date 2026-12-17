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
    def __init__(self, url, publisher, namespace, timeout, tls, identity, auth=None):
        u = urlsplit(url)
        if (u.scheme not in ("http", "https") or not u.hostname or u.port == 0
                or u.path not in ("", "/") or u.username is not None or u.query or u.fragment):
            raise ValueError("expected an HTTP(S) origin")
        self.address = u.netloc.lower() if u.port else u.netloc.lower() + (":443" if u.scheme == "https" else ":80")
        self.timeout = timeout
        self.headers = {"Bard-Node": publisher, "Bard-Namespace": namespace}
        self.context = None
        if u.scheme == "https":
            tls = tls or {}
            self.context = ssl.create_default_context(cafile=tls.get("ca"))
            if tls.get("cert") or tls.get("key"):
                self.context.load_cert_chain(tls["cert"], tls["key"])
            self.identity = tls.get("server_name", identity if tls.get("cert") else u.hostname)
        elif tls or auth:
            raise ValueError("TLS is required for credentials")
        if auth:
            name, value = auth
            if name.lower() != "authorization" and not re.fullmatch(r"x-[a-z0-9-]+", name.lower()):
                raise ValueError("expected Authorization or X-* Store credential header")
            self.headers[name] = value

    def request(self, path, data=None, *, method="POST", headers=None, size=None):
        if self.context:
            conn = _TLS(self.address, timeout=self.timeout, context=self.context)
            conn.identity = self.identity
        else:
            conn = http.client.HTTPConnection(self.address, timeout=self.timeout)
        try:
            conn.request(method, path, data, {**self.headers, **(headers or {})})
            res = conn.getresponse()
            if res.status != 200:
                raise HTTPFailure(res.status, f"{path}: HTTP {res.status}: {res.read(512).decode(errors='replace')}")
            limit = size if size is not None else _MAX
            body = res.read(limit + 1)
            if len(body) > limit:
                raise RuntimeError("oversized Bard response")
            if size is not None:
                if len(body) != size or res.getheader("ETag") != '"' + hashlib.sha256(body).hexdigest() + '"':
                    raise RuntimeError("invalid snapshot size or ETag")
                return body
            return json.loads(body)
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
        self.server = _Endpoint(server, publisher, namespace, timeout, tls, "registry.bard")
        self.clock = Lifecycle(self.server, publisher)
        self.readers = list(readers)
        self.s3 = isinstance(store, dict)
        if self.s3:
            from bard_s3 import S3
            if store_auth or store_tls:
                raise ValueError("Store TLS and HTTP credentials cannot be used with S3")
            self.store = S3(store, namespace, publisher, timeout)
            secure = self.server.context
        else:
            self.store = _Endpoint(store, publisher, namespace, timeout,
                                   tls if store_tls is None else store_tls,
                                   f"archive.{namespace}.bard", store_auth)
            secure = self.store.context
        if self.readers and not secure:
            raise ValueError("reader restrictions require HTTPS")
        self.publish_sessions, self.load_upstream = publish_sessions, load_upstream
        self.cache = None
        self.hints = Hints(topology_cache_seconds)
        scope = [server, self.store.address, "s3" if self.s3 else store, namespace, publisher, harness, self.readers]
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
        if not self.publish_sessions:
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
            descriptor["address"] = self.store.address
        ticket = self.server.post("/sdk/prepare", descriptor)
        session, meta = ticket["session"], ticket["meta"]
        if (ticket["store"] != ("s3" if self.s3 else self.store.address) or session != f"{self.publisher}/{alias}"
                or not _NAME.fullmatch(alias) or meta["version"] != digest or meta["revision"] != revision):
            raise RuntimeError("untrusted Store or invalid upload descriptor")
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
        if append:
            meta.update(version=receipt["version"], count=revision, size=receipt["size"])
        if (not re.fullmatch("[0-9a-f]{64}", receipt["version"])
                or not 0 < meta["size"] <= ticket["max_bytes"]
                or receipt["version"] != meta["version"] or receipt["revision"] != revision
                or not 0 < receipt["started_at"] <= meta["started_at"]
                or receipt["expires_at"] <= receipt["started_at"]):
            raise RuntimeError("invalid Store receipt")
        meta.update(started_at=receipt["started_at"], expires_at=min(receipt["started_at"] + meta["expires_at"] - meta["started_at"], receipt["expires_at"]),
                    retrieval="s3" if self.s3 else "http", address=self.store.address)
        pub = dict(session=session, meta=meta)
        if self.server.post("/publish", pub) is not True:
            raise RuntimeError("publication not acknowledged")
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
        if (meta.get("retrieval") != ("s3" if self.s3 else "http") or meta.get("address") != self.store.address
                or not re.fullmatch("[0-9a-f]{64}", version) or not 0 < meta["size"] <= _MAX
                or len(session.split("/")) != 2 or not all(_NAME.fullmatch(x) for x in session.split("/"))):
            raise RuntimeError("untrusted Store or invalid descriptor")
        if self.s3:
            body = self.store.read(session, meta, view["s3_open"])
        else:
            body = self.store.request(f"/v2/sessions/{session}?version={version}", method="GET", size=meta["size"])
        if hashlib.sha256(body).hexdigest() != version:
            raise RuntimeError("snapshot digest mismatch")
        if self.cache is None:
            self.cache = tempfile.TemporaryDirectory(prefix="bard-sdk-")
        with tempfile.NamedTemporaryFile(dir=self.cache.name, suffix=".json", delete=False) as out:
            out.write(body)
        return dict(path=str(Path(out.name).absolute()), session=session, version=version,
                    size=len(body), cached=False, harness=meta["harness"], format=meta["format"])
