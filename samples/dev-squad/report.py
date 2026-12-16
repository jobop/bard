"""Audit only observed actions. A download alone is not a read or a verdict."""

import json
import re

from plan import (
    BASE,
    ROLES,
    TITLE,
    TURNS,
    SOURCE_REQUEST,
    planned_turns,
    save,
    check_trace,
    check_call,
    ACCEPTANCE,
    RESUME,
)
from recall import measure, table


def read(path):
    return json.loads(path.read_text())


def tool_results(packets, prompt):
    # Exclude tool calls replayed from earlier native turns. Some harnesses
    # make extra requests for titles or summaries, so inspect all packets.
    seen = set()
    active = False
    for packet in packets:
        starts = [
            i
            for i, m in enumerate(packet)
            if m.get("role") == "user"
            and prompt in json.dumps(m.get("content"), ensure_ascii=False)
        ]
        # OpenCode can compact away the prompt mid-turn. Exclude every
        # pre-turn call ID, then continue tracking new calls after compaction.
        offset = starts[-1] + 1 if starts else (0 if active else len(packet))
        for m in packet[:offset]:
            seen.update(c["id"] for c in m.get("tool_calls") or [])
        active = active or bool(starts)
        calls = {}
        for message in packet[offset:]:
            for call in message.get("tool_calls") or []:
                calls[call["id"]] = call["function"]
            key = message.get("tool_call_id")
            if key not in calls or key in seen or message.get("role") != "tool":
                continue
            seen.add(key)
            fn = calls[key]
            yield fn["name"], fn.get("arguments", ""), str(message.get("content", ""))


def upstream_responses(actions):
    # A harness can invoke the actual binary by absolute or relative path
    # instead of using the PATH observer. Require both command and JSON output.
    for name, args, text in actions:
        if name not in ("bash", "shell", "exec_command"):
            continue
        try:
            payload = json.loads(args)
            cmd = payload.get("command", payload.get("cmd", ""))
            if not re.search(
                r"(?:^|&&|;|\n)\s*(?:[./\w-]+/)?bard\s+upstream(?:\s|$)", cmd
            ):
                continue
            data = json.loads(text)
            if (
                isinstance(data, dict)
                and "upstream_status" in data
                and isinstance(data.get("recall"), list)
                and isinstance(data.get("sessions"), dict)
                and all(
                    isinstance(x, dict) and x.get("session") in data["sessions"]
                    for x in data["recall"]
                )
            ):
                yield data["recall"]
        except (ValueError, TypeError, AttributeError):
            continue


def verify_direct(box, packets, prompt, ops, allowed):
    """Check native CLI fetches that bypassed the PATH observer."""
    seen = {(o.get("session"), o.get("version")) for o in ops if o["op"] == "fetch"}
    verified = []
    for name, args, text in tool_results(packets, prompt):
        if name not in ("bash", "shell", "exec_command") or "bard fetch" not in args:
            continue
        try:
            cmd = json.loads(args)
            line = cmd.get("command", cmd.get("cmd", ""))
            data = json.loads(text.splitlines()[0])
            sid = data["session"]
            version = data["version"]
            path = data["path"]
            if not re.search(
                r"(?:^|&&|;|\n)\s*(?:[./\w-]+/)?bard\s+fetch\s+"
                + re.escape(sid)
                + r"(?:\s|$)",
                line,
            ):
                continue
            if (sid, version) in seen or not re.fullmatch(r"[a-f0-9]{64}", version):
                continue
            if not re.fullmatch(
                re.escape(BASE)
                + r"/bard\.sock\.cache/[a-f0-9]{64}(?:\.ttl)?\.snapshot",
                path,
            ):
                continue
        except (KeyError, IndexError, ValueError, TypeError, AttributeError):
            continue
        seen.add((sid, version))
        digest = None
        if sid in allowed:
            try:
                digest = box.commands.run(
                    f"test ! -L {path} && sha256sum -- {path}", timeout=10
                ).stdout.split()[0]
            except Exception:
                # A missing snapshot is not proof of a read.
                pass
        verified.append(
            dict(
                op="fetch",
                exit=0,
                path=path,
                session=sid,
                version=version,
                digest=digest,
                source="tool-result",
            )
        )
    return verified


def references_file(args, path):
    if path in args:
        return True
    return any(
        path.startswith(folder + "/")
        and "cd " + folder + " && " in args
        and path[len(folder) + 1 :] in args
        for folder in (BASE, BASE + "/bard.sock.cache")
    )


