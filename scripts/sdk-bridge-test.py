"""Exercise the non-AF_UNIX runtime bridge even on Unix CI workers."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import time

root = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(root / 'sdk/python'))
from bard_sdk import Bard

binary = str(Path(sys.argv[1]).resolve())
with tempfile.TemporaryDirectory() as tmp:
    path = str(Path(tmp) / 'b')
    daemon = subprocess.Popen([binary, '--socket', path, 'daemon', '--no-install'])
    try:
        for _ in range(150):
            if Path(path).exists():
                break
            time.sleep(.05)
        client = Bard(socket=path, binary=binary)
        def request(op):
            return client._exchange(json.dumps(dict(op=op, harness='x-app', alias='bridge')).encode())
        try:
            assert request('open')['session']
            proc = client._bridge
            try:
                request('invalid')
            except RuntimeError as err:
                assert 'unknown SDK operation' in str(err)
            else:
                raise AssertionError('invalid request succeeded')
            assert request('open')['session'] and proc is client._bridge
        finally:
            client.close()
        subprocess.run(['node', '--experimental-strip-types', '--input-type=module', '-e', """
import assert from 'node:assert/strict'
import {Bard} from './sdk/typescript/index.ts'
const b = new Bard()
const send = op => b.exchange(JSON.stringify({op,harness:'x-app',alias:'node'}),process.argv[1],process.argv[2],5000)
try {
  assert.ok((await send('open')).session)
  const proc = b.bridge
  await assert.rejects(send('invalid'), /unknown SDK operation/)
  const results = await Promise.all([send('open'),send('open')])
  assert.ok(results.every(r => r.session))
  assert.equal(proc,b.bridge)
} finally { b.close() }
""", binary, path], cwd=root, check=True, timeout=20)
    finally:
        daemon.terminate()
        daemon.wait(timeout=10)
print('SDK bridge process reuse and error isolation passed')
