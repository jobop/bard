"""Replay the recorded responses and rebuild all paired counts. Standard library only."""
import argparse
import csv
import io
import json
import statistics
from pathlib import Path

from handoff import BASE, ARMS, check, read, cases, visible, packets, sessions, digest
from metric import judge
from readers import assignment


def validate(data, queries, truth):
    check(len(queries) == len(truth) == 60, "item count")
    for c in data:
        qq = [q for q in queries if q["case"] == c["id"]]
        check([q["stratum"] for q in qq] == ["stakeholder"] * 2 + ["probe"] * 3, "strata")
        for q in qq:
            key = truth[q["id"]]
            k = key["source"]
            if k == "absent":
                check(key["answers"] == ["UNKNOWN"], "missing evidence")
                continue
            document = c["records"][int(k)]["body"] if k.isnumeric() else c[k]
            check(key["quote"] in document, "quote " + q["id"])
            if q["stratum"] == "probe":
                check(key["answers"][0] in key["quote"] and int(k) == q["slot"]-1, "probe")
    check(read("results/freeze.json") == dict(sessions=sessions(data)), "freeze inventory")
    saved = read("results/retrieval.json")
    check(saved == dict(sessions=sessions(data), queries=packets(data, queries)), "retrieval replay")


def rows():
    data, qs, keys = cases(), read("data/questions.json"), read("data/key.json")
    validate(data, qs, keys)
    groups, index = assignment()
    answers = read("results/answers.json")
    check(set(answers) == {str(i) for i in groups}, "group count")
    pairs = {}
    for i, packets_i in groups.items():
        codes = {k for packet in packets_i for k in packet["questions"]}
        check(codes == set(answers[str(i)]), f"answer keys {i}")
        for code, response in answers[str(i)].items():
            row = index[code]
            check(row["reader"] == i and isinstance(response, str) and response.strip(), "response")
            pairs[row["id"], row["arm"]] = (i, response)
    for q in qs:
        c = next(c for c in data if c["id"] == q["case"])
        n, texts = visible(c, q["q"], c["records"])
        key = keys[q["id"]]
        check(len(texts["excerpt"].split()) <= min(len(texts[a].split()) for a in ("brief", "fields")), "budget")
        for arm in ARMS:
            reader, reply = pairs[q["id"], arm]
            yield dict(id=q["id"], case=c["id"], domain=c["id"].split("-")[0],
                       stratum=q["stratum"], slot=q["slot"], arm=arm, reader=reader,
                       question=q["q"], expected=key["answers"][0], response=reply,
                       **judge(reply, key, texts[arm]), words=len(texts[arm].split()),
                       selected=n if arm in ("lookup", "excerpt") else "", source=key["source"])


def compare(items):
    index = {a: {r["id"]:r for r in items if r["arm"] == a} for a in ARMS}
    answer = {}
    for arm, observed in index.items():
        v = list(observed.values())
        if not v:
            continue
        out = dict(n=len(v), correct=sum(r["exact"] for r in v),
                   holds=sum(r["abstain"] for r in v),
                   nonliteral=sum(r["copied"] == 0 for r in v),
                   hits=sum(r["present"] or 0 for r in v),
                   mean_words=round(statistics.mean(r["words"] for r in v), 1))
        for b in ("brief","fields"):
            diff = [r["exact"]-index[b][k]["exact"] for k, r in observed.items()]
            out["vs_"+b] = [diff.count(1), diff.count(-1)]
        answer[arm] = out
    return answer


def summary(data):
    demand = [r for r in data if r["stratum"] == "stakeholder" and not r["absent"]]
    probes = [r for r in data if r["stratum"] == "probe"]
    unsupported = [r for r in data if r["absent"]]
    result = dict(stakeholder=compare(demand), absent=compare(unsupported), probe=compare(probes))
    for key, group in (("stakeholder", demand), ("probe", probes)):
        for domain in ("retail","flights","release"):
            result[key+"_"+domain] = compare([r for r in group if r["domain"] == domain])
        for j in sorted({r["slot"] for r in group}):
            result[key+"_slot"+str(j)] = compare([r for r in group if r["slot"] == j])
    for matched in (True, False):
        valid = {r["id"] for r in probes if r["arm"] == "lookup"
                 and (r["selected"] == int(r["source"])) == matched}
        result["right_title" if matched else "other_title"] = compare([r for r in probes if r["id"] in valid])
    return result


def audit():
    ledger = read("data/ledger.json")
    # Two pre-freeze development versions of the code are superseded in this ledger.
    latest = {}
    for event in ledger:
        latest.update(event["sha256"])
    for name, sha in latest.items():
        check(digest((BASE/name).read_bytes()) == sha, "timestamped input changed " + name)
    merged = []
    for folder in ("retail", "flights", "releases"):
        merged += read("sources/"+folder+"/cases.json")
    check(merged == cases(), "upstream materials changed")
    data = list(rows())
    check(len(data)==300, "incomplete response panel")
    return data


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--save", action="store_true")
    args = p.parse_args()
    data = audit()
    report = summary(data)
    buf = io.StringIO()
    writer = csv.DictWriter(buf, fieldnames=list(data[0]), lineterminator="\n")
    writer.writeheader()
    writer.writerows(data)
    for name, text in (("scores.csv", buf.getvalue()), ("summary.json", json.dumps(report, indent=2)+"\n")):
        path = BASE/"results"/name
        if args.save:
            with path.open("x") as f:
                f.write(text)
        else:
            check(path.read_text() == text, "mismatch " + name)
    print("correct |", *ARMS)
    for k, table in report.items():
        print(k, "n="+str(table["brief"]["n"]), *(table[a]["correct"] for a in ARMS))