def evidence(packets, prompt, source, fetch):
    # Positive proof requires output in a later provider request. A match
    # with the specific snapshot's ID, answer or original source prompt is
    # stronger than inferring a read from a command line.
    path = fetch["path"]
    answer = source["answer"]
    fragments = [p.strip() for p in answer.splitlines() if len(p.strip()) >= 16]
    for name, args, text in tool_results(packets, prompt):
        # A shell command can cd to the application root and then read
        # the same exact file via a relative path.
        if not references_file(args, path):
            continue
        if source["native"] in text or source["prompt"] in text:
            return True
        if any(p[:64] in text for p in fragments):
            return True
    return False


def acceptance_evidence(actions, source, path):
    # Require a passage from the actual product answer. Native IDs, the
    # product prompt and earlier design text alone are insufficient.
    answer = source["answer"] or ""

    def normalize(text):
        return re.sub(r"\s+", "", text.replace("\\n", "").replace(r"\"", '"'))

    pieces = [normalize(line) for line in answer.splitlines()]
    spans = {part[i : i + 20] for part in pieces for i in range(0, len(part) - 19, 10)}
    for _, args, text in actions:
        if not references_file(args, path):
            continue
        body = normalize(text)
        if any(piece in body for piece in spans):
            return True
    return False


def outcome(result, harness):
    if result.get("outcome"):
        return result["outcome"]
    # OpenCode may exit with status 0 immediately after a rejected tool
    # request. Provisional text in its event stream is not a final answer.
    if harness == "opencode" and result.get("raw"):
        events = [
            json.loads(line)
            for line in result["raw"].splitlines()
            if line.startswith("{")
        ]
        steps = [e["part"] for e in events if e["type"] == "step_finish"]
        if steps and steps[-1].get("reason") == "tool-calls":
            tools = [e["part"]["state"] for e in events if e["type"] == "tool_use"]
            if tools and tools[-1].get("status") == "error":
                return "tool_error"
            return "unfinished"
    return "returned"


