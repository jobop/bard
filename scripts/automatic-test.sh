#!/bin/sh
set -eu
root=$PWD
tmp=$(mktemp -d)
pids=""
cleanup(){
  for p in $pids; do kill "$p" 2>/dev/null || true; done
  wait
  rm -rf "$tmp"
}
trap cleanup EXIT
go build -race -buildvcs=false -o "$tmp/bard" ./cmd/bard
cd "$tmp"
sh "$root/scripts/demo.sh"
cd .demo
for f in server.json alice.json bob.json archive.json; do sed 's/:1740/:2140/g' "$f" >"$f.new"; mv "$f.new" "$f"; done
method=http
if [ "${1:-}" = "--direct-s3" ]; then
  . "$root/scripts/direct-s3-fixture.sh"
fi
mkdir -p source/fix target
echo '{"type":"session","version":4,"id":"fix"}' >source/fix/session.v4.jsonl
cat dsh.jsonl >>source/fix/session.v4.jsonl
cp pi.jsonl target/time_demo.jsonl
jq --arg path "$PWD/source" '.sessions={} | .otlpListen="127.0.0.1:21431"|.autoPublish={dsh:{path:$path,description:"Release owner",metadata:{role:"owner"},readers:["bob"],native:true,autoArchive:true}}' alice.json >a.cfg
jq --arg path "$PWD/target" '.sessions={} | .otlpListen="127.0.0.1:21432"|.autoPublish={pi:{path:$path,readers:[],autoArchive:true}}' bob.json >b.cfg
export GORACE="atexit_sleep_ms=0 halt_on_error=1"
export BARD_SOCKET=$PWD/bob.sock
poll(){
 for i in $(seq 1 100);do
  if ../bard topology 2>/dev/null | jq -e "$1" >/dev/null;then return;fi
  sleep .2
 done
 ../bard topology
 exit 1
}
store=""
if [ "$method" = http ]; then
  ../bard archive archive.json & store=$!;pids="$store"
fi
../bard server server.json & server=$!;pids="$pids $server"
../bard --socket alice.sock daemon a.cfg --metadata project=demo & alice=$!;pids="$pids $alice"
../bard daemon b.cfg & bob=$!;pids="$pids $bob"
poll '(.sessions|length)==0'
node "$root/plugins/fixture.js" 21431 21432
ready="(.calls|length)==1 and ([.sessions[] |select(.retrieval==\"$method\")]|length)==2"
poll "$ready"
# Check archive-only recovery, not the registry's private catalog format.
call=$(../bard topology | jq -er '.calls |to_entries[]|select(.value.callee|startswith("bob/"))|.key')
id=$(../bard topology | jq -er --arg k "$call" '.calls[$k].callee')
if ../bard finalize "$id" --call aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/bbbbbbbbbbbbbbbb --timeout 500ms; then exit 1; fi
if ../bard finalize "$id"; then exit 1; fi
../bard finalize "$id" --call "$call" --timeout 20s | jq -e --arg k "$call" '.confirmed and .calls==[$k] and (.snapshot_only|not)'
if grep -q 'Check staging' catalog.json;then exit 1;fi
kill "$server" "$alice" "$bob"
wait "$server";wait "$alice";wait "$bob"
pids="$store"
../bard server server.json & pids="$pids $!"
export BARD_SOCKET=$PWD/cold.sock
../bard daemon b.cfg & pids="$pids $!"
poll "$ready"
export BARD_INVOCATION=$call
id=$(../bard upstream | jq -er '.sessions | to_entries[] | select(.value.harness=="dsh" and .value.description=="Release owner" and .value.metadata=={role:"owner",project:"demo"} and .value.readable)|.key')
file=$(../bard fetch "$id" | jq -er 'select(.cached==false)|.path')
cmp source/fix/session.v4.jsonl "$file"
echo "Automatic publication and archive-only recovery passed"
