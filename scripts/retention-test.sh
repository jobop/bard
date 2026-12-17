#!/usr/bin/env bash
# Run real processes with a short deployment-wide lease. Never modify a harness file.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
cleanup() {
  jobs -pr | xargs -r kill 2>/dev/null || true
  wait || true
  if (( $1 )); then tail -n 12 "$tmp"/*.log >&2 || true; fi
  rm -rf "$tmp"
}
trap 'cleanup $?' EXIT
go build -buildvcs=false -o "$tmp/bard" ./cmd/bard
cd "$tmp"
export HOME="$tmp"
unset BARD_SOCKET BARD_INVOCATION BARD_TRACEPARENT BARD_SOURCE_CONTEXTS BARD_WEB_ENABLED
cat >server.json <<'JSON'
{"auth":{"mode":"none"},"listen":"127.0.0.1:29500","archives":{"demo":"127.0.0.1:29503"},"catalog":"catalog.json","sessionTTLSeconds":12,"callTTLSeconds":12,"maxArchivedSessions":1}
JSON
cat >archive.json <<'JSON'
{"auth":{"mode":"none"},"listen":"127.0.0.1:29503","namespace":"demo","storage":{"type":"memory","maxSessions":1}}
JSON
cat >a.json <<'JSON'
{"auth":{"mode":"none"},"publisher":"a","namespace":"demo","server":"127.0.0.1:29500","storage":{"type":"http","endpoint":"127.0.0.1:29503"},"syncSeconds":1,"sessions":{"first":{"harness":"pi","native":true,"path":"native.jsonl"},"second":{"harness":"pi","native":true,"path":"native.jsonl"}}}
JSON
jq '.publisher="b"|.subscriptionMode="full"|del(.sessions)' a.json >b.json
echo '{"type":"session","id":"native"}' >native.jsonl
cp native.jsonl original
poll() {
 for i in {1..100};do
  if "$@" 2>/dev/null;then return;fi
  sleep .2
 done
 echo "timeout $*" >&2
 return 1
}
a(){ ./bard --socket a.sock "$@"; }
b(){ ./bard --socket b.sock "$@"; }
graph(){ b topology | jq -e "$1" >/dev/null; }
source(){ ./bard --socket a.sock daemon a.json >>a.log 2>&1 & src=$!; }
archive(){ ./bard store archive.json >>archive.log 2>&1 & store=$!; }
archive
./bard server server.json >server.log 2>&1 &
source
./bard --socket b.sock daemon b.json >b.log 2>&1 &
poll graph '.session_ttl_seconds==12 and (.sessions|length)==1'
id=$(b topology | jq -er '.sessions | keys[0]')
other=a/first
if [[ $id == a/first ]]; then other=a/second; fi
if a upload "$other" >failed.log 2>&1; then exit 1; fi
grep -q '507' failed.log
if b fetch "$other"; then exit 1; fi
file=$(b fetch "$id" | jq -er .path)
cmp "$file" original
echo "Store at capacity: only confirmed snapshots are discoverable"
kill "$store"; wait "$store"
if b fetch "$id" || a fetch "$id"; then exit 1; fi
echo "Store unavailable: neither cached nor native bytes bypass authorization"
poll graph '(.sessions|length)==0 and .stale==false'
if b fetch a/first >/dev/null 2>&1;then exit 1;fi
if a fetch a/first >/dev/null 2>&1;then exit 1;fi
kill "$src"; wait "$src"
source
restarted(){ a topology | jq -e '.session_ttl_seconds==12 and (.sessions|length)==0' >/dev/null; }
poll restarted
sleep 2
restarted
if a upload a/first >/dev/null 2>&1;then exit 1;fi
cmp original native.jsonl
echo "Expired local and archived sessions stayed unavailable across restart; native file intact"
