"""Offline, task-specific alternative to sending session links.

The hypothetical caller receives all the acknowledged worker outcomes. It
knows the A/B contract, and sends two flags alongside the original message.
We simulate encoding and decoding from the exact report text already saved.
No new model calls or network measurements are made.
"""

import json
import re
from collections import Counter
from pathlib import Path

import audit
from study import accepted

HERE = Path(__file__).resolve().parent


def encode(reports):
    # One flag per setting. A flag requires at least one test and no failure.
    passed = []
    for report in reports:
        if report == "Coordinator: Review requested.":
            continue
        match = re.fullmatch(r".+ test: A (PASS|FAIL), B (PASS|FAIL)", report)
        if not match:
            raise ValueError(report)
        passed.append(tuple(item == "PASS" for item in match.groups()))
    if not passed:
        return "00"
    return "".join("1" if all(column) else "0" for column in zip(*passed, strict=True))


def decode(handoff, flags):
    if handoff.startswith("Final override: deploy A"):
        return "A"
    return {"10": "A", "01": "B", "00": "H"}[flags]


def evaluate(cases):
    rows = []
    for case, prompt, gold in cases:
        _, handoff, *reports = prompt.splitlines()
        flags = encode(reports)
        action = decode(handoff, flags)
        rows.append(dict(case=case, flags=flags, action=action, gold=gold))
    return rows


def run():
    fixed = []
    for r in audit.inputs():
        if r["arm"] != "hb_all":
            continue
        task, scene = r["task"], r["scene"]
        gold, = (x for x in "ABH" if accepted(task, scene, x))
        fixed.append((task + "/" + scene, r["prompt"], gold))
    balanced = json.loads((HERE / "results/balanced.json").read_text())
    paired = [(r["coordinator"], r["all"]["prompt"], r["gold"]) for r in balanced["rows"]]
    groups = {"original": evaluate(fixed), "agreement": evaluate(paired)}
    for name, size in (("original", 18), ("agreement", 12)):
        rows = groups[name]
        passed = sum(r["action"] == r["gold"] for r in rows)
        if len(rows) != size or passed != size:
            raise ValueError((name, passed, size))
        print(name, passed, "/", size, "flag counts", dict(Counter(r["flags"] for r in rows)))
    return groups


if __name__ == "__main__":
    data = run()
    if json.loads((HERE / "results/compact.json").read_text()) != data:
        raise ValueError("Saved compact results differ from replay")
