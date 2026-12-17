#!/usr/bin/env bash
# Exercise recovery using the SDK fixtures, two real daemons and a standalone server.
set -euo pipefail
cd "$(dirname "$0")/.."
root=$PWD
tmp=$(mktemp -d)
cleanup() {
  jobs -pr | xargs -r kill 2>/dev/null || true
  wait || true
  rm -rf "$tmp"
}
trap cleanup EXIT
go build -race -buildvcs=false -o "$tmp/bard" ./cmd/bard
cd "$tmp"
export GORACE="atexit_sleep_ms=0 halt_on_error=1"
unset BARD_WEB_ENABLED BARD_SOCKET BARD_INVOCATION BARD_TRACEPARENT BARD_SOURCE_CONTEXTS
addr=127.0.0.1:29400
url=http://$addr/web
start_server() {
  ./bard server server.json >>server.log 2>&1 & srv=$!
}
daemon() {
  ./bard --socket "$1.sock" daemon --server "$addr" --publisher "$1" --otlp "127.0.0.1:$2" --sync 1 >>"$1.log" 2>&1 & daemon_pid=$!
}
poll() {
  for _ in {1..160}; do
    if "$@" 2>/dev/null; then return; fi
    sleep .2
  done
  tail -n 12 ./*.log >&2
  return 1
}
graph() { ./bard --socket "$1.sock" topology | jq -e "$2" >/dev/null; }
web() { curl -fsS --max-time 2 "$url/data" | jq -e "$1" >/dev/null; }
config() {
  jq -n --arg addr "$addr" --argjson ttl "$1" \
    '{auth:{mode:"none"},listen:$addr,sessionTTLSeconds:$ttl,callTTLSeconds:$ttl}' >server.json
}
config 180
start_server
poll curl -fsS "http://$addr/readyz" -o /dev/null
status=$(curl -sS -o /dev/null -w '%{http_code}' "$url/")
[[ $status == 403 || $status == 404 ]]
kill "$srv"; wait "$srv"
echo BARD_WEB_ENABLED=true > .env
start_server
daemon alpha 29431; x=$daemon_pid
daemon beta 29432; y=$daemon_pid
poll graph alpha '.stale==false'
poll graph beta '.stale==false'
node "$root/plugins/fixture.js" 29431 29432 serial
poll graph beta '(.calls|length)==1 and ([.calls[].prior[]?]|length)==1'
before=$(./bard --socket beta.sock topology | jq -Sc '.calls')
kill -KILL "$x"; wait "$x" || true
daemon alpha 29431; x=$daemon_pid
poll web 'any(.sessions[]; .recovered)'
poll graph alpha '(.calls|length)==2'
[[ $(./bard --socket alpha.sock topology | jq -Sc '.calls|with_entries(select(.value.callee|startswith("beta/")))') == "$before" ]]
kill -KILL "$srv"; wait "$srv" || true
poll graph beta '.stale'
kill -KILL "$y"; wait "$y" || true
daemon beta 29432; y=$daemon_pid
poll graph beta '.stale and (.calls|length)==1 and ([.calls[].prior[]?]|length)==1'
[[ $(./bard --socket beta.sock topology | jq -Sc '.calls') == "$before" ]]
echo 'Daemon restored scoped topology while the registry was still offline'
node "$root/plugins/fixture.js" 29431 29432 parallel
start_server
poll graph beta '(.stale==false) and (.calls|length)==2 and ([.calls[].prior[]?]|length)==1'
poll web '(.calls|length)==4'
kill -KILL "$srv" "$x" "$y"
for pid in "$srv" "$x" "$y"; do wait "$pid" || true; done
config 1
sleep 2
start_server
daemon alpha 29431
daemon beta 29432
poll web '(.sessions|length)==0 and (.calls|length)==0'
poll graph beta '(.sessions|length)==0 and (.calls|length)==0 and (.stale==false)'
echo "Web opt-in, crash recovery, disconnected events and cold expiry passed."
