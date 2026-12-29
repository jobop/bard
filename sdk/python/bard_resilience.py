"""Opt-in resilience for direct clients. Never persist credentials or trace headers."""

from collections import OrderedDict, deque
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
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
        return 200 <= error.status < 300 or error.status in (408, 429) or 500 <= error.status < 600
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
        self.lock = threading.Condition()
        self.streams = {}
        self.closed = False
        self.slots = threading.Semaphore(4)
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
            self.closed = True
            self.lock.wait_for(lambda: not self.streams)
            self.db.close()

    @contextmanager
    def _stream(self, alias):
        # Queue callers in arrival order without holding the SQLite lock during I/O.
        turn = object()
        with self.lock:
            if self.closed:
                raise RuntimeError("closed outbox")
            stream = self.streams.setdefault(alias, deque())
            stream.append(turn)
            self.lock.wait_for(lambda: stream[0] is turn)
        try:
            yield
        finally:
            with self.lock:
                stream.popleft()
                if not stream:
                    del self.streams[alias]
                self.lock.notify_all()

    def enqueue(self, send, op, harness, alias, revision, body, description, metadata):
        if type(revision) is not int or not 0 < revision < 2**53:
            raise ValueError("invalid revision")
        args = json.dumps([op, harness, description, metadata], sort_keys=True)
        with self._stream(alias):
            target = self._insert(alias, revision, args, body)
            return self._drain(send, alias, target, revision)

    def _insert(self, alias, revision, args, body):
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
            return target

    def flush(self, send):
        with self.lock:
            aliases = [row[0] for row in self.db.execute("SELECT alias FROM pending GROUP BY alias ORDER BY min(id)")]

        def replay(alias):
            with self._stream(alias):
                return self._drain(send, alias)

        if len(aliases) < 2:
            return replay(aliases[0]) if aliases else 0
        with ThreadPoolExecutor(max_workers=4) as pool:
            runs = [pool.submit(replay, alias) for alias in aliases]
        failures = [run.exception() for run in runs if run.exception()]
        if len(failures) > 1:
            raise RuntimeError(", ".join(map(str, failures))) from failures[0]
        return sum(run.result() for run in runs)

    def _drain(self, send, alias, target=None, revision=None):
        count = 0
        while True:
            with self.lock:
                # A repaired append must precede its already queued successor.
                row = self.db.execute(
                    "SELECT id,rev,args,body,created,deadline FROM pending WHERE alias=? ORDER BY rev LIMIT 1",
                    (alias,),
                ).fetchone()
            if not row:
                if target is not None:
                    raise RuntimeError("outbox claimed by another writer")
                return count
            key, rev, args, body, created, deadline = row
            op, harness, description, metadata = json.loads(args)

            def cap(until):
                with self.lock, self.db:
                    self.db.execute("UPDATE pending SET deadline=min(deadline,?) WHERE id=?", (until, key))

            try:
                with self.slots:
                    if deadline <= time.time():
                        raise RuntimeError("outbox item expired")
                    result = send(op, harness, alias, rev, body, description, metadata, cap, created)
            except Exception as error:
                retry = transient(error)
                if not retry:
                    with self.lock, self.db:
                        self.db.execute("DELETE FROM pending WHERE id=?", (key,))
                if target is not None and key != target:
                    reason = "pending" if retry else f"rejected: {error}"
                    raise RuntimeError(f"queued {alias}@{revision}, blocked by {alias}@{rev} ({reason})") from error
                if retry:
                    raise RuntimeError(f"queued {alias}@{rev}, publication not confirmed, retry flush()") from error
                message = f"rejected {alias}@{rev}: {error}"
                if isinstance(error, HTTPFailure):
                    raise HTTPFailure(error.status, message) from error
                raise RuntimeError(message) from error
            with self.lock, self.db:
                self.db.execute("DELETE FROM pending WHERE id=?", (key,))
            count += 1
            if key == target:
                return result
