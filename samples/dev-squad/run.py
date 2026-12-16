#!/usr/bin/env python3
"""开发小队效果验证 — run once with three private E2B sandboxes."""

import argparse
import json
import os
import sys
import time
from pathlib import Path

from plan import BASE, HARNESSES, NODES, ROLES, TITLE, planned_turns, save
from report import report


def main():
    os.umask(0o077)
    p = argparse.ArgumentParser(description=TITLE)
    p.add_argument(
        "--probe",
        action="store_true",
        help="after the last turn run 3 sets of four isolated OpenCode startup probes",
    )
    p.add_argument(
        "--git-repo",
        default=os.getenv("BARD_SQUAD_REPO"),
        metavar="OWNER/REPO",
        help="private GitHub repository for pinned game artifacts",
    )
    p.add_argument(
        "--local-git",
        action="store_true",
        help="deliver through a private local bare repository",
    )
    p.add_argument(
        "--include-prototype",
        action="store_true",
        help="also deliver any code produced on the product turn",
    )
    p.add_argument(
        "--request-source",
        action="store_true",
        help="explicitly ask both agents to consult the original decision in turns 7 and 8",
    )
    p.add_argument("--output", type=Path, help="new private run directory")
    p.add_argument("--cache", type=Path, default=Path(".bard-squad/cache"))
    action = p.add_mutually_exclusive_group()
    action.add_argument(
        "--plan",
        action="store_true",
        help="print exact turns without allocating resources",
    )
    action.add_argument(
        "--build-only",
        action="store_true",
        help="prepare Linux runtime archives without creating sandboxes",
    )
    action.add_argument(
        "--report", type=Path, help="recompute the audit from an existing run"
    )
    args = p.parse_args()
    if args.local_git and args.git_repo:
        p.error("choose one Git transport")
    if args.include_prototype and not (args.git_repo or args.local_git):
        p.error("--include-prototype requires --git-repo or --local-git")
    print(TITLE)
    if args.plan:
        for i, (node, prompt) in enumerate(planned_turns(args.request_source), 1):
            print(i, ROLES[node], HARNESSES[NODES.index(node)], prompt)
        return
    if args.report:
        report(args.report)
        return
    from fleet import MODEL, Fleet, build
    from scenario import Trial

    folder = args.cache.resolve()
    if args.build_only:
        build(folder)
        return
    for var in ("E2B_API_KEY", "SILICONFLOW_API_KEY"):
        if not os.getenv(var):
            p.error("missing " + var)
    model = os.getenv("BARD_TEST_MODEL", MODEL)
    out = (
        args.output or Path(".bard-squad") / time.strftime("%Y%m%d-%H%M%S")
    ).resolve()
    if out.exists():
        p.error("choose a new output directory")
    build(folder)
    out.mkdir(parents=True, mode=0o700)
    print("Private results:", out)
    fleet = Fleet(out, model)
    try:
        from delivery import Delivery

        delivery = (
            Delivery(fleet, args.git_repo, args.include_prototype)
            if args.git_repo or args.local_git
            else None
        )
        fleet.create(folder)
        trial = Trial(fleet, delivery, request_source=args.request_source)
        try:
            trial.run()
            if args.probe:
                samples = []
                for _ in range(3):
                    data = fleet.boxes["n2"].commands.run(
                        "cd " + BASE + " && python3 measure.py", timeout=100
                    )
                    samples.extend(
                        json.loads(line) for line in data.stdout.splitlines()
                    )
                    save(out / "startup.json", samples)
                print("Startup samples:", out / "startup.json")
        finally:
            trial.http.close()
    finally:
        fleet.close()
        if (out / "history.json").exists():
            report(out)


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        # SDK failures can contain headers. Only show the redacted diagnostic.
        message = str(exc)
        for key in ("E2B_API_KEY", "SILICONFLOW_API_KEY"):
            if os.getenv(key):
                message = message.replace(os.environ[key], "[redacted]")
        sys.exit(type(exc).__name__ + ": " + message[:800])
