"""Diagnostic with the correct full source held fixed on each second question."""
import argparse
from pathlib import Path
from within import items, check, cases, code, save, judge, read, BASE, INSTRUCTION


def messages():
    documents = {c["id"]:c for c in cases()}
    for r in items():
        k = r["prior"]["source"]
        rec = documents[r["case"]]["records"][k]
        yield r,code("full-log/"+r["id"]),rec["body"]


def score():
    answers=read("results/whole_answers.json")
    out=[]
    for r,key,body in messages():
        row=judge(answers[key],{"answers":[r["answer"]]},body)
        out.append(dict(id=r["id"],reply=answers[key],words=len(body.split()),**row))
    check(len(out)==len(answers)==36,"full source count")
    return out


if __name__ == "__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("--give",type=Path)
    parser.add_argument("--save",action="store_true")
    args=parser.parse_args()
    if args.give:
        for number in range(3):
            packets=[dict(case=r["case"],evidence=body,questions={key:r["question"]})
                     for r,key,body in messages() if r["group"]==number]
            save(args.give/f"complete{number}.json",dict(instructions=INSTRUCTION,packets=packets))
    else:
        results=score()
        if args.save:
            save(BASE/"results/whole.json",results)
        else:
            check(read("results/whole.json")==results,"full source replay")
        print("whole",len(results),{k:sum(r[k] for r in results) for k in ("exact","abstain","words")})
