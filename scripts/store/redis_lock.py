"""Disposable Redis + S3 without conditional writes. Run after building ./bard."""

import io
import json
import logging
import os
import subprocess
import sys
import tempfile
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
from lab import port

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / "sdk/python"))
from bard_sdk import Bard

bucket = "bard-redis-test"
binary = Path("bard").resolve(strict=True)
s3 = create_backend_app("s3")
blocked = threading.Event()
release = threading.Event()
completed = threading.Event()
reject = threading.Event()
failed = threading.Event()
uploads = []
held_body = b"delayed"


def objects(env, respond):
    if env["REQUEST_METHOD"] == "PUT" and "/bard/index/" in env["PATH_INFO"]:
        env.pop("HTTP_IF_MATCH", None)
        env.pop("HTTP_IF_NONE_MATCH", None)
        data = env["wsgi.input"].read(int(env["CONTENT_LENGTH"]))
        env["wsgi.input"] = io.BytesIO(data)
        uploads.append(data)
        if reject.is_set():
            failed.set()
            respond("403 Forbidden", [("Content-Type", "application/xml")])
            return [b"<Error><Code>AccessDenied</Code></Error>"]
        if held_body in data and not blocked.is_set():
            blocked.set()
            assert release.wait(30)
            result = s3(env, respond)
            completed.set()
            return result
    return s3(env, respond)


def wait(check, what, timeout=15):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        if check():
            return
        time.sleep(0.05)
    raise AssertionError("timeout: " + what)


def stop(proc):
    if proc.poll() is None:
        proc.kill()
        proc.wait(timeout=10)


def request(
    peer,
    data=None,
    revision=1,
    base=None,
    version="",
    ns="default",
    alias="job",
    ticket="",
    expiry=None,
    event=False,
):
    headers = {"Bard-Node": "worker", "Bard-Namespace": ns}
    path = "/v2/sessions/worker/" + alias
    if ticket:
        path += "?receipt=" + ticket
    if version:
        path += "?version=" + version
    if data is not None:
        meta = dict(
            harness="x-test",
            provider="x-test",
            format="session-json",
            size=len(data),
            count=1,
            revision=revision,
            version=sha256(data).hexdigest(),
        )
        if expiry:
            meta["expires_at"] = expiry
        headers["Bard-Meta"] = json.dumps(meta)
        if base:
            headers["Bard-Base-Version"] = base["version"]
            headers["Bard-Base-Revision"] = str(base["revision"])
        if event:
            headers["Bard-Max-Bytes"] = "10000"
    c = HTTPConnection(peer, timeout=15)
    try:
        c.request("GET" if data is None else ("POST" if event else "PUT"), path, data, headers)
        res = c.getresponse()
        return res.status, res.read()
    finally:
        c.close()


