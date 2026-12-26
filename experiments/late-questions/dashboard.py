"""Generate a self-contained report. Run python dashboard.py PATH_TO_LATE_QUESTIONS."""
import argparse
from collections import Counter
from html import escape as esc
from pathlib import Path
import sys

sys.dont_write_bytecode = True
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("experiment", type=Path)
args = parser.parse_args()
sys.path.insert(0, str(args.experiment.resolve()))
from handoff import ARMS, cases, read, visible, combined, check
from score import audit
from sensitivity import evaluate
import within
import cross
import whole

records = audit()
choices = read("results/choices_audit.json")
check(choices == evaluate(), "inconsistent exploratory routing")
route = {item["id"]:item for item in choices}
docs = {case["id"]:case for case in cases()}
gold = read("data/key.json")
responses = {(r["id"], r["arm"]):r for r in records}
groups = {"stakeholder":"可答追问", "probe":"细节题", "absent":"缺失或歧义"}
labels = {
    "brief":"普通简报", "fields":"结构化简报", "excerpt":"短摘录",
    "lookup":"简报＋一条", "all":"简报＋三条", "model":"模型选一条"
}
notes = {"brief":"事先撰写", "fields":"事先撰写", "excerpt":"按题截取",
         "lookup":"ID 或 Bard", "all":"全部记录", "model":"加简报 · 事后"}
check(tuple(labels)[:-1] == ARMS, "unexpected policies")
questions = read("data/questions.json")
check(Counter(i["group"] for i in choices)=={"stakeholder":17,"probe":36,"absent":7}, "strata")
domains = {"retail":"电商", "flights":"航班", "release":"版本升级"}
def title(cid):
    kind, date = cid.split("-", 1)
    if kind == "release":
        stamp = "v"+date.replace("-", ".")
    else:
        stamp = date.replace("-","").upper().replace("Q"," Q")
    return domains[kind]+" · "+stamp

def entry(q):
    k, cid = q["id"], q["case"]
    r, d, key = route[k], docs[cid], gold[k]
    sel, texts = visible(d, q["q"], d["records"])
    m = r["choice"]
    check(sel==r["lexical"], "lexical routing")
    texts["model"] = combined(d, [d["records"][m]])
    arms = {}
    for a in labels:
        if a == "model":
            values = (r["correct"][m], r["responses"][m],r["words"][m])
        else:
            values = tuple(responses[k,a][p] for p in ("exact","response","words"))
        check(values[2]==len(texts[a].split()),"evidence length")
        arms[a] = values
    return dict(k=k, cid=cid, d=d, key=key, group=r["group"], q=q["q"],
                arms=arms, texts=texts, sel=sel, m=m)

data = [entry(q) for q in questions]
def table():
    rows = []
    for a, label in labels.items():
        cells = []
        for group in groups:
            sample = [item["arms"][a] for item in data if item["group"]==group]
            n = len(sample)
            hit = sum(ok for ok,_,_ in sample)
            words = sum(w for _,_,w in sample)/n
            cells.append(f'<td><strong>{hit}<small>/{n}</small></strong><i style="--p:{100*hit/n:.2f}%"></i><span>{words:.1f} 词</span></td>')
        rows.append(f'<tr class="{a}"><th scope="row">{label}<small>{notes[a]}</small></th>{"".join(cells)}</tr>')
    return "".join(rows)

