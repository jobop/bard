"""Rebuild the evidence packets. Run without --bard for an offline replay."""

from __future__ import annotations
import argparse
import hashlib
import json
import math
import re
from contextlib import ExitStack
from pathlib import Path
from urllib.request import Request, urlopen

BASE = Path(__file__).resolve().parent
CAP = 85
ARMS = ("brief", "fields", "excerpt", "lookup", "all")
STOP = set(("a an and are as at be by can did do does for from has how i in is it its "
            "many much of on or our should that the their there this to was were what "
            "when which who with would you").split())


def read(path):
    return json.loads((BASE / path).read_bytes())


def encoded(value):
    return json.dumps(value, ensure_ascii=False, separators=(",", ":")).encode()


def digest(buf):
    return hashlib.sha256(buf).hexdigest()


def check(value, error):
    if not value:
        raise ValueError(error)


def cases():
    data = read("data/cases.json")
    check(len(data) == len({c["id"] for c in data}) == 12, "case inventory")
    for c in data:
        check(len(c["records"]) == 3, "record inventory")
        check(all(0 < len(c[k].split()) <= CAP for k in ["summary", "structured"]), "brief length")
        check(len({r["title"] for r in c["records"]}) == 3, "titles")
    return data


def terms(text):
    tokens = set(re.findall("[a-z0-9]+", text.casefold())) - STOP
    return {t[:-1] if len(t) > 4 and t.endswith("s") else t for t in tokens}


def best(query, texts):
    """Smoothed inverse document frequency overlap with stable ties."""
    q, docs = terms(query), list(map(terms, texts))
    weights = {w: 1 + math.log((1 + len(docs)) / (1 + sum(w in d for d in docs)))
               for w in sorted(q)}
    scores = [sum(x for w, x in weights.items() if w in d) for d in docs]
    return max(range(len(texts)), key=scores.__getitem__)


def excerpt(query, record, cap):
    words = record["body"].split()
    windows = [" ".join(words[i:i+cap]) for i in range(max(1, len(words) - cap + 1))]
    return windows[best(query, windows)]


def combined(c, records):
    return "\n\n".join([c["summary"]] + [r["title"] + "\n" + r["body"] for r in records])


def visible(c, q, records):
    i = best(q, [r["title"] for r in records])
    cap = min(len(c[k].split()) for k in ("summary", "structured"))
    return i, dict(brief=c["summary"], fields=c["structured"], excerpt=excerpt(q, records[i], cap),
                   lookup=combined(c, [records[i]]), all=combined(c, records))


def ids(c):
    return [c["id"] + "-w" + str(i) + "/work" for i in range(3)]


def describe(c, explicit, discovered, recs):
    check(set(explicit) == set(discovered) and explicit == ids(c), "worker identity")
    check(recs == c["records"], "record mismatch")
    return dict(case=c["id"], inline=explicit, discovered=sorted(discovered),
                versions=[digest(encoded(r)) for r in recs])


def live(c, server, store, queries):
    from bard_sdk import Bard

    def client(stack, suffix, writer=True):
        name = c["id"] + "-" + suffix
        sdk = Bard("x-study", publisher=name, server=server, store=store if writer else None,
                   strict=True)
        stack.callback(sdk.close)
        return sdk

    # This sender carries worker IDs plus title and digest; its reader knows the Store URL.
    direct = []
    with ExitStack() as stack:
        sender = client(stack, "lead")
        task = sender.open("case")
        for i, record in enumerate(c["records"]):
            dispatch = sender.dispatch("case", task)
            worker = client(stack, "w" + str(i))
            entry = worker.open("work", dispatch["headers"])
            result = worker.publish("work", 1, record, description=record["title"])
            worker.finish("work", entry)
            sender.receive("case", dispatch)
            direct.append((result["session"], record["title"], result["meta"]["version"]))
        message = sender.dispatch("case", task)
    with ExitStack() as stack:
        receiver = client(stack, "reader", False)
        entry = receiver.open("review", message["headers"])
        upstream = receiver.upstream(entry)["sessions"]
        inline = [sid for sid, _, _ in direct]
        hidden = {k for k, v in upstream.items() if not v.get("readable")}
        check(hidden == {c["id"] + "-lead/case"}, "expected unpublished coordinator only")
        upstream = {k: v for k, v in upstream.items() if k not in hidden}
        check(set(upstream) == set(inline), "candidate scope")
        # Canonical ordering uses the known publication slot suffix, never answer labels.
        keys = sorted(upstream)
        check(keys == inline, "candidate order")
        def direct_read(i):
            sid, _, version = direct[i]
            request = Request(store + "/v2/sessions/" + sid + "?version=" + version,
                              headers={"Bard-Namespace": "default", "Bard-Node": c["id"] + "-reader"})
            with urlopen(request, timeout=10) as response:
                raw = response.read()
            check(digest(raw) == version, "direct read digest")
            return raw

        def sdk_read(i):
            path = receiver.fetch(entry, keys[i])["path"]
            return Path(path).read_bytes()

        for sid, title, version in direct:
            meta = upstream[sid]
            check(meta["readable"] and meta["description"] == title and meta["version"] == version,
                  "descriptor mismatch")
        # Separate exhaustive integrity pass. It does not feed the ranker.
        recs = []
        for i in range(len(keys)):
            raw = direct_read(i)
            check(raw == sdk_read(i), "direct vs SDK bytes")
            recs.append(json.loads(raw))
        for q in queries:
            direct_i = best(q, [row[1] for row in direct])
            found_i = best(q, [upstream[k]["description"] for k in keys])
            check(found_i == direct_i, "routing mismatch")
            via_sdk, via_ids = sdk_read(found_i), direct_read(direct_i)
            check(via_sdk == via_ids == encoded(recs[found_i]), "selected record mismatch")
        return describe(c, inline, upstream, recs)


def sessions(data, binary=None, questions=()):
    if not binary:
        return [describe(c, ids(c), ids(c), c["records"]) for c in data]
    from services import services
    with services(Path(binary).resolve()) as (server, store):
        return [live(c, server, store, [q["q"] for q in questions if q["case"] == c["id"]])
                for c in data]


def packets(data, questions):
    index = {c["id"]: c for c in data}
    rows = []
    for item in questions:
        c = index[item["case"]]
        i, texts = visible(c, item["q"], c["records"])
        rows.append(dict(id=item["id"], case=c["id"], selected=i, session=ids(c)[i],
                         words={a: len(x.split()) for a, x in texts.items()},
                         sha256={a: digest(x.encode()) for a, x in texts.items()}))
    return rows


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--bard")
    p.add_argument("--freeze", action="store_true")
    p.add_argument("--save", action="store_true")
    args = p.parse_args()
    data = cases()
    questions = [] if args.freeze else read("data/questions.json")
    outcomes = {"sessions": sessions(data, args.bard, questions)}
    if questions:
        outcomes["queries"] = packets(data, questions)
    dest = BASE / "results" / ("freeze.json" if args.freeze else "retrieval.json")
    if args.save:
        check(args.bard, "saving requires live services")
        with dest.open("x") as f:
            json.dump(outcomes, f, indent=2)
            f.write("\n")
    else:
        check(read(dest) == outcomes, "replay mismatch")
    print("live" if args.bard else "offline", "packages", len(data), "records", len(data)*3,
          "matched queries", len(questions))


if __name__ == "__main__":
    main()
