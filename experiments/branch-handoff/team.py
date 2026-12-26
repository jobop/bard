"""Tool-using worker and reviewing agent on matched dispatch pairs."""

import argparse
import json
from pathlib import Path

from infer import Reader
from study import TASKS, accepted, manifest, passes, rows_for, workload

NEEDS = {
    "refund": (
        "One invoice is shared by all resellers. Deduplicate across merchants.",
        "Different merchants reuse invoice numbers. Keep them separate.",
    ),
    "timeout": (
        "Normal duration 110ms, hard deadline 350ms.",
        "Normal duration 530ms, hard deadline 1000ms.",
    ),
    "rollout": ("Allow 3-7 of every 100 requests.", "Allow 20-30 of every 100 requests."),
}


def worker(task, profile, ask):
    topic, a, b = TASKS[task]
    prompt = f"Choose {topic}. A={a}, B={b}. {NEEDS[task][profile]} Reply A or B."
    attempts = []
    for _ in range(2):
        proposal = ask(prompt)
        if proposal not in ("A", "B"):
            raise ValueError("invalid proposal")
        ok = passes(task, profile, proposal)
        attempts.append(proposal + (" PASS" if ok else " FAIL"))
        if ok:
            break
        prompt += f"\nTool: {proposal} failed. Try another setting."
    return ", ".join(attempts)


def score_row(r, ask):
    action = ask(r["prompt"])
    return dict(r, action=action, success=accepted(r["task"], r["scene"], action))


def replay(data):
    def reader(name):
        calls = data[name]["calls"]
        answers = {x["prompt"]: x["answer"] for x in calls}
        if len(calls) != len(answers):
            raise ValueError("duplicate inference")
        used = set()

        def ask(prompt):
            used.add(prompt)
            return answers[prompt]

        return ask, lambda: used == set(answers)

    propose, done1 = reader("worker")
    review, done2 = reader("reviewer")
    expected = []
    for task in TASKS:
        for scene in ("left", "right"):
            profiles, docs, _, _ = workload(task, scene)
            for i, profile in enumerate(profiles):
                docs[str(i)] = docs[str(i)][0], worker(task, profile, propose)
            visible = ["root", "0" if scene == "left" else "1"]
            for r in rows_for(task, scene, visible, lambda k, docs=docs: docs[k][1], docs):
                expected.append(score_row(r, review))
    if not (done1() and done2() and expected == data["rows"]):
        raise ValueError("team replay mismatch")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for arg in ("binary", "worker_weights", "reviewer_weights", "out"):
        parser.add_argument(arg, type=Path)
    args = parser.parse_args()
    proposer = Reader(args.worker_weights, "AB")
    shared = proposer if args.worker_weights.samefile(args.reviewer_weights) else None
    reviewer = Reader(args.reviewer_weights, shared=shared)
    stream = manifest(args.binary, worker_fn=lambda t, p: worker(t, p, proposer))
    scored = [score_row(r, reviewer) for r in stream]
    data = {"worker": proposer.data, "reviewer": reviewer.data, "rows": scored}
    replay(data)
    args.out.write_text(json.dumps(data, indent=2) + "\n")
