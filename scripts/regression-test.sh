#!/usr/bin/env bash
# Run from a checkout with the plugin dependencies installed (cd plugins && npm ci).
# Keep the fixed-port suites serial and use disposable, local services only.
set -euo pipefail
cd "$(dirname "$0")/.."
if (( $# > 1 )) || [[ $# == 1 && $1 != --mysql ]]; then
  echo "usage: bash scripts/regression-test.sh [--mysql]" >&2
  exit 2
fi
unset BARD_TEST_S3 BARD_WEB_ENABLED BARD_SOCKET BARD_INVOCATION BARD_TRACEPARENT BARD_SOURCE_CONTEXTS
go vet ./...
go test -race -shuffle=on -count=2 ./...
(cd plugins && npm test && npm run test:package)
node --test samples/*.test.mjs
node --experimental-strip-types scripts/sdk-simplified-test.mjs
node --experimental-strip-types --test scripts/sdk-*-view-test.mjs
python3 -B scripts/sdk-scope-test.py
(
  sdk_lab=$(mktemp -d)
  trap 'rm -rf "$sdk_lab"' EXIT
  go build -o "$sdk_lab/bard" ./cmd/bard
  python3 -B scripts/sdk-bridge-test.py "$sdk_lab/bard"
  python3 -B scripts/sdk-test.py "$sdk_lab/bard"
  python3 -B scripts/sdk-direct-test.py "$sdk_lab/bard"
  for scheme in http https; do
    python3 -B scripts/sdk-direct-test.py "$sdk_lab/bard" --gateway "$scheme"
  done
  python3 -B scripts/store-auth-test.py "$sdk_lab/bard"
  go build -o "$sdk_lab/custom-store" ./samples/sdk/custom-store
  python3 -B scripts/store-auth-test.py "$sdk_lab/bard" "$sdk_lab/custom-store"
)
for suite in adapter-test integration archive-test discovery-test automatic-test recovery-test retention-test memory-test; do
  echo "Running $suite"
  bash "scripts/$suite.sh"
done
bash scripts/memory-test.sh --baggage
python3 -B scripts/memory_effects_test.py
python3 -B scripts/live_e2e_test.py
EFFECTS="select combine amend review parallel restricted complete unpublished moved shared" bash scripts/memory-test.sh --effects
bash samples/trusted.sh --local
bash samples/trusted.sh --hitl
bash samples/trusted.sh
bash samples/run.sh
bash samples/run.sh --isolation
SESSIONS=300 bash scripts/daemon-load.sh
if [[ ${1:-} == --mysql ]]; then
  bash scripts/mysql-tcp-test.sh
  bash scripts/cluster-test.sh --sdk-direct
  BARD_TEST_LONG_OUTAGE=1 BARD_TEST_COMPACT=0 bash scripts/cluster-test.sh
  BARD_TEST_COMPACT=1 bash scripts/cluster-test.sh
  bash scripts/server-load.sh --chaos
fi
echo "Bard regression suite passed"
