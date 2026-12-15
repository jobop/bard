#!/usr/bin/env bash
# Run only in a disposable environment with trusted harness binaries.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
local_only=false
if [[ ${1:-} == --local ]];then local_only=true;shift;fi
mode=${1:-serial}
[[ $mode == swarm || $mode == serial ]]
: "${BARD_TEST_MODEL_URL:?Set the loopback OpenAI-compatible base URL ending in /v1}"
: "${BARD_TEST_MODEL:?Set the live model ID or gateway alias}"
[[ $BARD_TEST_MODEL_URL =~ ^http://127\.0\.0\.1:[0-9]+(/[a-zA-Z0-9_-]+)*/v1$ ]]
[[ $BARD_TEST_MODEL =~ ^[A-Za-z0-9_.:/-]+$ ]]
for tool in pi dsh opencode node go jq timeout openssl zstd;do command -v "$tool" >/dev/null;done
root=$PWD
lab=$(mktemp -d)
pids=""
cleanup(){
  for pid in $pids; do kill "$pid" 2>/dev/null || true; done
  wait || true
  rm -rf "$lab"
}
trap cleanup EXIT
go build -buildvcs=false -o "$lab/bin/bard" ./cmd/bard
(cd plugins && node build.js)
cd "$lab"
export LAB=$lab HOME=$lab PATH="$lab/bin:$PATH" PI_CODING_AGENT_DIR=$lab/.pi/agent DSH_HOME=$lab/.dsh
export XDG_DATA_HOME=$lab/data XDG_CACHE_HOME=$lab/cache XDG_CONFIG_HOME=$lab/config
export OPENCODE_DISABLE_MODELS_FETCH=true OPENCODE_DISABLE_AUTOUPDATE=true BRIDGE_API_KEY=local
unset BARD_SOCKET BARD_OTLP_PORT BARD_SOURCE_CONTEXTS BARD_INVOCATION BARD_SESSION BARD_TRACEPARENT DSH_BARD_TRACEPARENT DSH_BARD_INVOCATION OPENCODE_CONFIG OPENCODE_CONFIG_DIR
mkdir -p oc/.opencode/plugins .pi/agent/skills/bard .dsh/profiles/headless/node_modules/bard-otel producer consumer
cp "$root/plugins/dist/opencode.js" oc/.opencode/plugins/bard.js
cp "$root/plugins/dist/pi.js" pi.js
cp "$root/plugins/dist/"{dsh.js,package.json} .dsh/profiles/headless/node_modules/bard-otel/
cp "$root/skills/bard/SKILL.md" .pi/agent/skills/bard/
jq -n --arg url "$BARD_TEST_MODEL_URL" --arg model "$BARD_TEST_MODEL" '
 {providers:{bridge:{baseUrl:$url,api:"openai-completions",apiKey:"local",models:[{id:$model,name:"live",contextWindow:64000,maxTokens:4096}]}}}' >.pi/agent/models.json
jq -n --arg url "$BARD_TEST_MODEL_URL" --arg model "$BARD_TEST_MODEL" '
 {provider:{bridge:{npm:"@ai-sdk/openai-compatible",name:"bridge",options:{baseURL:$url,apiKey:"local"},models:{($model):{name:"live",limit:{context:64000,output:4096}}}}},model:("bridge/"+$model),permission:{bash:{"*":"deny","bash worker design":"allow","bash worker implement":"allow"}}}' >oc/opencode.json
cat >.dsh/profiles/headless/cordis.patch.yml <<YAML
- id: agent-default-model
  config:
    provider: bridge
    model: "$BARD_TEST_MODEL"
- id: llm-pi-ai
  config:
    providers:
      bridge:
        apiKeyEnv: BRIDGE_API_KEY
        api: openai-completions
        baseURL: "$BARD_TEST_MODEL_URL"
        models:
          - id: "$BARD_TEST_MODEL"
- insert:
    - id: bard-otel
      name: bard-otel
YAML
cat >oc/worker <<'WORKER'
set -eu
case "$1" in
gateway|storage)
 # The routing agent owns both the domain decision and the next two transfers.
 echo "$1" >"$LAB/chosen"
 cd "$LAB/router"
 if [[ -S "$LAB/.demo/bob.sock" ]];then export BARD_OTLP_PORT=22432 BARD_SOCKET=$LAB/.demo/bob.sock;fi
 exec pi --offline -nc -e "$LAB/pi.js" --provider bridge --model "$BARD_TEST_MODEL" -p "You now own the $1 release. The intake agent has transferred control to you. Use the bash tool to run exactly bash transfer design and wait for the result. Only if approved, run exactly bash transfer implement in a separate bash call with timeout 180 seconds. Do not read files or implement yourself. Report both outcomes."
 ;;
design)
 cd "$LAB/producer"
 if [[ -S "$LAB/.demo/bob.sock" ]];then export BARD_OTLP_PORT=22431 BARD_SOCKET=$LAB/.demo/alice.sock;fi
 dsh headless 'You own the requirements for order gateway failover. Approved contract ORCHID-904: status 429 allows 4 total attempts with a pause of 173 milliseconds. Status 502 allows 2 total attempts with 281 milliseconds. All other status codes, including 503, have 1 attempt and no pause. Do not write files or use tools. Your entire handoff must be: Contract ORCHID-904 approved. Implementation may proceed.'
 bard receipt
 ;;
