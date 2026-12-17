"""Prove cross-language HB, Store transfer and mixed-mode interoperability."""
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from threading import Event
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
S3 = "--s3" in sys.argv
INSTALLED = "--installed" in sys.argv
sys.path.insert(0, str(Path.cwd() if INSTALLED else ROOT / "sdk/python"))
from bard_sdk import Bard

BINARY = Path(sys.argv[1]).resolve(strict=True)
NODE = shutil.which("node")


def address():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return "127.0.0.1:%d" % sock.getsockname()[1]


def wait(fn):
    end = time.monotonic() + 12
    while time.monotonic() < end:
        try:
            value = fn()
            if value:
                return value
        except (OSError, RuntimeError):
            pass
        time.sleep(.1)
    raise AssertionError("timed out waiting for " + str(fn))


def denied(fn, reason):
    try:
        fn()
    except (RuntimeError, ValueError) as exc:
        assert reason in str(exc), exc
        return
    raise AssertionError("unexpected success, expected " + reason)


def stop(proc):
    if proc.poll() is None:
        proc.terminate()
        proc.wait(timeout=8)


with tempfile.TemporaryDirectory(prefix="bard-d-") as lab, ExitStack() as stack:
    def launch(*args):
        proc = subprocess.Popen([BINARY, *args], cwd=lab, stdout=sys.stderr)
        stack.callback(stop, proc)
        return proc

    server, store = address(), address()
    while server == store:
        store = address()
    if S3:
        store = "s3"
        endpoints = [server]
        storage = dict(type="s3", endpoint=os.environ["BARD_TEST_S3"], bucket="bard-test",
                       region="us-east-1", insecure=True)
    else:
        launch("store", "--auth", "none", "--listen", store, "--storage", "file", "--path", "data")
        second = address()
        while second in (server, store):
            second = address()
        launch("store", "--auth", "none", "--listen", second, "--storage", "file", "--path", "second")
        endpoints = [server, store, second]
        storage = dict(type="http", endpoint=store)
    launch("server", "--auth", "none", "--listen", server, "--catalog", "./state")
    for endpoint in endpoints:
        wait(lambda: socket.create_connection(("127.0.0.1", int(endpoint.split(":")[1])), timeout=1)).close()

    # Windows may search the current directory for bard.exe before PATH.
    if not INSTALLED:
        stack.callback(os.chdir, Path.cwd())
        os.chdir(lab)
    original_path = os.environ["PATH"]
    os.environ["PATH"] = str(Path(lab) / "no-executables")
    assert shutil.which("bard") is None
    origins = dict(server="http://" + server, store=storage if S3 else "http://" + store)

    if INSTALLED and not S3:
        # Exercise both documented examples against installed packages only.
        guide = (ROOT / "sdk/direct.md").read_text()
        for language, command, file in (("python", sys.executable, "direct.py"), ("js", NODE, "direct.mjs")):
            code = guide.split("```" + language + "\n")[1].split("```")[0]
            Path(file).write_text(code.replace("127.0.0.1:7400", server).replace("127.0.0.1:7401", store))
            output = subprocess.check_output([command, file], timeout=25, text=True)
            assert json.loads(output) == {"retry_503": False}

    def direct(name, **options):
        client = Bard("x-" + name, publisher=name, **{**origins, **options})
        stack.callback(client.close)
        return client

    denied(lambda: direct("host", readers=["reader"]), "HTTPS")
    denied(lambda: direct("host", store_auth=("Authorization", "test")), "TLS")
    if not S3:
        clock = direct("clock")
        active = clock.open("root")
        job = clock.dispatch("root", active)
        with ThreadPoolExecutor(max_workers=4) as pool:
            receipts = list(pool.map(lambda _: clock.receive("root", job), range(8)))
        assert all(row == receipts[0] for row in receipts)
        clock.close()
        command = [NODE, "--experimental-strip-types", ROOT / "scripts/sdk-clock-test.mjs"]
        if INSTALLED:
            command.append((Path.cwd() / "node_modules/@jobop/bard-sdk/index.js").as_uri())
        config = dict(origins, publisher="clock", harness="x-clock")
        outcome = json.loads(subprocess.check_output(command, text=True, timeout=30, input=json.dumps(
            dict(config=config, root=active, job=job, receipt=receipts[0]))))
        restored = direct("clock")
        denied(lambda: restored.dispatch("root", active), "recover")
        assert restored.recover("root", outcome["finish"])
        assert restored.receive("root", outcome["job"]) == outcome["receipt"]
        assert restored.finish("root", active) == outcome["finish"]
        denied(lambda: restored.dispatch("root", active), "finished")
        print("Concurrent Python -> Node -> Python caller recovery passed")

    host, reader = direct("host"), direct("reader")
    root = host.open("root")
    original = host.publish("root", 1, {"value": 21}, description="需求")
    task = host.dispatch("root", root)
    worker = [NODE, "--experimental-strip-types", ROOT / "samples/sdk/direct-worker.mjs"]
    if INSTALLED:
        worker.append((Path.cwd() / "node_modules/@jobop/bard-sdk/index.js").as_uri())
    pub = json.loads(subprocess.check_output(
        worker, encoding="utf-8", timeout=30, cwd=lab, input=json.dumps(dict(origins, headers=task["headers"]))))
    assert pub["session"] == "team/job"

    def delegate(alias, active=root, **links):
        return reader.open(alias, host.dispatch("root", active, **links)["headers"])

    parallel = delegate("parallel")
    receipt = host.receive("root", task)
    assert receipt == host.receive("root", task)
    review = delegate("review")
    assert set(reader.upstream(parallel)["sessions"]) == {"host/root"}
    denied(lambda: reader.fetch(parallel, "team/job"), "outside")
    assert set(reader.upstream(review)["sessions"]) == {"host/root", "team/job"}
    snap = reader.fetch(review, "team/job")
    assert snap["version"] == pub["meta"]["version"]
    assert json.loads(Path(snap["path"]).read_bytes()) == {"answer": 42}
    assert direct("reader", load_upstream=False).upstream(review)["upstream_status"] == "disabled"
    disabled = reader.open("disabled", dict(host.dispatch("root", root)["headers"], baggage="bard.load_upstream=false"))
    assert reader.upstream(disabled)["upstream_status"] == "disabled"
    denied(lambda: direct("stranger").upstream(review), "400")
    denied(lambda: direct("reader", namespace="other").upstream(review), "404")
    wrong = dict(storage, bucket="wrong-test") if S3 else origins["server"]
    denied(lambda: direct("reader", store=wrong).fetch(review, "team/job"), "untrusted")
    denied(lambda: direct("host", publish_sessions=False).publish("root", 2, {}), "disabled")
    denied(lambda: host.publish("huge", 1, "x" * 1048576), "413")
    denied(lambda: direct("host", store=wrong).publish("root", 2, {}), "untrusted")
    if not S3:
        # Two Sessions from one publisher in the same namespace may use different Stores.
        endpoint = "http://" + second
        alternate = direct("host", store=endpoint)
        client = direct("reader", store=endpoint)
        session = alternate.open("second")
        alternate.publish("second", 1, {"location": 2})
        request = client.open("another", alternate.dispatch("second", session)["headers"])
        denied(lambda: reader.fetch(request, "host/second"), "untrusted")
        fetched = client.fetch(request, "host/second")
        assert json.loads(Path(fetched["path"]).read_bytes()) == {"location": 2}
        denied(lambda: client.fetch(review, "team/job"), "untrusted")
        print("Two Stores without a registry mapping: independent routing and trust checks passed")
    other = host.open("root")
    denied(lambda: reader.fetch(delegate("isolated", other), "team/job"), "outside")
    resumed = delegate("linked", other, after=receipt["span"])
    assert "team/job" in reader.upstream(resumed)["sessions"]
    team = Bard("x-worker", publisher="team", **origins)
    saved = team.append("log", 2, {"done": True})
    assert saved["meta"]["count"] == 2
    denied(lambda: team.append("log", 2, "conflict"), "409")
    denied(lambda: team.append("log", 4, "gap"), "409")
    assert direct("host").recover("root", task)
    replay = host.publish("root", 1, {"value": 21}, description="需求")
    assert replay["meta"]["expires_at"] == original["meta"]["expires_at"]
    if S3:
        # Pause revision 2 after prepare. It must not overwrite revision 3
        # even on a bucket that accepts every PUT unconditionally.
        slow = direct("host")
        aws = slow.direct.store._client()
        blocked, release = Event(), Event()

        def delay(params, **_):
            assert "IfMatch" not in params and "IfNoneMatch" not in params
            blocked.set()
            assert release.wait(15)

        aws.meta.events.register("before-parameter-build.s3.PutObject", delay)
        with ThreadPoolExecutor(max_workers=1) as pool:
            stale = pool.submit(slow.publish, "root", 2, {"value": 22})
            try:
                assert blocked.wait(10)
                newest = host.publish("root", 3, {"value": 23})
            finally:
                release.set()
            denied(stale.result, "409")
        aws.meta.events.unregister("before-parameter-build.s3.PutObject", delay)
        denied(lambda: host.publish("root", 3, {"value": 23}, description="changed"), "409")
        denied(lambda: host.publish("root", 3, {"value": 24}), "409")
        result = reader.fetch(review, "host/root")
        assert json.loads(Path(result["path"]).read_bytes()) == {"value": 23}
        assert newest["meta"]["address"].startswith("s3:") and newest["meta"]["s3_blob"]
        assert storage["bucket"] not in json.dumps(newest) and storage["endpoint"] not in json.dumps(newest)
        denied(lambda: direct("host", store=dict(storage, endpoint="192.0.2.1")), "loopback")
        denied(lambda: direct("host", store=dict(storage, endpoint="http://localhost")), "configuration")
        denied(lambda: direct("host", store=dict(storage, bucket="foo/bar")), "configuration")
        team.append("log", 3, {"emoji": "🚀", "big": 9007199254740993})
        denied(lambda: team.append("log", 4, "x" * 1048570), "413")
        print("Direct S3: delayed stale PUT, metadata conflicts, endpoint, size and location checks passed")

    reader.close()
    assert not Path(snap["path"]).exists()
    print("Direct SDK: no CLI or Daemon, Python to Node, HB, recovery, HITL, isolation, TTL policy and events passed")

    # Only the legacy participant gets a Daemon and an absolute binary path.
    os.environ["PATH"] = original_path
    local = Path(lab) / "local"
    cfg = dict(auth=dict(mode="none"), server=server, publisher="legacy", syncSeconds=1,
               storage=storage)
    Path(lab, "legacy.json").write_text(json.dumps(cfg))
    daemon = launch("--socket", local, "daemon", "legacy.json", "--no-install")
    legacy = Bard("x-legacy", socket=local, binary=BINARY)
    incoming = host.dispatch("root", root)
    active = wait(lambda: legacy.open("worker", incoming["headers"]))
    cached = wait(lambda: legacy.fetch(active, "team/job"))
    assert json.loads(Path(cached["path"]).read_bytes()) == {"answer": 42}
    legacy.publish("worker", 1, {"ok": True})
    legacy.finish("worker", active)
    host.receive("root", incoming)
    check = delegate("mixed")
    wait(lambda: "legacy/worker" in reader.upstream(check).get("sessions", {}))
    stop(daemon)
    result = reader.fetch(check, "legacy/worker")
    assert json.loads(Path(result["path"]).read_bytes()) == {"ok": True}
    if S3:
        # The daemon reads an SDK-produced prefix, then the SDK resumes the daemon log.
        shared = direct("legacy")
        shared.append("events", 1, {"value": 9007199254740993})
        # The daemon is already stopped, so resume its snapshot using a new instance.
        restarted = launch("--socket", local, "daemon", "legacy.json", "--no-install")
        wait(lambda: legacy.append("events", 2, {"ok": True}))
        stop(restarted)
        finished = shared.append("events", 3, {"done": True})
        assert finished["meta"]["count"] == 3
        obj = shared.direct.store.read("legacy/events", finished["meta"], True)
        assert json.loads(obj)["events"] == [{"value": 9007199254740993}, {"ok": True}, {"done": True}]
        # Verify the read path rejects a corrupted public reference.
        key = "bard/none/v2/default/host/root/3-" + newest["meta"]["version"] + ".json"
        aws.put_object(Bucket=storage["bucket"], Key=key, Body=b'{"value":24}')
        denied(lambda: reader.fetch(review, "host/root"), "digest")
        print("Direct S3: cross-runtime append takeover and tampered body rejection passed")
    print("Mixed SDK: direct -> Daemon -> direct, including after Daemon exit passed")

    if S3:
        # An authenticated registry and an unauthenticated one share a bucket.
        # Never grant a reader access through an expired or superseded ACL.
        subprocess.run(["sh", ROOT / "scripts/demo.sh"], cwd=lab, check=True)
        folder = Path(lab, ".demo")
        secure = address()
        config = json.loads((folder / "server.json").read_text())
        config.update(listen=secure, archives={"demo": "s3"}, catalog="secure-catalog.json")
        for field in ("ca", "cert", "key"):
            config[field] = str(folder / config[field])
        (folder / "server.json").write_text(json.dumps(config))
        launch("server", folder / "server.json")
        wait(lambda: socket.create_connection(("127.0.0.1", int(secure.split(":")[1])), timeout=1)).close()

        def authenticated(name, grant):
            return direct(name, namespace="demo", server="https://" + secure, readers=grant, tls=dict(
                ca=folder / "ca.pem", cert=folder / f"{name}.demo.pem", key=folder / f"{name}.demo.key"))

        writer, consumer = authenticated("alice", ["bob"]), authenticated("bob", [])
        origin = writer.open("root")
        writer.publish("root", 1, {"value": "private"})
        job = consumer.open("review", writer.dispatch("root", origin)["headers"])
        before = consumer.fetch(job, "alice/root")
        assert json.loads(Path(before["path"]).read_bytes()) == {"value": "private"}
        replacement = authenticated("alice", [])
        denied(lambda: replacement.publish("root", 1, {"value": "private"}), "409")
        replacement.publish("root", 2, {"value": "private"})
        denied(lambda: consumer.fetch(job, "alice/root"), "outside")
        print("Direct S3: mTLS, same-revision ACL rejection and revoked access passed")
