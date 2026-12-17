"""Offline end-to-end SDK exercise. No SDK has HTTP credentials or a Store URL."""
from contextlib import ExitStack
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tempfile

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'samples/sdk'))
from team import Bard, run, wait
from distributed import exercise
from takeover import takeover
import time


def address():
    with socket.socket() as listener:
        listener.bind(('127.0.0.1', 0))
        return f'127.0.0.1:{listener.getsockname()[1]}'


def stop(child):
    if child.poll() is None:
        child.kill()
        child.wait(timeout=5)


binary = Path(sys.argv[1]).resolve(strict=True)
with tempfile.TemporaryDirectory(prefix='bard-sdk-') as tmp, ExitStack() as stack:
    base = Path(tmp)
    registry, store = address(), address()

    def start(*args):
        child = subprocess.Popen([binary, *args], cwd=base)
        stack.callback(stop, child)
        return child

    store_config = base / "store.json"
    store_config.write_text(json.dumps(dict(listen=store, auth={"mode": "none"},
                                             storage=dict(type="file", path="store"))))
    start("store", store_config)
    config = base / 'registry.json'
    config.write_text(json.dumps(dict(listen=registry, auth={'mode': 'none'}, archives={'default': store},
                                      callTTLSeconds=10, sessionTTLSeconds=20)))
    start('server', config)

    def launch(name, publisher, sources=None):
        path = base / name
        config = dict(auth=dict(mode='none'), server=registry, publisher=publisher, syncSeconds=1,
                      storage=dict(type='http', endpoint=store))
        if sources:
            config["autoPublish"] = sources
        config_path = base / (name + '.json')
        config_path.write_text(json.dumps(config))
        child = start('--socket', path, 'daemon', config_path, '--no-install')

        def ready():
            assert child.poll() is None
            proc = subprocess.run([binary, '--socket', path, 'topology'], capture_output=True, timeout=5)
            return not proc.returncode and not json.loads(proc.stdout)['stale']
        wait(ready)
        return path, child

    caller, caller_proc = launch('caller', 'host')
    worker, proc = launch('worker', 'team')
    replica, _ = launch('replica', 'team')
    run(binary, caller, worker, replica, lambda: stop(proc))

    exercise(binary, caller, replica, launch, stop, base)
    takeover(binary, launch, stop, replica)
    adapter = Bard("x-embedded", binary=binary, socket=caller)
    adapter.install("runtime_source", Bard("x-consumer", binary=binary, socket=replica))

    if os.environ.get("BARD_TEST_KAFKA"):
        from transports import exercise_transports
        exercise_transports(binary, caller, replica, os.environ["BARD_TEST_KAFKA"])

    # A fresh call expires before the SDK's published bytes.
    source = Bard('x-owner', binary=binary, socket=caller)
    consumer = Bard('x-worker', binary=binary, socket=replica)
    root = source.open('plan')
    task = source.dispatch('plan', root)
    child = consumer.open('check', task['headers'])
    published = source.publish('plan', 1, {'scope': 'keep'})
    sid = published['session']
    # A second session will be used again shortly before its first deadline.
    prior = source.open('returning')
    old_call = consumer.open('again', source.dispatch('returning', prior)['headers'])
    first = source.publish('returning', 1, {'proof': 42})
    reused_id = first['session']
    wait(lambda: consumer.fetch(old_call, reused_id))

    def cli(*args):
        return subprocess.run([binary, '--socket', replica, *args], capture_output=True, timeout=6)

    def topology():
        return json.loads(cli('topology').stdout)

    view = wait(lambda: (g if child['invocation'] in (g := topology()).get('calls', {}) and
                        g['sessions'].get(sid, {}).get('readable') else None))
    assert view['call_ttl_seconds'] == 10 and view['session_ttl_seconds'] == 20
    call_end = view['calls'][child['invocation']]['expires_at']
    end = published['meta']['expires_at']
    assert call_end < end
    cached = Path(consumer.fetch(child, sid)['path'])
    time.sleep(max(0, call_end + .2 - time.time()))
    wait(lambda: child['invocation'] not in topology().get('calls', {}))
    assert json.loads(cli('fetch', sid).stdout)['cached']
    # Without an active call, the related subscription no longer includes this
    # foreign record. An authorized explicit lookup can still resolve it.
    # The local deadline can precede the next subscription sync.
    try:
        consumer.fetch(child, sid)
    except RuntimeError:
        pass
    else:
        raise AssertionError("expired invocation allowed a scoped fetch")
    wait(lambda: sid not in (topology().get('sessions') or {}))
    assert json.loads(cli('topology','--session',sid).stdout)['sessions'][sid]['expires_at'] == end
    first_end = first['meta']['expires_at']
    time.sleep(max(0, first_end - 5 - time.time()))
    current = source.open('returning')
    new_call = consumer.open('again', source.dispatch('returning', current)['headers'])
    second = source.publish('returning', 2, {'proof': 42})
    new_end = second['meta']['expires_at']
    assert new_end > first_end
    wait(lambda: (consumer.upstream(new_call).get('sessions') or {}).get(reused_id, {}).get('expires_at') == new_end)
    stop(caller_proc)
    time.sleep(max(0, max(end, first_end) + .2 - time.time()))
    assert cli('fetch', sid).returncode != 0
    assert not cached.exists()
    assert sid not in (json.loads(cli('topology','--session',sid).stdout).get('sessions') or {})
    assert old_call['invocation'] not in topology().get('calls', {})
    assert json.loads(Path(consumer.fetch(new_call, reused_id)['path']).read_bytes()) == {'proof': 42}
    print('TTL: a new publication survived the old deadline and publisher exit')
    print('TTL: invocation expired first, independent fetch kept deadline, lazy cache removal passed')
