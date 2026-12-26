"""Exploratory comparison at one full record per query, using all three choices."""
from pathlib import Path
import argparse
import random
import json
from handoff import digest, cases, check, read, best, combined, BASE
from readers import INSTRUCTION
from score import audit
from metric import judge


def menu():
    rng = random.Random(6031)
    lookup = {c["id"]:c for c in cases()}
    rows = []
    reference = {}
    for q in read("data/questions.json"):
        titles = [r["title"] for r in lookup[q["case"]]["records"]]
        shuffled = titles.copy()
        rng.shuffle(shuffled)
        code = digest(("titles/"+q["id"]).encode())[:8]
        rows.append(dict(code=code, request=q["q"], options=shuffled))
        reference[code] = (q["id"], [titles.index(t) for t in shuffled])
    rng.shuffle(rows)
    return rows, reference


def batches():
    groups = {k:[] for k in range(3)}
    hidden = {}
    for j,c in enumerate(cases()):
        titles = [r["title"] for r in c["records"]]
        for i,rec in enumerate(c["records"]):
            g = (j+i)%3
            questions = {}
            for q in read("data/questions.json"):
                if q["case"] != c["id"] or i == best(q["q"], titles):
                    continue
                code = digest(f"extra/{i}/{q['id']}".encode())[:8]
                hidden[code] = (q["id"], i)
                questions[code] = q["q"]
            if questions:
                groups[g].append(dict(case=c["id"], evidence=combined(c,[rec]), questions=questions))
    return groups, hidden


def evaluate():
    main = audit()
    outcomes = {(r["id"],r["selected"]): (r["exact"],r["words"],r["response"]) for r in main if r["arm"]=="lookup"}
    refs = read("data/key.json")
    groups, hidden = batches()
    answers = read("results/alternate.json")
    for i, packets in groups.items():
        keys = {k for p in packets for k in p["questions"]}
        check(keys == set(answers[str(i)]), "extra responses")
        for packet in packets:
            for code in packet["questions"]:
                key = hidden[code]
                response = answers[str(i)][code]
                stats = judge(response,refs[key[0]],packet["evidence"])
                check(key not in outcomes, "duplicate answer")
                outcomes[key] = (stats["exact"],len(packet["evidence"].split()),response)
    check(len(outcomes)==180,"coverage")
    _, mapping = menu()
    choices = read("results/choice.json")
    check(set(choices) == set(mapping), "selector coverage")
    picked = {qid:order[choices[k]] for k,(qid,order) in mapping.items()}
    rows = []
    for item in main:
        if item["arm"] != "lookup":
            continue
        k = item["id"]
        rows.append(dict(id=k, group="absent" if item["absent"] else item["stratum"],
                         source=item["source"], lexical=item["selected"], choice=picked[k],
                         correct=[outcomes[k,j][0] for j in range(3)],
                         responses=[outcomes[k,j][2] for j in range(3)],
                         words=[outcomes[k,j][1] for j in range(3)]))
    return rows


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--prepare", type=Path)
    parser.add_argument("--save", action="store_true")
    args = parser.parse_args()
    if args.prepare:
        groups,_ = batches()
        for i,packets in groups.items():
            obj = {"instructions": INSTRUCTION, "packets": packets}
            (args.prepare/f"s{i}.json").write_text(json.dumps(obj,indent=2,ensure_ascii=False)+"\n")
            print(i,len(packets),sum(len(p["questions"]) for p in packets))
        (args.prepare/"shuffled.json").write_text(json.dumps(menu()[0],indent=1,ensure_ascii=False))
    else:
        rows = evaluate()
        if args.save:
            with (BASE/"results/choices_audit.json").open("x") as out:
                json.dump(rows,out,indent=2,ensure_ascii=False)
                out.write("\n")
        else:
            check(rows == read("results/choices_audit.json"),"routing audit")
        for g in ("stakeholder","probe","absent"):
            group = [r for r in rows if r["group"]==g]
            print(g, len(group),"fixed",*[sum(r["correct"][i] for r in group) for i in range(3)])
            for m in ("lexical","choice"):
                print(m, "correct",sum(r["correct"][r[m]] for r in group),"words",
                      round(sum(r["words"][r[m]] for r in group)/len(group),1),
                      "source matches",sum(str(r[m])==r["source"] for r in group))
