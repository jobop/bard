#!/usr/bin/env bash
# Two independent Pi processes. Run only in a disposable test environment.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
root=$PWD
: "${BARD_TEST_MODEL_URL:?Set a trusted loopback OpenAI-compatible gateway}"
: "${BARD_TEST_MODEL:?Set the live model ID}"
[[ $BARD_TEST_MODEL_URL =~ ^http://127\.0\.0\.1:[0-9]+(/[a-zA-Z0-9_-]+)*/v1$ ]]
command -v pi >/dev/null
lab=$(mktemp -d)
pids=()
cleanup() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  wait || true
  rm -rf "$lab"
}
trap cleanup EXIT
go build -buildvcs=false -o "$lab/bard" ./cmd/bard
tar -xzf plugins/bard-otel-0.1.0.tgz -C "$lab" package/pi.js package/SKILL.md
cmp skills/bard/SKILL.md "$lab/package/SKILL.md"
cd "$lab"
export HOME=$lab
unset BARD_INVOCATION BARD_SESSION BARD_TRACEPARENT DSH_BARD_TRACEPARENT DSH_BARD_INVOCATION BARD_SOCKET BARD_OTLP_PORT BARD_SOURCE_CONTEXTS BARD_WEB_ENABLED
sh "$root/scripts/demo.sh" 2>cert.log
cd .demo
sed 's/:1740/:2460/g' server.json >server.cfg
for node in alice bob; do
  port=24631
  [[ $node == alice ]] || port=24632
  mkdir "$node"
  sed 's/:1740/:2460/g' "$node.json" | jq --arg dir "$PWD/$node" --arg port "$port" '
    .sessions={} | .syncSeconds=1 | .otlpListen=("127.0.0.1:"+$port) |
    .autoPublish={pi:{path:$dir,native:true,readers:(if .publisher=="alice" then ["bob"] else [] end)}}' >"$node.cfg"
done
start() {
  ../bard "$@" >>services.log 2>&1 &
  pids+=("$!")
}
sed 's/:1740/:2460/g' archive.json >store.cfg
start store store.cfg
start server server.cfg
for node in alice bob; do start --socket "$node.sock" daemon "$node.cfg"; done
sleep 1
for pid in "${pids[@]}"; do kill -0 "$pid" || { tail -15 services.log; exit 1; }; done
node "$root/samples/blind-review.mjs" "$@"
