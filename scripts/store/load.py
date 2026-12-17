from lab import fixture, read
from time import perf_counter as now
from concurrent.futures import ThreadPoolExecutor
from threading import Barrier
import math
import json
import os

workers = int(os.getenv("WORKERS", "8"))
duration = float(os.getenv("DURATION", "10"))


def timed(fn, samples):
    def wrap(*args, **kwargs):
        start = now()
        result = fn(*args, **kwargs)
        samples.append((now() - start) * 1000)
        return result

    return wrap


for mode in ["http", "s3"]:
    for kib in (16, 256):
        with fixture(mode) as t:
            lanes = []
            for lane in range(workers):
                w, r, active, sid = t.pair(lane)
                assert read(r, active, sid) == dict(lane=lane)
                stats = {"publish": [], "fetch": []}
                for client, op, name in ((w, "publish", "write"), (r, "fetch", "read")):
                    store = client.direct.store
                    attr = name if mode == "s3" else "request"
                    setattr(store, attr, timed(getattr(store, attr), stats[op]))
                lanes.append([w, r, active, sid, 1, None, stats])
            for op in ("publish", "fetch"):
                times = []
                barrier = Barrier(workers, action=lambda: times.append(now()))

                def run(lane):
                    w, r, active, sid, rev, body, stats = lanes[lane]
                    lat = []
                    errors = []
                    barrier.wait()
                    while now() < times[0] + duration:
                        if op == "publish":
                            rev += 1
                            header = "%03d/%012d/" % (lane, rev)
                            payload = header + "x" * (kib * 1024 - 2 - len(header))
                        start = now()
                        try:
                            if op == "publish":
                                desc = w.publish("work", rev, payload)
                                assert desc["meta"]["size"] == 1024 * kib
                                body = payload
                            else:
                                assert read(r, active, sid) == body
                            lat.append((now() - start) * 1000)
                        except Exception as exc:
                            errors.append(str(exc)[:150])
                            if len(errors) > 25:
                                break
                    lanes[lane][4:6] = [rev, body]
                    return lat, stats[op], errors, now()

                with ThreadPoolExecutor(workers) as pool:
                    results = list(pool.map(run, range(workers)))
                elapsed = max(row[3] for row in results) - times[0]

                def quantile(xs):
                    v = sorted(xs)
                    return (
                        [
                            round(v[math.ceil(p * len(v)) - 1], 2)
                            for p in (0.5, 0.95, 0.99)
                        ]
                        if v
                        else []
                    )

                samples, storage, err = [
                    sum((r[i] for r in results), []) for i in range(3)
                ]
                print(
                    json.dumps(
                        dict(
                            store=mode,
                            KiB=kib,
                            op=op,
                            workers=workers,
                            seconds=round(elapsed, 3),
                            ok=len(samples),
                            errors=len(err),
                            sample_error=err[:1],
                            ops_s=round(len(samples) / elapsed, 1),
                            e2e_ms=quantile(samples),
                            storage_ms=quantile(storage),
                        )
                    ),
                    flush=True,
                )
                assert not err and len(samples) == len(storage) > 0
            for w, r, active, sid, rev, body, stats in lanes:
                assert read(r, active, sid) == body
