#!/usr/bin/env bash
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
dir=samples/dev-squad
# Planning and replay require only the Python standard library.
case "${1:-}" in
  --plan|--report|--report=*|--help|-h) exec python3 "$dir/run.py" "$@" ;;
esac
venv=.bard-squad/venv
if ! python3 -c 'from importlib.metadata import version; import httpx; assert version("e2b")=="2.68.0"' 2>/dev/null; then
  if [[ ! -x "$venv/bin/python" ]]; then
    python3 -m venv "$venv"
  fi
  env -u GH_TOKEN -u GITHUB_TOKEN -u E2B_API_KEY -u SILICONFLOW_API_KEY "$venv/bin/python" -m pip install -q -r "$dir/requirements.txt"
  exec "$venv/bin/python" "$dir/run.py" "$@"
fi
exec python3 "$dir/run.py" "$@"