def detail(item):
    k,cid,d,key,group,q,arms,texts,sel,m = item.values()
    reason = key["source"]
    if reason == "absent":
        ref = "判定理由（评审说明，非原文）"
    elif reason.isnumeric():
        i = int(reason)
        ref = f'原文 · 记录 {i+1} · {d["records"][i]["title"]}'
    else:
        ref = "原文 · "+{"summary":"普通简报","structured":"结构化简报"}[reason]
    acceptable = " / ".join(dict((x.casefold(),x) for x in key["answers"]).values())
    if k == "D09-1":
        ref += "。原指令允许纠正错误前提，本题仍按单一答案缺失计分。"
    if k == "D09-2":
        ref += "。原文描述申请发布凭证时的地址，题目询问路由标识，两种表述不完全等价。"
    cards = []
    for a,label in labels.items():
        ok,answer,w = arms[a]
        selected = m if a=="model" else sel
        pick = ""
        if a in ("excerpt","lookup","model"):
            pick = f'<p class="picked">选中记录 {selected+1} · {esc(d["records"][selected]["title"])}</p>'
        status = ("拒答" if ok else "作答") if group=="absent" else ("正确" if ok else "未得分")
        cards.append(f"""<details class="arm"><summary><span class="state s{ok}">{status}</span>
            <b>{label}</b><span class="ans" lang="en">{esc(answer)}</span><span class="word">{w} 词</span></summary>
            <div class="material">{pick}<div lang="en">{esc(texts[a])}</div></div></details>""")
    flags = []
    if arms['lookup'][0]>arms['brief'][0]: flags.append('gain')
    if arms['lookup'][0]<arms['brief'][0]: flags.append('loss')
    if arms['excerpt'][0]<arms['brief'][0]: flags.append('cut')
    if arms['model'][0]>arms['lookup'][0]: flags.append('route')
    if not arms['all'][0]: flags.append('full')
    return f"""<details class="item" id="{k}" data-case="{cid}" data-group="{group}" data-flags="{' '.join(flags)}">
    <summary><span class="meta"><b>{k}</b> {title(cid)}　{groups[group]}</span><span class="query" lang="en">{esc(q)}</span></summary>
    <div class="answer"><div class="key"><b>参考答案　<span lang="en">{esc(acceptable)}</span></b>
    <div>{esc(ref)}</div><blockquote lang="en">{esc(key["quote"])}</blockquote></div>
    <p class="hint">展开任一回答，核对该策略下读者看到的英文材料。</p>
    {''.join(cards)}</div></details>"""

options = "".join(f'<option value="{c}">{title(c)}</option>' for c in docs)
body = "".join(map(detail,data))

# Audit both supplemental panels and pair each new question with its two actual reader inputs.
matrix = cross.score()
check(matrix == read("results/window_matrix.json"), "cross-source replay")
check(Counter((x["target"]==x["asked"],x["exact"]) for x in matrix)
      == {(True,1):30,(True,0):6,(False,0):72}, "cross-source interpretation")
scores = within.score()
check(scores == read("results/within.json"), "within-source replay")
packets = {(r["id"],r["condition"]):r for r in within.packets()}
results = {(r["id"],r["condition"]):r for r in scores}
refs = read("data/followup.json")
first = {q["id"]:q["q"] for q in questions}
items = list(within.items())
check(len(items)==36 and len(packets)==len(results)==72,"supplement size")
check((min(r["words"] for r in scores),max(r["words"] for r in scores))==(48,71),"word range")
check(Counter((results[r["id"],"reuse"]["exact"],results[r["id"],"refocus"]["exact"]) for r in items)
      == {(0,1):12,(0,0):12,(1,1):12}, "supplement outcomes")
check(sum(x["changed"] for x in scores)==44, "supplement changes")
complete = read("results/whole.json")
check(complete==whole.score() and sum(r["exact"] for r in complete)==36,"whole record replay")
whole_mean = sum(r["words"] for r in complete)/len(complete)
by_record = {r["id"]:r for r in complete}

