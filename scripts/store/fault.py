"""Crash probes for a private, loopback-only deployment. No cloud keys."""

import json
import time
import sqlite3
import random
from pathlib import Path
from threading import Event, Lock
from concurrent.futures import ThreadPoolExecutor
from lab import fixture, read
from botocore.exceptions import BotoCoreError


def fails(fn):
    try:
        fn()
    except (OSError, RuntimeError, BotoCoreError) as e:
        return type(e).__name__ + " " + str(e)[:80]
    raise AssertionError("unexpected success")


for mode in ("http", "s3"):
    with fixture(mode) as t:
        w, r, active, sid = t.pair(0)

        def get():
            return read(r, active, sid)

        def meta():
            return r.upstream(active)["sessions"][sid]

        first = dict(lane=0)
        assert get() == first
        for layer in ("store", "server"):
            t.stop(layer)
            stats = dict(
                mode=mode,
                down=layer,
                fetch=fails(get),
                publish=fails(lambda: w.publish("work", 2, {"v": 2})),
            )
            if layer == "store":
                assert meta()["revision"] == 1
                stats["upstream"] = "available"
            else:
                stats["upstream"] = fails(meta)
            t.start(layer)
            assert meta()["revision"] == 1
            assert get() == first
            print(json.dumps(stats, ensure_ascii=False), flush=True)

        # Lose the directory request after the object write; the server remains up.
        def fail_commit(path, params):
            if path == "/publish":
                raise ConnectionError("simulated lost commit")
            return post(path, params)

        post = w.direct.server.post
        w.direct.server.post = fail_commit
        assert "simulated lost commit" in fails(lambda: w.publish("work", 2, {"v": 2}))
        w.direct.server.post = post
        assert meta()["revision"] == 1
        assert get() == first
        # Crash after the object write and before the directory sees /publish.
        post = w.direct.server.post

        def crash(path, params):
            if path == "/publish":
                t.stop("server")
            return post(path, params)

        w.direct.server.post = crash
        failure = fails(lambda: w.publish("work", 2, {"v": 2}))
        w.direct.server.post = post
        t.start("server")
        assert meta()["revision"] == 1
        assert get() == first
        w.publish("work", 2, {"v": 2})
        assert get() == {"v": 2}
        assert meta()["revision"] == 2
        fails(lambda: w.publish("work", 1, {"stale": True}))
        assert get() == {"v": 2}
        print(
            json.dumps(
                dict(
                    mode=mode,
                    after_put_before_commit=failure,
                    previous_confirmed=True,
                    recovered_by_same_revision=True,
                    stale_rejected=True,
                )
            ),
            flush=True,
        )

# Unique sessions preserve every acknowledgement for the final audit.
rng = random.Random(615)
with fixture("http") as t:
    for round_no in range(1, 6):
        stop = Event()
        ready = Event()
        lock = Lock()
        hits = []
        attempts = []

        def stream(i):
            c = t.client("load" + str(i))
            for j in range(60):
                if stop.is_set():
                    break
                alias = f"a{round_no}-{j}"
                data = dict(lane=i, round=round_no, seq=j, pad="y" * 16384)
                try:
                    receipt = c.publish(alias, 1, data)
                    with lock:
                        hits.append(
                            (receipt["session"], receipt["meta"]["version"], data)
                        )
                        if len(hits) >= 40:
                            ready.set()
                except (OSError, RuntimeError) as e:
                    attempts.append((alias, str(e)[:120]))
                    break

        with ThreadPoolExecutor(8) as pool:
            jobs = [pool.submit(stream, i) for i in range(8)]
            assert ready.wait(8)
            time.sleep(rng.uniform(0.001, 0.025))
            t.stop("store")
            time.sleep(0.02)
            stop.set()
            for f in jobs:
                f.result()
        t.start("store")
        assert hits and attempts
        if round_no == 1:
            audit = []
        audit += hits
        c = t.client("verify")

        def inspect(item):
            sid, digest, expected = item
            data = c.direct.store.request(
                "/v2/sessions/" + sid + "?version=" + digest,
                method="GET",
                size=len(json.dumps(expected, separators=(",", ":")).encode()),
            )
            assert json.loads(data) == expected

        with ThreadPoolExecutor(8) as pool:
            list(pool.map(inspect, audit))
        print(
            json.dumps(
                dict(
                    kill=round_no,
                    acks=len(hits),
                    interrupted=len(attempts),
                    verified=len(audit),
                )
            ),
            flush=True,
        )
    t.stop("store")
    files = [
        f
        for f in Path(t.tmp, "bodies").rglob("*")
        if f.is_file() and f.read_bytes()[:16] == b"SQLite format 3\x00"
    ]
    assert files
    for f in files:
        with sqlite3.connect(f) as db:
            result = db.execute("pragma integrity_check").fetchall()
            assert result == [("ok",)], result
            print("SQLite integrity_check OK")
