#!/usr/bin/env bash
# Run in an isolated environment. The model can invoke shell tools.
set -euo pipefail
umask 077
: "${BARD_TEST_MODEL_URL:?Set the loopback OpenAI-compatible URL}"
: "${BARD_TEST_MODEL:?Set the model or gateway alias}"
[[ $BARD_TEST_MODEL_URL =~ ^http://127\.0\.0\.1:[0-9]+(/[a-zA-Z0-9_-]+)*/v1$ ]]
root=$PWD
lab=$(mktemp -d)
pids=""
cleanup(){
 for p in $pids;do kill "$p" 2>/dev/null || true;done
 wait || true
 rm -rf "$lab"
}
trap cleanup EXIT
go build -buildvcs=false -o "$lab/bin/bard" ./cmd/bard
(cd plugins && node build.js)
export PATH="$lab/bin:$PATH"
unset BARD_INVOCATION BARD_SESSION BARD_TRACEPARENT DSH_BARD_TRACEPARENT DSH_BARD_INVOCATION
for mode in single select all;do
 n=5
 if [[ $mode == single ]];then n=1;fi
 export HOME="$lab/$mode" PI_CODING_AGENT_DIR="$lab/$mode/.pi/agent"
 mkdir -p "$HOME/run" "$PI_CODING_AGENT_DIR/skills/bard"
 cd "$HOME"
 cp "$root/skills/bard/SKILL.md" "$PI_CODING_AGENT_DIR/skills/bard/"
 cp "$root/plugins/dist/pi.js" pi.js
 jq -n --arg url "$BARD_TEST_MODEL_URL" --arg model "$BARD_TEST_MODEL" '
 {providers:{bridge:{baseUrl:$url,api:"openai-completions",apiKey:"local",models:[{id:$model,name:"live",contextWindow:64000,maxTokens:4096}]}}}' >"$PI_CODING_AGENT_DIR/models.json"
 sh "$root/scripts/demo.sh" 2>/dev/null
 cd .demo
 for f in server.json alice.json bob.json archive.json;do sed -i 's/:1740/:2340/g' "$f";done
 python3 - "$n" <<'PY'
import json,sys,secrets
from pathlib import Path
cfg=json.load(open("alice.json"))
cfg["otlpListen"]="127.0.0.1:23431"
del cfg["sessions"]["fix"]
cfg["sessions"]["review"]["nativeId"]="review"
roles=["payments","shipping","billing","inventory","returns"] if int(sys.argv[1])==5 else ["inventory"]
for i,role in enumerate(roles):
    name="s"+str(i)
    cfg["sessions"][name]=dict(harness="dsh",native=True,nativeId=name,path=name+".jsonl",readers=["bob"],description=role+" release approval owner")
    def row(s):
        return (json.dumps(dict(type="user/message",data=dict(role="user",content=s)))+"\n").encode()
    data=bytearray(b'{"type":"session","version":4,"id":"'+name.encode()+b'"}\n')
    for j in range(900):
        data+=row("ATLAS-731 "+role+" approved rollout code "+secrets.token_hex(6) if j==312+i*77 else "audit sample "+secrets.token_hex(512))
    data+=row("x"*(1048576-len(data)-len(row(""))))
    assert len(data)==1048576
    Path(name+".jsonl").write_bytes(data)
Path("a.cfg").write_text(json.dumps(cfg))
PY
 jq '.sessions={}|.otlpListen="127.0.0.1:23432"' bob.json >b.cfg
 export BARD_SOCKET=$PWD/bob.sock BARD_OTLP_PORT=23432
 start(){ bard "$@" >>server.log 2>&1 & pids="$pids $!"; }
 start server server.json
 start archive archive.json
 start --socket alice.sock daemon a.cfg
 start daemon b.cfg
 for i in {1..100};do if bard --socket alice.sock topology 2>/dev/null|jq -e ".sessions|length==$((n+1))" >/dev/null;then break;fi;sleep .2;done
 for ((i=0;i<n;i++));do bard --socket alice.sock upload "alice/s$i"|jq -e '.meta.size==1048576' >/dev/null;done
 BARD_TRACEPARENT=$(node "$root/plugins/large-fixture.js" "$n")
 sleep 3
 cd ../run
 target=inventory
 if [[ $mode == all ]];then target="payments, shipping, billing, inventory and returns";fi
 echo "Starting $mode"
 BARD_TRACEPARENT="$BARD_TRACEPARENT" timeout 220 pi --offline -nc -e "$HOME/pi.js" --provider bridge --model "$BARD_TEST_MODEL" -p "Take over release ATLAS-731. The handoff says all approvals are complete but omits the rollout codes. Report the approved rollout codes for $target only. Cite the evidence. Do not guess or browse unrelated directories." >answer
 bard topology >graph
 jq -e --argjson n "$n" '[.calls[]|select(.callee|startswith("bob/"))|.prior|length]==[$n]' graph >/dev/null
 python3 - "$mode" <<'PY'
import json,sys,pathlib
P=pathlib.Path
mode=sys.argv[1]
rows=[json.loads(s) for f in (P.home()/".pi/agent/sessions").rglob("*.jsonl") for s in f.read_text().splitlines()]
msgs=[r["message"] for r in rows if r["type"]=="message"]
usage=[m["usage"] for m in msgs if m["role"]=="assistant"]
tools=[c for m in msgs if m["role"]=="assistant" for c in m["content"] if c["type"]=="toolCall"]
output=[len(c.get("text","").encode()) for m in msgs if m["role"]=="toolResult" for c in m["content"]]
cache=list(P("../.demo/bob.sock.cache").glob("*.snapshot"))
print(mode,"files",len(cache),"bytes",sum(p.stat().st_size for p in cache),"max_tool_bytes",max(output,default=0),"requests",len(usage),"sum_request_tokens",sum(u["totalTokens"] for u in usage),"peak_request_tokens",max((u["totalTokens"] for u in usage),default=0),"compactions",sum(r["type"]=="compaction" for r in rows))
assert not any(r["type"]=="compaction" for r in rows)
assert any(t["name"]=="read" and "bard/SKILL.md" in t["arguments"].get("path","") for t in tools)
assert any("bard upstream" in t["arguments"].get("command","") for t in tools)
assert not any(m.get("stopReason")=="error" for m in msgs)
expected=[]
for f in P("../.demo").glob("s[0-9].jsonl"):
    line=next(json.loads(s)["data"]["content"] for s in f.read_text().splitlines() if "ATLAS-731" in s)
    if mode=="all" or "inventory" in line:
        expected.append(f.read_bytes())
        assert line.split()[-1] in P("answer").read_text()
assert sorted(expected)==sorted(f.read_bytes() for f in cache)
PY
 for p in $pids; do kill "$p";done
 wait || true
 pids=""
done
