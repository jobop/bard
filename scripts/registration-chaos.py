"""Exercise the private two-replica fixture created by server-load.sh."""

import hashlib
import http.client
import json
import os
import random
import signal
import socket
import subprocess
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

PORTS = (28600, 28604)
WORKERS = int(os.environ.get("WORKERS", "32"))
ROUNDS = int(os.environ.get("CHAOS_ROUNDS", "8"))
SEED = int(os.environ.get("CHAOS_SEED", str(time.time_ns())))
DISCONNECT = (ConnectionError, http.client.IncompleteRead)


def request(port, path, node=None, body=None, sent=None):
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=4)
    try:
        headers = {"Bard-Namespace": "chaos", "Bard-Node": node} if node else {}
        conn.request("POST" if node else "GET", path, body, headers)
        if sent:
            sent()
        response = conn.getresponse()
        data = response.read()
        if response.status == 503 and not node:
            return None
        if response.status != 200:
            raise RuntimeError(f"{port} {path} HTTP {response.status}: {data[:160]}")
        return json.loads(data)
    finally:
        conn.close()


def start(servers, port):
    with open(f"{port}.log", "ab") as log:
        child = subprocess.Popen(
            ["./bard", "server", f"{port}.json"], stdout=log, stderr=subprocess.STDOUT
        )
    servers[port] = child
    deadline = time.monotonic() + 10
    while child.poll() is None and time.monotonic() < deadline:
        try:
            if request(port, "/readyz") is True:
                return
        except ConnectionRefusedError:
            pass
        time.sleep(0.02)
    raise RuntimeError(f"replica {port} failed to start, exit={child.poll()}")


def crash(child):
    if child.poll() is not None:
        raise RuntimeError(f"unexpected server exit {child.returncode}")
    child.kill()
    if child.wait(timeout=5) != -signal.SIGKILL:
        raise RuntimeError("server was not killed by the test")


def wave(pool, servers, victim, threshold, turn, expected):
    survivor = next(p for p in PORTS if p != victim)
    lock = threading.Lock()
    killed = threading.Event()
    inflight = accepted = interrupted = at_kill = 0

    def maybe_crash():
        nonlocal at_kill
        # If the threshold ACK drains the last outstanding request, fire
        # on the next send, before that worker reads its response.
        if not killed.is_set() and accepted >= threshold and inflight > 0:
            at_kill = inflight
            crash(servers[victim])
            killed.set()

    def sent():
        nonlocal inflight
        with lock:
            inflight += 1
            maybe_crash()

    def register(i):
        nonlocal inflight, accepted, interrupted
        # Each logical write has a fresh key. Never overwrite a successful
        # registration, even after failover. Replay only an ambiguous request.
        node = f"n{turn}-{i}"
        sid = node + "/work"
        version = hashlib.sha256(sid.encode()).hexdigest()
        meta = dict(harness="pi", provider="pi", count=i+1, version=version,
                    size=len(sid), format="visible-json", revision=1, started_at=int(time.time()))
        conn = http.client.HTTPConnection("127.0.0.1", 28608, timeout=5)
        try:
            headers = {"Bard-Namespace": "chaos", "Bard-Node": node, "Bard-Meta": json.dumps(meta)}
            path = "/v2/sessions/" + sid
            conn.request("PUT", path, sid, headers)
            receipt = json.loads(conn.getresponse().read())
            if receipt["version"] != version or receipt["revision"] != meta["revision"] or receipt["started_at"] != meta["started_at"] or receipt["expires_at"] <= receipt["started_at"]:
                raise RuntimeError(f"store write mismatch for {sid}")
            conn.request("GET", path + "?version=" + version, headers=headers)
            if conn.getresponse().read() != sid.encode():
                raise RuntimeError(f"store read mismatch for {sid}")
        finally:
            conn.close()
        meta.update(address="127.0.0.1:28608", retrieval="http")
        body = json.dumps(dict(session=sid, meta=meta))
        target = victim if i % 2 == 0 and not killed.is_set() else survivor
        try:
            ack = request(
                target, "/publish", node, body, sent if target == victim else None
            )
        except DISCONNECT:
            if target != victim or not killed.wait(1):
                raise
            with lock:
                interrupted += 1
            ack = request(survivor, "/publish", node, body)
        if ack is not True:
            raise RuntimeError(f"invalid acknowledgement for {sid}")
        with lock:
            if target == victim and not killed.is_set():
                inflight -= 1
                accepted += 1
                maybe_crash()
        return sid, (version, i + 1)

    # Schedule the kill by acknowledged progress, not CPU-dependent sleeps.
    batch = dict(pool.map(register, range(WORKERS * 4)))
    if not killed.is_set():
        raise RuntimeError(f"round {turn}: no kill during concurrent registration")
    # Demand an independent successful publication while the victim is down.
    sid, value = register(WORKERS * 4)
    batch[sid] = value
    expected.update(batch)
    start(servers, victim)
    print(
        f"round={turn} killed={victim} ack_before_kill={accepted} "
        f"inflight={at_kill} retries={interrupted} survivor={survivor} "
        f"ack_total={len(expected)}",
        flush=True,
    )
    return interrupted


