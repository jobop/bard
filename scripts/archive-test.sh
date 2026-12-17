#!/bin/sh
set -eu
root=$PWD
tmp=$(mktemp -d)
go build -race -buildvcs=false -o "$tmp/bard" ./cmd/bard
cd "$tmp"
pids=""
cleanup(){
  for p in $pids; do kill "$p" 2>/dev/null || true; done
  wait
  rm -rf "$tmp"
}
trap cleanup EXIT
sh "$root/scripts/demo.sh"
cd .demo
# This fixture intentionally audits unrelated sessions without dispatching work.
jq '.subscriptionMode="full"' bob.json >audit.json
mv audit.json bob.json
export GORACE="atexit_sleep_ms=0 halt_on_error=1"
method=http
if [ "${1:-}" = "--direct-s3" ]; then
  . "$root/scripts/direct-s3-fixture.sh"
else
  # Mix typed and legacy HTTP configuration to check interoperability.
  jq '.storage={type:"http",endpoint:.archive} | del(.archive)' alice.json > http.json
  mv http.json alice.json
fi
if [ -n "${BARD_TEST_S3:-}" ] && [ "$method" = http ]; then
  jq --arg endpoint "$BARD_TEST_S3" '.storage={type:"s3",endpoint:$endpoint,insecure:true,region:"us-east-1",bucket:"bard-test"}' archive.json > s3.json
  mv s3.json archive.json
fi
start(){
 ../bard "$1" "$1.json" & pid=$!
 pids="$pids $pid"
}
start server
srv=$pid
store=""
if [ "$method" = http ]; then
 start archive
 store=$pid
fi
../bard --socket alice.sock daemon alice.json & alice=$!
pids="$pids $alice"
export BARD_SOCKET=$PWD/bob.sock
../bard daemon bob.json & bob=$!
pids="$pids $bob"
poll(){
 for i in $(seq 1 90); do
   if ../bard topology 2>/dev/null | jq -e "$1" >/dev/null; then return; fi
   sleep 0.2
 done
 exit 1
}
poll '.sessions["alice/fix"].retrieval=="daemon"'
poll '.max_session_upload_bytes==1048576'
version=$(../bard --socket alice.sock upload alice/fix | jq -er '.meta.version')
../bard --socket alice.sock finalize alice/review --snapshot-only | jq -e .confirmed
if grep -q staging catalog.json; then exit 1; fi
poll ".sessions[\"alice/fix\"].retrieval==\"$method\""
# A failed upload must not replace the previous archive object.
cp dsh.jsonl original.jsonl
jq -nc '{type:"tool/result",data:{text:("x"*1048576)}}' >> dsh.jsonl
if ../bard --socket alice.sock upload alice/fix 2> rejected; then exit 1; fi
grep -q 'server upload limit of 1048576 bytes' rejected
kill "$alice" "$srv" "$bob"
wait "$alice"; wait "$srv"; wait "$bob"
pids="$store"
if [ -n "${BARD_TEST_S3:-}" ] && [ "$method" = http ]; then
 kill "$store"; wait "$store"; pids=""
 start archive
fi
start server
../bard daemon bob.json & bob=$!
pids="$pids $bob"
poll ".sessions[\"alice/fix\"].retrieval==\"$method\""
file=$(../bard fetch alice/fix --version "$version" | jq -er '.path')
cmp "$file" original.jsonl
../bard fetch alice/fix | jq -e '.harness=="dsh" and .cached==true'
if ../bard fetch alice/fix --version wrong; then exit 1; fi
if ../bard fetch alice/review; then exit 1; fi
if [ "$method" = s3 ]; then
  ../bard topology | jq -e '.sessions["alice/fix"].address | startswith("s3:")'
  if grep -Fq "$BARD_TEST_S3" catalog.json || grep -Fq bard-test catalog.json; then exit 1; fi
  echo "Direct S3 archive recovery and permissions passed"
  exit 0
fi
status=$(curl --silent --noproxy '*' --resolve archive.demo.bard:17403:127.0.0.1 --cacert ca.pem --cert bob.demo.pem --key bob.demo.key -o /dev/null -w '%{http_code}' https://archive.demo.bard:17403/v2/sessions/alice/review)
test "$status" = 403
echo "Archive recovery and permissions passed"
