"""Measure new tool result bytes, separately from native snapshot growth."""

import json
import re
from decimal import Decimal, ROUND_HALF_UP

from plan import NODES, ROLES


def measure(actions, snapshot, version, previous):
    # The controller uses a fixed cache directory. Count entire tool outputs
    # returned to the model, not the size of the files downloaded by the CLI.
    reads = discovery = 0
    for name, args, text in actions:
        try:
            fields = json.loads(args)
        except (ValueError, TypeError):
            continue
        if not isinstance(fields, dict):
            continue
        shell = name in ("bash", "shell", "exec_command")
        command = (fields.get("command") or fields.get("cmd")) if shell else None
        paths = [command, *(fields.get(k) for k in ("path", "filePath", "file_path"))]
        if isinstance(command, str) and re.search(
            r"(?:^|&&|;|\n)\s*(?:[./\w-]+/)?bard\s+(?:upstream|fetch)\b", command
        ):
            discovery += len(text.encode())
        elif any(isinstance(p, str) and "bard.sock.cache" in p for p in paths):
            reads += len(text.encode())

    size = snapshot.get("size") if snapshot.get("version") == version else None
    baseline = previous.get("snapshot_bytes") if previous else None
    return {
        "snapshot_bytes": size,
        "previous_turn": previous["index"] if previous else None,
        "growth_bytes": size - baseline if size is not None and baseline is not None else None,
        "upstream_result_bytes": reads,
        "discovery_result_bytes": discovery,
    }


def kib(value):
    if value is None:
        return "—"
    rounded = (Decimal(value) / 1024).quantize(Decimal("0.01"), rounding=ROUND_HALF_UP)
    return f"{rounded} KiB"


def table(turns):
    resumed = {row["role"]: row for row in turns if row["previous_turn"] is not None}
    if not resumed:
        return []
    lines = [
        "",
        "## 实际回读了多少内容",
        "",
        "同一 Session 两次快照之差为增长量。工具返回只统计再次参与时进入模型请求的内容，按调用 ID 去重。",
        "",
        "| 角色 | Session 增长 | 回读上游工具返回量 | 查询拓扑及拉取返回量 |",
        "|---|---:|---:|---:|",
    ]
    for node in NODES:
        row = resumed.get(ROLES[node])
        if row:
            agent = {"pi": "Pi", "opencode": "OpenCode"}.get(row["agent"], row["agent"])
            lines.append(
                f"| {row['role']} {agent} | {kib(row['growth_bytes'])} "
                f"| {kib(row['upstream_result_bytes'])} | {kib(row['discovery_result_bytes'])} |"
            )
    lines += [
        "",
        "横线表示缺少可核对的快照大小。两类数据的序列化方式不同，不能直接相减计算回读的净开销。",
    ]
    return lines
