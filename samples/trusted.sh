#!/usr/bin/env bash
# Exercise discovery, transfer and recovery without certificates or a model.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
root=$PWD
lab=$(mktemp -d)
trap 'jobs -pr | xargs -r kill 2>/dev/null || true; wait || true; rm -rf "$lab"' EXIT
go build -buildvcs=false -o "$lab/bard" ./cmd/bard
cd "$lab"
unset BARD_SOURCE_CONTEXTS BARD_INVOCATION DSH_BARD_INVOCATION BARD_TRACEPARENT DSH_BARD_TRACEPARENT BARD_SESSION
export BARD_SOCKET=$PWD/b.sock
mkdir -p src/fix dst
echo '{"type":"session","version":4,"id":"fix"}' >src/fix/session.v4.jsonl
echo '{"type":"user/message","data":{"role":"user","content":"Original evidence"}}' >>src/fix/session.v4.jsonl
echo '{"type":"session","id":"demo","version":3}' >dst/time_demo.jsonl
echo '{"type":"message","id":"a","parentId":null,"message":{"role":"user","content":"Verify fix"}}' >>dst/time_demo.jsonl
poll(){
 for i in {1..100};do
  if ./bard --socket "$1" topology 2>/dev/null | jq -e ".stale==false and ($2)" >/dev/null;then return;fi
  sleep .25
 done
 ./bard --socket "$1" topology
 exit 1
}
if [[ ${1:-} == --local ]];then
 unset BARD_LOCAL_MODE BARD_SOCKET BARD_OTLP_PORT DSH_HOME PI_CODING_AGENT_DIR XDG_DATA_HOME
 export HOME=$lab
 echo '{"type":"tool/result","data":{"message":{"role":"tool","content":[{"type":"text","text":"Evidence in tool output"},{"type":"text","text":"API_KEY=omitted-value"}]},"meta":{"private":"omitted-value"}}}' >>src/fix/session.v4.jsonl
 mkdir -p .dsh .pi/agent
 mv src .dsh/sessions
 mv dst .pi/agent/sessions
 ./bard daemon &
 poll .bard/agent.sock '(.sessions|length)==0'
 node "$root/plugins/fixture.js" --local
 poll .bard/agent.sock '(.calls|length)==2 and ([.calls[].prior[]?]|length)==1 and ([.sessions[]|select(.readable)]|length)==2'
 BARD_INVOCATION=$(./bard topology|jq -er '.calls|to_entries[]|select((.value.prior|length)==1)|.key')
 export BARD_INVOCATION
 id=$(./bard upstream|jq -er '.sessions|to_entries[]|select(.value.harness=="dsh" and .value.readable)|.key')
 grep -q 'Original evidence' "$(./bard fetch "$id"|jq -er .path)"
 echo 'Standalone daemon, plugin port discovery and upstream fetch passed'
 unset BARD_INVOCATION
 node "$root/scripts/handoff-test.mjs"
 exit 0
fi
registry=(server --auth none --listen 127.0.0.1:25400 --store 127.0.0.1:25403 --catalog catalog.json)
client=(daemon --server 127.0.0.1:25400 --sync 1 --store 127.0.0.1:25403)
./bard store --auth none --listen 127.0.0.1:25403 &
./bard "${registry[@]}" & registry_pid=$!
./bard --socket a.sock "${client[@]}" --otlp 127.0.0.1:25431 --dsh-dir src & a=$!
./bard "${client[@]}" --otlp 127.0.0.1:25432 --pi-dir dst & b=$!
poll a.sock '(.sessions|length)==0'
poll b.sock '(.sessions|length)==0'
if [[ ${1:-} == --hitl ]]; then
 ./bard --socket c.sock "${client[@]}" --otlp 127.0.0.1:25433 &
 poll c.sock '(.sessions|length)==0'
 mkdir -p node_modules/bard-otel
 tar -xzf "$root/plugins/bard-otel-0.1.0.tgz" --strip-components=1 -C node_modules/bard-otel
 cp "$root/samples/hitl.mjs" .
 node hitl.mjs > calls.json
 export BARD_SOCKET=$PWD/c.sock
 review=$(jq -r .review calls.json)
 independent=$(jq -r .independent calls.json)
 implementation=$(jq -r .implementation calls.json)
 design=$(jq -r .design calls.json)
 poll c.sock "([.sessions[]|select(.readable)]|length)>=2 and .calls[\"$review\"].handoff==\"$implementation\" and .calls[\"$implementation\"].handoff==\"$design\" and .calls[\"$independent\"]!=null"
 export BARD_INVOCATION=$review
 ./bard upstream > review.json
 dev=$(jq -er --arg key "$implementation" '.calls[$key].callee' <(BARD_INVOCATION= ./bard topology))
 spec=$(jq -er --arg key "$design" '.calls[$key].callee' <(BARD_INVOCATION= ./bard topology))
 jq -e --arg dev "$dev" --arg spec "$spec" '
   [.recall[] | select(.session==$dev or .session==$spec)] ==
    [{session:$dev,depth:1},{session:$spec,depth:2,via:$dev}]
   and ([.sessions[].harness] - ["script"] | sort)==["dsh","pi"]' review.json
 grep -q 'Verify fix' "$(./bard fetch "$dev" | jq -er .path)"
 grep -q 'Original evidence' "$(./bard fetch "$spec" | jq -er .path)"
 export BARD_INVOCATION=$independent
 ./bard upstream | jq -e 'all(.sessions[]?; .harness=="script")'
 if ./bard fetch "$spec" >error.log 2>&1; then exit 1; fi
 grep -q 'outside current upstream' error.log
 echo 'HITL passed: selected reply, two-hop recall, unrelated branch excluded, same-session isolation'
 exit 0
fi
node "$root/plugins/fixture.js" 25431 25432
poll b.sock '(.calls|length)==1 and ([.calls[].prior[]?]|length)==1 and ([.sessions[]|select(.readable)]|length)==2'
node=$(cat b.sock.node)
./bard --socket other.sock daemon --server 127.0.0.1:25400 --publisher "$node" --namespace other --otlp= &
poll other.sock '(.sessions|length)==0'
BARD_INVOCATION=$(./bard topology|jq -er '.calls|to_entries[]|select((.value.prior|length)==1)|.key')
export BARD_INVOCATION
id=$(./bard upstream|jq -er '.sessions|to_entries[]|select(.value.harness=="dsh" and .value.readable)|.key')
file=$(./bard fetch "$id"|jq -er 'select(.cached==false)|.path')
grep -q 'Original evidence' "$file"
./bard fetch "$id"|jq -e .cached
cp "$file" expected
call=$BARD_INVOCATION
unset BARD_INVOCATION
./bard --socket a.sock upload "$id" >/dev/null
poll b.sock 'any(.sessions[];.retrieval=="http")'
! grep -q 'Original evidence' catalog.json || exit 1
kill "$a" "$b" "$registry_pid"
wait "$a";wait "$b";wait "$registry_pid"
mv b.sock.cache previous
./bard "${registry[@]}" &
./bard "${client[@]}" --otlp= &
poll b.sock 'any(.sessions[];.retrieval=="http")'
test "$(cat b.sock.node)" = "$node"
export BARD_INVOCATION=$call
./bard upstream | jq -e --arg id "$id" '.sessions[$id].readable'
cmp expected "$(./bard fetch "$id"|jq -er 'select(.cached==false)|.path')"
echo 'Trusted discovery, namespace isolation, cache and cold archive fetch passed'
