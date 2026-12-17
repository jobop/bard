"""Three SDK processes race one session through a shared HTTP Store."""

from concurrent.futures import ProcessPoolExecutor
from multiprocessing import get_context
from pathlib import Path
import sqlite3

from lab import Bard, fixture, read
from bard_resilience import HTTPFailure


def contender(server, store, lane, revision, barrier, interrupt):
    client = Bard("x-load", publisher="producer0", server=server, store=store)
    post = client.direct.server.post

    def sync(path, payload):
        if interrupt and path == "/publish":
            raise ConnectionError("lost publication")
        reply = post(path, payload)
        if path == "/sdk/prepare":
            barrier.wait(timeout=20)
        return reply

    client.direct.server.post = sync
    try:
        client.publish("work", revision, {"winner": lane, "rev": revision})
        return 200
    except HTTPFailure as error:
        return error.status
    except ConnectionError as error:
        assert str(error) == "lost publication"
        return 202  # Test marker: only the storage write completed.
    finally:
        client.close()


def run():
    ctx = get_context("spawn")
    with (
        fixture("http") as t,
        ctx.Manager() as manager,
        ProcessPoolExecutor(3, mp_context=ctx) as pool,
    ):
        writer, reader, active, sid = t.pair(0)
        endpoint = "http://" + t.address
        revision, body = 1, {"lane": 0}
        for turn in range(12):
            barrier = manager.Barrier(3)
            interrupt = turn % 3 == 0
            revisions = [revision + 1 + (lane if turn % 2 else 0) for lane in range(3)]
            jobs = [
                pool.submit(contender, endpoint, t.store, lane, rev, barrier, interrupt)
                for lane, rev in enumerate(revisions)
            ]
            results = [job.result(timeout=45) for job in jobs]
            assert sorted(results) == [202 if interrupt else 200, 409, 409], results
            lane = results.index(202 if interrupt else 200)
            if interrupt:
                assert read(reader, active, sid) == body
                writer.publish(
                    "work", revisions[lane], {"winner": lane, "rev": revisions[lane]}
                )
            revision, body = revisions[lane], {"winner": lane, "rev": revisions[lane]}
            assert read(reader, active, sid) == body
            assert reader.upstream(active)["sessions"][sid]["revision"] == revision
            with sqlite3.connect(Path(t.tmp, "bodies", "sessions.sqlite")) as db:
                assert db.execute("SELECT count(*) FROM bodies").fetchone() == (2,)
        # The digest alone cannot distinguish A -> B -> A. Release a stale
        # high-revision writer after the same bytes have been published again.
        delayed = t.client("producer0")
        post = delayed.direct.server.post

        def aba(path, payload):
            ticket = post(path, payload)
            if path == "/sdk/prepare":
                writer.publish("work", revision + 1, {"middle": True})
                writer.publish("work", revision + 2, body)
            return ticket

        delayed.direct.server.post = aba
        try:
            delayed.publish("work", revision + 3, {"stale": True})
        except HTTPFailure as error:
            assert error.status == 409
        else:
            raise AssertionError("stale writer replaced reused digest")
        assert read(reader, active, sid) == body
        print(
            "CAS: 3 SDK processes, 12 winners, 24 conflicts, 4 recoveries, ABA rejected"
        )


if __name__ == "__main__":
    run()
