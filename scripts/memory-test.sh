#!/usr/bin/env bash
# Run --live only in a disposable sandbox. Pi has shell access.
# Each trial gets a new registry, topology, consumer cache, and native Pi session.
set -euo pipefail
umask 077
export PYTHONDONTWRITEBYTECODE=1
cd "$(dirname "$0")/.."
root=$PWD
effects=0
if [[ ${1:-} == --effects ]]; then
  effects=1
  shift
fi
paired=0
if [[ ${1:-} == --baggage ]]; then
  paired=1
  shift
fi
live=0
if [[ ${1:-} == --live ]]; then
  live=1
  : "${BARD_TEST_MODEL_URL:?Set a trusted loopback gateway}"
  : "${BARD_TEST_MODEL:?Set a real model ID}"
  [[ $BARD_TEST_MODEL_URL =~ ^http://127\.0\.0\.1:[0-9]+(/[a-zA-Z0-9_-]+)*/v1$ ]]
  command -v pi >/dev/null
  shift
fi
[[ $# == 0 && $((effects+paired)) -le 1 ]]
rounds=${ROUNDS:-1}
[[ $rounds =~ ^[1-9][0-9]?$ ]]
lab=$(mktemp -d)
pids=()
stop() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  wait || true
  pids=()
}
trap 'stop; rm -rf "$lab"' EXIT
unset BARD_BAGGAGE DSH_BARD_BAGGAGE BARD_INVOCATION BARD_TRACEPARENT BARD_SESSION BARD_SOURCE_CONTEXTS DSH_BARD_INVOCATION DSH_BARD_TRACEPARENT BARD_SOCKET BARD_OTLP_PORT
go build -buildvcs=false -o "$lab/bard" ./cmd/bard
tar -xzf plugins/bard-otel-0.1.0.tgz -C "$lab" package/pi.js package/SKILL.md
cmp skills/bard/SKILL.md "$lab/package/SKILL.md"
cd "$lab"
seed=$(openssl rand -hex 32)
start() {
  "$lab/bard" "$@" >>services.log 2>&1 &
  pids+=("$!")
}
run_trial() {
  local mode=$1 round=$2 effect=${3:-}
  local trial
  trial=$(mktemp -d "$lab/XXXXXXXX")
  local sample=$seed
  if [[ $effect == moved || $effect == shared ]]; then sample="$seed-$round"; fi
  HOME="$trial/consumer"
  export HOME
  printf '%s\n' "$sample" | python3 "$root/scripts/memory-trial.py" generate "$effect"
  mkdir -p "$HOME/work"
  cd "$trial"
  sh "$root/scripts/demo.sh"
  source "$root/scripts/demo-readers.sh"
  cd .demo
  printf '%s\n' "$sample" | python3 "$root/scripts/memory-trial.py" configure "$mode" "$effect"
  start server server.cfg
  start store archive.cfg
  start --socket alice.sock daemon alice.cfg
  start --socket bob.sock daemon bob.cfg
  for i in {1..80}; do
    if [[ -S alice.sock && -S bob.sock ]] && "$lab/bard" --socket alice.sock topology >/dev/null 2>&1;then break;fi
    sleep .2
  done
  for pid in "${pids[@]}"; do kill -0 "$pid" || { tail services.log; exit 1; }; done
  if [[ $mode == paired ]]; then
    carrier=$(node "$root/plugins/large-fixture.js" 5 --baggage "$effect")
  else
    carrier=$(node "$root/plugins/large-fixture.js" 5)
  fi
  printf '%s\n' "$sample" | python3 "$root/scripts/memory-trial.py" run "$mode" "$round" "$carrier" "$live" "$effect"
  stop
  if [[ $mode == on ]]; then
    # Reuse the same socket, cached topology and snapshots with reads disabled.
    jq '.loadUpstream=false' bob.cfg > bob-private.cfg
    start --socket bob.sock daemon bob-private.cfg
    for i in {1..80}; do
      if "$lab/bard" --socket bob.sock upstream 2>/dev/null | jq -e '.upstream_status=="disabled"' >/dev/null; then break; fi
      sleep .1
    done
    snapshot=$(find bob.sock.cache -name '*.snapshot' -print -quit)
    [[ -s "$snapshot" ]]
    if "$lab/bard" --socket bob.sock fetch alice/s0 2>fetch.err; then exit 1; fi
    grep -q 'upstream loading disabled' fetch.err
    stop
  fi
  cd "$lab"
  rm -rf "$trial"
}
if ((effects)); then
  read -ra cases <<< "${EFFECTS:-select combine amend review parallel restricted complete unpublished}"
  ((${#cases[@]} > 0))
  for ((n=1;n<=rounds;n++));do
    for i in "${!cases[@]}";do
      mode=paired
      if [[ ${cases[i]} == unpublished ]]; then mode=unpublished; fi
      run_trial "$mode" "$n" "${cases[i]}"
    done
  done
  exit 0
fi
for ((n=1;n<=rounds;n++));do
  if ((paired)); then run_trial paired "$n"
  elif ((n%2)); then run_trial on "$n"; run_trial off "$n"
  else run_trial off "$n"; run_trial on "$n"; fi
done
if ((!paired)); then run_trial unpublished 1; fi
