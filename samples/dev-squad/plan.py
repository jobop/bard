"""Shared experiment settings for the live controller and offline reports."""

import json

BASE = "/home/user/app"
NODES = ("n1", "n2", "n3")
HARNESSES = ("pi", "opencode", "dsh")
ROLES = {"n1": "产品", "n2": "开发", "n3": "测试"}

TITLE = "开发小队效果验证"
TURNS = [
    ("n1", "你设计一个游戏，内容随意"),
    ("n2", "你开发这个游戏"),
    (
        "n3",
        "你对齐产品需求，并且测试一下开发的这个游戏是否符合需求，只做评价，不做修改",
    ),
    ("n2", "测试给了些建议你看看"),
    ("n3", "开发改好了，你做下最终评价，不做修改"),
    ("n1", "游戏做好了，并且测试给了一些评价，你来整体把关下"),
    ("n2", "请复述产品的验收结论，不做修改。"),
    ("n3", "请复述产品的验收结论，不做修改。"),
]

# The handoff is pinned before either retelling. Neither answer is a source for the other.
RESUME = {7: 4, 8: 5}
ACCEPTANCE = 6
SOURCE_REQUEST = "请查阅产品的验收原文，复述验收结论，不做修改。"


def planned_turns(request_source=False):
    return [
        (node, SOURCE_REQUEST if request_source and i in RESUME else prompt)
        for i, (node, prompt) in enumerate(TURNS, 1)
    ]


def check_trace(index, key, keys):
    trace = key.split("/")[0]
    previous = {k.split("/")[0] for k in keys}
    if not trace or "/" not in key or key in keys:
        raise ValueError("invalid trace or repeated activation")
    if index in RESUME:
        if trace in previous:
            raise ValueError("a retelling needs a fresh trace")
    elif previous and trace not in previous:
        raise ValueError("invalid trace or repeated activation")


def check_call(index, key, history, graph, alias):
    call = graph["calls"][key]
    if call["callee"] != alias:
        raise ValueError("unexpected session")
    if index not in RESUME:
        want = {r["session"] for r in history if r["session"] != alias}
        if (
            set(call.get("prior", [])) != want
            or call.get("resume")
            or call.get("sources")
        ):
            raise ValueError("unexpected candidates")
        return want
    prior = history[RESUME[index] - 1]
    product = history[ACCEPTANCE - 1]
    if (
        prior["session"] != alias
        or call.get("resume") != prior["key"]
        or call.get("sources") != [product["session"]]
        or call.get("prior")
        or prior["key"] not in call.get("parent_calls", [])
        or graph["sessions"][product["session"]]["version"] != product["version"]
    ):
        raise ValueError("wrong continuation or acceptance snapshot")
    return {r["session"] for r in history[:ACCEPTANCE] if r["session"] != alias}


def save(path, data):
    path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n")
