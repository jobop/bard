"""Exploratory cross-question reuse with real, verbatim, fixed-size windows."""
import argparse
from pathlib import Path
import random
import json

from handoff import read, cases, check, digest, BASE
from readers import INSTRUCTION
from metric import judge


def code(msg):
    return digest(msg.encode())[:8]


def study():
    data = cases()
    qs = read("data/questions.json")
    for j,c in enumerate(data):
        size = min(len(c[k].split()) for k in ("summary","structured"))
        questions = [q for q in qs if q["case"]==c["id"] and q["stratum"]=="probe"]
        check(len(questions)==3, "one per record")
        for slot,q in enumerate(questions):
            options = []
            for i,r in enumerate(c["records"]):
                words = r["body"].split()
                check(len(words)>size, "window size")
                for start in (0,(len(words)-size)//2,len(words)-size):
                    options.append(dict(source=i,start=start,text=" ".join(words[start:start+size])))
            random.Random("position/"+q["id"]).shuffle(options)
            yield dict(case=c["id"],question=q["q"],id=q["id"],size=size,
                       key=code("window/"+q["id"]),options=options,
                       group=(slot+j)%3,tests=questions)


def write_packets(folder):
    groups = {i:[] for i in range(3)}
    for r in study():
        groups[r["group"]].append(dict(key=r["key"],question=r["question"],
                                       options={str(j):w["text"] for j,w in enumerate(r["options"])}))
    for i, group in groups.items():
        check(len(group)==12, "case mix")
        (folder/f"select{i}.json").write_text(json.dumps(group, ensure_ascii=False, indent=1))


def selected():
    decisions = read("results/window_choices.json")
    jobs = list(study())
    check(set(decisions)=={j["key"] for j in jobs}, "choices")
    for r in jobs:
        i=decisions[r["key"]]
        check(type(i) is int and 0<=i<9, "selection index")
        chosen = r["options"][i]
        qs = list(r["tests"])
        random.Random("test-order/"+r["id"]).shuffle(qs)
        yield r,chosen,{code(r["id"]+"/"+q["id"]):q for q in qs}


def give(folder):
    groups={i:[] for i in range(3)}
    for r, chosen, test in selected():
        groups[r["group"]].append(dict(case=r["case"],evidence=chosen["text"],
                                       questions={k:q["q"] for k,q in test.items()}))
    for i,group in groups.items():
        out=dict(instructions=INSTRUCTION,packets=group)
        (folder/f"window{i}.json").write_text(json.dumps(out,ensure_ascii=False,indent=2))


def score():
    key=read("data/key.json")
    answers=read("results/window_answers.json")
    rows=[]
    for r,chosen,test in selected():
        for k,q in test.items():
            reply=answers[k]
            stats=judge(reply,key[q["id"]],chosen["text"])
            rows.append(dict(case=r["case"],target=r["id"],asked=q["id"],words=r["size"],
                             group=r["group"],source=chosen["source"],start=chosen["start"],
                             reply=reply,**stats))
    check(len(rows)==len(answers)==108,"full matrix")
    return rows


if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("--select", type=Path)
    parser.add_argument("--give", type=Path)
    parser.add_argument("--save", action="store_true")
    opts=parser.parse_args()
    if opts.select:
        write_packets(opts.select)
    elif opts.give:
        give(opts.give)
    else:
        rows=score()
        for matched in (True,False):
            items=[r for r in rows if (r["target"]==r["asked"])==matched]
            print("matched" if matched else "reused",len(items),
                  {f:sum(r[f] for r in items) for f in ("exact","present","abstain","words")})
        if opts.save:
            with (BASE/"results/window_matrix.json").open("x") as f:
                json.dump(rows,f,indent=2,ensure_ascii=False)
                f.write("\n")
        else:
            check(rows==read("results/window_matrix.json"),"matrix replay")
