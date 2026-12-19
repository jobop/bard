"""Scoped calls must not cancel or repeat business operations."""
import sys
import tempfile
from pathlib import Path
from concurrent.futures import ThreadPoolExecutor

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'sdk/python'))
from bard_sdk import Bard

def fail(*args, **kwargs):
    raise TimeoutError('offline')

for phase in ('open', 'finish', 'publish'):
    errors = []
    client = Bard(on_error=lambda op, exc: errors.append(op))
    client.open = lambda *args: {'session': 'p/plan'}
    client.finish = lambda *args: None
    setattr(client, phase, fail)
    ran = []
    with client.session('plan') as s:
        ran.append(True)
        if phase != 'finish':
            assert s.publish({}) is None
        if phase == 'open':
            assert s.active is None and s.dispatch() is None
    assert ran == [True] and errors == [phase] and isinstance(s.error, TimeoutError)

client.strict = True
client.finish = fail
try:
    with client.session('plan'):
        raise KeyError('business')
except KeyError:
    pass
else:
    raise AssertionError('lost application error')
client.open = fail
try:
    with client.session('plan'):
        raise AssertionError('strict mode ran application')
except TimeoutError:
    pass

numbers = []
client.open = lambda *args: {}
client.finish = lambda *args: None
client.publish = lambda alias, rev, data: numbers.append(rev)
with client.session('plan') as scope, ThreadPoolExecutor(8) as pool:
    list(pool.map(scope.publish, range(100)))
assert len(numbers) == 100 and sorted(set(numbers)) == numbers
print('Python scoped failure, strict mode and concurrent revision checks passed')
