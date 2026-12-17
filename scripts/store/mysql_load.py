"""Three-replica HTTP benchmark. Invoked from the disposable MySQL fixture."""

import json
import math
import os
import signal
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from hashlib import sha256
from http.client import HTTPConnection
from pathlib import Path


def measure(peers, root):
    workers = int(os.getenv("WORKERS", "8"))
    duration = float(os.getenv("DURATION", "4"))
    size = int(os.getenv("KIB", "64")) * 1024
    assert workers > 0 and duration > 0 and size >= 1024
    # Use technical text with varied content, not a zero-filled buffer.
    corpus = (Path(__file__).resolve().parents[2] / "docs/reference.md").read_bytes()
    sample = json.dumps(
        (corpus * (size // len(corpus) + 1))[:size].decode("utf-8", "ignore")
    ).encode()
    sample = sample[1 : size - 72].rstrip(b"\\")
    sample = sample[: sample.rfind(b" ")]
    pending = {}
    states = []
    for i in range(workers):
        sessions = [HTTPConnection(p, timeout=15) for p in peers]
        states.append([sessions, 0, b"", ""])

    def op(i, turn, write):
        sessions, rev, data, digest = states[i]
        conn = sessions[(turn + i) % len(peers)]
        path = f"/v2/sessions/worker/job{i}"
        headers = {"Bard-Node": "worker", "Bard-Namespace": "default"}
        if write:
            if rev:
                headers.update(
                    {"Bard-Base-Version": digest, "Bard-Base-Revision": str(rev)}
                )
            data = (
                b'{"turn":"'
                + f"{i}/{rev + 1}".encode()
                + b'","text":"'
                + sample
                + b'"}'
            ).ljust(size)
            assert len(data) == size
            digest = sha256(data).hexdigest()
            headers["Bard-Meta"] = json.dumps(
                {
                    "harness": "x-work",
                    "provider": "x-work",
                    "format": "session-json",
                    "size": size,
                    "count": 1,
                    "revision": rev + 1,
                    "version": digest,
                }
            )
            conn.request("PUT", path, data, headers)
        else:
            conn.request("GET", path + "?version=" + digest, headers=headers)
        reply = conn.getresponse()
        result = reply.read()
        if reply.status == 202 and write:
            ticket = json.loads(result)["receipt_id"]
            pending[i] = (conn, path + "?receipt=" + ticket, data, digest)
        if reply.status != 200:
            return reply.status
        if write:
            receipt = json.loads(result)
            assert receipt["revision"] == rev + 1 and receipt["version"] == digest
            states[i][1:] = rev + 1, data, digest
        else:
            assert result == data
        return 200

    for i in range(workers):
        assert op(i, 0, True) == 200
        for peer in range(len(peers)):
            assert op(i, peer, False) == 200

    with ThreadPoolExecutor(workers) as pool:
        for phase, every in [("read", 0), ("90/10", 10), ("80/20", 5), ("write", 1)]:
            clock = []
            start = threading.Barrier(
                workers, action=lambda clock=clock: clock.append(time.monotonic())
            )

            def lane(i, start=start, clock=clock, every=every, phase=phase):
                start.wait()
                samples = []
                while time.monotonic() < clock[0] + duration:
                    t = time.monotonic()
                    turn = len(samples)
                    status = op(i, turn, every and (turn + i) % every == 0)
                    assert status == 200, (phase, i, status)
                    samples.append((time.monotonic() - t) * 1000)
                return samples, time.monotonic()

            results = list(pool.map(lane, range(workers)))
            elapsed = max(x[1] for x in results) - clock[0]
            times = sorted(t for values, _ in results for t in values)
            print(
                json.dumps(
                    {
                        "phase": phase,
                        "workers": workers,
                        "kib": size // 1024,
                        "ok": len(times),
                        "qps": round(len(times) / elapsed, 1),
                        "p95_ms": round(times[math.ceil(0.95 * len(times)) - 1], 2),
                        "p99_ms": round(times[math.ceil(0.99 * len(times)) - 1], 2),
                    }
                ),
                flush=True,
            )
            time.sleep(1)
        for i in range(workers):
            for peer in range(len(peers)):
                assert op(i, peer, False) == 200
        # Pause only the disposable database whose pid file is in this fixture.
        pid = int((root / "mysql.pid").read_text())
        os.kill(pid, signal.SIGSTOP)
        try:
            t = time.monotonic()
            reads = list(pool.map(lambda i: op(i, 0, False), range(workers)))
            read_ms = round(1000 * (time.monotonic() - t), 1)
            writes = list(pool.map(lambda i: op(i, 0, True), range(workers)))
            if os.getenv("BARD_INDEX_BINARY"):
                assert all(x >= 500 for x in writes), writes
            else:
                assert reads == [200] * workers and writes == [202] * workers, (
                    reads,
                    writes,
                )
        finally:
            os.kill(pid, signal.SIGCONT)
        t = time.monotonic()
        for i, (conn, path, data, digest) in pending.items():
            while True:
                conn.request(
                    "GET",
                    path,
                    headers={"Bard-Node": "worker", "Bard-Namespace": "default"},
                )
                reply = conn.getresponse()
                result = reply.read()
                if reply.status == 200:
                    receipt = json.loads(result)["receipt"]
                    assert (
                        receipt["version"] == digest
                        and receipt["revision"] == states[i][1] + 1
                    )
                    states[i][1:] = receipt["revision"], data, digest
                    break
                assert reply.status == 202 and time.monotonic() - t < 20, result
                time.sleep(0.05)
        for i in range(workers):
            assert op(i, 1, True) == 200
            assert op(i, 2, False) == 200
        print(
            {
                "outage_reads": reads.count(200),
                "read_ms": read_ms,
                "accepted": writes.count(202),
                "committed_after_recovery": len(pending),
                "recovery_batch_ms": round(1000 * (time.monotonic() - t), 1),
            },
            flush=True,
        )
    for sessions, *_ in states:
        for conn in sessions:
            conn.close()
