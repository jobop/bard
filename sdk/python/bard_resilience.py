"""Opt-in resilience for direct clients. Never persist credentials or trace headers."""

from collections import OrderedDict
import hashlib
import http.client
import json
import os
from pathlib import Path
import sqlite3
import ssl
import threading
import time


class HTTPFailure(RuntimeError):
    def __init__(self, status, message):
        super().__init__(message)
        self.status = status


def transient(error):
    if isinstance(error, HTTPFailure):
        return error.status in (202, 408, 429) or 500 <= error.status < 600
    if isinstance(error, ssl.SSLError):
        return False
    status = getattr(error, "response", {}).get("ResponseMetadata", {}).get("HTTPStatusCode", 0)
    return (
        isinstance(error, (ConnectionError, TimeoutError, http.client.IncompleteRead))
        or type(error).__name__
        in (
            "gaierror",
            "EndpointConnectionError",
            "ConnectTimeoutError",
            "ReadTimeoutError",
            "ConnectionClosedError",
        )
        or status in (202, 408, 429)
        or 500 <= status < 600
    )


class Hints:
    def __init__(self, seconds):
        if type(seconds) is not int or not 0 <= seconds <= 3600:
            raise ValueError("topology_cache_seconds must be 0..3600")
        self.seconds = seconds
        self.views = OrderedDict()
        self.lock = threading.Lock()

    def lookup(self, params, request):
        if not self.seconds:
            return request()
        key = hashlib.sha256(json.dumps(params, sort_keys=True).encode()).digest()
        try:
            view = request()
        except Exception as error:
            with self.lock:
                cached = self.views.pop(key, None)
                if not transient(error) or not cached or cached[0] <= time.time():
                    raise
                self.views[key] = cached
                return json.loads(cached[1])
        until = min(time.time() + self.seconds, view.get("cache_until", 0))
        with self.lock:
            self.views.pop(key, None)
            if until > time.time() and view.get("upstream_status") != "disabled":
                # Keep only discovery hints. Cached permissions never authorize a read.
                hint = dict(
                    stale=True,
                    upstream_status="stale",
                    recall=view.get("recall", []),
                    sessions={sid: {"readable": False} for sid in view.get("sessions", {})},
                )
                raw = json.dumps(hint)
                if len(raw) <= 65536:
                    self.views[key] = (until, raw)
                    if len(self.views) > 128:
                        self.views.popitem(last=False)
        return view


class Outbox:
    """One ordered stream per alias. Retries use the exact original bytes."""

    def __init__(self, directory, scope):
        root = Path(directory)
        root.mkdir(mode=0o700, parents=True, exist_ok=True)
        if root.is_symlink() or (os.name == "posix" and root.stat().st_mode & 0o077):
            raise ValueError("use a private outbox directory")
        name = hashlib.sha256(json.dumps(scope, sort_keys=True).encode()).hexdigest()
        self.db = sqlite3.connect(root / ("python-" + name + ".sqlite"), check_same_thread=False)
        self.lock = threading.RLock()
        self.db.executescript("""
            PRAGMA journal_mode=WAL;
            PRAGMA synchronous=FULL;
            PRAGMA secure_delete=ON;
            CREATE TABLE IF NOT EXISTS pending(
              id INTEGER PRIMARY KEY AUTOINCREMENT, alias TEXT, rev INTEGER,
              args TEXT, body BLOB, created INTEGER, deadline INTEGER, UNIQUE(alias,rev));
        """)

    def close(self):
        with self.lock:
            self.db.close()

    def enqueue(self, send, op, harness, alias, revision, body, description, metadata):
        if type(revision) is not int or not 0 < revision < 2**53:
            raise ValueError("invalid revision")
        args = json.dumps([op, harness, description, metadata], sort_keys=True)
        with self.lock:
            self.db.execute("BEGIN IMMEDIATE")
            with self.db:
                prev = self.db.execute(
                    "SELECT id,args,body FROM pending WHERE alias=? AND rev=?", (alias, revision)
                ).fetchone()
                if prev:
                    if prev[1:] != (args, body):
                        raise RuntimeError("409: pending revision conflict")
                    target = prev[0]
                else:
                    count, size = self.db.execute(
                        "SELECT count(*),coalesce(sum(length(body)+length(args)),0) FROM pending"
                    ).fetchone()
                    if count >= 256 or size + len(body) + len(args) > 64 << 20:
                        raise RuntimeError("outbox full")
                    target = self.db.execute(
                        "INSERT INTO pending(alias,rev,args,body,created,deadline) VALUES(?,?,?,?,?,?)",
                        (alias, revision, args, body, int(time.time()), int(time.time()) + 86400),
                    ).lastrowid
            return self.flush(send, alias, target)

    def flush(self, send, only=None, target=None):
        with self.lock:
            count = 0
            while True:
                row = self.db.execute(
                    "SELECT id,alias,rev,args,body,created,deadline FROM pending WHERE (? IS NULL OR alias=?) ORDER BY id LIMIT 1",
                    (only, only),
                ).fetchone()
                if not row:
                    if target is not None:
                        raise RuntimeError("outbox claimed by another writer")
                    return count
                key, alias, rev, args, body, created, deadline = row
                op, harness, description, metadata = json.loads(args)

                def cap(until):
                    with self.db:
                        self.db.execute(
                            "UPDATE pending SET deadline=min(deadline,?) WHERE id=?", (until, key)
                        )

                try:
                    if deadline <= time.time():
                        raise RuntimeError("outbox item expired")
                    result = send(op, harness, alias, rev, body, description, metadata, cap, created)
                except Exception as error:
                    if transient(error):
                        raise RuntimeError(
                            f"queued {alias}@{rev}, publication not confirmed, retry flush()"
                        ) from error
                    with self.db:
                        self.db.execute("DELETE FROM pending WHERE id=?", (key,))
                    raise
                with self.db:
                    self.db.execute("DELETE FROM pending WHERE id=?", (key,))
                count += 1
                if key == target:
                    return result
