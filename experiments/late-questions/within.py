"""New question about the same source, keeping the passage budget per case fixed."""
import argparse
import random
from pathlib import Path
import json

from cross import code, selected
from handoff import BASE, read, check, cases
from metric import judge
from readers import INSTRUCTION


def items():
    bycase={c["id"]:c for c in cases()}
    next_q=read("data/followup.json")
    original=read("data/key.json")
    check(len(next_q)==36,"new requests")
    for row,window,_ in selected():
        c=bycase[row["case"]]
        ref=next_q[row["id"]]
        idx=int(original[row["id"]]["source"])
        check(idx == window["source"], "initial selection must be within the intended record")
        qid=row["id"]
        check(ref["answer"] in ref["quote"] and ref["quote"] in c["records"][idx]["body"],qid)
        check(ref["answer"] not in original[qid]["answers"],"need a distinct fact")
        options=[x for x in row["options"] if x["source"]==idx]
        random.Random("again/"+qid).shuffle(options)
        check(len(options)==3 and window in options, "fixed report")
        yield dict(id=qid,case=c["id"],key=code("another/"+qid),group=row["group"],
                   question=ref["q"],answer=ref["answer"],options=options,prior=window)


def save(path,obj):
    path.write_text(json.dumps(obj,indent=1,ensure_ascii=False)+"\n")


def select(folder):
    for n in range(3):
        data=[dict(key=r["key"],question=r["question"],options=[w["text"] for w in r["options"]])
              for r in items() if r["group"]==n]
        save(folder/f"focus{n}.json",data)


def packets():
    d=read("results/followup_choices.json")
    check(len(d)==36,"choice count")
    for r in items():
        new=r["options"][d[r["key"]]]
        # Each fresh reader sees one passage per case. Reuse identical prompts.
        for i,w in enumerate([r["prior"],new]):
            yield dict(id=r["id"],group=r["group"]+3*i,case=r["case"],
                       altered=r["prior"]["text"]!=new["text"],key=code(w["text"]+"/"+r["question"]),
                       evidence=w["text"],question=r["question"],answer=r["answer"],
                       condition=("reuse","refocus")[i])


def give(folder):
    for n in range(6):
        data=[dict(case=r["case"],evidence=r["evidence"],questions={r["key"]:r["question"]})
              for r in packets() if r["group"]==n and (r["altered"] or n<3)]
        check(len(data)==len({p["case"] for p in data}),"packet isolation")
        save(folder/f"evidence{n}.json",dict(instructions=INSTRUCTION,packets=data))
        print(n,len(data))


def score():
    d=read("results/followup_answers.json")
    tests=list(packets())
    check({r["key"] for r in tests}==set(d), "replay keys")
    results=[]
    for r in tests:
        reply=d[r["key"]]
        stats=judge(reply,{"answers":[r["answer"]]},r["evidence"])
        results.append(dict(id=r["id"],case=r["case"],changed=r["altered"],reply=reply,
                            condition=r["condition"],words=len(r["evidence"].split()),**stats))
    return results


if __name__=="__main__":
    p=argparse.ArgumentParser()
    p.add_argument("--select",type=Path)
    p.add_argument("--give",type=Path)
    p.add_argument("--save",action="store_true")
    args=p.parse_args()
    if args.select:
        select(args.select)
    elif args.give:
        give(args.give)
    else:
        rows=score()
        for mode in ("reuse","refocus"):
            part=[r for r in rows if r["condition"]==mode]
            print(mode,len(part),{k:sum(r[k] for r in part)
                                  for k in ("exact","present","changed","abstain","words")})
        if args.save:
            with (BASE/"results/within.json").open("x") as f:
                json.dump(rows,f,indent=2,ensure_ascii=False)
                f.write("\n")
        else:
            check(rows==read("results/within.json"),"within-source replay")
