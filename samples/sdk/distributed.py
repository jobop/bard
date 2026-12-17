"""Exercise delivery, replay and recovery against the disposable SDK lab."""
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import subprocess
import threading
import urllib.request

from team import Bard, HERE, wait
from bard_sdk import extract_headers, http_headers, grpc_metadata, kafka_headers


@contextmanager
def policy_service():
    class Policy(BaseHTTPRequestHandler):
        status = 204
        reads = []

        def do_POST(self):
            request = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            self.reads.append(request)
            self.send_response(self.status)
            self.end_headers()

        def log_message(self, *_):
            pass

    with ThreadingHTTPServer(("127.0.0.1", 0), Policy) as server:
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield Policy, f"http://127.0.0.1:{server.server_port}/read"
        finally:
            server.shutdown()
            thread.join()


def refused(action):
    try:
        action()
    except RuntimeError:
        return
    raise AssertionError("unexpected success")


def exercise(binary, caller, replica, launch, stop, base, policy):
    root = Bard("x-dispatcher", binary=binary, socket=caller)
    reviewer = Bard("x-reviewer", binary=binary, socket=caller)
    replay = Bard("x-orders", binary=binary, socket=replica)
    first, proc = launch("events", "team")
    active = root.open("queue", {"baggage": "channel=web"})
    job = root.dispatch("queue", active)
    with subprocess.Popen(["node", "--experimental-strip-types", HERE / "events.mjs"],
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as worker:
        try:
            json.dump(dict(binary=str(binary), socket=str(first)), worker.stdin)
            worker.stdin.close()
            port = int(worker.stdout.readline())
            headers = http_headers(job, {"Authorization": "fixture", "TraceParent": "stale"})
            req = urllib.request.Request(f"http://127.0.0.1:{port}/run", data=b"", headers=headers)
            with urllib.request.urlopen(req, timeout=20) as reply:
                delivery = json.load(reply)
            assert worker.wait(timeout=6) == 0
        finally:
            if worker.poll() is None:
                worker.kill()
    # A queue redelivery reaches a different daemon with the same logical identity.
    again = replay.open("orders", kafka_headers(job, [("key", b"one"), ("key", b"two")]))
    assert again == delivery["active"]
    assert extract_headers(grpc_metadata(job)) == job["headers"]
    original = replay.append("orders", 1, {"type": "created"})
    assert original["meta"]["expires_at"] == delivery["snapshot"]["meta"]["expires_at"]
    stop(proc)
    refused(lambda: replay.append("orders", 3, {"type": "skipped"}))
    added = replay.append("orders", 2, {"type": "checked"})
    refused(lambda: replay.append("orders", 2, {"type": "changed"}))
    assert replay.append("orders", 2, {"type": "checked"}) == added
    # Worker completion does not imply receipt by the caller.
    parallel = reviewer.open("before", grpc_metadata(root.dispatch("queue", active)))
    receipt = root.receive("queue", job)
    assert root.receive("queue", job) == receipt
    review = reviewer.open("after", grpc_metadata(root.dispatch("queue", active)))
    sid = "team/orders"
    wait(lambda: sid in (reviewer.upstream(review).get("sessions") or {}))
    assert sid not in (reviewer.upstream(parallel).get("sessions") or {})
    refused(lambda: reviewer.fetch(parallel, sid))
    result = wait(lambda: reviewer.fetch(review, sid))
    assert json.loads(Path(result["path"]).read_bytes())["events"] == [{"type": "created"}, {"type": "checked"}]
    assert reviewer.fetch(review, sid)["cached"]
    for code in (403, 500):
        policy.status = code
        refused(lambda: reviewer.fetch(review, sid))
    policy.status = 204
    assert reviewer.fetch(review, sid)["cached"]
    assert policy.reads[-1]["reader"] == "host" and policy.reads[-1]["session"] == sid
    print("HTTP delivery, Kafka/gRPC carriers, replica replay, ordered append, HB and cache revocation passed")

    notes = base / "records"
    notes.mkdir()
    rows = [{"sid": "memo"}, {"actor": "assistant", "value": "approved", "private": "omit"}]
    (notes / "memo.jsonl").write_text("".join(json.dumps(r)+"\n" for r in rows))
    source = {"x-notes": {"path": str(notes), "jsonl": {
        "idField": "sid", "roleField": "actor", "textField": "value"}}}
    runtime, runtime_proc = launch("notes", "notes", source)
    adapter = Bard("x-notes", binary=binary, socket=runtime)
    parent = root.open("memo")
    work = root.dispatch("memo", parent)
    current = adapter.open("memo", work["headers"])
    root.receive("memo", work)
    check = reviewer.open("audit", root.dispatch("memo", parent)["headers"])
    target = current["session"]
    wait(lambda: (reviewer.upstream(check).get("sessions") or {}).get(target, {}).get("readable"))
    stop(runtime_proc)
    output = Path(reviewer.fetch(check, target)["path"]).read_text()
    assert "approved" in output and "omit" not in output
    print("Runtime JSONL adapter and filtered Store retrieval after daemon exit passed")
