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
for f in server.json alice.json bob.json archive.json; do sed "s/:1740/:1940/g" "$f" >"$f.new"; mv "$f.new" "$f"; done
jq '.otlpListen="127.0.0.1:19431"|.sessions.review.description="Private role"|.sessions.review.nativeId="review"|.sessions.fix.nativeId="fix"' alice.json >a.cfg
jq '.otlpListen="127.0.0.1:19432"|.sessions.check.nativeId="demo"' bob.json >b.cfg
export GORACE="atexit_sleep_ms=0 halt_on_error=1"
export BARD_SOCKET=$PWD/bob.sock
jq '.edges=[]' server.json >legacy.json
if ../bard server legacy.json >legacy.log 2>&1; then exit 1; fi
jq -e '.error | contains("unknown field") and contains("edges")' legacy.log
../bard server server.json & pids="$!"
../bard store archive.json & pids="$pids $!"
../bard --socket alice.sock daemon a.cfg & source_pid=$!; pids="$pids $source_pid"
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
# The file exists locally but is outside this parallel invocation's upstream.
test -f "$file"
BARD_INVOCATION="$call" ../bard topology | jq -e '(.sessions|keys)==["alice/review"]'
if BARD_INVOCATION="$call" ../bard fetch alice/fix 2>err; then exit 1; fi
grep -q 'outside current upstream' err
grep -q 'type' "$file"
echo "OTLP discovery, scoped upstream, ACL and direct fetch passed"

# No CLI baggage here. The invocation must retain its own decision in the directory.
branches=$(node "$root/plugins/baggage-fixture.js")
b=$(echo "$branches" | jq -er .b)
c=$(echo "$branches" | jq -er .c)
d=$(echo "$branches" | jq -er .d)
again=$(echo "$branches" | jq -er .again)
poll ".calls[\"$b\"].upstream_disabled and .calls[\"$d\"].upstream_disabled and .calls[\"$c\"] and .calls[\"$again\"]"
BARD_INVOCATION="$b" BARD_BAGGAGE=bard.load_upstream=true ../bard upstream | jq -e '.upstream_status=="disabled" and (.sessions|length)==0'
BARD_INVOCATION="$b" ../bard topology | jq -e '.upstream_status=="disabled"'
BARD_INVOCATION="$d" ../bard --socket alice.sock upstream | jq -e '.upstream_status=="disabled"'
if BARD_INVOCATION="$b" ../bard fetch alice/fix 2>err; then exit 1; fi
grep -q 'upstream loading disabled' err
# The propagated shell span differs from the invocation but shares its trace.
foreign="00-${call%/*}-1111111111111111-01"
current="00-${c%/*}-1111111111111111-01"
test "${call%/*}" != "${c%/*}"
BARD_TRACEPARENT="$current" BARD_INVOCATION="$c" ../bard upstream | jq -e '.sessions["alice/fix"].readable'
if BARD_TRACEPARENT="$foreign" BARD_INVOCATION="$c" ../bard fetch alice/fix 2>err; then exit 1; fi
grep -q 'invocation trace mismatch' err
if BARD_TRACEPARENT="$current" BARD_INVOCATION= ../bard fetch alice/fix 2>err; then exit 1; fi
grep -q 'no active invocation' err
shared_path="$file"
for id in "$c" "$again"; do
  BARD_INVOCATION="$id" ../bard upstream | jq -e '.sessions["alice/fix"].readable'
  file=$(BARD_INVOCATION="$id" ../bard fetch alice/fix | jq -er .path)
  cmp "$file" dsh.jsonl
  # Re-entry reuses the same regular file after checking the new invocation.
  test "$file" = "$shared_path"
  test -f "$file" && test ! -L "$file" || exit 1
done
BARD_INVOCATION="$c" BARD_BAGGAGE="other=redacted,bard.load_upstream=false" ../bard upstream | jq -e '.upstream_status=="disabled"'
if DSH_BARD_INVOCATION="$c" DSH_BARD_BAGGAGE=bard.load_upstream=false ../bard fetch alice/fix 2>err; then exit 1; fi
grep -q 'upstream loading disabled' err
echo "W3C baggage across HTTP and shell, branch isolation, cached fetch and re-entry passed"

# Wait for an updated registration so a stale consumer cache cannot pass.
restart_source(){
  kill "$source_pid"
  wait "$source_pid"
  ../bard --socket alice.sock daemon "$1" & source_pid=$!
  pids="$pids $source_pid"
}
before=$(../bard topology | jq -Sc .calls)
jq '.sessions.new={harness:"pi",nativeId:"added",native:true,path:"pi.jsonl",readers:["bob"]} |
    .sessions.fix.description="after expansion"' a.cfg >expanded.cfg
restart_source expanded.cfg
poll '.sessions["alice/fix"].description=="after expansion"'
[ "$(../bard topology | jq -Sc .calls)" = "$before" ]
BARD_INVOCATION="$c" ../bard upstream | jq -e '.sessions["alice/fix"].readable'
BARD_INVOCATION="$b" ../bard upstream | jq -e '.upstream_status=="disabled"'
jq '.sessions.fix.readers=[] | del(.sessions.new)' expanded.cfg >revoked.cfg
restart_source revoked.cfg
poll '.sessions["alice/fix"].readable==false'
[ "$(../bard topology | jq -Sc .calls)" = "$before" ]
if BARD_INVOCATION="$c" ../bard fetch alice/fix 2>err; then exit 1; fi
grep -q 'access denied' err
echo "Source expansion preserved invocations and revocation denied cached reads"
