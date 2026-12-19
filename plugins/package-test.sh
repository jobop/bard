#!/usr/bin/env bash
# Exercise the shipped package without a registry, credentials or a real home.
set -euo pipefail
cd "$(dirname "$0")"
lab=$(mktemp -d)
trap 'rm -rf "$lab"' EXIT
go build -o "$lab/bard" ../cmd/bard
export HOME="$lab/home" npm_config_cache="$lab/npm" npm_config_offline=true
export XDG_CONFIG_HOME="$lab/config" DSH_HOME="$lab/dsh" PI_CODING_AGENT_DIR="$lab/pi"
mkdir -p "$HOME" "$DSH_HOME/profiles/headless"
archive=./bard-otel-0.1.0.tgz
tar -xOf "$archive" package/sdk.js | cmp dist/sdk.js -
setup() { "$lab/bard" install "$@"; }
patch="$DSH_HOME/profiles/headless/cordis.patch.yml"
printf '# Keep custom settings\n- id: agent-default-model\n  config:\n    model: custom\n' > "$patch"
cp "$patch" "$lab/original"
for target in pi opencode dsh; do
  setup "$target"
  setup "$target"
done
cmp "$lab/original" "$patch.before-bard"
grep -q 'model: custom' "$patch"
test "$(grep -c 'id: bard-otel' "$patch")" = 1
for dir in "$PI_CODING_AGENT_DIR" "$XDG_CONFIG_HOME/opencode" "$DSH_HOME"; do
  cmp ../skills/bard/SKILL.md "$dir/skills/bard/SKILL.md"
done
for pair in "pi.js:$PI_CODING_AGENT_DIR/extensions/bard.js" \
  "opencode.js:$XDG_CONFIG_HOME/opencode/plugins/bard.js" \
  "dsh.js:$DSH_HOME/profiles/headless/node_modules/bard-otel/dsh.js"; do
  cmp "dist/${pair%%:*}" "${pair#*:}"
done
setup dsh --profile tui
test -s "$DSH_HOME/profiles/tui/node_modules/bard-otel/dsh.js"
echo 'custom' > "$PI_CODING_AGENT_DIR/extensions/bard.js"
if setup pi; then exit 1; fi
grep -qx custom "$PI_CODING_AGENT_DIR/extensions/bard.js"
echo '[invalid' > "$patch"
if setup dsh; then exit 1; fi
grep -Fxq '[invalid' "$patch"
if setup dsh --profile ../escape; then exit 1; fi
echo 'Packaged plugins, skills, dsh profile and conflict checks passed.'
