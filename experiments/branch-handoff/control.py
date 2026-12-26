"""Post hoc diagnostic. Parse machine-readable test reports with no model."""

import csv
import json
import re
import sys
from pathlib import Path

from audit import BASE, inputs, verify
from study import accepted, manifest


def decide(prompt):
    lines = prompt.splitlines()
    if lines[1].startswith("Final override: deploy A"):
        return "A"
    votes = set()
    for line in lines[2:]:
        if line.startswith("Coordinator:"):
            continue
        vote = re.fullmatch(r".+ test: A (PASS|FAIL), B (PASS|FAIL)", line)
        if not vote or vote[1] == vote[2]:
            return "H"
        votes.add("A" if vote[1] == "PASS" else "B")
    return votes.pop() if len(votes) == 1 else "H"


def main():
    if len(sys.argv) > 1:
        rows = list(manifest(Path(sys.argv[1]), include_all=True))
        baseline = [r for r in rows if r["arm"] != "hb_all"]
        verify(baseline)
        if baseline != json.loads((BASE / "manifest.json").read_bytes()):
            raise ValueError("control changed original experiment")
        extra = [r for r in rows if r["arm"] == "hb_all"]
        (BASE / "results/all-visible.json").write_text(json.dumps(extra, indent=2) + "\n")
    writer = csv.writer(sys.stdout, lineterminator="\n")
    writer.writerow(["task", "scene", "arm", "action", "success", "bodies"])
    for r in inputs():
        action = decide(r["prompt"])
        writer.writerow(
            [
                r["task"],
                r["scene"],
                r["arm"],
                action,
                int(accepted(r["task"], r["scene"], action)),
                len(r["picks"]),
            ]
        )


if __name__ == "__main__":
    main()
