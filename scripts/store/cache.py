"""Observe the daemon cache with the store and directory offline in turn."""

import json
import subprocess
import time
from pathlib import Path
from lab import Bard, fixture


def wait(fn):
    until = time.monotonic() + 10
    while True:
        try:
            return fn()
        except RuntimeError:
            if time.monotonic() > until:
                raise
            time.sleep(0.15)


for mode in ("http", "s3"):
    with fixture(mode) as t:
        binary = str(Path("bard").resolve())
        sock = Path(t.tmp, "cache.sock")
        cfg = dict(
            auth=dict(mode="none"),
            server=t.address,
            publisher="worker",
            syncSeconds=1,
            storage=t.store if mode == "s3" else dict(type="http", endpoint=t.target),
        )
        Path(t.tmp, "cache.json").write_text(json.dumps(cfg))
        p = subprocess.Popen(
            [binary, "--socket", str(sock), "daemon", "cache.json", "--no-install"],
            cwd=t.tmp,
        )
        try:
            d = Bard("x-worker", socket=sock, binary=binary)
            w = t.client("source")
            root = w.open("job")
            w.publish("job", 1, {"ok": True})
            dispatch = w.dispatch("job", root)
            active = wait(lambda: d.open("check", dispatch["headers"]))

            def fetch():
                data = d.fetch(active, "source/job")
                assert json.loads(Path(data["path"]).read_bytes()) == {"ok": True}
                return dict(verified=True, cached=data["cached"])

            wait(fetch)
            assert fetch()["cached"]
            for service in ["store", "server"]:
                t.stop(service)
                time.sleep(2.3)
                result = dict(mode=mode, down=service)
                try:
                    view = d.upstream(active)
                    result.update(
                        visible="source/job" in view.get("sessions", {}),
                        stale=view.get("stale", False),
                    )
                except RuntimeError as e:
                    result.update(discovery_failed=str(e)[:100])
                try:
                    result.update(fetch())
                except RuntimeError as e:
                    result.update(fetch_failed=str(e)[:170])
                assert result.get("visible") and result["stale"] == (
                    service == "server"
                ), result
                if (mode, service) in [("http", "server"), ("s3", "store")]:
                    assert result.get("cached"), result
                else:
                    assert "fetch_failed" in result, result
                print(json.dumps(result), flush=True)
                if service == "store":
                    t.start("store")
                    wait(fetch)
        finally:
            p.kill()
            p.wait()
