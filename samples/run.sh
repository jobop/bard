#!/usr/bin/env bash
# Run from any directory. One isolated registry and two independent daemons.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
root=$PWD
lab=$(mktemp -d)
pids=""
stop() {
  for pid in $pids; do kill "$pid" 2>/dev/null || true; done
  for pid in $pids; do wait "$pid" || true; done
  pids=""
}
cleanup() {
  stop
  if [[ -n ${store:-} ]];then kill "$store" 2>/dev/null || true; wait "$store" || true;fi
  rm -rf "$lab"
}
trap cleanup EXIT
export SAMPLE_LIVE=0
if [[ ${1:-} == --live || ${1:-} == --full ]];then
  mode=$1
  shift
  export SAMPLE_LIVE=1
  : "${BARD_TEST_MODEL_URL:?Set a trusted loopback model gateway URL}"
  : "${BARD_TEST_MODEL:?Set the gateway model ID}"
  [[ $BARD_TEST_MODEL_URL =~ ^http://127\.0\.0\.1:[0-9]+(/[a-zA-Z0-9_-]+)*/v1$ ]]
  command -v pi >/dev/null
  if [[ $mode == --full ]];then
    export SAMPLE_LIVE=full
    export SAMPLE_PI_BIN
    SAMPLE_PI_BIN=$(command -v pi)
  fi
  (cd plugins && node build.js)
fi
export SAMPLE_ISOLATION=0 SAMPLE_BUSINESS=0
if [[ ${1:-} == --business ]]; then
  [[ $SAMPLE_LIVE == full && $# == 1 ]]
  export SAMPLE_BUSINESS=1
  set -- --isolation
fi
if [[ ${1:-} == --isolation ]]; then
  [[ $# == 1 && $SAMPLE_LIVE != 1 ]]
  shift
  export SAMPLE_ISOLATION=1
fi
if [[ -n ${BARD_SAMPLE_BINARY:-} ]]; then
  install -Dm755 "$BARD_SAMPLE_BINARY" "$lab/bin/bard"
else
  go build -buildvcs=false -o "$lab/bin/bard" ./cmd/bard
fi
cd "$lab"
export PATH="$lab/bin:$PATH" HOME=$lab
unset BARD_TRACEPARENT DSH_BARD_TRACEPARENT BARD_INVOCATION DSH_BARD_INVOCATION BARD_SOURCE_CONTEXTS BARD_SESSION BARD_SOCKET
sh "$root/scripts/demo.sh" 2>cert.log || { cat cert.log;exit 1; }
cd .demo
run(){ node "$root/samples/runner.mjs" "$@"; }
run plan "$@"
start(){
  bard "$@" >>services.log 2>&1 &
  pids="$pids $!"
}
boot(){
  start server server.json
  for n in alice bob;do start --socket "$n.sock" daemon "$n.$1";done
  sleep .5
  for p in $store $pids;do kill -0 "$p" || { tail -20 services.log;exit 1; };done
}
bard archive archive.json >>services.log 2>&1 & store=$!
if [[ $SAMPLE_ISOLATION == 1 ]]; then
  node "$root/samples/watch-registry.mjs" >>services.log 2>&1 &
  pids="$pids $!"
fi
boot active
run exercise
stop
boot cold
run recovery
