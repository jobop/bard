"""A Python dispatcher and TypeScript worker on independent local Daemons."""
import json
from pathlib import Path
import subprocess
import sys
import time

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parents[1] / 'sdk/python'))
from bard_sdk import Bard


def wait(action):
    end = time.monotonic() + 18
    last = None
    while time.monotonic() < end:
        try:
            last = action()
            if last:
                return last
        except RuntimeError as exc:
            last = exc
        time.sleep(.2)
    raise AssertionError(f'timeout: {last}')


def run(binary, caller, worker, replica, stop_worker):
    host = Bard('x-coordinator', binary=binary, socket=caller)
    reader = Bard('x-review', binary=binary, socket=caller)
    root = host.open('root')
    task = host.dispatch('root', root)
    result = subprocess.run(['node', '--experimental-strip-types', HERE / 'worker-host.mjs'],
                            input=json.dumps(dict(binary=str(binary), socket=str(worker), headers=task['headers'])),
                            capture_output=True, text=True, timeout=25)
    if result.returncode:
        raise AssertionError(result.stderr)
    pub = json.loads(result.stdout)
    assert pub['session'] == 'team/job'
    parallel = reader.open('parallel', host.dispatch('root', root)['headers'])
    receipt = host.receive('root', task)
    assert host.receive('root', task) == receipt
    review = reader.open('review', host.dispatch('root', root)['headers'])

    def visible(activation):
        view = reader.upstream(activation)
        return 'team/job' in (view.get('sessions') or {})

    wait(lambda: visible(review))
    stop_worker()
    assert not visible(parallel)
    try:
        reader.fetch(parallel, pub['session'])
    except RuntimeError:
        pass
    else:
        raise AssertionError('parallel sibling could fetch worker data')
    fetched = reader.fetch(review, pub['session'])
    assert json.loads(Path(fetched['path']).read_bytes()) == {'alias': 'job', 'answer': 42}
    # New trace, explicit receipt link. The worker has already exited.
    next_root = host.open('root')
    resumed = reader.open('resume', host.dispatch('root', next_root, after=receipt['span'])['headers'])
    wait(lambda: visible(resumed))
    other = Bard('x-worker', binary=binary, socket=replica)
    repeated = other.publish('job', 2, {'alias': 'job', 'answer': 42})
    assert repeated['meta']['expires_at'] == pub['meta']['expires_at']
    for revision in (1, 2):
        try:
            other.publish('job', revision, {'answer': -1})
        except RuntimeError as exc:
            assert '409' in str(exc), exc
        else:
            raise AssertionError(f'conflicting revision {revision} accepted')
    other.publish('job', 3, {'answer': 43})
    wait(lambda: json.loads(Path(reader.fetch(review, pub['session'])['path']).read_bytes()) == {'answer': 43})
    print('SDK: Python + TypeScript, plugin, HB, explicit link, stale and conflicting writes passed')
