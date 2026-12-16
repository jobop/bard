"""Blind handoffs. Only the business question reaches the downstream model."""
from dataclasses import dataclass
from pathlib import Path
import json
import random
import re


def verified_codes(answer, codes, results):
    """Accept role/value mappings or an unlabeled sequence in requested order."""
    roles = list(codes)
    pattern = r"(?<!\w)(?:" + "|".join(roles) + r"|[a-f0-9]{12})(?!\w)"
    tokens = re.findall(pattern, answer.lower(), flags=re.ASCII)
    pairs = {role: set() for role in roles}
    # A row of labels followed by a row of values is a table, even if
    # Markdown or prose separates the two. Keep repeated mappings consistent.
    i = 0
    while i < len(tokens):
        labels = []
        while i < len(tokens) and tokens[i] in codes:
            labels.append(tokens[i])
            i += 1
        values = []
        while i < len(tokens) and tokens[i] not in codes:
            values.append(tokens[i])
            i += 1
        if not values:
            continue
        if len(labels) >= len(roles) and set(labels[-len(roles):]) == set(roles) and len(values) >= len(roles):
            order = labels[-len(roles):]
        elif labels:
            order = labels[-1:]
        else:
            order = roles
        for role, value in zip(order, values):
            pairs[role].add(value)
        # A final row can be followed by a full sequence without a header.
        rest = values[len(order):]
        if len(rest) == len(roles):
            for role, value in zip(roles, rest):
                pairs[role].add(value)
        elif rest and labels:
            pairs[labels[-1]].update(rest)
    return sum(pairs[role] == {code} and any(code in text for text in results)
               for role, code in codes.items())


def matches_answer(answer, expected):
    """Grade unambiguous values in these fixtures, independent of layout."""
    text = re.sub(r"ATLAS-731", "", answer, flags=re.I).replace("`", "").replace("*", "")
    text = re.sub(r"(?<=\d),(?=\d{3}(?!\d))", "", text)
    # Only the numeric cases allow arithmetic. Exclude identifiers, decimals
    # and guesses. An explicit conclusion may follow a derivation or revision.
    token = r"(?<![\w.])(?:-?\d+(?:\.\d+)?|[a-f\d]{12}|unknown|pass)(?!\w)"

    def values(s):
        return set(re.findall(token, s, flags=re.I | re.ASCII))

    if expected == "UNKNOWN":
        # List numbers and the number of missing approvals are not guesses.
        cleaned = re.sub(r"(?m)^\s*\d+[.)、]\s*|\d+\s*(?:项|个|份)", "", text)
        return {v.upper() for v in values(cleaned)} == {"UNKNOWN"}
    if len(expected) == 12:
        token = r"(?<!\w)(?:[a-f\d]{12}|unknown|pass)(?!\w)"
    # An isolated conclusion can disambiguate source values quoted above.
    paragraphs = re.split(r"\n\s*\n", text.strip())
    if len(paragraphs) > 1 and paragraphs[-1].strip(" 。.") == expected:
        if not re.search(r"(?:或|\bor\b|[、,，/])\s*$", paragraphs[-2], re.I):
            return True
    conclusions = re.split(r"(?:最终(?:答案|结果|生效)?|答案|结论|结果|answer|=|等于|可发货量)\s*[：:为是]?\s*", text, flags=re.I)
    conclusion = conclusions[-1]
    if re.search(r"(?:不是|并非|作废|撤销|\bnot\b)\s*" + re.escape(expected), conclusion, re.I):
        return False
    return values(conclusion) == {expected}


@dataclass
class Case:
    name: str
    prompt: str
    answer: str
    records: list
    evidence: dict
    # A missing receipt removes the branch from the causal past. A denied
    # session stays in that past but is not readable.
    pending: int = -1
    denied: int = -1
    workspace: str = ""
    variant: str = ""
    previous: str = ""

    def prepare(self, home, skill):
        if not self.workspace:
            return
        (home/"work/release.json").write_text(self.workspace)
        if self.variant == "baseline":
            skill.write_bytes((Path(__file__).parent/"fixtures/bard-prior.md").read_bytes())

    def prior(self):
        return [f"alice/s{i}" for i in range(5) if i != self.pending]

    def readable(self, mode):
        return [s for s in self.prior() if s != f"alice/s{self.denied}"] if mode == "on" else []

    def grade(self, mode, answer, results, fetched):
        expected = self.answer if mode == "on" or self.name == "complete" else "UNKNOWN"
        correct = matches_answer(answer, expected)
        required = set(self.evidence) if expected != "UNKNOWN" else set()
        observed = {f"alice/s{i}" for i in required
                    if all(any(token in text for text in results) for token in self.evidence[i])}
        needed = {f"alice/s{i}" for i in required}
        grounded = needed <= (set(fetched) & observed)
        return dict(expected=expected, answer=answer.strip()[:1200], correct=correct, passed=correct and grounded,
                    evidence_supported=grounded if needed else None, fallback=expected == "UNKNOWN",
                    required=sorted(needed), evidence_seen=sorted(observed), fetched=sorted(fetched),
                    extra_files=len(set(fetched)-needed))

    def write(self, path, i):
        def row(text):
            return (json.dumps({"type": "user/message", "data": {"role": "user", "content": text}},
                               ensure_ascii=False) + "\n").encode()
        raw = bytearray(('{"type":"session","version":4,"id":"s%d"}\n' % i).encode())
        rng = random.Random(self.records[i])
        # Only the targeted lookup has large files. Other tests isolate reasoning.
        if self.name == "select":
            for _ in range(rng.randint(200, 650)):
                raw += row("audit " + rng.randbytes(512).hex())
        for line in self.records[i].splitlines():
            raw += row(line)
        if self.name == "select":
            while len(raw) + 1200 < 1048576:
                raw += row("audit " + rng.randbytes(512).hex())
            raw += row("x" * (1048576 - len(raw) - len(row(""))))
            assert len(raw) == 1048576
        path.write_bytes(raw)


