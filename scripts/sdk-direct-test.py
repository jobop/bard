"""Prove cross-language HB, Store transfer and mixed-mode interoperability."""
from contextlib import ExitStack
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
    launch("store", "--auth", "none", "--listen", store, "--storage", "file", "--path", "data")
    launch("server", "--auth", "none", "--listen", server, "--store", store, "--catalog", "./state")
    for endpoint in (server, store):
        wait(lambda: socket.create_connection(("127.0.0.1", int(endpoint.split(":")[1])), timeout=1)).close()

    # Windows may search the current directory for bard.exe before PATH.
    if not INSTALLED:
        stack.callback(os.chdir, Path.cwd())
        os.chdir(lab)
    original_path = os.environ["PATH"]
    os.environ["PATH"] = str(Path(lab) / "no-executables")
    assert shutil.which("bard") is None
    origins = dict(server="http://" + server, store="http://" + store)

    if INSTALLED:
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
    denied(lambda: direct("reader", store=origins["server"]).fetch(review, "team/job"), "untrusted")
    denied(lambda: direct("host", publish_sessions=False).publish("root", 2, {}), "disabled")
    denied(lambda: host.publish("huge", 1, "x" * 1048576), "413")
    denied(lambda: direct("host", store=origins["server"]).publish("root", 2, {}), "untrusted")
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
    reader.close()
    assert not Path(snap["path"]).exists()
    print("Direct SDK: no CLI or Daemon, Python to Node, HB, recovery, HITL, isolation, TTL policy and events passed")

    # Only the legacy participant gets a Daemon and an absolute binary path.
    os.environ["PATH"] = original_path
    local = Path(lab) / "local"
    cfg = dict(auth=dict(mode="none"), server=server, publisher="legacy", syncSeconds=1,
               storage=dict(type="http", endpoint=store))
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
    print("Mixed SDK: direct -> Daemon -> direct, including after Daemon exit passed")