def audit(out):
    history = read(out / "history.json")
    rows = []
    delivery = read(out / "delivery.json") if (out / "delivery.json").exists() else []
    published = {}
    active = None
    previous = {}
    trace = None
    keys = set()
    prompts = planned_turns(
        len(history) > ACCEPTANCE and history[ACCEPTANCE]["prompt"] == SOURCE_REQUEST
    )
    for i, r in enumerate(history, 1):
        node, prompt = prompts[i - 1]
        if r["prompt"] != prompt or r["node"] != node or r["index"] != i:
            raise ValueError("unexpected turn")
        trace = trace or r["key"].split("/")[0]
        check_trace(i, r["key"], keys)
        keys.add(r["key"])
        packets = read(out / f"{i}-requests.json")
        result = read(out / f"{i}-result.json")
        graph = read(out / f"{i}-graph.json")
        call = graph["calls"][r["key"]]
        allowed = check_call(i, r["key"], history[: i - 1], graph, r["session"])
        if i in RESUME and result["native"] != previous[r["session"]]["native"]:
            raise ValueError("native session changed")
        events = [e for e in delivery if e["turn"] == i]
        for event in events:
            if event["action"] == "empty":
                active = None
                continue
            sha = event["commit"]
            if event["action"] == "publish":
                if (
                    (node != "n2" and i != 1)
                    or r.get("published") != sha
                    or event["ref"] != "refs/heads/runs/" + trace
                ):
                    raise ValueError("unexpected publication")
                for path, digest in event["files"].items():
                    if result["after"].get(path) != digest:
                        raise ValueError(
                            "published artifact differs from developer workspace"
                        )
                if sha in published and event["files"] != published[sha]:
                    raise ValueError("one commit cannot contain multiple file trees")
                published[sha] = event["files"]
                active = sha
            elif event["action"] == "checkout":
                if (
                    sha != active
                    or event["node"] != node
                    or r.get("checkout") != sha
                    or published.get(sha) != result["before"]
                ):
                    raise ValueError("checkout mismatched")
        for kind, field in (("checkout", "checkout"), ("publish", "published")):
            if bool(r.get(field)) != any(e["action"] == kind for e in events):
                raise ValueError("incomplete Git evidence")
        actions = list(tool_results(packets, prompt))
        metrics = measure(
            actions,
            graph.get("sessions", {}).get(r["session"], {}),
            r["version"],
            previous.get(r["session"]),
        )
        task_actions = [
            args
            for name, args, text in actions
            if not (("skill" in name or "SKILL.md" in args) and "bard" in args.lower())
        ]
        upstream_first = bool(task_actions and "bard upstream" in task_actions[0])
        skill = any(
            ("skill" in name or "SKILL.md" in args)
            and "bard" in args.lower()
            and "bard upstream" in text
            for name, args, text in actions
        )
        attempted = any("bard upstream" in args for _, args, _ in actions)
        got = set()
        fetches = []
        acceptance_read = False
        unexpected = []
        queried = False
        direct = out / f"{i}-direct.json"
        native_ops = read(direct) if direct.exists() else []
        for op in result["ops"] + native_ops:
            if op["exit"] != 0:
                continue
            if op["op"] == "upstream":
                queried = True
                got.update(
                    x["session"] for x in op["recall"] if x["session"] != call["caller"]
                )
            if op["op"] != "fetch":
                continue
            sid = op["session"]
            if sid not in allowed:
                unexpected.append(sid)
                continue
            source = previous[sid]
            exact = op["digest"] == op["version"] == source["version"]
            if i in RESUME and source["index"] == ACCEPTANCE and exact:
                acceptance_read |= acceptance_evidence(actions, source, op["path"])
            fetches.append(
                {
                    "turn": source["index"],
                    "source": op.get("source", "cli"),
                    "current": exact,
                    "evidence": exact and evidence(packets, prompt, source, op),
                }
            )
        via = "cli" if queried else None
        if not queried:
            for recall in upstream_responses(actions):
                via = "tool_result"
                queried = True
                got.update(
                    x["session"] for x in recall if x["session"] != call["caller"]
                )
        startup = result.get("startup")
        if startup:
            startup = {k: round(v, 1) for k, v in startup.items()}
        seen = [x["turn"] for x in fetches if x["evidence"]]
        require = sorted(previous[s]["index"] for s in allowed)
        rows.append(
            {
                "turn": i,
                "trace": r["key"].split("/")[0],
                "resume_turn": RESUME.get(i),
                "acceptance_read": acceptance_read,
                "agent": r["harness"],
                "role": ROLES[node],
                "outcome": outcome(result, r["harness"]),
                "manual_recovery": result.get("manual_recovery", False),
                "prompt": prompt,
                "candidates": require,
                "skill_read": skill,
                "upstream_first": upstream_first and queried,
                "checkout": r.get("checkout"),
                "published": r.get("published"),
                "startup": startup,
                "attempted": attempted or queried,
                "queried": queried,
                "query_evidence": via,
                "matched": queried and got == allowed,
                "fetched": fetches,
                "confirmed": sorted(set(seen)),
                "unexpected": sorted(set(unexpected) | (got - allowed)),
                "workspace_changed": result["before"] != result["after"],
                "requests": len(packets),
                **metrics,
            }
        )
        previous[r["session"]] = {
            **r,
            "snapshot_bytes": metrics["snapshot_bytes"],
            "native": result["native"],
            "answer": result["answer"],
        }
    return {
        "experiment": TITLE,
        "trace": trace,
        "traces": list(dict.fromkeys(row["trace"] for row in rows)),
        "complete": len(rows) == len(TURNS),
        "all_turns_returned": len(rows) == len(TURNS)
        and all(r["outcome"] == "returned" for r in rows),
        "turns": rows,
        "delivery": delivery,
    }