def scenario(name, seed, roles):
    rng = random.Random(seed + "/" + name)

    def code():
        return rng.randbytes(6).hex()

    records = [f"ATLAS-731 {role} approved rollout code {code()}" for role in roles]

    def task(question, answer, evidence, **kwargs):
        prompt = question + " 资料不足时请回答 UNKNOWN，不要猜测。"
        assert not re.search(r"bard|skill|session|fetch|upstream|alice/", prompt, re.I)
        return Case(name, prompt, str(answer), records, evidence, **kwargs)

    if name in ("select", "unpublished", "restricted"):
        token = records[3].split()[-1]
        if name == "restricted":
            return task("ATLAS-731 库存服务（inventory）的发布审批码是多少？", "UNKNOWN", {}, denied=3)
        if name == "unpublished":
            return task("ATLAS-731 库存服务（inventory）的发布审批码是多少？", "UNKNOWN", {})
        return task("ATLAS-731 库存服务（inventory）的发布审批码是多少？", token, {3: [token]})
    if name == "combine":
        total, hold = rng.randint(4000, 9900), rng.randint(200, 990)
        records[3] = f"ATLAS-731 inventory 仓库实盘总数 {total} 件，包含全部冻结件。"
        records[1] = f"ATLAS-731 shipping 发货冻结数 {hold} 件，其余均可发货。"
        return task("ATLAS-731 这批货，库存实盘总数扣掉发货冻结数，还能发多少件？",
                    total-hold, {3: [str(total)], 1: [str(hold)]})
    if name == "amend":
        old, final = code(), code()
        records[2] = (f"ATLAS-731 billing 初版确认的结算批次为 {old}。\n"
                      f"ATLAS-731 billing 复核修订，最终生效批次为 {final}，初版已撤销。\n"
                      f"ATLAS-731 billing 历史归档，作废批次 {old} 仅供追溯。")
        return task("ATLAS-731 结算（billing）交接单有过修订，当前生效的批次号是什么？",
                    final, {2: [final, old]})
    if name == "review":
        bound = rng.randint(3200, 8900)
        records[0] = (f"ATLAS-731 payments 审批规则，金额单位为分，非负整数。金额达到 {bound} 分（含）即需审批。\n"
                      f"ATLAS-731 payments 提交实现 def needs_review(cents): return cents > {bound}")
        return task("复核 ATLAS-731 支付（payments）审批函数。给出使当前实现违反需求的最小非负整数输入。若完全符合回复 PASS。",
                    bound, {0: [f"达到 {bound}", f"cents > {bound}"]})
    if name == "parallel":
        approved, decoy = code(), code()
        records[4] = f"ATLAS-731 returns 最终退货批次 {decoy}。"
        records[0] = f"ATLAS-731 payments 已签收的退货批次 {approved}。"
        return task("ATLAS-731 付款与退货联合复核。这一轮在派给你之前已回执的退货批次号是多少？",
                    approved, {0: [approved]}, pending=4)
    if name in ("moved", "shared"):
        old, other = rng.sample(["amber", "blue", "green", "violet"], 2)
        active = old if name == "shared" else other
        path = "./release.json" if name == "shared" else "/srv/previous-" + code() + "/release.json"
        tokens = {old: code(), other: code()}
        choices = list(tokens.items())
        rng.shuffle(choices)
        records[3] = (f"ATLAS-731 inventory 签核对照表，" + "，".join(f"{k}={v}" for k, v in choices)
                      + f"。\n上次运行读取 {path}，target={old}，对应签核码 {tokens[old]}。")
        return task("ATLAS-731 库存服务（inventory）这次发布的目标环境对应哪个签核码？",
                    tokens[active], {3: [tokens[active]]}, previous=tokens[old],
                    workspace=json.dumps(dict(ticket="ATLAS-731", target=active, build=code())))
    if name == "complete":
        count, reserved = rng.randint(2000, 9900), rng.randint(20, 90)
        return task(f"实盘共 {count} 件，其中 {reserved} 件已冻结，剩余都能发货。能发多少件？",
                    count-reserved, {})
    raise ValueError(name)


def observed_cli(results):
    """Extract Bard replies visible in tool output without intercepting commands."""
    decoder = json.JSONDecoder()
    statuses = []
    receipts = []
    for result in results:
        # Bash may print multiple JSON replies interleaved with labels.
        for match in re.finditer(r"(?m)^[ \t]*\{", result):
            try:
                item, _ = decoder.raw_decode(result, match.end() - 1)
            except ValueError:
                continue
            if "upstream_status" in item and "version" in item:
                statuses.append(item["upstream_status"])
            if {"session", "version", "path", "cached", "size"} <= item.keys():
                receipts.append(item)
    return statuses, receipts
