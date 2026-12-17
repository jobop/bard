"""Run one direct SDK phase in the private cluster-test.sh fixture."""
import argparse
from contextlib import ExitStack
import json
import os
from pathlib import Path
import sys
import time

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "sdk/python"))
from bard_sdk import Bard


def endpoint(config):
    return "http://" + json.loads(Path(config + ".json").read_text())["listen"]


def wait_for(description, check):
    deadline = time.monotonic() + 25
    last = None
    while time.monotonic() < deadline:
        try:
            last = check()
            if last:
                return last
        except (OSError, RuntimeError) as exc:
            last = exc
        time.sleep(.2)
    raise TimeoutError(f"{description}: {last}")


def snapshot(client, active, session, expected, version):
    result = client.fetch(active, session)
    assert result["version"] == version, result
    assert json.loads(Path(result["path"]).read_bytes()) == expected


def run(phase, stack):
    # Simulate fresh applications with only their business handles after each fault.
    handles = Path("sdk-handles.json")
    state = {} if phase == "seed" else json.loads(handles.read_text())
    server = "one" if phase in ("seed", "verify") else "two"

    def client(name, replica=server):
        sdk = Bard("x-" + name, server=endpoint(replica), store=endpoint("archive"),
                   namespace="demo", publisher=name, timeout=5)
        stack.callback(sdk.close)
        return sdk

    host = client("host")
    reader = client("reader", "two" if phase == "seed" else server)
    if phase == "seed":
        worker = client("worker", "two")
        root = host.open("root")
        pub = host.publish("root", 1, {"value": 21})
        job = host.dispatch("root", root)
        active = worker.open("job", job["headers"])
        wait_for("root on replica two", lambda: "host/root" in worker.upstream(active).get("sessions", {}))
        snapshot(worker, active, "host/root", {"value": 21}, pub["meta"]["version"])
        done = worker.publish("job", 1, {"answer": 42})
        worker.finish("job", active)
        parallel = reader.open("parallel", host.dispatch("root", root)["headers"])
        receipt = host.receive("root", job)
        later = reader.open("later", host.dispatch("root", root)["headers"])
        wait_for("receipt on replica two", lambda: "worker/job" in reader.upstream(later).get("sessions", {}))
        snapshot(reader, later, "worker/job", {"answer": 42}, done["meta"]["version"])
        state.update(root=root, job=job, receipt=receipt, parallel=parallel, worker=done["meta"]["version"])
    elif phase == "takeover":
        assert host.recover("root", state["receipt"])
        assert host.receive("root", state["job"]) == state["receipt"]
        Path("sdk-recovered").touch()
        wait_for("database outage", Path("sdk-offline").exists)
        phase = "offline"
    if phase == "offline":
        dispatch = host.dispatch("root", state["root"])
        check = reader.open("check", dispatch["headers"])
        snapshot(reader, check, "worker/job", {"answer": 42}, state["worker"])
        saved = reader.publish("check", 1, {"checked": 42})
        reader.finish("check", check)
        # Reuse the original dispatch handle to record the actual receipt.
        host.receive("root", dispatch)
        review = client("final").open("review", host.dispatch("root", state["root"])["headers"])
        state.update(final=review, review=saved["meta"]["version"])

    # Finishing a worker never makes it visible to a previously dispatched sibling.
    assert set(reader.upstream(state["parallel"])["sessions"]) == {"host/root"}
    if phase in ("offline", "restart", "verify"):
        final = client("final")
        active = state["final"]
        if phase == "verify":
            # /syncz can turn green before the next replication poll.
            wait_for("offline publication on replica one",
                     lambda: "reader/check" in final.upstream(active).get("sessions", {}))
        view = final.upstream(active)
        assert bool(view.get("degraded")) == (phase != "verify"), view
        assert set(view["sessions"]) == {"host/root", "worker/job", "reader/check"}, view
        snapshot(final, active, "worker/job", {"answer": 42}, state["worker"])
        snapshot(final, active, "reader/check", {"checked": 42}, state["review"])
    if phase in ("seed", "offline"):
        handles.write_text(json.dumps(state))
    print(f"Direct SDK {phase} passed on replica {server}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("phase", choices=("seed", "takeover", "restart", "verify"))
    args = parser.parse_args()
    os.environ["PATH"] = ""
    with ExitStack() as stack:
        run(args.phase, stack)
