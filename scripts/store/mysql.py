"""Run via scripts/mysql-tcp-test.sh --store with disposable MySQL and S3."""

import json
import logging
import os
import signal
import subprocess
import sys
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from hashlib import sha256
from http.client import HTTPConnection
from pathlib import Path

import boto3
from moto.server import create_backend_app
from werkzeug.serving import make_server

root = Path(sys.argv[1])
mysql_port = int(sys.argv[2])
bucket = "bard-test-index"
barrier = None
unavailable = threading.Event()
attempted = threading.Event()
s3 = create_backend_app("s3")


def objects(env, respond):
    # Emulate storage that ignores conditional writes.
    if env["REQUEST_METHOD"] == "PUT":
        env.pop("HTTP_IF_MATCH", None)
        env.pop("HTTP_IF_NONE_MATCH", None)
        if unavailable.is_set():
            attempted.set()
            respond("403 Forbidden", [("Content-Type", "application/xml")])
            return [b"<Error><Code>AccessDenied</Code></Error>"]
    return s3(env, respond)


def sql(query):
    return subprocess.check_output(
        [
            "mysql",
            f"--defaults-file={root}/client.cnf",
            "--protocol=SOCKET",
            f"--socket={root}/mysql.sock",
            "-uroot",
            "-BN",
            "bard_index",
            "-e",
            query,
        ],
        text=True,
    ).strip()


def stop(proc):
    if proc.poll() is None:
        proc.kill()
        proc.wait(timeout=10)