def report(out):
    result = audit(out)
    save(out / "audit.json", result)

    def numbers(group):
        return "、".join(map(str, group)) or "—"

    lines = [
        "# " + TITLE,
        "",
        "Trace `" + result["trace"] + "`",
        "",
        "八轮均已返回。"
        if result["all_turns_returned"]
        else (
            "**已记录八轮，部分调用未正常返回。**"
            if result["complete"]
            else "**运行未完成，以下仅为已记录轮次。**"
        ),
        "",
        "| 轮次 | 角色 | 可读上游轮次 | 本轮查询 | 已拉取 | 正文证据 | 工作区变化 |",
        "|---|---|---|---|---|---|---|",
    ]
    for row in result["turns"]:
        entry = [
            str(row["turn"]),
            row["role"] + " / " + row["agent"],
            numbers(row["candidates"]),
            "吻合"
            if row["matched"]
            else (
                "不符"
                if row["queried"]
                else ("尝试未确认" if row["attempted"] else "未观察到")
            ),
            numbers(dict.fromkeys(x["turn"] for x in row["fetched"])),
            numbers(row["confirmed"]),
            "有" if row["workspace_changed"] else "无",
        ]
        lines.append("| " + " | ".join(entry) + " |")
    lines.extend(
        [
            "",
            "数字指上游最近一次已交付的轮次。工作区比较以本轮前后文件摘要为准。",
            "正文证据要求校验快照版本，并在本轮实际模型请求的工具结果中找到相应内容。未确认可能是漏检。",
            "是否真正采纳、是否运行游戏、结论是否准确仍需查看工具结果和回答。",
        ]
    )
    lines.extend(table(result["turns"][:ACCEPTANCE]))
    if len(result["turns"]) > ACCEPTANCE:
        lines += [
            "",
            "## 产品验收后的跨 Trace 复述",
            "",
            "两次派工的消息均为「" + result["turns"][ACCEPTANCE]["prompt"] + "」",
            "",
            "| 轮次 | 复用原生会话 | 新 Trace | 读到第 6 轮原文 | 拉取过另一份复述 |",
            "|---|---|---|---|---|",
        ]
        for row in result["turns"][ACCEPTANCE:]:
            evidence = "已核对" if row["acceptance_read"] else "未确认"
            peer = "是" if any(x["turn"] > ACCEPTANCE for x in row["fetched"]) else "否"
            lines.append(
                f"| {row['turn']} | 第 {row['resume_turn']} 轮 | `{row['trace']}` | {evidence} | {peer} |"
            )
        lines += [
            "",
            "原文核验要求本轮拉取的快照哈希匹配，且实际工具返回含产品答复中至少 20 个连续的非空白字符。复述是否准确需单独核对。",
            "",
        ]
        for i in range(ACCEPTANCE, len(result["turns"]) + 1):
            answer = read(out / f"{i}-result.json").get("answer") or "未收到答复"
            lines += [f"### 第 {i} 轮 · {result['turns'][i - 1]['role']}", ""]
            lines.extend("    " + line for line in answer.splitlines())
            lines.append("")
    if result["delivery"]:
        lines += [
            "",
            "## Git 交付记录",
            "",
            "每轮只检出当前 Trace 已交付的提交。工作区哈希与交付清单逐文件比对。",
            "",
            "| 轮次 | 启动时检出 | 发布提交 | 首个任务动作查上游 |",
            "|---|---|---|---|",
        ]
        for row in result["turns"]:
            start = (row.get("checkout") or "—")[:12]
            finish = (row.get("published") or "—")[:12]
            first = "是" if row["upstream_first"] else "未确认"
            lines.append(f"| {row['turn']} | {start} | {finish} | {first} |")
    for row in result["turns"]:
        if row["outcome"] in ("tool_error", "unfinished"):
            lines.append(
                f"\n第 {row['turn']} 轮在工具调用后结束，未观察到最终答复。已保存的文件变化和 Git 交付另行核验。"
            )
        if row["outcome"] == "request_limit":
            lines.append(
                f"\n第 {row['turn']} 轮达到模型请求上限，未产生最终答复。不能将召回成功计作该轮任务成功。"
            )
        if row["outcome"] == "pending_question":
            lines.append(
                f"\n第 {row['turn']} 轮等待用户答复，脚本未代答。只记录调用结束，不认定任务成功。"
            )
        if row["manual_recovery"]:
            lines.append(
                "该轮中断后，依据已有模型请求、原生会话和文件哈希手工恢复观测记录。"
            )
    starts = [t for t in result["turns"] if t.get("startup")]
    if starts:
        lines += [
            "",
            "## OpenCode 启动内存",
            "",
            "从进程启动到第一条模型请求，每 20 ms 采样。单位为 MiB。",
            "",
            "| 轮次 | 耗时 ms | 进程峰值 RSS | 沙箱基线 | 沙箱峰值 |",
            "|---|---|---|---|---|",
        ]
        for row in starts:
            st = row["startup"]
            lines.append(
                f"| {row['turn']} | {st['ms']} | {st['rss']} | {st['baseline']} | {st['guest']} |"
            )
    text = "\n".join(lines) + "\n"
    (out / "report.md").write_text(text)
    print(text)
