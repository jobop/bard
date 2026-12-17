"""Reuse a Session ID on shared media, with independent revisions and topology."""

from pathlib import Path
import sqlite3

from lab import boto3, fixture, read
from bard_resilience import HTTPFailure


def denied(call, status):
    try:
        call()
    except HTTPFailure as exc:
        assert exc.status == status, exc
        return
    except RuntimeError as exc:
        assert str(exc).startswith(f"{status}:"), exc
        return
    raise AssertionError("unexpected success")


for mode in ("http", "s3"):
    with fixture(mode, ("red", "blue")) as t:

        def graph(c):
            return c.direct.server.post("/topology", None)

        a, b = (t.client("source", ns) for ns in ("red", "blue"))
        red, blue = (t.client("reader", ns) for ns in ("red", "blue"))
        sid = "source/work"
        root = a.open("work")
        a.publish("work", 1, "red-1")
        a.publish("only-red", 1, "red")
        red_job = red.open("inspect", a.dispatch("work", root)["headers"])
        assert read(red, red_job, sid) == "red-1"
        assert not graph(blue).get("sessions") and not graph(blue).get("calls")
        root_b = b.open("work")
        b.publish("work", 1, "blue-1")
        b.publish("only-blue", 1, "blue")
        blue_job = blue.open("inspect", b.dispatch("work", root_b)["headers"])
        assert read(blue, blue_job, sid) == "blue-1"
        assert read(red, red_job, sid) == "red-1"

        # A write in red between prepare and upload in blue must not cause a conflict.
        post = b.direct.server.post

        def interleave(path, payload):
            ticket = post(path, payload)
            if path == "/sdk/prepare":
                a.publish("work", 2, "red-2")
            return ticket

        b.direct.server.post = interleave
        b.publish("work", 2, "blue-2")
        b.direct.server.post = post
        denied(lambda: a.publish("work", 2, "conflicting-red-2"), 409)
        a.publish("work", 3, "red-3")
        if mode == "http":
            blue_version = graph(blue)["sessions"][sid]["version"]
            denied(
                lambda: red.direct.store.request(
                    f"/v2/sessions/{sid}?version={blue_version}",
                    method="GET",
                    size=1024,
                ),
                409,
            )

        for stage in ("warm", "cold"):
            if stage == "cold":
                t.stop("server")
                t.start("server")
            for space, consumer, job, other in (
                ("red", red, red_job, blue_job),
                ("blue", blue, blue_job, red_job),
            ):
                view = graph(consumer)
                assert set(view["sessions"]) == {
                    "reader/inspect",
                    sid,
                    "source/only-" + space,
                }, view
                revision = 3 if space == "red" else 2
                assert view["sessions"][sid]["revision"] == revision
                assert job["invocation"] in view["calls"]
                assert other["invocation"] not in view["calls"]
                assert read(consumer, job, sid) == f"{space}-{revision}"
        if mode == "http":
            with sqlite3.connect(Path(t.tmp, "bodies", "sessions.sqlite")) as db:
                assert db.execute("SELECT count(*) FROM snapshots").fetchone() == (4,)
                assert db.execute("SELECT count(*) FROM bodies").fetchone() == (6,)
        else:
            objects = boto3.client(
                "s3", endpoint_url="http://" + t.target
            ).list_objects_v2(Bucket="bard-test")["Contents"]
            for ns in ("red", "blue"):
                assert any(
                    x["Key"].startswith(f"bard/none/v2/{ns}/source/work/")
                    for x in objects
                )
        print(
            mode,
            "independent red@3 and blue@2, isolated calls and bodies after restart OK",
        )
