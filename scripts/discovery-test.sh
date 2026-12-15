#!/bin/sh
set -eu
root=$PWD
tmp=$(mktemp -d)
pids=""
cleanup(){
  for pid in $pids; do kill "$pid" 2>/dev/null || true; done
  wait
  rm -rf "$tmp"
}
trap cleanup EXIT
go build -race -buildvcs=false -o "$tmp/bard" ./cmd/bard
cd "$tmp"
sh "$root/scripts/demo.sh"
cd .demo
for f in server.json alice.json bob.json; do sed "s/:1740/:1940/g" "$f" >"$f.new"; mv "$f.new" "$f"; done
jq '.otlpListen="127.0.0.1:19431"|.sessions.review.description="Private role"|.sessions.review.nativeId="review"|.sessions.fix.nativeId="fix"' alice.json >a.cfg
jq '.otlpListen="127.0.0.1:19432"|.sessions.check.nativeId="demo"' bob.json >b.cfg
export GORACE="atexit_sleep_ms=0 halt_on_error=1"
export BARD_SOCKET=$PWD/bob.sock
jq '.edges=[]' server.json >legacy.json
if ../bard server legacy.json >legacy.log 2>&1; then exit 1; fi
jq -e '.error | contains("unknown field") and contains("edges")' legacy.log
../bard server server.json & pids="$!"
../bard --socket alice.sock daemon a.cfg & pids="$pids $!"
../bard daemon b.cfg & pids="$pids $!"
poll(){
 filter=$1; shift
 for i in $(seq 1 60); do
   if ../bard topology "$@" 2>/dev/null | jq -e "$filter" >/dev/null; then return; fi
   sleep .2
 done
 exit 1
}
poll '(.sessions|keys)==["bob/check"]'
poll '(.sessions|keys)==["alice/fix"] and .sessions["alice/fix"].readable' --session alice/fix
../bard topology | jq -e '(.sessions|keys)==["bob/check"]'
../bard upstream bob/check | jq -e '(.edges|length)==0'
node "$root/plugins/fixture.js"
poll '(.calls|length)==1 and ([.calls[].prior[]?]==["alice/fix"])'
../bard upstream bob/check | jq -e '.sessions["alice/fix"].readable and (.sessions["alice/review"].readable==false) and (.sessions["alice/review"].description==null) and (.edges|length)==2'
if ../bard fetch alice/review; then exit 1; fi
file=$(../bard fetch alice/fix | jq -er .path)
cmp "$file" dsh.jsonl
# Use the same sessions under a new invocation, this time without a prior result.
call=$(node "$root/plugins/fixture.js" 19431 19432 parallel)
poll '(.calls|length)==2'
../bard upstream bob/check "$call" | jq -e '(.sessions|keys)==["alice/review"] and (.edges|length)==1'
echo "OTLP discovery, scoped upstream, ACL and direct fetch passed"
