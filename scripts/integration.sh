#!/bin/sh
set -eu
root=$PWD
tmp=$(mktemp -d)
go build -race -buildvcs=false -o "$tmp/bard" ./cmd/bard
cd "$tmp"
sh "$root/scripts/demo.sh"
cd .demo
# This fixture intentionally audits unrelated sessions without dispatching work.
jq '.subscriptionMode="full"' bob.json >audit.json
mv audit.json bob.json
jq '.sessions.fix.harnessVersion="0.3.0-rc.2"' alice.json > new.json
mv new.json alice.json
# Exercise a single line beyond common tool output and scanner limits.
jq -nc '{type:"tool/result",data:{text:("x"*300000)}}' >> dsh.jsonl
pids=""
cleanup(){
  for p in $pids; do kill "$p" 2>/dev/null || true; done
  wait
  rm -rf "$tmp"
}
trap cleanup EXIT
export BARD_SOCKET=$PWD/bob.sock BARD_SESSION=bob/check
export GORACE="atexit_sleep_ms=0 halt_on_error=1"
# An mTLS daemon must fail closed before registering in the wrong namespace.
jq '.namespace="other"' alice.json > mismatch.json
if timeout 5 ../bard --socket mismatch.sock daemon mismatch.json --no-install > mismatch.log 2>&1; then exit 1; fi
grep -Fq 'certificate must identify alice.other.bard' mismatch.log
../bard server server.json & srv=$!
../bard store archive.json & store=$!
pids="$srv $store"
../bard --socket alice.sock daemon alice.json & alice=$!
pids="$pids $alice"
../bard daemon bob.json & bob=$!
pids="$pids $bob"
poll(){
  for i in $(seq 1 60); do
    if ../bard topology 2>/dev/null | jq -e "$1" >/dev/null; then return; fi
    sleep 0.2
  done
  exit 1
}
poll '.sessions["alice/fix"].readable and (.sessions["alice/review"].readable==false)'
../bard topology | jq -e '.sessions["alice/fix"].harness=="dsh" and .sessions["alice/review"].harness=="opencode"'
../bard local | jq -e '.["bob/check"].harness=="pi"'
deny=$(../bard topology | jq -r '.sessions["alice/review"].version')
if ../bard fetch alice/review --version "$deny"; then exit 1; fi
file=$(../bard fetch alice/fix | jq -er 'select(.harness=="dsh" and .provider==.harness and .harnessVersion=="0.3.0-rc.2" and .format=="native-jsonl" and .cached==false) | .path')
cmp "$file" dsh.jsonl
../bard fetch alice/fix | jq -e '.cached==true'
printf 'damaged' > "$file"
../bard fetch alice/fix | jq -e '.cached==false'
cmp "$file" dsh.jsonl
# Once a consumer has a digest, a later delivery must not rewrite its evidence.
cp dsh.jsonl old.jsonl
h1=$(sha256sum old.jsonl | cut -d' ' -f1)
pinned=$(../bard fetch alice/fix --version "$h1" | jq -er '.path')
test "$file" != "$pinned"
../bard fetch alice/fix --version "$h1" | jq -e '.cached==true'
cmp "$pinned" old.jsonl
echo '{"type":"user/message","data":{"content":"more"}}' >> dsh.jsonl
poll '.sessions["alice/fix"].count==4'
kill "$srv"
wait "$srv"
pids="$store $alice $bob"
poll '.stale==true'
cmp "$file" old.jsonl
new=$(../bard fetch alice/fix | jq -er '.path')
cmp "$new" dsh.jsonl
test "$new" = "$file"
test "$(find bob.sock.cache -type f | wc -l)" -eq 2
h2=$(sha256sum dsh.jsonl | cut -d' ' -f1)
second=$(../bard fetch alice/fix --version "$h2" | jq -er '.path')
cmp "$second" dsh.jsonl
cmp "$pinned" old.jsonl
../bard fetch alice/fix | jq -e '.cached==true'
if ../bard fetch alice/fix --version "$(sha256sum old.jsonl | cut -d' ' -f1)"; then exit 1; fi
cmp "$file" dsh.jsonl
../bard server server.json & srv=$!
pids="$pids $srv"
poll '.stale==false and .sessions["alice/fix"].count==4'
echo "Session Store read, automatic refresh, stale cache and recovery passed"
