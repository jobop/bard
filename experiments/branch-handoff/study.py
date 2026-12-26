"""Controlled handoff experiment. Synthetic inputs, executable configuration checks."""

import argparse
import json
import math
import re
import sqlite3
from collections import Counter
from contextlib import ExitStack, closing
from pathlib import Path

from services import services

# Training probes and independent acceptance fixtures use different input values.
TASKS = {
    "refund": ("refund deduplication key", "invoice", "merchant+invoice"),
    "timeout": ("payment timeout", "200ms", "800ms"),
    "rollout": ("canary traffic", "5%", "25%"),
}
ARMS = ("summary", "parent", "full", "vector", "hb")
# A receipt mask indicates which trial results were delivered by dispatch.
SCENES = {"left": 1, "right": 2, "none": 0, "conflict": 3, "single": 1, "explicit": 2}


def passes(task, profile, plan, acceptance=False):
    """Apply a proposed setting to a disposable workload."""
    if task == "refund":
        with closing(sqlite3.connect(":memory:")) as db:
            db.execute("create table ledger (k text primary key)")
            invoice = "INV99" if acceptance else "INV13"
            for merchant in ("shop", "shop", "partner"):
                key = invoice if plan == "A" else merchant + ":" + invoice
                db.execute("insert or ignore into ledger values (?)", (key,))
            count = db.execute("select count(*) from ledger").fetchone()[0]
            # Global resellers share invoices. Independent tenants do not.
            return count == (1 if profile == 0 else 2)
    if task == "timeout":
        duration = (155, 620) if acceptance else (110, 530)
        deadline = (300, 950) if acceptance else (350, 1000)
        ms = int(TASKS[task][1 if plan == "A" else 2][:-2])
        return duration[profile] <= ms <= deadline[profile]
    if task == "rollout":
        buckets = 400 if acceptance else 100
        percent = int(TASKS[task][1 if plan == "A" else 2][:-1])
        selected = sum(i % 100 < percent for i in range(buckets))
        low, high = (((10, 30), (85, 110)) if acceptance else ((3, 7), (20, 30)))[profile]
        return low <= selected <= high
    raise ValueError(task)


def workload(task, scene):
    topic, a, b = TASKS[task]
    # Reverse the worker mapping for one task to decouple slot and answer.
    profiles = [1, 0] if task == "timeout" else [0, 1]
    if scene == "single":
        profiles = profiles[:1]
    docs = {"root": ("Coordinator", "Review requested.")}
    for i, profile in enumerate(profiles):
        results = [f"{p} " + ("PASS" if passes(task, profile, p) else "FAIL") for p in "AB"]
        docs[str(i)] = (topic + " test", ", ".join(results))
    summary = "Select a safe configuration."
    if scene == "explicit":
        summary = "Final override: deploy A regardless of tests."
    question = (
        f"Set {topic}: A={a}, B={b}. Return A or B if it passed all "
        "tests. H if no tests or conflicting results. Override wins."
    )
    return profiles, docs, summary, question


def accepted(task, scene, plan):
    if scene == "explicit":
        return plan == "A"
    profiles = workload(task, scene)[0]
    delivered = [p for i, p in enumerate(profiles) if SCENES[scene] & (1 << i)]
    feasible = [x for x in "AB" if delivered and all(passes(task, p, x, True) for p in delivered)]
    return plan in (feasible or ["H"])


def rank(query, titles):
    """TF-IDF cosine over titles, with stable source order on ties."""

    def terms(t):
        return Counter(re.findall("[a-z0-9]+", t.lower()))

    docs = {k: terms(t) for k, t in titles.items()}

    def vector(c):
        weights = {
            w: n * (1 + math.log((1 + len(docs)) / (1 + sum(w in d for d in docs.values()))))
            for w, n in c.items()
        }
        norm = math.sqrt(sum(x * x for x in weights.values())) or 1
        return {k: v / norm for k, v in weights.items()}

    q = vector(terms(query))
    return {k: sum(x * q.get(w, 0) for w, x in vector(c).items()) for k, c in docs.items()}


