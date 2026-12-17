"""Measure the HTTP SQLite Store independently of the registry after seeding."""

from lab import fixture
from concurrent.futures import ThreadPoolExecutor
from time import perf_counter as now
from threading import Barrier
import hashlib
import json
import math
import os

n = int(os.getenv("WORKERS", "8"))
seconds = float(os.getenv("DURATION", "10"))
for kib in (16, 256):
    with fixture("http") as lab:
        states = []
        for i in range(n):
            c = lab.client("writer" + str(i))
            p = c.publish("file", 1, "start")
            states.append(
                [c.direct.store, "/v2/sessions/" + p["session"], p["meta"], None]
            )
        lab.stop("server")
        for method in ["PUT", "GET"]:
            clock = []
            gate = Barrier(n, action=lambda: clock.append(now()))

            def run(i):
                store, path, m, body = states[i]
                samples = []
                errors = []
                gate.wait()
                while now() < clock[0] + seconds:
                    try:
                        start = now()
                        if method == "PUT":
                            base = m["version"]
                            rev = m["revision"] + 1
                            prefix = f'"{i}:{rev}:'.encode()
                            body = prefix + b"x" * (kib * 1024 - len(prefix) - 1) + b'"'
                            m.update(
                                revision=rev,
                                version=hashlib.sha256(body).hexdigest(),
                                size=len(body),
                            )
                            reply = store.request(
                                path,
                                body,
                                method="PUT",
                                headers={
                                    "Bard-Meta": json.dumps(m),
                                    "Bard-Base-Version": base,
                                    "Bard-Base-Revision": str(rev - 1),
                                    "Content-Type": "application/octet-stream",
                                },
                            )
                            assert (
                                reply["version"] == m["version"]
                                and reply["revision"] == rev
                            )
                        else:
                            result = store.request(
                                path + "?version=" + m["version"],
                                method="GET",
                                size=len(body),
                            )
                            assert result == body
                        samples.append(1000 * (now() - start))
                    except Exception as e:
                        errors.append(repr(e)[:130])
                        if len(errors) > 10:
                            break
                states[i][3] = body
                return samples, errors, now()

            with ThreadPoolExecutor(n) as pool:
                results = list(pool.map(run, range(n)))
            elapsed = max(row[2] for row in results) - clock[0]
            times = sorted(sum((row[0] for row in results), []))
            errors = sum((row[1] for row in results), [])
            print(
                json.dumps(
                    dict(
                        backend="HTTP SQLite",
                        KiB=kib,
                        workers=n,
                        seconds=round(elapsed, 3),
                        op=method,
                        ok=len(times),
                        errors=len(errors),
                        sample_error=errors[:1],
                        ops_s=round(len(times) / elapsed, 1),
                        ms=[
                            round(times[math.ceil(len(times) * q) - 1], 2)
                            for q in (0.50, 0.95, 0.99)
                        ]
                        if times
                        else [],
                    )
                ),
                flush=True,
            )
            assert not errors and times
