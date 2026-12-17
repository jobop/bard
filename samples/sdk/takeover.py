"""Take over a caller from a clean filesystem, then accept a late result."""
import json
import subprocess
from pathlib import Path

from team import Bard, HERE, wait
from distributed import refused


def takeover(binary, launch, stop, replica):
    first, p1 = launch("leader", "control")
    second, p2 = launch("replacement", "control")
    third, _ = launch("another", "control")
    source = Bard("x-coordinator", binary=binary, socket=first)
    worker = Bard("x-task", binary=binary, socket=replica)
    new = Bard("x-coordinator", binary=binary, socket=second)
    reader = Bard("x-review", binary=binary, socket=third)
    root = source.open("order")
    job = source.dispatch("order", root)
    active = worker.open("work", job["headers"])
    worker.publish("work", 1, {"total": 37})
    worker.finish("work", active)
    # Publish a durable trace checkpoint before handing off the controller.
    source.publish("order", 1, {"state": "waiting"})
    wait(lambda: "control/order" in (worker.upstream(active).get("sessions") or {}))
    stop(p1)
    refused(lambda: new.receive("order", job))
    refused(lambda: new.recover("wrong", job))
    refused(lambda: Bard("x-wrong", binary=binary, socket=second).recover("order", job))
    refused(lambda: Bard("x-coordinator", binary=binary, socket=replica).recover("order", job))
    # A TypeScript process on the replacement host restores the Python dispatch.
    subprocess.run(["node", "--experimental-strip-types", HERE / "recover.mjs"],
                   input=json.dumps(dict(binary=str(binary), socket=str(second), job=job)),
                   text=True, timeout=20, check=True)
    pending = reader.open("pending", new.dispatch("order", root)["headers"])
    receipt = new.receive("order", job)
    # A TypeScript process on the replacement host restores the Python dispatch.
    subprocess.run(["node", "--experimental-strip-types", HERE / "recover.mjs"],
                   input=json.dumps(dict(binary=str(binary), socket=str(second), job=job)),
                   text=True, timeout=20, check=True) and new.receive("order", job) == receipt
    new.publish("order", 2, {"state": "received"})
    stop(p2)
    last = Bard("x-coordinator", binary=binary, socket=third)
    wait(lambda: last.recover("order", receipt))
    assert last.receive("order", job) == receipt
    final = reader.open("final", last.dispatch("order", root)["headers"])
    wait(lambda: "team/work" in (reader.upstream(final).get("sessions") or {}))
    wait(lambda: "control/order" in (reader.upstream(pending).get("sessions") or {}))
    assert "team/work" not in (reader.upstream(pending).get("sessions") or {})
    refused(lambda: reader.fetch(pending, "team/work"))
    assert json.loads(Path(reader.fetch(final, "team/work")["path"]).read_bytes()) == {"total": 37}
    last.finish("order", root)
    refused(lambda: last.dispatch("order", root))
    print("Two cold caller takeovers, late receipt, idempotency and HB isolation passed")