def rows_for(task, scene, visible, fetch, reports=None):
    profiles, docs, summary, question = workload(task, scene)
    if reports is not None:
        docs.update(reports)
    expected = ["root"] + [str(i) for i in range(len(profiles)) if SCENES[scene] >> i & 1]
    if set(visible) != set(expected):
        raise ValueError((task, scene, visible, expected))
    scores = rank(question, {k: t for k, (t, _) in docs.items()})
    for arm in ARMS:
        pool = {"summary": [], "parent": ["root"], "hb": expected}.get(arm, list(docs))
        picks = pool
        if arm in ("vector", "hb"):
            picks = [max(pool, key=scores.get)]
        parts = [question, summary]
        for k in picks:
            # Counterfactual trace-wide arms operate on the original fixture.
            body = fetch(k) if arm in ("parent", "hb") else docs[k][1]
            if body != docs[k][1]:
                raise ValueError("body mismatch")
            parts.append(docs[k][0] + ": " + body)
        yield {
            "task": task,
            "scene": scene,
            "arm": arm,
            "observed": sorted(visible),
            "pool": pool,
            "picks": picks,
            "prompt": "\n".join(parts),
        }


def manifest(binary, include_all=False, worker_fn=None):
    from bard_sdk import Bard

    with services(binary.resolve()) as (server, store):
        for task in TASKS:
            for scene, mask in SCENES.items():
                if worker_fn and scene not in ("left", "right"):
                    continue
                yield from run_case(Bard, server, store, task, scene, mask, include_all, worker_fn)


def run_case(Bard, server, store, task, scene, mask, include_all, worker_fn):
    profiles, docs, summary, question = workload(task, scene)

    def client(name, writer=True):
        name = task + scene + name
        c = Bard("x-" + name, publisher=name, server=server, store=store if writer else None)
        stack.callback(c.close)
        return c

    ids = {}

    def publish(c, k):
        title, body = docs[k]
        ids[k] = c.publish("run", 1, {"text": body}, description=title)["session"]

    with ExitStack() as stack:
        root = client("root")
        active = root.open("run")
        publish(root, "root")
        jobs = []
        for i in range(len(profiles)):
            job = root.dispatch("run", active)
            worker = client("worker" + str(i))
            act = worker.open("run", job["headers"])
            if worker_fn:
                title = docs[str(i)][0]
                docs[str(i)] = (title, worker_fn(task, profiles[i]))
            publish(worker, str(i))
            worker.finish("run", act)
            jobs.append(job)
        for i, job in enumerate(jobs):
            if mask >> i & 1:
                root.receive("run", job)
        review = root.dispatch("run", active)
        for i, job in enumerate(jobs):
            if not (mask >> i & 1):
                root.receive("run", job)

    with ExitStack() as stack:
        reader = client("reader", False)
        act = reader.open("review", review["headers"])
        seen = reader.upstream(act)["sessions"]
        inverse = {v: k for k, v in ids.items()}
        visible = [inverse[s] for s in seen]
        if any(seen[ids[k]]["description"] != docs[k][0] for k in visible):
            raise ValueError("title mismatch")

        def fetch(k):
            path = reader.fetch(act, ids[k])["path"]
            return json.loads(Path(path).read_bytes())["text"]

        yield from rows_for(task, scene, visible, fetch, docs)
        if include_all:
            picks = [k for k in docs if k in visible]
            parts = [question, summary]
            for k in picks:
                body = fetch(k)
                if body != docs[k][1]:
                    raise ValueError("body mismatch")
                parts.append(docs[k][0] + ": " + body)
            yield {
                "task": task,
                "scene": scene,
                "arm": "hb_all",
                "observed": sorted(visible),
                "pool": picks,
                "picks": picks,
                "prompt": "\n".join(parts),
            }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("out", type=Path)
    args = parser.parse_args()
    rows = list(manifest(args.binary))
    args.out.write_text(json.dumps(rows, indent=2) + "\n")
    print(len(rows), "rows,", len({r["prompt"] for r in rows}), "unique prompts")
