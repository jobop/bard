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
        launch("store", "--listen", store, "--storage", "file", "--path", "data")
        second = address()
        while second in (server, store):
            second = address()
        launch("store", "--listen", second, "--storage", "file", "--path", "second")
        endpoints = [server, store, second]
        storage = dict(type="http", endpoint=store)
    launch("server", "--listen", server, "--catalog", "./state")
    for endpoint in endpoints:
        wait(lambda: socket.create_connection(("127.0.0.1", int(endpoint.split(":")[1])), timeout=1)).close()

    # Windows may search the current directory for bard.exe before PATH.
    if not INSTALLED:
        stack.callback(os.chdir, Path.cwd())
        os.chdir(lab)
    gateway_mode = "--gateway" in sys.argv
    if gateway_mode:
        from sdk_gateway import gateway
        base, check_gateway = gateway(stack, sys.argv[sys.argv.index("--gateway") + 1], server, store, second)
        storage["endpoint"] = base + "/bard/Store/"
    original_path = os.environ["PATH"]
    os.environ["PATH"] = str(Path(lab) / "no-executables")
    assert shutil.which("bard") is None
    origins = dict(server="http://" + server, store=storage if S3 else "http://" + store)

    if gateway_mode:
        origins = dict(server=base + "/bard/Registry/", store=base + "/bard/Store")
    if INSTALLED and not S3:
        # The other SDK tests rely on the default 1 MiB limit. Give restored
        # harness history a separate registry with a larger snapshot budget.
        large = address()
        Path(lab, "large.json").write_text(json.dumps({
            "listen": large, "maxSessionUploadBytes": 2 << 20
        }))
        launch("server", "large.json")
        wait(lambda: socket.create_connection(("127.0.0.1", int(large.split(":")[1])), timeout=1)).close()
        harness = (ROOT / "scripts/sdk-harness-test.mjs").read_text()
        subprocess.run([NODE, "--input-type=module", "-", "http://" + large, origins["store"]],
                       input=harness, text=True, check=True, timeout=45)
        readme = Path("node_modules/@jobop/bard-sdk/README.md").read_text()
        custom = readme.split("```javascript\n")[1].split("```")[0]
        config_path = Path(lab) / "bard-direct.json"
        config_path.write_text(json.dumps(dict(origins, publisher="custom")))
        subprocess.run([NODE, "--input-type=module"], input=custom, text=True, check=True, timeout=15,
                       env=dict(os.environ, BARD_SDK_CONFIG=str(config_path)))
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

    denied(lambda: direct("host", readers=["reader"]), "Store authentication")
    denied(lambda: direct("host", server="https://localhost", tls={"cert": "old"}), "unsupported")
    denied(lambda: direct("host", store="http://example.org", store_auth=("Authorization", "test")), "TLS")
    if not S3:
        for suffix in ("/../other", "/%2e%2e", "//store", "/store?x", "/store#token"):
            invalid = "https://gateway.example/base" + suffix
            denied(lambda: direct("host", store=invalid), "base URL")
            denied(lambda: direct("host", server=invalid), "base URL")
        caller = direct("caller")
        incoming = caller.dispatch("root", caller.open("root"))["headers"]
        clock = direct("clock")
        active = clock.open("root", incoming)
        job = clock.dispatch("root", active)
        clock.close()
        clock = direct("clock")
        assert clock.open("root", incoming) == active
        assert clock.recover("root", job)
        with ThreadPoolExecutor(max_workers=4) as pool:
            receipts = list(pool.map(lambda _: clock.receive("root", job), range(8)))
        assert all(row == receipts[0] for row in receipts)
        assert clock.recover("root", job) and clock.receive("root", job) == receipts[0]
        clock.close()
        command = [NODE, "--experimental-strip-types", ROOT / "scripts/sdk-clock-test.mjs"]
        if INSTALLED:
            command.append((Path.cwd() / "node_modules/@jobop/bard-sdk/index.js").as_uri())
        config = dict(origins, publisher="clock", harness="x-clock")
        outcome = json.loads(subprocess.check_output(command, text=True, timeout=30, input=json.dumps(
            dict(config=config, root=active, incoming=incoming, job=job, receipt=receipts[0]))))
        restored = direct("clock")
        denied(lambda: restored.dispatch("root", active), "recover")
        assert restored.recover("root", outcome["finish"])
        assert restored.open("root", incoming) == active
        assert restored.receive("root", outcome["job"]) == outcome["receipt"]
        assert restored.finish("root", active) == outcome["finish"]
        denied(lambda: restored.dispatch("root", active), "finished")
        print("Concurrent Python -> Node -> Python caller recovery passed")

    if not INSTALLED and not S3 and not gateway_mode:
        from sdk_outbox import check_outbox
        check_outbox(stack, NODE, server, origins["store"], denied)
        subprocess.run([NODE, "--experimental-strip-types", ROOT / "scripts/sdk-publication-test.mjs",
                        origins["server"], origins["store"]], check=True, timeout=35)

    if not S3:
        minimal = Bard(**origins)
        stack.callback(minimal.close)
        with minimal.session("probe") as probe:
            example = probe.publish({"check": True})
            assert probe.publish({"check": False})["meta"]["revision"] > example["meta"]["revision"]
            assert example["session"].startswith("app-") and example["session"] == probe["session"]
        assert minimal.harness == "x-app"
    host = direct("host")
    reader = direct("reader") if S3 else direct("reader", store=None)
    if not S3:
        denied(lambda: reader.publish("missing", 1, {}), "disabled")
    root = host.open("root")
    original = host.publish("root", 1, {"value": 21}, description="需求")
    task = host.dispatch("root", root)
    worker = [NODE, "--experimental-strip-types", ROOT / "samples/sdk/direct-worker.mjs"]
    if INSTALLED:
        worker.append((Path.cwd() / "node_modules/@jobop/bard-sdk/index.js").as_uri())
    # The worker and caller reach one Store through different service routes.
    worker_origins = dict(origins, store=base + "/worker/api") if gateway_mode else origins
    pub = json.loads(subprocess.check_output(
        worker, encoding="utf-8", timeout=30, cwd=lab, input=json.dumps(dict(worker_origins, headers=task["headers"]))))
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
    if S3:
        wrong = dict(storage, bucket="wrong-test")
    else:
        wrong = base + "/bard/other" if gateway_mode else "http://" + second
    if S3:
        denied(lambda: direct("reader", store=wrong).fetch(review, "team/job"), "untrusted")
    denied(lambda: direct("host", publish_sessions=False).publish("root", 2, {}), "disabled")
    denied(lambda: host.publish("huge", 1, "x" * 1048576), "413")
    denied(lambda: direct("host", store=wrong).publish("root", 2, {}), "untrusted" if S3 else "409")
    if not S3:
        # Two Sessions from one publisher in the same namespace may use different Stores.
        alternate = direct("host", store=wrong)
        client = direct("reader", store=wrong)
        session = alternate.open("second")
        alternate.publish("second", 1, {"location": 2})
        request = client.open("another", alternate.dispatch("second", session)["headers"])
        fetched = reader.fetch(request, "host/second")
        assert json.loads(Path(fetched["path"]).read_bytes()) == {"location": 2}
        assert client.fetch(review, "team/job")["version"] == pub["meta"]["version"]
        # One registry-only Node reader follows both publications.
        probe = """
import { readFileSync } from 'node:fs'
import assert from 'node:assert/strict'
const { Bard } = await import(process.argv[1])
const { server, store, review, request } = JSON.parse(readFileSync(0))
const minimal = new Bard({server,store})
try {
  await minimal.withSession('probe', async active => {
    const [pub, next] = await Promise.all([active.publish({check:true}), active.publish({check:false})])
    assert.ok(next.meta.revision > pub.meta.revision)
    assert.match(pub.session, /^app-/)
    assert.equal(pub.session, active.session)
  })
} finally { minimal.close() }
const r = new Bard({ publisher: 'reader', harness: 'x-reader', server })
try {
  for (const [call, id, expected] of [[review, 'team/job', {answer:42}], [request, 'host/second', {location:2}]]) {
    const file = await r.fetch(call, id)
    assert.deepEqual(JSON.parse(readFileSync(file.path)), expected)
  }
  await assert.rejects(r.publish('missing', 1, {}), /disabled/)
} finally { r.close() }
"""
        module = (Path.cwd() / "node_modules/@jobop/bard-sdk/index.js" if INSTALLED
                  else ROOT / "sdk/typescript/index.ts")
        subprocess.run([NODE, "--experimental-strip-types", "--input-type=module", "-e", probe, module.as_uri()],
                       input=json.dumps(dict(**origins, review=review, request=request)),
                       check=True, text=True, timeout=20)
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
    cfg = dict(server=origins["server"].rstrip("/") if gateway_mode else server, publisher="legacy", syncSeconds=1,
               storage=storage)
    if gateway_mode:
        Path(lab, "native.jsonl").write_text('{"type":"user/message","data":{"role":"user","content":"gateway"}}\n')
        cfg["sessions"] = dict(native=dict(harness="dsh", native=True, path="native.jsonl"))
    Path(lab, "legacy.json").write_text(json.dumps(cfg))
    daemon = launch("--socket", local, "daemon", "legacy.json", "--no-install")
    legacy = Bard("x-legacy", socket=local, binary=BINARY)
    incoming = host.dispatch("root", root)
    active = wait(lambda: legacy.open("worker", incoming["headers"]))
    cached = wait(lambda: legacy.fetch(active, "team/job"))
    assert json.loads(Path(cached["path"]).read_bytes()) == {"answer": 42}
    legacy.publish("worker", 1, {"ok": True})
    legacy.finish("worker", active)
    if not S3 and not gateway_mode:
        subprocess.run([NODE, "--experimental-strip-types", "--input-type=module", "-e", """
import assert from 'node:assert/strict'
const {Bard} = await import(process.argv[1])
const b = new Bard({socket:process.argv[2], binary:process.argv[3], strict:true})
try {
  await b.withSession('native', async scope => {
    const a = await scope.publish({step:1})
    const next = await scope.publish({step:2})
    assert.ok(next.meta.revision > a.meta.revision)
    if (process.platform !== 'win32') assert.equal(b.bridge, undefined)
  })
} finally { b.close() }
""", module.as_uri(), local, BINARY], check=True, timeout=25)
    stack.callback(legacy.close)
    host.receive("root", incoming)
    check = delegate("mixed")
    wait(lambda: "legacy/worker" in reader.upstream(check).get("sessions", {}))
    if gateway_mode:
        # A writer can resume through a different authority. Its base must still match.
        takeover = direct("legacy", store="http://" + store.replace("127.0.0.1", "localhost"))
        takeover.publish("worker", 2, {"step": 2})
        legacy.publish("worker", 3, {"ok": True, "step": 3})
        status = subprocess.check_output([BINARY, "--socket", local, "finalize", "legacy/native",
                                          "--snapshot-only"], timeout=15)
        assert json.loads(status)["confirmed"]
    stop(daemon)
    result = reader.fetch(check, "legacy/worker")
    expected = {"ok": True, "step": 3} if gateway_mode else {"ok": True}
    assert json.loads(Path(result["path"]).read_bytes()) == expected
    if not S3:
        # A consuming daemon has no storage setting or publisher credentials.
        Path(lab, "consumer.json").write_text(json.dumps(dict(
            publisher="consumer", server=origins["server"], syncSeconds=1)))
        sock = Path(lab, "consumer")
        proc = launch("--socket", sock, "daemon", "consumer.json", "--no-install")
        consumer = Bard("x-consumer", socket=sock, binary=BINARY)
        stack.callback(consumer.close)
        for alias, job, name, value in [
                ("one", host.dispatch("root", root), "team/job", {"answer": 42}),
                ("two", alternate.dispatch("second", session), "host/second", {"location": 2})]:
            call = wait(lambda: consumer.open(alias, job["headers"]))
            fetched = wait(lambda: consumer.fetch(call, name))
            assert json.loads(Path(fetched["path"]).read_bytes()) == value
        stop(proc)
        print("Registry-only Python, TypeScript and Daemon read two independent Stores")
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
        obj = shared.direct.store.read("legacy/events", finished["meta"])
        assert json.loads(obj)["events"] == [{"value": 9007199254740993}, {"ok": True}, {"done": True}]
        # Verify the read path rejects a corrupted public reference.
        key = "bard/none/v2/default/host/root/3-" + newest["meta"]["version"] + ".json"
        aws.put_object(Bucket=storage["bucket"], Key=key, Body=b'{"value":24}')
        denied(lambda: reader.fetch(review, "host/root"), "digest")
        print("Direct S3: cross-runtime append takeover and tampered body rejection passed")
    print("Mixed SDK: direct -> Daemon -> direct, including after Daemon exit passed")
    if gateway_mode:
        check_gateway()