def pair(r):
    k,cid = r["id"],r["case"]
    source = docs[cid]["records"][r["prior"]["source"]]
    a,b = results[k,"reuse"],results[k,"refocus"]
    check(a["words"]==b["words"], "word budget")
    check(a["changed"] or a["reply"]==b["reply"],"identical evidence")
    outcome = "新答对" if b["exact"]>a["exact"] else ("均答对" if a["exact"] else "均未得分")
    panels = []
    for method,name in [("reuse","沿用原片段"),("refocus","按新题重选")]:
        res = results[k,method]
        evidence = packets[k,method]["evidence"]
        quote = esc(refs[k]["quote"])
        ok = res["exact"]
        position = next(w["start"] for w in r["options"] if w["text"]==evidence)
        text = esc(evidence).replace(quote, f"<mark>{quote}</mark>")
        panels.append(f"""<div><b>{name}</b> <span class="word">第 {position+1}–{position+res["words"]} 词</span>
            <p><span class="state s{ok}">{'正确' if ok else '未得分'}</span> <b lang="en">{esc(res['reply'])}</b></p>
            <p lang="en">{text}</p></div>""")
    note = "" if a["changed"] else '<p class="hint">两次选中了相同片段，第二问只作答一次。</p>'
    opened = " open" if k=="P01-1" else ""
    return f"""<details class="pair" id="new-{k}" data-case="{cid}" data-outcome="{outcome}"{opened}>
    <summary><span class="meta"><b>{k}</b>{title(cid)} · {a["words"]} 词 · {outcome}</span>
    <span class="query" lang="en">{esc(r["question"])}</span></summary>
    <div class="answer"><p class="sub">同一条记录 · <span lang="en">{esc(source["title"])}</span></p>
    <p>上一题　<span lang="en">{esc(first[k])}</span></p>
    <div class="key"><b>新题参考答案　<span lang="en">{esc(r["answer"])}</span></b>
    <blockquote lang="en">{esc(refs[k]["quote"])}</blockquote></div>{note}
    <div class="duo">{''.join(panels)}</div>
    <details class="full"><summary>完整记录对照 · {by_record[k]["words"]} 词 · 答对</summary>
    <div><b lang="en">{esc(by_record[k]["reply"])}</b><p lang="en">{esc(source["body"])}</p></div></details></div></details>"""

