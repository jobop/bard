"""Offline audit of all recorded model and tool decisions, including team handoffs."""

import csv
import io
import json
from collections import Counter
from contextlib import redirect_stdout

import audit
import control
import team
from audit import BASE, check_weights
from study import ARMS, TASKS, accepted, workload


def verify_csv(name, generate):
    buf = io.StringIO()
    with redirect_stdout(buf):
        generate()
    if buf.getvalue() != (BASE / "results" / name).read_text():
        raise ValueError(f"Mismatch in {name}")
    return list(csv.DictReader(io.StringIO(buf.getvalue())))


def check_team(name, worker_model, reviewer_model):
    data = json.loads((BASE / "results" / name).read_bytes())
    check_weights(worker_model, data["worker"])
    check_weights(reviewer_model, data["reviewer"])
    team.replay(data)
    for role in ("worker", "reviewer"):
        calls = data[role]["calls"]
        if any(
            c["completion_tokens"] != 1
            or c["total_tokens"] != c["prompt_tokens"] + 1
            or c["answer"] not in ("A", "B", "H")
            for c in calls
        ):
            raise ValueError("invalid team call")
        print(name, role, len(calls), "calls,", sum(c["total_tokens"] for c in calls), "tokens")

    # Single-worker diagnostic: score its own last proposal on the held-out acceptance fixture.
    answers = {c["prompt"]: c["answer"] for c in data["worker"]["calls"]}
    direct = 0
    for task in TASKS:
        for i, scene in enumerate(("left", "right")):
            profile = workload(task, scene)[0][i]
            attempts = team.worker(task, profile, answers.__getitem__)
            direct += accepted(task, scene, attempts.split(", ")[-1][0])
    print(name, "direct final proposal", direct, "/ 6")
    for arm in ARMS:
        rows = [r for r in data["rows"] if r["arm"] == arm]
        print(name, arm, sum(r["success"] for r in rows), "/ 6", Counter(r["action"] for r in rows))


if __name__ == "__main__":
    verify_csv("decisions.csv", audit.main)
    rules = verify_csv("rules.csv", control.main)
    print("rules", Counter(r["arm"] for r in rules if r["success"] == "1"))
    check_team("team.json", "qwen05", "qwen15")
    check_team("team7.json", "qwen7", "qwen7")
