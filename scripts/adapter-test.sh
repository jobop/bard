#!/usr/bin/env bash
# Exercise a fourth integration in an isolated source tree. No agent account is needed.
set -euo pipefail
cd "$(dirname "$0")/.."
root=$PWD
lab=$(mktemp -d)
pid=
cleanup() {
  if [[ -n $pid ]]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" || true
  fi
  rm -rf "$lab"
}
trap cleanup EXIT
cp -R cmd internal skills go.mod go.sum "$lab/"
mkdir "$lab/plugins" "$lab/sdk"
cp -R sdk/mysqlconn "$lab/sdk/"
cp plugins/*.{js,go,json} "$lab/plugins/"
ln -s "$root/plugins/node_modules" "$lab/plugins/node_modules"
cd "$lab"
cat >internal/harness/exampleagent.json <<'JSON'
{
  "name":"exampleagent","executable":"demo-harness","flag":"demo-dir",
  "config":{"env":"FIXTURE_CONFIG","base":".test-agent"},
  "source":{"env":"FIXTURE_DATA","base":".test-data","path":"runs"},
  "plugin":"hooks/start.mjs","skill":"instructions/bard/SKILL.md"
}
JSON
cat >internal/harness/exampleagent.go <<'GO'
package harness

import (
 "encoding/json"
 "path/filepath"
)

func init() {
 register("exampleagent", Adapter{
  Format: "native-jsonl", Native: nativeLines,
  Store: DirectoryStore{Match: func(path, id string) bool {return filepath.Base(path) == id+".events"},
  Verify: func(raw []byte, id string) bool {
   var item struct{ Run string }
   return json.Unmarshal(raw, &item)==nil && item.Run == id
  }},
  Parse: func(raw []byte, add emit) error {
   var item struct{ Note string }
   if err:=json.Unmarshal(raw,&item); err!=nil{return err}
   add("user", item.Note)
   return nil
  },
 })
}
GO
cat >plugins/exampleagent.js <<'JS'
import { setup } from './sdk.js'
const hook = setup('exampleagent')
hook.open('abc')
await hook.flush()
JS
export npm_config_cache="$lab/npm"
(cd plugins && npm run bundle)
go build -buildvcs=false -o bard ./cmd/bard
export HOME="$lab/home" FIXTURE_CONFIG="$lab/config" FIXTURE_DATA="$lab/data"
export XDG_CONFIG_HOME="$HOME/.config" XDG_DATA_HOME="$HOME/.local/share"
export DSH_HOME="$HOME/.dsh" PI_CODING_AGENT_DIR="$HOME/.pi/agent"
unset BARD_SOCKET BARD_OTLP_PORT BARD_TRACEPARENT DSH_BARD_TRACEPARENT BARD_SOURCE_CONTEXTS
mkdir -p "$HOME/bin" "$FIXTURE_DATA/runs"
export PATH="$HOME/bin:$PATH"
printf '#!/bin/sh\nexit 1\n' > "$HOME/bin/demo-harness"
chmod 700 "$HOME/bin/demo-harness"
echo '{"run":"abc","note":"adapter-proof","private":"not-for-export"}' > "$FIXTURE_DATA/runs/abc.events"
./bard doctor | grep '^exampleagent: install '
./bard daemon --auto-install >daemon.log 2>&1 & pid=$!
for _ in {1..100}; do
  if ./bard topology >/dev/null 2>&1; then break; fi
  sleep .1
done
./bard doctor | grep '^exampleagent: ready '
cmp skills/bard/SKILL.md "$FIXTURE_CONFIG/instructions/bard/SKILL.md"
node "$FIXTURE_CONFIG/hooks/start.mjs"
for _ in {1..100}; do
  id=$(./bard topology | jq -r '.sessions // {} | to_entries[] | select(.value.harness=="exampleagent" and .value.readable) | .key')
  if [[ -n "$id" ]]; then break; fi
  sleep .1
done
file=$(./bard fetch "$id" | jq -er .path)
grep -q adapter-proof "$file"
if grep -q not-for-export "$file"; then exit 1; fi
./bard uninstall exampleagent
test ! -e "$FIXTURE_CONFIG/hooks/start.mjs"
test ! -e "$FIXTURE_CONFIG/instructions/bard/SKILL.md"
echo "Fourth adapter passed detection, setup, event binding, discovery, filtered fetch and uninstall."
