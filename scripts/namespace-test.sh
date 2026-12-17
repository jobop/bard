#!/usr/bin/env bash
# Run inside scripts/s3-test.py. Two workspaces deliberately reuse every ID.
set -euo pipefail
: "${BARD_TEST_S3:?run python scripts/s3-test.py}"
umask 077
tmp=$(mktemp -d)
stop() {
  jobs -pr | xargs -r kill || true
  wait || true
}
trap 'stop; rm -rf "$tmp"' EXIT
go build -buildvcs=false -o "$tmp/bard" ./cmd/bard
cd "$tmp"
unset BARD_INVOCATION BARD_SESSION BARD_TRACEPARENT BARD_SOCKET BARD_BAGGAGE
address=127.0.0.1:28531
jq -n --arg addr "$address" '{auth:{mode:"none"},listen:$addr,catalog:"catalog.json",archives:{default:"s3",red:"s3"}}' >server.json
poll() {
  local socket=$1 condition=$2
  for _ in {1..100}; do
    if ./bard --socket "$socket" topology 2>/dev/null | jq -e "$condition" >/dev/null; then return; fi
    sleep .1
  done
  echo "Timeout waiting for $socket $condition" >&2
  exit 1
}

./bard server server.json &
for space in default red; do
  printf '{"type":"user/message","data":{"role":"user","content":"%s"}}\n' "$space" >"$space.jsonl"
  jq -n --arg space "$space" --arg server "$address" --arg endpoint "$BARD_TEST_S3" '
    {auth:{mode:"none"},publisher:"alice",server:$server,syncSeconds:1,
     storage:{type:"s3",endpoint:$endpoint,insecure:true,region:"us-east-1",bucket:"bard-test"},
     sessions:{work:{harness:"dsh",native:true,path:($space+".jsonl")}}}
    | if $space=="default" then . else .namespace=$space end' >"$space.json"
  ./bard --socket "$space.sock" daemon "$space.json" --no-install &
done
for space in default red; do
  poll "$space.sock" '.sessions["alice/work"].readable'
  ./bard --socket "$space.sock" upload alice/work | jq -er '.meta.version' >"$space.version"
done
stop

# No live publisher or previous consumer state. Reuse one reader socket and cache.
./bard server server.json &
for space in red default red; do
  jq '.publisher="bob" | .subscriptionMode="full" | del(.sessions)' "$space.json" >reader.json
  ./bard --socket reader.sock daemon reader.json --no-install &
  reader=$!
  poll reader.sock ".stale==false and .sessions[\"alice/work\"].version==\"$(cat "$space.version")\""
  path=$(./bard --socket reader.sock fetch alice/work | jq -er .path)
  cmp "$path" "$space.jsonl"
  other=red
  if [[ $space == red ]]; then other=default; fi
  if ./bard --socket reader.sock fetch alice/work --version "$(cat "$other.version")" >rejected 2>&1; then
    echo "Accepted the other namespace's digest" >&2
    exit 1
  fi
  kill "$reader"
  wait "$reader"
done
echo 'Namespace isolation passed across registry restart, shared S3 and reader cache reuse'
