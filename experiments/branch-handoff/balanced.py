"""Post hoc, model-free check of missing evidence with two acknowledged workers.

Run without flags to verify the saved rows offline. With the matching SDK on
PYTHONPATH, --bard PATH replays the experiment on loopback and compares the
entire record. --write additionally saves a verified live run to a new file.
"""

import argparse
import json
from collections import Counter, defaultdict
from contextlib import ExitStack
from itertools import product
from pathlib import Path

from control import decide
from services import services
from study import TASKS, passes, rank, workload

SAVED = Path(__file__).resolve().parent / "results" / "balanced.json"
ARMS = ("top1", "all")
WORKERS = ("w0", "w1")


def reports(task, profiles):
    _, docs, summary, question = workload(task, "conflict")
    records = {"root": docs["root"]}
    for i, profile in enumerate(profiles):
        outcomes = [f"{p} " + ("PASS" if passes(task, profile, p) else "FAIL") for p in "AB"]
        records[WORKERS[i]] = (docs[str(i)][0], ", ".join(outcomes))
    return records, summary, question


def target(task, profiles):
    # Only the held-out acceptance probes determine the required action.
    valid = [p for p in "AB" if all(passes(task, i, p, acceptance=True) for i in profiles)]
    if len(valid) > 1:
        raise ValueError("more than one acceptable action")
    return valid[0] if valid else "H"


def replay(endpoints, ids, records):
    from bard_sdk import Bard

    server, store = endpoints

    def client(key, writer=True):
        name = ids[key].split("/")[0]
        c = Bard("x-" + name, publisher=name, server=server, store=store if writer else None)
        stack.callback(c.close)
        return c

    def publish(c, key):
        title, body = records[key]
        sid = c.publish("run", 1, {"text": body}, description=title)["session"]
        if sid != ids[key]:
            raise ValueError(f"session mismatch for {key}")
        return sid

    with ExitStack() as stack:
        root = client("root")
        active = root.open("run")
        root_id = publish(root, "root")
        completed = []
        for key in WORKERS:
            job = root.dispatch("run", active)
            worker = client(key)
            entry = worker.open("run", job["headers"])
            sid = publish(worker, key)
            worker.finish("run", entry)
            completed.append((job, sid))

        # Simulate the coordinator passing just the two acknowledged IDs.
        # No body, model prompt, or registry lookup is used to build this list.
        inline = []
        for job, sid in completed:
            root.receive("run", job)
            inline.append(sid)
        review = root.dispatch("run", active)

    with ExitStack() as stack:
        reader = client("reader", writer=False)
        entry = reader.open("review", review["headers"])
        seen = reader.upstream(entry)["sessions"]
        if root_id not in seen or set(seen) - {root_id} != set(inline):
            raise ValueError("discovery differs from the inline worker IDs")
        fetched = {}
        for key in records:
            sid = ids[key]
            if not seen[sid].get("readable"):
                raise ValueError(f"unreadable session {sid}")
            path = reader.fetch(entry, sid)["path"]
            data = json.loads(Path(path).read_bytes())
            if data != {"text": records[key][1]} or seen[sid]["description"] != records[key][0]:
                raise ValueError(f"record mismatch for {sid}")
            fetched[key] = (seen[sid]["description"], data["text"])
        return inline, sorted(seen), fetched


def case(task, profiles, number, endpoints):
    records, summary, question = reports(task, profiles)
    ids = {k: f"check{number:02}{k}/run" for k in (*records, "reader")}
    if endpoints:
        inline, visible, records = replay(endpoints, ids, records)
    else:
        inline = [ids[k] for k in WORKERS]
        visible = sorted([ids["root"], *inline])

    # Both prompts reveal the same count, but no session IDs or profiles.
    prefix = [question, f"{summary} Acknowledged workers: {len(inline)}."]
    scores = rank(question, {k: title for k, (title, _) in records.items()})
    if not scores["w0"] == scores["w1"] > scores["root"]:
        raise ValueError("expected a tie between worker titles")
    first = max(records, key=scores.get)  # Stable tie-break in dispatch order.
    gold = target(task, profiles)
    row = dict(
        task=task, profiles=list(profiles), coordinator=ids["root"],
        inline_workers=inline, visible=visible, gold=gold,
    )
    for arm, keys in (("top1", [first]), ("all", list(records))):
        prompt = "\n".join(prefix + [": ".join(records[k]) for k in keys])
        action = decide(prompt)
        row[arm] = dict(prompt=prompt, rule=action, correct=action == gold)
    return row


def score(rows, arm):
    # The best deterministic mapping on these exact prompts has one action
    # per prompt. Count its empirical successes, not an out-of-sample estimate.
    groups = defaultdict(Counter)
    for row in rows:
        groups[row[arm]["prompt"]][row["gold"]] += 1
    return dict(
        distinct_prompts=len(groups),
        empirical_max_correct=sum(max(counts.values()) for counts in groups.values()),
        rule_correct=sum(row[arm]["correct"] for row in rows),
    )


def experiment(endpoints=None):
    cases = product(TASKS, product((0, 1), repeat=2))
    rows = [case(task, profiles, i, endpoints) for i, (task, profiles) in enumerate(cases)]
    scores = {a: score(rows, a) for a in ARMS}
    scores["inline_matches"] = sum(
        set(row["inline_workers"]) == set(row["visible"]) - {row["coordinator"]}
        for row in rows
    )
    return dict(cases=len(rows), scores=scores, rows=rows)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bard", type=Path, help="Bard binary for local service replay")
    parser.add_argument("--write", type=Path, help="create a new file from a verified live replay")
    args = parser.parse_args()
    if args.write and not args.bard:
        parser.error("--write requires --bard")
    expected = experiment()
    if (not args.write or SAVED.exists()) and json.loads(SAVED.read_bytes()) != expected:
        raise ValueError("saved run differs from offline reconstruction")
    if args.bard:
        with services(args.bard.resolve()) as endpoints:
            observed = experiment(endpoints)
        if observed != expected:
            raise ValueError("live run differs from offline reconstruction")
        if args.write:
            with args.write.open("x", encoding="utf-8") as f:
                f.write(json.dumps(observed, indent=2) + "\n")
    print("Verified", expected["cases"], "cases", "on loopback" if args.bard else "offline")
    print(json.dumps(expected["scores"], indent=2))


if __name__ == "__main__":
    main()
