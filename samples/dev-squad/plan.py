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
]


def save(path, data):
    path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n")
