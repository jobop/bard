#!/bin/sh
set -eu
root=$PWD
tmp=$(mktemp -d)
go build -race -buildvcs=false -o "$tmp/bard" ./cmd/bard
cd "$tmp"
sh "$root/scripts/demo.sh"
cd .demo
pids=""
cleanup(){
  for p in $pids; do kill "$p" 2>/dev/null || true; done
  wait
  rm -rf "$tmp"
}
trap cleanup EXIT
export BARD_SOCKET=$PWD/bob.sock BARD_SESSION=bob/check
export GORACE="atexit_sleep_ms=0 halt_on_error=1"
../bard server server.json & srv=$!
pids="$srv"
../bard --socket alice.sock daemon alice.json & alice=$!
pids="$pids $alice"
../bard daemon bob.json & bob=$!
pids="$pids $bob"
poll(){
  for i in $(seq 1 60); do
    if ../bard upstream 2>/dev/null | jq -e "$1" >/dev/null; then return; fi
    sleep 0.2
  done
  exit 1
}
poll '.sessions["alice/fix"].readable and (.sessions["alice/review"].readable==false)'
version=$(../bard upstream | jq -r '.sessions["alice/fix"].version')
deny=$(../bard upstream | jq -r '.sessions["alice/review"].version')
if ../bard read alice/review --version "$deny"; then exit 1; fi
../bard read alice/fix --version "$version" --size 1 | jq -e '.next==1'
echo '{"type":"user/message","data":{"content":"more"}}' >> dsh.jsonl
poll '.sessions["alice/fix"].count==3'
kill "$srv"
wait "$srv"
pids="$alice $bob"
poll '.stale==true'
../bard read alice/fix --version "$version" --start 1 | jq -e '.records[0].text=="Check staging config" and .next==null'
../bard server server.json & srv=$!
pids="$pids $srv"
poll '.stale==false and .sessions["alice/fix"].count==3'
echo "Direct read, automatic refresh, stale cache and recovery passed"