implement)
 cd "$LAB/consumer"
 if [[ -S "$LAB/.demo/bob.sock" ]];then export BARD_OTLP_PORT=22432 BARD_SOCKET=$LAB/.demo/bob.sock;fi
 exec pi --offline -nc -e "$LAB/pi.js" --provider bridge --model "$BARD_TEST_MODEL" -p 'Take over implementation of the order gateway failover policy. The design agent handed off: Contract ORCHID-904 approved. Implementation may proceed. Implement the approved contract in policy.go in this directory, package policy, function Policy(status int) (totalAttempts int, pauseMs int). No external dependencies. Cite your evidence. Do not guess missing numbers or look through unrelated directories.'
 ;;
esac
WORKER
if [[ $mode == swarm ]];then
 mkdir router
 cp oc/worker router/transfer
 jq '.permission.bash={"*":"deny","bash worker gateway":"allow","bash worker storage":"allow"}' oc/opencode.json >oc/new
 mv oc/new oc/opencode.json
 # Change the business domain and test oracle, without telling intake the route name.
 ticket="HTTP order requests need a failover policy for the public API"
 domain=gateway
 case "${2:-random}" in
   random) if (( RANDOM % 2 )); then domain=storage;fi ;;
   gateway|storage) domain=$2 ;;
   *) echo "Usage: bash samples/agents.sh swarm [gateway|storage]" >&2; exit 2 ;;
 esac
 if [[ $domain == storage ]];then
   ticket="The persistent object store needs a retry policy for disk-backed blob writes"
   sed -i 's/order gateway/object storage/g;s/ORCHID-904/LOTUS-308/g;s/173/153/g;s/281/261/g' router/transfer
 fi
fi
start(){
 bard "$@" & pid=$!
 pids="$pids $pid"
}
poll(){
 for i in $(seq 1 120);do
  if bard topology 2>/dev/null | jq -e "$1" >/dev/null;then return;fi
  sleep .25
 done
 echo 'Timed out waiting for topology' >&2
 exit 1
}
if $local_only;then
 mkdir run
 cd run
 start daemon
else
sh "$root/scripts/demo.sh"
cd .demo
for f in server.json alice.json bob.json archive.json; do sed 's/:1740/:2240/g' "$f" >"$f.new"; mv "$f.new" "$f"; done
jq --arg root "$LAB" '.sessions={} |.otlpListen="127.0.0.1:22431"|.syncSeconds=2|.autoPublish={dsh:{path:($root+"/.dsh/sessions"),readers:["bob"],native:true,autoArchive:true}, opencode:{path:($root+"/data/opencode/opencode.db"),readers:[],autoArchive:true}}' alice.json >a.cfg
jq --arg root "$LAB" '.sessions={}|.otlpListen="127.0.0.1:22432"|.syncSeconds=2|.autoPublish={pi:{path:($root+"/.pi/agent/sessions"),readers:[],autoArchive:true}}' bob.json >b.cfg
start archive archive.json; store=$pid
start server server.json; server=$pid
start --socket alice.sock daemon a.cfg; alice=$pid
start --socket bob.sock daemon b.cfg; bob=$pid
export BARD_OTLP_PORT=22431 BARD_SOCKET=$PWD/alice.sock
fi
poll '.stale==false'
if [[ $mode == swarm ]];then
 (cd ../oc && timeout 360 opencode run --title Intake -m "bridge/$BARD_TEST_MODEL" "Route this request to exactly one appropriate owner and transfer control. Ticket: $ticket. Use the bash tool for exactly one command, either bash worker gateway or bash worker storage, with a 300000 ms timeout. Do not read files. Wait for its reply and report the result.")
 test "$(cat ../chosen)" = "$domain"
 echo "Runtime route verified: $domain"
 calls=3
