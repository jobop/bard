#!/usr/bin/env bash
# Build and import the packaged bindings outside the source tree.
set -euo pipefail
cd "$(dirname "$0")/.."
repo=$PWD
out=$(mkdir -p "$1" && cd "$1" && pwd)
lab=$(mktemp -d)
trap 'rm -rf "$lab"' EXIT
mkdir "$lab/ts" "$lab/py" "$lab/consumer"
node plugins/sdk-build.js
cp -R sdk/typescript/{bundle,harness} "$lab/ts/"
cp sdk/typescript/{prepack.js,package.json,index.ts,direct.js,direct.d.ts,s3.js,resilience.js,lifecycle.js} "$lab/ts/"
cp sdk/python/{pyproject.toml,bard_sdk.py,bard_direct.py,bard_s3.py,bard_resilience.py,bard_lifecycle.py} "$lab/py/"
cp sdk/typescript/README.md "$lab/ts/README.md"
cp sdk/python/README.md "$lab/py/README.md"
if [[ -n ${2:-} ]]; then
  python3 -B scripts/sdk_release.py "$2" --stage "$lab"
fi
(cd "$lab/ts" && npm pack --pack-destination "$out")
python3 -m pip wheel --no-deps --no-build-isolation --wheel-dir "$out" "$lab/py"
cd "$lab/consumer"
npm install --ignore-scripts --no-audit --no-fund "$out"/jobop-bard-sdk-*.tgz
node --input-type=module <<'JS'
import {Bard, extractHeaders, kafkaHeaders} from '@jobop/bard-sdk'
import assert from 'node:assert/strict'
const headers = {traceparent: 'test'}
assert.deepEqual(extractHeaders(kafkaHeaders({headers})), headers)
for (const method of ['append', 'recover', 'publishPage', 'watch', 'install']) {
  assert.equal(typeof Bard.prototype[method], 'function')
}
JS
python3 -m pip install --no-deps --no-index --target "$lab/consumer" "$out"/bard_session_sdk-*.whl
python3 -B - <<'END'
from bard_sdk import Bard, extract_headers, kafka_headers
headers = {"traceparent":"test"}
assert extract_headers(kafka_headers({"headers":headers})) == headers
for method in ('append', 'recover', 'publish_page', 'watch', 'install'):
    assert callable(getattr(Bard, method))
END
if [[ -n ${BARD_TEST_SDK_DOCS:-} ]]; then
  python3 -B "$repo/scripts/sdk-direct-test.py" "$repo/bard" --installed
  PATH="$repo:$PATH" python3 -B "$repo/scripts/sdk-doc-test.py" "$lab/py/README.md"
fi
if [[ -n ${BARD_TEST_SDK_S3:-} ]]; then
  npm install --no-audit --no-fund --ignore-scripts @aws-sdk/client-s3@3.1192.0
  python3 -B "$repo/scripts/s3-test.py" --sdk-only --installed
fi
