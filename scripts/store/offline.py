"""Recover pending writes across client and registry restarts, with no new dispatch for cached reads."""

import json
import subprocess
from pathlib import Path
from lab import Bard, fixture, read


def rejected(fn, reason=""):
    try:
        fn()
    except (OSError, RuntimeError) as exc:
        assert reason in str(exc), exc
        return
    raise AssertionError("expected failure")


for mode in ("http", "s3"):
    with fixture(mode) as t:
        w, r, active, sid = t.pair(0)
        origins = dict(server="http://" + t.address, store=t.store)
        outbox = str(Path(t.tmp, "pending"))

        def sender(name="py"):
            c = Bard("x-load", publisher=name, outbox_dir=outbox, **origins)
            t.clients.append(c)
            return c

        def consumer():
            c = Bard(
                "x-load", publisher="reader0", topology_cache_seconds=60, **origins
            )
            t.clients.append(c)
            return c

        reader = consumer()
        view = reader.upstream(active)
        assert view["sessions"][sid]["readable"] and view["cache_until"] > 0, view
        view["sessions"].clear()
        node = [
            "node",
            "--experimental-strip-types",
            Path(__file__).with_suffix(".mjs"),
        ]
        params = dict(**origins, active=active, sid=sid, outboxDir=outbox)
        with subprocess.Popen(
            node, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True
        ) as child:
            child.stdin.write(json.dumps(params) + "\n")
            child.stdin.flush()
            assert child.stdout.readline().strip() == "ready"
            t.stop("server")
            child.stdin.write("offline\n")
            child.stdin.flush()
            assert child.wait(timeout=20) == 0
        hint = reader.upstream(active)
        assert hint["stale"] and hint["sessions"] == {sid: {"readable": False}}
        rejected(lambda: reader.fetch(active, sid), "stale")
        rejected(
            lambda: reader.upstream(dict(active, invocation=active["invocation"] + "0"))
        )
        rejected(
            lambda: reader.upstream(
                dict(
                    active,
                    headers=dict(active["headers"], baggage="bard.load_upstream=false"),
                )
            )
        )
        rejected(lambda: r.upstream(active))
        a = sender()
        rejected(lambda: a.publish("file", 1, {"a": 1}), "queued")
        rejected(lambda: a.publish("file", 1, {"a": 2}), "conflict")
        rejected(lambda: a.append("log", 1, {"one": 1}), "queued")
        a.close()
        t.start("server")
        assert read(reader, active, sid) == {"lane": 0}
        assert sender("other").flush() == 0
        a = sender()
        assert a.flush() == 2 and a.flush() == 0
        subprocess.run(
            node,
            input=json.dumps(dict(params, resume=True)) + "\n",
            text=True,
            check=True,
            timeout=30,
        )

        def verify(publisher, alias):
            source = t.client(publisher)
            root = source.open(alias)
            act = r.open("inspect", source.dispatch(alias, root)["headers"])
            return read(r, act, publisher + "/" + alias)

        assert verify("py", "file") == {"a": 1}
        assert verify("ts", "events")["events"] == [{"index": n} for n in (1, 2, 3)]
        t.stop("store")
        rejected(lambda: a.append("log", 2, {"two": 2}), "queued")
        t.start("store")
        a.append("log", 3, {"three": 3})
        assert a.flush() == 0
        assert verify("py", "log")["events"] == [{"one": 1}, {"two": 2}, {"three": 3}]
        rejected(lambda: a.publish("huge", 1, "x" * 1048576), "413")
        assert a.flush() == 0
        print(mode, "SDK stale isolation, denied fetch, outbox and replay passed")