paired = "".join(map(pair,items))
page = """<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>交接之后，追问能答对多少？ · Bard 协作实验</title>
<style>
:root{--ink:#122e34;--sub:#466067;--green:#006a5a;--paper:#f5f6f2;--line:#d4dfda;--red:#a3351d}
*{box-sizing:border-box}
body{margin:0;background:var(--paper);color:var(--ink);font:16px/1.65 system-ui,"PingFang SC","Microsoft YaHei",sans-serif;font-variant-numeric:tabular-nums;overflow-wrap:anywhere}
main,header,footer{width:min(920px,92%);margin:auto}
header{display:flex;align-items:center;justify-content:space-between;padding:18px 0;border-bottom:1px solid #9aaba8;font-size:14px}
header b{font-size:16px;letter-spacing:.05em}
header b:before{content:"";display:inline-block;width:12px;height:12px;margin-right:9px;background:var(--green);box-shadow:4px -4px #a1d0bf}
a,button{color:var(--green);text-decoration:underline;text-underline-offset:4px}
h1,h2,p,blockquote{margin:0}h1{font-size:clamp(22px,7.1vw,44px);line-height:1.25;letter-spacing:-.04em;margin:9px 0 14px}
h2{font-size:23px;line-height:1.4}p+p{margin-top:10px}
section{margin:31px 0}.sub,.hint,footer{font-size:14px;color:var(--sub)}
.intro p:nth-of-type(2){font-size:clamp(16px,2.25vw,20px);max-width:43em}.intro strong{color:var(--green)}
.head{display:flex;gap:6px;align-items:baseline;justify-content:space-between;flex-wrap:wrap;margin-bottom:12px}
table{width:100%;border-spacing:0;table-layout:fixed;background:white;border:1px solid var(--line);border-radius:12px;overflow:hidden}
th,td{padding:10px 6px;line-height:1.25;text-align:center}
th:first-child{width:27%;text-align:left;padding-left:3%}
thead{color:white;background:var(--ink);font-size:14px}
tbody tr+tr>*{border-top:1px solid var(--line)}
td strong{font-size:19px}td small{font-size:14px;color:var(--sub);font-weight:500}td span,th small{font-size:13px;font-weight:400;color:var(--sub)}
th small{display:block;margin-top:4px}i{display:block;width:min(84px,90%);height:4px;border-radius:3px;margin:5px auto 3px;background:linear-gradient(90deg,var(--bar,#55787f) var(--p),#dee6e6 var(--p))}
.lookup{background:#e2f3eb;--bar:#00715e;color:#005548}.excerpt td:nth-child(2){color:var(--red);--bar:var(--red)}.model{background:#f0eef8;--bar:#6b599b}.model>*{border-top:1px dashed #9087ae}
.hint{margin:10px 0}.notes{display:grid;grid-template-columns:1fr 1fr;gap:18px;margin:22px 0}
.notes div{padding-top:10px;border-top:2px solid #98afa9}.notes p{margin-top:3px;color:var(--sub);font-size:15px}
details{background:white}summary{cursor:pointer;position:relative;list-style:none;padding:14px 42px 14px 18px}
summary::-webkit-details-marker{display:none}summary:after{content:"＋";position:absolute;right:14px;top:calc(50% - 14px);font-weight:500;font-size:19px;color:var(--green)}
details[open]>summary:after{content:"−"}summary:hover,button:hover{background:#ebf5f1}
details[open]>summary{background:#eef5f1}
.method,.item{border:1px solid var(--line);border-radius:10px;overflow:hidden}.method>div{padding:18px;font-size:15px}
[hidden]{display:none!important}.controls{display:grid;grid-template-columns:1fr 1fr 1.3fr auto;gap:10px;align-items:end;margin:12px 0}
label{font-size:13px;color:var(--sub);display:block}select,button{font:inherit;cursor:pointer}select{background:white;color:var(--ink);display:block;width:100%;border-radius:7px;border:1px solid #9ab0ac;padding:8px;font-size:15px;margin-top:4px;height:44px}
button{border:none;background:none;padding:6px 8px;font-size:14px;min-height:44px}
button:focus-visible,summary:focus-visible,select:focus-visible{outline:3px solid #106e78;outline-offset:-3px}
.item{margin-bottom:9px;scroll-margin-top:10px}.meta{font-size:13px;display:block;color:var(--sub);margin-bottom:3px}.meta b{color:var(--green);margin-right:8px}.query{font-size:17px;font-weight:550}
.answer{padding:16px}.key{border-left:3px solid var(--green);background:#f6f8f5;padding:12px}
.key div,.picked{color:var(--sub);font-size:14px;margin-top:4px}
blockquote{font-size:15px;margin-top:6px}.arm{border-top:1px solid var(--line)}
.arm summary{display:grid;grid-template-columns:60px 125px 1fr auto;align-items:center;gap:8px;padding-left:4px}
.state{text-align:center;font-size:13px;font-weight:600;border-radius:5px;padding:3px}
.s1{background:#dff3e9;color:#075743}.s0{background:#faece6;color:#90321c}.word{color:var(--sub);font-size:13px}
.material{padding:12px 16px;font-size:15px;white-space:pre-wrap}.picked{margin:0 0 8px;color:var(--green);font-weight:600}
footer{padding:18px 0 35px;border-top:1px solid var(--line)}footer p{margin-top:14px}
#empty,#newEmpty{padding:18px;background:white}
.duo,.compare{display:grid;grid-template-columns:1fr 1fr;gap:14px}
.compare{gap:0;border:1px solid var(--line);border-radius:12px;overflow:hidden;margin:16px 0}
.compare>div{background:white;padding:14px 8%;font-size:clamp(14px,2vw,17px);font-weight:600}
.compare>div+div{background:#e2f3eb;color:#005548;--bar:#00715e}
.compare strong{display:block;font-size:clamp(34px,5vw,44px);line-height:1.3}
.compare small{color:var(--sub);font-size:19px;font-weight:450}
.compare i{width:100%;height:6px;margin:7px 0}
.focus{font-size:15px;background:white;border:1px solid var(--line);border-radius:10px;margin:16px 0 12px}
.focus>summary{color:var(--green);font-weight:650}
.focus .controls{grid-template-columns:1fr 1fr auto;margin:12px}
.focus .controls button{min-height:36px}
.focus .hint{margin-left:12px;margin-right:12px}
.pair{border-top:1px solid var(--line)}
.pair .key,.duo{margin-top:12px}
.duo>div{background:#f5f7f5;border-radius:9px;padding:12px}
.duo>div+div{background:#eef7f3}
.duo p{margin-top:7px}
.duo .state{margin-right:3px;padding:3px 6px}
.full{margin-top:12px;border-top:1px solid var(--line)}.full>div{padding:12px}
mark{background:#ffe5a4;color:inherit}
#mainStudy{border-top:1px solid #9aaba8;padding-top:26px}
#mainStudy h2{margin:4px 0 10px}
header nav{display:flex;gap:15px}
@media(max-width:620px){
section{margin:24px 0}header{padding:13px 0}h2{font-size:20px}
th,td{padding:9px 1px;font-size:13px}th:first-child{width:29%;padding-left:2%}thead th{font-size:12px}
td strong{font-size:17px}td small{font-size:13px}td span,th small{font-size:12px}
.notes{grid-template-columns:1fr;gap:14px}.controls{grid-template-columns:1fr 1fr}
.controls label:nth-child(3){grid-column:1/3}.controls button{grid-column:1/3;min-height:34px;padding:3px}
select{font-size:16px;padding:6px}.sub,.hint,footer{font-size:13px}
summary{padding:13px 33px 13px 11px}summary:after{right:8px}
.answer{padding:10px}.arm summary{grid-template-columns:51px 1fr auto;gap:4px 7px;font-size:14px}
.ans{grid-row:2;grid-column:2/4;font-size:15px}.query{font-size:16px}.material{padding:10px 5px}
.duo{grid-template-columns:1fr}.focus .controls{grid-template-columns:1fr 1fr}
.compare>div{padding:11px 9%}.compare small{font-size:16px}
header nav{font-size:13px;gap:12px}
}
@media print{body{background:white}.controls,header a,footer a,.jump{display:none}tr,.item,.notes div{break-inside:avoid}table{print-color-adjust:exact}}
</style></head>
<body id="top"><header><b>Bard　协作实验</b><nav><a href="#paired">新题 36</a><a href="#mainStudy">原题 60</a></nav></header>
<main>
<section class="intro"><p class="sub">同一条记录，第二问　／　36 道合成追问 · 补充探索</p>
<h1>交接之后，追问能答对多少？</h1>
<p>同一份工作记录，问题换了，读者能看的词数不变。看到新问题后再选片段，<strong>多答对 12 道</strong>。</p>
<div class="compare">
<div>沿用上一题的片段<strong>12<small> / 36 道</small></strong><i style="--p:33.33%"></i></div>
<div>按新问题重选片段<strong>24<small> / 36 道</small></strong><i style="--p:66.67%"></i></div>
</div>
<p class="sub">每对片段等长，含 48–71 个英文词。22 题换了片段，14 题选回原片段并复用同一次回答。只控制读者看到的文字量，未控制挑选成本。</p>
<p class="sub">作为上限对照，直接提供已知来源的完整记录，读者答对 36/36，平均每题 %%MEAN%% 词。定位正确来源的成本另计。</p>
<p><b>电商案例</b>　上一题问 2017 年第三季度有多少订单晚到至少七天，原片段给出了 205 单。第二问改问 9 月的延误率。原片段刚好在 8 月数据后截断，读者答 UNKNOWN。重选的 61 词里写着 <strong>4.4%</strong>。</p>
<details class="focus" id="paired"><summary>核对全部 36 道新题的片段与回答</summary>
<form class="controls" id="newFilters" hidden>
<label>案例<select id="newCase"><option value="">全部案例</option>%%OPTIONS%%</select></label>
<label>结果<select id="outcome"><option value="">全部结果</option><option>新答对</option><option>均答对</option><option>均未得分</option></select></label>
<button type="reset">重置筛选</button></form>
<p class="hint"><b id="newCount" role="status">36 / 36 题</b>　每题先列第二问。黄色标出片段中完整出现的参考引文。得分按规范化短答案精确匹配，P04-1 的「16 days」因此未匹配「16」。</p>
<p id="newEmpty" hidden>没有符合条件的新题，请更换筛选条件。</p>
%%PAIRED%%
</details>
<details class="method"><summary><b>片段怎么选？换一条记录又怎样？</b></summary><div>
<p>每个案例有三条工作记录。先从每条的开头、中间、结尾各取一个等长片段，智能体根据原细节题从九个候选中选一段。选中片段均来自出题记录。随后围绕同一条记录的另一项事实合成第二问，再从这条记录的三个片段中重选。两种条件下，读者各自只看一个片段回答第二问。</p>
<p>在另一项跨记录对照中，用选中片段回答原题，答对 30/36。用该片段回答同一案例另外两条记录的题，答对 0/72。出题时已刻意分开事实来源，不能据此推断日常追问复用材料的成功率。</p>
<p>同一条记录也有局限。重选后仍有 12 道未得分。题目由智能体根据记录合成，案例和模板重复，这些数字只描述本次样本。</p>
</div></details>
<p class="hint">Codex 智能体重新分析了电商订单、航班数据和软件版本历史，并模拟追问。实验未使用 GLM，也没有采集生产会话。</p>
</section>
<section class="intro" id="mainStudy"><p class="sub">原实验　／　12 个案例 · 60 道合成题</p>
<div class="head"><h2>简报之外，再读多少材料？</h2><a class="sub" href="#explore">逐题核对 ↓</a></div>
<p>在 17 道有据可答的业务追问中，普通简报答对 <strong>11 道</strong>。用短摘录替换简报，只答对 <strong>3 道</strong>。保留简报再调取一条完整记录，答对 <strong>16 道</strong>，平均阅读量接近原来的三倍。</p>
</section>
<section><div class="head"><h2>按题型看结果</h2><span class="sub">前两列为答对数，末列为拒答数　·　每题平均证据词数</span></div>
<table aria-label="六种策略下的答对数、拒答数及平均可见证据词数"><thead><tr><th scope="col">读者所见</th><th scope="col">可答追问</th><th scope="col">细节题</th><th scope="col">缺失或歧义</th></tr></thead>
<tbody>%%TABLE%%</tbody></table>
<p class="hint">最后一列统计 7 题中严格回答 UNKNOWN 的次数。词数按空白分隔，仅计读者可见的证据，未计问题、检索、标题选择、调用费或耗时。紫色行是事后探索。</p>
<div class="notes">
<div><b>短摘录漏掉了决策依据</b><p>摘录不超过两份简报中较短的一份。对照普通简报，可答追问中有 2 题从错变对、10 题从对变错。14 份摘录里出现了答案字样，但字样本身无法证明推荐顺序等结论。</p></div>
<div><b>多读材料后，拒答也减少了</b><p>加一条记录后，可答追问多答对 5 题，没有原来答对的题变错。面对 7 道依据不足或含糊的追问，拒答从 5 次降到 4 次。读完三条拒答 3 次。</p></div>
<div><b>显式 ID 与 Bard 取回了相同内容</b><p>两种方式共享标题、顺序、权限和版本。36 条记录逐字节一致，60 次选择全部相同。相同输入复用同一份回答，无法据此把分数差归功于 Bard。</p></div>
<div><b>选哪一条会影响细节题</b><p>按词语匹配选中出题记录 20 次，模型选中 34 次，分母均为 36。事后让模型只看问题和打乱顺序的标题，再按选择取用已记录的回答。该行没有重新运行整套流程。</p></div></div>
<details class="method"><summary><b>出题、评分与局限</b></summary><div>
<p>每个案例先固定两份至多 85 词的简报、三条工作记录，再请只看任务和标题的出题者提出两道追问。24 道追问中，17 道有据可答，7 道依据不足或有歧义。另一位出题者读过记录后逐条出题，36 道细节题因此都有依据。三组分别报告。</p>
<p>按词语匹配的策略先从三个标题中选一个，再截取最相关的连续片段，或将该记录全文附在普通简报后。提取短片段时可以读取整条记录。模型选择标题的事后分析覆盖每题的三种单条选择，共 180 份回答，含原有 60 份。</p>
<p>主实验由 11 个 Codex 读者上下文分组作答，共 300 份回答。相同证据可供多道题共用，同一读者只看到同一案例的一种材料。按事前固定的备选短答案正规化后精确匹配，允许大小写、千分位等差异。得分不衡量解释质量，答错也可能是合理拒答。</p>
<p>缺失或歧义组采用严格规则。即使指令允许纠正错误前提，合理的纠正也可能失分，例如 D09-1。部分题目含有标题线索，多个案例沿用相似模板，题目也共享材料。这组小样本不能代表独立用户请求，无法估算生产环境的平均收益。</p>
</div></details></section>
<section id="explore"><div class="head"><h2>逐题核对</h2><span id="count" role="status" class="sub">60 / 60 题</span></div>
<p class="sub">展开问题可看参考依据和六种回答。以下筛选只影响题目列表。</p>
<form class="controls" id="filters" hidden>
<label>案例<select id="case"><option value="">全部案例</option>%%OPTIONS%%</select></label>
<label>题型<select id="group"><option value="">全部题型</option><option value="stakeholder">可答追问</option><option value="probe">细节题</option><option value="absent">缺失或歧义</option></select></label>
<label>表现<select id="flags"><option value="">全部表现</option><option value="gain">简报错，加一条对</option><option value="loss">简报对，加一条错</option><option value="cut">简报对，短摘录错</option><option value="route">按词选后答错，模型选后答对</option><option value="full">读三条仍未得分</option></select></label>
<button type="reset">重置筛选</button>
</form>
<p id="empty" hidden>没有符合条件的题目，请更换筛选条件。</p>
%%BODY%%
</section></main>
<footer><a href="#top">回到顶部 ↑</a><p>电商案例改编自 Olist《<a href="https://www.kaggle.com/datasets/olistbr/brazilian-ecommerce">Brazilian E-Commerce Public Dataset by Olist</a>》第 2 版（2021 年 10 月 1 日更新），经筛选、汇总、翻译和分析，适用的衍生数据按 <a href="https://creativecommons.org/licenses/by-nc-sa/4.0/">CC BY-NC-SA 4.0</a> 共享。航班案例来自 Hadley Wickham 与 Posit Software 的 <a href="https://nycflights13.tidyverse.org/">nycflights13</a>（美国交通统计局数据，CC0）。版本案例来自 <a href="https://github.com/jobop/bard">jobop/bard</a> 的 Git 历史，建议仅适用于对应版本。</p></footer>
<script>
const filterNew=document.getElementById('newFilters');
const pairs=[...document.querySelectorAll('.pair')];
function refreshPairs(){
 const c=document.getElementById('newCase').value,o=document.getElementById('outcome').value;
 let n=0;
 for(const row of pairs){
  row.hidden=Boolean((c&&row.dataset.case!==c)||(o&&row.dataset.outcome!==o));
  if(!row.hidden)n++;
 }
 document.getElementById('newCount').textContent=n+' / '+pairs.length+' 题';
 document.getElementById('newEmpty').hidden=!!n;
}
filterNew.hidden=false;
filterNew.addEventListener('change',refreshPairs);
filterNew.addEventListener('reset',()=>setTimeout(refreshPairs,0));
document.querySelector('a[href="#paired"]').addEventListener('click',()=>document.getElementById('paired').open=true);
refreshPairs();
const form=document.getElementById('filters'), items=[...document.querySelectorAll('.item')];
function apply(){
 const [c,g,f]=Array.from(form.querySelectorAll('select'),el=>el.value);
 let total=0;
 for(const item of items){
  const d=item.dataset;
  item.hidden=Boolean((c&&c!==d.case)||(g&&g!==d.group)||(f&&!d.flags.split(' ').includes(f)));
  if(!item.hidden) total++;
 }
 document.getElementById('count').textContent=total+' / '+items.length+' 题';
 document.getElementById('empty').hidden=total!==0;
}
form.hidden=false;
form.addEventListener('change',apply);
form.addEventListener('reset',()=>setTimeout(apply,0));
apply();
</script></body></html>"""
page=page.replace("%%TABLE%%",table()).replace("%%OPTIONS%%",options).replace("%%BODY%%",body).replace("%%PAIRED%%",paired)
page=page.replace("%%MEAN%%",f"{whole_mean:.1f}")
out=Path(__file__).with_name("Bard-Late-Questions.html")
out.write_text(page,encoding="utf-8")
print(f"{out.name}: {len(data)} main questions, {len(records)} main responses, {len(items)} follow-up questions")
