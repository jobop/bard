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
export GORACE="atexit_sleep_ms=0 halt_on_error=1"
if [ -n "${BARD_TEST_S3:-}" ]; then
  jq --arg endpoint "$BARD_TEST_S3" '.storage={type:"s3",endpoint:$endpoint,insecure:true,region:"us-east-1",bucket:"bard-test"}' archive.json > s3.json
  mv s3.json archive.json
fi
start(){
 ../bard "$1" "$1.json" & pid=$!
 pids="$pids $pid"
}
start server
srv=$pid
start archive
store=$pid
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
version=$(../bard --socket alice.sock upload alice/fix | jq -er '.meta.version')
../bard --socket alice.sock upload alice/review
if grep -q staging catalog.json; then exit 1; fi
poll '.sessions["alice/fix"].retrieval=="http"'
kill "$alice" "$srv" "$bob"
wait "$alice"; wait "$srv"; wait "$bob"
pids="$store"
if [ -n "${BARD_TEST_S3:-}" ]; then
 kill "$store"; wait "$store"; pids=""
 start archive
fi
start server
../bard daemon bob.json & bob=$!
pids="$pids $bob"
poll '.sessions["alice/fix"].retrieval=="http"'
../bard read alice/fix --version "$version" --start 1 | jq -e '.records[0].text=="Check staging config"'
if ../bard read alice/fix --version wrong; then exit 1; fi
status=$(curl --silent --noproxy '*' --resolve archive.demo.bard:17403:127.0.0.1 --cacert ca.pem --cert bob.demo.pem --key bob.demo.key -o /dev/null -w '%{http_code}' -d '{"Session":"alice/review","Version":"wrong","Size":1}' https://archive.demo.bard:17403/v1/read)
test "$status" = 403
echo "Archive recovery and permissions passed"