def run(stack, address):
    global barrier
    client = boto3.client("s3", endpoint_url="http://" + address)
    client.create_bucket(Bucket=bucket)
    config = f"""store:
  listen: 127.0.0.1:0
  storage:
    type: s3
    endpoint: {address}
    region: us-east-1
    insecure: true
    bucket: {bucket}
  mysql:
    address: 127.0.0.1:{mysql_port}
    database: bard_index
    user: idx
    passwordEnv: BARD_INDEX_PASSWORD
    ca: "{root}/ca.pem"
"""

    def launch(contents, reject=False, slot=None):
        if not os.getenv("BARD_INDEX_BINARY"):
            contents = contents.replace(
                "    database: bard_index",
                f"    database: bard_index\n    stateDir: {root}/queue-{slot or time.time_ns()}\n    maxPending: 8",
            )
        path = root / "components.yaml"
        path.write_text(contents, encoding="utf-8")
        log = root / f"store-{time.time_ns()}.log"
        with log.open("w") as output:
            proc = subprocess.Popen(
                [root / "bard", "server", path],
                stdout=output,
                stderr=subprocess.STDOUT,
                cwd=root,
            )
        stack.callback(stop, proc)
        for _ in range(250):
            lines = log.read_text()
            if proc.poll() is not None:
                assert reject and proc.returncode != 0 and "store.mysql" in lines, lines
                return
            if "store listening on" in lines and (
                "registry:" not in contents or "server listening on" in lines
            ):
                assert not reject, lines
                return proc, lines.split("store listening on ")[1].splitlines()[0]
            time.sleep(0.04)
        raise RuntimeError(log.read_text())

    launch(config + "    tls: false\n", reject=True)  # MySQL account requires SSL.
    launch(config.replace(f'"{root}/ca.pem"', '""'), reject=True)
    registry = (root / "server.yaml").read_text().replace("/replica", "/combined")
    # One process uses different database users, passwords and TLS policies.
    first, a = launch(registry + config)
    _, b = launch(config + "    tls: true\n")
    _, c = launch(
        config.replace("user: idx", "user: plain").replace("ca.pem", "unused.pem")
        + "    tls: false\n"
    )
    peers = [a, b, c]

    def request(
        peer,
        body=None,
        revision=None,
        base=None,
        version=None,
        namespace="default",
        expiry=None,
        ticket=None,
        event=False,
        alias="job",
    ):
        headers = {"Bard-Node": "worker", "Bard-Namespace": namespace}
        path = "/v2/sessions/worker/" + alias
        if ticket:
            path += "?receipt=" + ticket
        if version:
            path += "?version=" + version
        if body is not None:
            if barrier is not None:
                barrier.wait(timeout=10)
            if event:
                headers["Bard-Max-Bytes"] = "10000"
            meta = {
                "harness": "x-work",
                "provider": "x-work",
                "format": "session-json",
                "size": len(body),
                "count": 1,
                "version": sha256(body).hexdigest(),
                "revision": revision,
            }
            if expiry:
                meta["expires_at"] = expiry
            headers["Bard-Meta"] = json.dumps(meta)
            if base:
                headers["Bard-Base-Version"] = base["version"]
                headers["Bard-Base-Revision"] = str(base["revision"])
        conn = HTTPConnection(peer, timeout=20)
        try:
            conn.request(
                "GET" if body is None else ("POST" if event else "PUT"),
                path,
                body,
                headers,
            )
            response = conn.getresponse()
            return response.status, response.read()
        finally:
            conn.close()

    if os.getenv("BARD_INDEX_BENCH"):
        from mysql_load import measure

        return measure(peers, root)

    unavailable.set()
    receipt = previous = None
    rounds = int(os.environ.get("BARD_CAS_ROUNDS", "32"))
    with ThreadPoolExecutor(3) as pool:
        for turn in range(rounds):
            barrier = threading.Barrier(3)
            rev = receipt["revision"] + 1 if receipt else 1
            bodies = [f"turn-{turn}-lane-{i}".encode() for i in range(3)]
            revisions = [rev + (i if turn % 2 else 0) for i in range(3)]
            jobs = [
                pool.submit(request, peer, bodies[i], revisions[i], receipt)
                for i, peer in enumerate(peers)
            ]
            results = [job.result() for job in jobs]
            barrier = None
            codes = [r[0] for r in results]
            assert sorted(codes) == [200, 409, 409], results
            winner = codes.index(200)
            current = bodies[winner]
            committed = json.loads(results[winner][1])
            assert committed["version"] == sha256(current).hexdigest()
            assert committed["revision"] == revisions[winner]
            for peer in peers:
                assert request(peer) == (200, current)
                if receipt:
                    assert request(peer, version=receipt["version"]) == (200, previous)
            replay = request(b, current, committed["revision"], receipt)
            assert replay[0] == 200 and json.loads(replay[1]) == committed, replay
            assert request(c, b"delayed", rev + 1000, receipt)[0] == 409
            receipt, previous = committed, current

    print(
        f"{rounds} races across 3 Store processes: {rounds} commits, {rounds * 2} conflicts"
    )
    assert attempted.wait(4), "no async upload attempted"
    assert request(c) == (200, previous)
    unavailable.clear()
    for _ in range(200):
        if (
            client.list_objects_v2(Bucket=bucket)["KeyCount"] == 2
            and sql("SELECT count(*) FROM bard_store_objects") == "2"
        ):
            break
        time.sleep(0.1)
    else:
        raise RuntimeError("unbounded object retention")
    # A failed head update must roll back the body too.
    sql(
        "CREATE TRIGGER fail_commit BEFORE UPDATE ON bard_store_heads "
        "FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='injected failure'"
    )
    try:
        assert request(b, b"uncommitted", rev + 30, receipt)[0] == 502
    finally:
        sql("DROP TRIGGER fail_commit")
    assert request(c) == (200, previous)
    assert client.list_objects_v2(Bucket=bucket)["KeyCount"] == 2
    assert sql("SELECT count(*) FROM bard_store_objects") == "2"
    updated = b"after-rollback"
    status, new = request(c, updated, rev + 31, receipt)
    assert status == 200
    assert request(b, version=receipt["version"]) == (200, previous)
    receipt, previous = json.loads(new), updated
    for _ in range(100):
        if client.list_objects_v2(Bucket=bucket)["KeyCount"] == 2:
            break
        time.sleep(0.1)
    else:
        raise RuntimeError("orphan cleanup failed")
    stop(first)
    restarted, d = launch(config, slot="d")
    assert request(d) == (200, previous)
    _, other = launch(config.replace("store:\n", "store:\n  namespace: other\n"))
    assert request(other, namespace="other")[0] == 404
    assert (
        request(other, b"other", 1, namespace="other", expiry=int(time.time()) + 2)[0]
        == 200
    )
    assert request(c) == (200, previous)
    sql("RENAME TABLE bard_store_heads TO paused_heads")
    try:
        assert request(d)[0] == 502
        assert request(b, b"offline", rev + 32, receipt)[0] == 502
    finally:
        sql("RENAME TABLE paused_heads TO bard_store_heads")
    assert request(d) == (200, previous)
    time.sleep(2.1)
    assert request(other, namespace="other")[0] == 404
    assert request(other, b"fresh", 1, namespace="other")[0] == 200
    assert request(d) == (200, previous)
    # Stop the actual DB, not the HTTP servers. All competitors start
    # from one version and must preserve its precondition after restart.
    peers = [d, b, c]
    for peer in peers:
        assert request(peer, version=receipt["version"]) == (200, previous)
    status, raw = request(b, b'{"op":"a"}', 1, event=True, alias="events")
    assert status == 200, raw
    event_base = json.loads(raw)
    pid = int((root / "mysql.pid").read_text())
    os.kill(pid, signal.SIGSTOP)
    try:
        assert request(b, version=receipt["version"]) == (200, previous)
        assert request(b)[0] == 502
        assert request(b, version="0" * 64)[0] == 502
        with ThreadPoolExecutor(3) as pool:
            bodies = [f"offline-{i}".encode() for i in range(3)]
            jobs = [
                pool.submit(request, p, bodies[i], rev + 32, receipt)
                for i, p in enumerate(peers)
            ]
            results = [job.result() for job in jobs]
        assert [x[0] for x in results] == [202] * 3, results
        tickets = [json.loads(x[1])["receipt_id"] for x in results]
        for i, peer in enumerate(peers):
            assert request(peer, ticket=tickets[i])[0] == 202
            assert request(peer, ticket=tickets[(i + 1) % 3])[0] == 404
        status, raw = request(
            b, b'{"op":"b"}', 2, event_base, event=True, alias="events"
        )
        assert status == 202, raw
        event_ticket = json.loads(raw)["receipt_id"]
        assert request(b, ticket=event_ticket)[0] == 404
        stop(restarted)
        _, peers[0] = launch(config, slot="d")
        assert request(peers[0], ticket=tickets[0])[0] == 202
    finally:
        os.kill(pid, signal.SIGCONT)
    for _ in range(180):
        results = [request(peer, ticket=tickets[i]) for i, peer in enumerate(peers)]
        codes = [x[0] for x in results]
        event_code, event_receipt = request(b, ticket=event_ticket, alias="events")
        if 202 not in codes and event_code != 202:
            break
        time.sleep(0.1)
    assert sorted(codes) == [200, 409, 409], results
    assert event_code == 200, event_receipt
    status, event_body = request(c, alias="events")
    assert status == 200 and json.loads(event_body)["events"] == [
        {"op": "a"},
        {"op": "b"},
    ]
    assert (
        json.loads(event_receipt)["receipt"]["version"]
        == sha256(event_body).hexdigest()
    )
    assert json.loads(event_receipt)["receipt"]["size"] == len(event_body)
    winner = codes.index(200)
    assert (
        json.loads(results[winner][1])["receipt"]["version"]
        == sha256(bodies[winner]).hexdigest()
    )
    for peer in peers:
        assert request(peer) == (200, bodies[winner])
    print(
        "MySQL stopped: 3 accepted; restart during outage; recovery: 1 committed, 2 conflicts"
    )
    print(
        "Independent TLS, rollback, cleanup, replay, restart, namespace, expiry and index outage passed"
    )


if __name__ == "__main__":
    os.environ.update(
        AWS_ACCESS_KEY_ID="test",
        AWS_SECRET_ACCESS_KEY="test",
        AWS_DEFAULT_REGION="us-east-1",
        NO_PROXY="127.0.0.1,localhost",
    )
    os.environ.pop("AWS_SESSION_TOKEN", None)
    logging.getLogger("werkzeug").setLevel(logging.ERROR)
    with ExitStack() as stack:
        http = make_server("127.0.0.1", 0, objects, threaded=True)
        stack.callback(http.server_close)
        threading.Thread(target=http.serve_forever, daemon=True).start()
        stack.callback(http.shutdown)
        run(stack, f"127.0.0.1:{http.server_port}")