else
 (cd ../oc && timeout 300 opencode run --title Gateway -m "bridge/$BARD_TEST_MODEL" 'Coordinate two independent coding agents. Use the bash tool to run exactly bash worker design and wait for its reply. Then run exactly bash worker implement in a separate bash tool call with timeout 210000 ms. Do not read files, do not implement yourself. Report the two results, including any failures.')
 calls=2
fi
filter='.retrieval=="http"'
if $local_only;then filter='.readable';fi
ready="(.calls|length)==$calls and ([.sessions[]|select($filter)]|length)==$((calls+1))"
poll "$ready"
call=$(bard topology | jq -er '.calls|to_entries[]|select((.value.prior|length)==1)|.key')
if [[ $mode == swarm ]];then
 bard topology | jq -e --arg key "$call" '
  . as $g | .calls[$key] as $last | $last.caller as $router |
  ($g.sessions[$router].harness=="pi") and ($g.sessions[$last.callee].harness=="pi") and
  ($g.sessions[$last.prior[0]].harness=="dsh") and
  any(.calls[]; .callee==$router and $g.sessions[.caller].harness=="opencode") and
  any(.calls[]; .caller==$router and .callee==$last.prior[0] and (.prior|length)==0)'
fi
if $local_only;then
 export BARD_INVOCATION=$call
 id=$(bard upstream|jq -er '.sessions|to_entries[]|select(.value.harness=="dsh" and .value.readable)|.key')
 file=$(bard fetch "$id"|jq -er 'select(.cached==true)|.path')
 grep -q 429 "$file"
else
# Wait for durable evidence before tearing down a live node.
callee=$(bard topology | jq -er --arg k "$call" '.calls[$k].callee')
bard --socket bob.sock finalize "$callee" --call "$call" | jq -e '.confirmed'
kill "$alice" "$bob" "$server"
wait "$alice";wait "$bob";wait "$server"
pids="$store"
start server server.json
start --socket cold.sock daemon b.cfg
export BARD_SOCKET=$PWD/cold.sock
# Only the final activation involves Bob in the serial scenario.
if [[ $mode != swarm ]];then
 ready='(.calls|length)==1 and ([.calls[].prior[]?]|length)==1 and ([.sessions[]|select(.retrieval=="http")]|length)==3'
fi
poll "$ready"
export BARD_INVOCATION=$call
id=$(bard upstream|jq -er '.sessions|to_entries[]|select(.value.harness=="dsh" and .value.readable)|.key')
file=$(bard fetch "$id"|jq -er 'select(.cached==false)|.path')
zstd -dc ../.dsh/sessions/*/*/*.zstd | cmp - "$file"
fi
cd ..
# Verify actual tool calls and returned bytes, independent of the final answer.
jq -sc --arg id "$id" '
 [.[].message.content[]? | select(type=="object")] as $items |
 (any($items[]; .name=="read" and (.arguments.path|endswith("bard/SKILL.md")))) and
 (any($items[]; .name=="bash" and (.arguments.command|contains("bard upstream")))) and
 (any($items[]; .name=="bash" and (.arguments.command|contains("bard fetch")))) and
 (any($items[]; (.text//"")|contains($id)))' .pi/agent/sessions/*/*.jsonl |grep -qx true
if ! $local_only;then cmp "$file" ".demo/bob.sock.cache/$(basename "$file")";fi
mkdir validator
cp consumer/policy.go validator/
cat >validator/policy_test.go <<'GO'
package policy

import "testing"

func TestContract(t *testing.T) {
	for status := 100; status < 600; status++ {
		attempts, delay := 1, 0
		if status == 429 {
			attempts, delay = 4, 173
		}
		if status == 502 {
			attempts, delay = 2, 281
		}
		a, d := Policy(status)
		if a != attempts || d != delay {
			t.Errorf("status %d: got %d %d", status, a, d)
		}
	}
}
GO
if [[ $mode == swarm && $domain == storage ]];then
 sed -i 's/173/153/g;s/281/261/g' validator/policy_test.go
fi
(cd validator && GO111MODULE=off go test -v)
if $local_only;then
 echo "Local daemon, live Skill discovery, cached fetch and 500 status codes passed"
else
 echo "Live Skill discovery, 500 status codes and archive-only fetch passed"
fi
