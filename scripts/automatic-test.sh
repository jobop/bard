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
../bard archive archive.json & store=$!;pids="$store"
../bard server server.json & server=$!;pids="$pids $server"
../bard --socket alice.sock daemon a.cfg --metadata project=demo & alice=$!;pids="$pids $alice"
../bard daemon b.cfg & bob=$!;pids="$pids $bob"
poll '(.sessions|length)==0'
node "$root/plugins/fixture.js" 21431 21432
ready='(.calls|length)==2 and ([.sessions[] |select(.retrieval=="http")]|length)==2'
poll "$ready"
# The topology can be live one sync before the archive stores the new edge.
for i in $(seq 1 100);do
 if jq -e '[.[] | .evidence[]? |select(.kind=="dispatch")|.span]|unique|length==2' catalog.json >/dev/null;then break;fi
 sleep .2
done
call=$(../bard topology | jq -er '.calls |to_entries[]|select(.value.callee|startswith("bob/"))|.key')
if grep -q 'Check staging' catalog.json;then exit 1;fi
kill "$server" "$alice" "$bob"
wait "$server";wait "$alice";wait "$bob"
pids="$store"
../bard server server.json & pids="$pids $!"
export BARD_SOCKET=$PWD/cold.sock BARD_INVOCATION=$call
../bard daemon b.cfg & pids="$pids $!"
poll "$ready"
id=$(../bard upstream | jq -er '.sessions | to_entries[] | select(.value.harness=="dsh" and .value.description=="Release owner" and .value.metadata=={role:"owner",project:"demo"} and .value.readable)|.key')
file=$(../bard fetch "$id" | jq -er 'select(.cached==false)|.path')
cmp source/fix/session.v4.jsonl "$file"
echo "Automatic publication and archive-only recovery passed"
