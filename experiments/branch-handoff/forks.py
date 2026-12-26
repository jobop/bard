"""Verify all 16 receipt subsets offline, or replay on local Bard services."""

import argparse
import json
from contextlib import ExitStack
from pathlib import Path

from services import services


def replay(binary):
    from bard_sdk import Bard

    with services(binary) as (server, store):
        for mask in range(16):
            with ExitStack() as producers:
                def agent(stack, name, writer=True):
                    name = f"m{mask}{name}"
                    client = Bard("x-" + name, publisher=name, server=server,
                                  store=store if writer else None)
                    stack.callback(client.close)
                    return client

                docs = {}

                def publish(client, marker):
                    key = client.publish("task", 1, {"proof": marker},
                                         description=f"Evidence {marker}")["session"]
                    docs[key] = marker

                caller = agent(producers, "root")
                root = caller.open("task")
                publish(caller, -1)
                jobs = []
                for i in range(4):
                    worker = agent(producers, f"producer{i}")
                    job = caller.dispatch("task", root)
                    active = worker.open("task", job["headers"])
                    publish(worker, i)
                    worker.finish("task", active)
                    jobs.append(job)
                for i, job in enumerate(jobs):
                    if mask & (1 << i):
                        caller.receive("task", job)
                early = caller.dispatch("task", root)
                for i, job in enumerate(jobs):
                    if not mask & (1 << i):
                        caller.receive("task", job)
                late = caller.dispatch("task", root)

            # Both readers start after every receipt and after the producers close.
            for phase, message in enumerate((early, late)):
                with ExitStack() as readers:
                    reader = agent(readers, f"reader{phase}", False)
                    active = reader.open("read", message["headers"])
                    seen = set(reader.upstream(active)["sessions"])
                    for key in sorted(seen):
                        path = reader.fetch(active, key)["path"]
                        if json.loads(Path(path).read_bytes()) != {"proof": docs[key]}:
                            raise ValueError(f"Wrong marker in {key}")
                    yield dict(mask=mask, phase=phase, read=sorted(docs[k] for k in seen))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bard", type=Path, help="path to a local Bard binary")
    binary = parser.parse_args().bard
    expected = [
        dict(mask=m, phase=p, read=[-1] + [i for i in range(4) if p or m & (1 << i)])
        for m in range(16) for p in range(2)
    ]
    saved = Path(__file__).parent / "results" / "forks.json"
    if json.loads(saved.read_bytes()) != expected:
        raise ValueError("Saved fixture does not match the receipt subsets")
    if binary and list(replay(binary.resolve())) != expected:
        raise ValueError("Service replay does not match the receipt subsets")
    print("live" if binary else "offline", "sets", len(expected),
          "markers", sum(len(row["read"]) for row in expected))


if __name__ == "__main__":
    main()