def run(stack, root):
    http = make_server("127.0.0.1", 0, objects, threaded=True)
    stack.callback(http.server_close)
    threading.Thread(target=http.serve_forever, daemon=True).start()
    stack.callback(http.shutdown)
    stack.callback(release.set)
    addr = f"127.0.0.1:{http.server_port}"
    client = boto3.client("s3", endpoint_url="http://" + addr)
    client.create_bucket(Bucket=bucket)
    rport = str(port())

    def cli(*args):
        return subprocess.check_output(
            ["redis-cli", "-h", "127.0.0.1", "-p", rport, "--raw", *args],
            text=True,
            timeout=3,
            stderr=subprocess.DEVNULL,
        ).strip()

    def start_db():
        proc = subprocess.Popen(
            [
                "redis-server",
                "--bind",
                "127.0.0.1",
                "--port",
                rport,
                "--dir",
                str(root),
                "--requirepass",
                os.environ["REDISCLI_AUTH"],
                "--appendonly",
                "yes",
                "--appendfsync",
                "always",
                "--save",
                "",
            ],
            stdout=subprocess.DEVNULL,
        )
        stack.callback(stop, proc)

        def ping():
            assert proc.poll() is None
            try:
                return cli("ping") == "PONG"
            except subprocess.CalledProcessError:
                return False

        wait(ping, "Redis")
        return proc

    db = start_db()
    print(subprocess.check_output(["redis-server", "--version"], text=True).strip(), flush=True)

    def launch(slot, ns="default", listen="127.0.0.1:0"):
        cfg = root / f"{slot}.yaml"
        cfg.write_text(f"""store:
  namespace: {ns}
  listen: {listen}
  storage: {{type: s3, endpoint: {addr}, bucket: {bucket}, region: us-east-1, insecure: true}}
  redis:
    address: 127.0.0.1:{rport}
    passwordEnv: REDISCLI_AUTH
    tls: false
    stateDir: {root}/queue-{slot}
    maxPending: 1
""")
        log = root / f"{slot}.log"
        with log.open("w") as f:
            proc = subprocess.Popen(
                [binary, "server", cfg], cwd=root, stdout=f, stderr=subprocess.STDOUT
            )
        stack.callback(stop, proc)

        def ready():
            assert proc.poll() is None, log.read_text()
            return "store listening on " in log.read_text()

        wait(ready, "Store")
        return proc, log.read_text().split("store listening on ")[1].splitlines()[0]

    count = int(os.environ.get("BARD_REDIS_REPLICAS", "3"))
    assert 3 <= count <= 100
    stores = [launch(i) for i in range(count)]
    peers = [addr for _, addr in stores]
    status, raw = request(peers[0], b"initial")
    assert status == 200, (status, raw)
    base = json.loads(raw)
    key = "bard/index/redis/v1/" + sha256(b"bard/none/v1/default/worker/job.json").hexdigest()

    def stored(data):
        try:
            return client.get_object(Bucket=bucket, Key=key)["Body"].read() == data
        except client.exceptions.NoSuchKey:
            return False

    wait(lambda: stored(b"initial"), "initial upload")
    gate = threading.Barrier(100)

    def compete(i):
        gate.wait(15)
        return request(peers[i % count], f"candidate-{i}".encode(), 2, base)

    with ThreadPoolExecutor(100) as pool:
        results = list(pool.map(compete, range(100)))
    codes = [r[0] for r in results]
    assert codes.count(200) == 1 and codes.count(409) == 99, codes
    i = codes.index(200)
    current = f"candidate-{i}".encode()
    base = json.loads(results[i][1])
    wait(lambda: stored(current), "CAS winner")
    assert all(request(p) == (200, current) for p in peers)
    assert client.list_objects_v2(Bucket=bucket)["KeyCount"] == 1
    print(
        f"{count} Store processes, 100 concurrent writers, 1 commit, 99 conflicts, 1 S3 object",
        flush=True,
    )
    status, raw = request(peers[1], held_body, 3, base)
    assert status == 200
    assert blocked.wait(10), uploads
    lock = cli("KEYS", "bard:store:*:lock")
    assert lock and len(lock.splitlines()) == 1
    owner = cli("GET", lock)
    assert 0 < int(cli("PTTL", lock)) <= 15000
    status, new = request(peers[2], b"newer", 4, json.loads(raw))
    assert status == 200
    # A slow object PUT does not block a new Redis commit. No second PUT
    # may start while the old lock is valid, and renewal must extend it.
    wait(lambda: int(cli("PTTL", lock)) < 12000, "lease age")
    wait(lambda: int(cli("PTTL", lock)) > 12500, "lease renewal")
    assert cli("GET", lock) == owner and not any(b"newer" in upload for upload in uploads)
    assert request(peers[0]) == (200, b"newer")
    assert cli("DEL", lock) == "1"
    wait(lambda: stored(b"newer"), "replacement upload")
    # Simulate a different owner. The first uploader must not release its lock.
    assert (
        cli(
            "EVAL",
            "if redis.call('EXISTS', KEYS[1]) == 1 then return 0 end "
            "redis.call('SET', KEYS[1], 'replacement') return redis.call('PEXPIRE', KEYS[1], 12000)",
            "1",
            lock,
        )
        == "1"
    )
    release.set()
    assert completed.wait(8)
    wait(lambda: stored(held_body), "old PUT arriving last")
    _, cold = launch("cold")
    assert request(cold) == (200, b"newer")
    assert request(cold, version=json.loads(raw)["version"]) == (200, held_body)
    assert cli("GET", lock) == "replacement"
    cli("DEL", lock)
    wait(lambda: stored(b"newer"), "digest repair after stale upload")
    assert client.list_objects_v2(Bucket=bucket)["KeyCount"] == 1
    print(
        "Renewal, forced lease loss, foreign unlock rejection and stale PUT repair passed", flush=True
    )
    reject.set()
    status, raw = request(peers[0], b"queued", 5, json.loads(new))
    assert status == 200 and failed.wait(8)
    assert request(cold) == (200, b"queued")
    reject.clear()
    wait(lambda: stored(b"queued"), "S3 recovery")
    other = launch("other", "other")[1]
    assert request(other, ns="other")[0] == 404
    assert request(other, b"private", ns="other", expiry=int(time.time()) + 4)[0] == 200
    wait(lambda: client.list_objects_v2(Bucket=bucket)["KeyCount"] == 2, "namespace")
    wait(lambda: client.list_objects_v2(Bucket=bucket)["KeyCount"] == 1, "expiration")
    assert stored(b"queued") and request(other, ns="other")[0] == 404
    base = json.loads(raw)
    assert request(cold, version=base["version"]) == (200, b"queued")
    for p, _ in stores[3:]:
        stop(p)
    peers = peers[:3]
    stop(db)
    assert request(cold, version=base["version"]) == (200, b"queued")
    assert request(cold)[0] == 502
    tickets = []
    for i, peer in enumerate(peers):
        code, data = request(peer, f"offline-{i}".encode(), 6, base)
        assert code == 202, (code, data)
        tickets.append(json.loads(data)["receipt_id"])
        assert request(peer, b"extra", alias="extra")[0] == 507
    stop(stores[0][0])
    peers[0] = launch(0)[1]
    assert request(peers[0], ticket=tickets[0])[0] == 202
    start_db()

    def outcomes():
        return [request(p, ticket=t)[0] for p, t in zip(peers, tickets)]

    wait(lambda: sorted(outcomes()) == [200, 409, 409], "offline receipts")
    winner = f"offline-{outcomes().index(200)}".encode()
    wait(lambda: stored(winner), "offline winner")
    receipts = cli("KEYS", "bard:store:*:receipt:*").splitlines()
    assert receipts and all(int(cli("TTL", k)) > 0 for k in receipts)
    bodies = cli("KEYS", "bard:store:*:body").splitlines()
    assert bodies and all(int(cli("TTL", k)) > 0 for k in bodies)
    assert client.list_objects_v2(Bucket=bucket)["KeyCount"] == 1
    assert all(request(p) == (200, winner) for p in peers)
    status, data = request(peers[0], b'{"op":"a"}', event=True, alias="events")
    assert status == 200
    assert request(peers[1], b'{"op":"b"}', 2, json.loads(data), event=True, alias="events")[0] == 200
    assert json.loads(request(cold, alias="events")[1])["events"] == [{"op": "a"}, {"op": "b"}]
    print("Namespace, TTL, S3 outage, Redis AOF restart, bounded WAL, replay and append passed")

    # Keep the service address but replace both the Store process and its local state.
    log = root / "registry.log"
    with log.open("w") as f:
        registry = subprocess.Popen(
            [binary, "server", "--listen", "127.0.0.1:0"],
            cwd=root,
            stdout=f,
            stderr=subprocess.STDOUT,
        )
    stack.callback(stop, registry)
    wait(lambda: "server listening on " in log.read_text(), "registry")
    server = log.read_text().split("server listening on ")[1].splitlines()[0]
    first, service = launch("first")
    origins = dict(server="http://" + server, store="http://" + service)

    def direct(name):
        sdk = Bard("x-" + name, publisher=name, **origins)
        stack.callback(sdk.close)
        return sdk

    publisher = direct("owner")
    active = publisher.open("demo")
    pub = publisher.publish("demo", 1, {"value": "before"})
    assert pub["meta"]["address"] == origins["store"]
    headers = publisher.dispatch("demo", active)["headers"]
    stop(first)
    assert launch("replacement", listen=service)[1] == service
    reader = direct("reader")
    job = reader.open("review", headers)
    first_read = reader.fetch(job, "owner/demo")
    assert json.loads(Path(first_read["path"]).read_bytes()) == {"value": "before"}
    direct("owner").publish("demo", 2, {"value": "after"})
    second_read = reader.fetch(job, "owner/demo")
    assert json.loads(Path(second_read["path"]).read_bytes()) == {"value": "after"}
    print("SDK publication, Store replacement and CAS update without registry mapping passed")


if __name__ == "__main__":
    logging.getLogger("werkzeug").setLevel(logging.ERROR)
    os.environ.update(
        REDISCLI_AUTH=os.urandom(16).hex(),
        AWS_ACCESS_KEY_ID="test",
        AWS_SECRET_ACCESS_KEY="test",
        AWS_DEFAULT_REGION="us-east-1",
        AWS_EC2_METADATA_DISABLED="true",
        NO_PROXY="127.0.0.1,localhost",
    )
    for name in ("AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_SESSION_TOKEN"):
        os.environ.pop(name, None)
    with tempfile.TemporaryDirectory() as tmp, ExitStack() as stack:
        run(stack, Path(tmp))
