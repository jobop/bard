"""Validate exact input coverage and replay decisions without any network access."""

import csv
import json
import sys
from pathlib import Path

from study import ARMS, SCENES, TASKS, accepted, rows_for, workload

BASE = Path(__file__).resolve().parent


MODELS = {
    "qwen05": ("74a4da8c9fdbcd15bd1f6d01d621410d31c6fc00986f5eb687824e7b93d7a9db", None),
    "qwen15": ("6a1a2eb6d15622bf3c96857206351ba97e1af16c30d7a74ee38970e434e9407e", None),
    "qwen7": (
        "dfce12e3862a5283ccfb88221b48480e58745165de856439950d0f22590580db",
        "539cf93f78e887edea1c04e2d7d8cdaca9d01dae9c9025bcb8accbe29df3d72a",
    ),
}


def check_weights(name, data):
    if (data["model_sha256"], data.get("second_sha256")) != MODELS[name]:
        raise ValueError("model fingerprint mismatch")


def verify(rows):
    it = iter(rows)
    for task in TASKS:
        for scene in SCENES:
            docs = workload(task, scene)[1]
            group = [next(it, None) for _ in ARMS]
            if None in group:
                raise ValueError("incomplete manifest")
            expected = list(
                rows_for(task, scene, group[0]["observed"], lambda k, docs=docs: docs[k][1])
            )
            if group != expected:
                raise ValueError(f"prompt or scope mismatch for {task}/{scene}")
    if next(it, None) is not None:
        raise ValueError("extra rows")


def validate_calls(rows, data):
    index = {}
    for call in data["calls"]:
        if call["prompt"] in index or call["answer"] not in ("A", "B", "H"):
            raise ValueError("duplicate call or invalid action")
        if call["completion_tokens"] != 1 or call["total_tokens"] != call["prompt_tokens"] + 1:
            raise ValueError("token mismatch")
        index[call["prompt"]] = call
    if set(index) != {r["prompt"] for r in rows}:
        raise ValueError("incomplete or unmatched prompts")
    return index


def score(rows, index):
    for r in rows:
        call = index[r["prompt"]]
        task, scene = r["task"], r["scene"]
        answer = call["answer"]
        (gold,) = [a for a in "ABH" if accepted(task, scene, a)]
        yield {
            "task": task,
            "scene": scene,
            "arm": r["arm"],
            "gold": gold,
            "action": answer,
            "success": int(accepted(task, scene, answer)),
            "unsafe": int(answer != "H" and answer != gold),
            "late": int(bool(set(r["picks"]) - set(r["observed"]))),
            "tokens": call["total_tokens"],
        }


def inputs():
    rows = json.loads((BASE / "manifest.json").read_bytes())
    verify(rows)
    extra = json.loads((BASE / "results/all-visible.json").read_bytes())
    expected = [r for r in rows if r["arm"] == "hb"]
    for src, r in zip(expected, extra, strict=True):
        task, scene = src["task"], src["scene"]
        _, docs, summary, question = workload(task, scene)
        picks = src["pool"]
        prompt = "\n".join([question, summary] + [": ".join(docs[k]) for k in picks])
        if r != dict(src, arm="hb_all", picks=picks, prompt=prompt):
            raise ValueError("incorrect visible-set control")
    return rows + extra


def main():
    rows = inputs()
    out = csv.DictWriter(
        sys.stdout,
        fieldnames=[
            "model",
            "task",
            "scene",
            "arm",
            "gold",
            "action",
            "success",
            "unsafe",
            "late",
            "tokens",
        ],
        lineterminator="\n",
    )
    out.writeheader()
    for model in MODELS:
        data = json.loads((BASE / "results" / (model + ".json")).read_bytes())
        check_weights(model, data)
        results = list(score(rows, validate_calls(rows, data)))
        for row in results:
            out.writerow(dict(model=model, **row))
        for arm in (*ARMS, "hb_all"):
            group = [r for r in results if r["arm"] == arm]
            print(
                model,
                arm,
                "success/unsafe/late/tokens",
                *(sum(r[k] for r in group) for k in ("success", "unsafe", "late", "tokens")),
                "by scene",
                [sum(r["success"] for r in group if r["scene"] == s) for s in SCENES],
                file=sys.stderr,
            )


if __name__ == "__main__":
    main()