def converge(expected):
    deadline = time.monotonic() + 20
    state = {}
    while time.monotonic() < deadline:
        views = []
        for port in PORTS:
            sync = request(port, "/syncz") or {}
            view = request(port, "/topology", "n1-0", "null")
            actual = {
                sid: (s["version"], s["count"])
                for sid, s in view.get("sessions", {}).items()
            }
            diff = expected.items() ^ actual.items()
            state[port] = (sync, len(diff), next(iter(diff), None))
            if (
                sync.get("synchronized")
                and sync.get("pending") == 0
                and not view.get("degraded")
                and view.get("version")
                and not diff
            ):
                views.append(view)
        if len(views) == 2 and views[0] == views[1]:
            return
        time.sleep(0.1)
    raise RuntimeError(
        f"replicas did not converge (sync, differences, sample): {state}"
    )


def main():
    if not 4 <= WORKERS <= 128 or not 2 <= ROUNDS <= 100:
        raise ValueError("expected WORKERS=4..128 and CHAOS_ROUNDS=2..100")
    # Refuse an occupied port before sending any synthetic registrations.
    for port in PORTS:
        with socket.create_server(("127.0.0.1", port)):
            pass
    rng = random.Random(SEED)
    victims = list(PORTS) + rng.choices(PORTS, k=ROUNDS - 2)
    rng.shuffle(victims)
    print(
        f"registration chaos: seed={SEED} workers={WORKERS} rounds={ROUNDS}", flush=True
    )
    servers, expected = {}, {}
    retries = 0
    try:
        for port in PORTS:
            start(servers, port)
        began = time.monotonic()
        with ThreadPoolExecutor(max_workers=WORKERS) as pool:
            for turn, victim in enumerate(victims, 1):
                retries += wave(
                    pool, servers, victim, rng.randint(2, WORKERS), turn, expected
                )
        stopped = time.monotonic()
        converge(expected)
        lag = time.monotonic() - stopped
        for child in servers.values():
            crash(child)
        Path("acks.json").write_text(json.dumps(expected))
        print(
            f"Both topologies match all {len(expected)} acknowledgements, "
            f"retries={retries}, convergence={lag:.3f}s, elapsed={time.monotonic() - began:.2f}s"
        )
    finally:
        for child in servers.values():
            if child.poll() is None:
                child.kill()
                child.wait()


if __name__ == "__main__":
    # SIGTERM should also unwind the fixture and reap both child processes.
    def terminate(signum, frame):
        raise SystemExit(128 + signum)

    signal.signal(signal.SIGTERM, terminate)
    main()
