# Bard Python SDK

Python 3.9+. [Direct integration](https://github.com/jobop/bard/blob/main/sdk/direct.md#direct-integration) needs only the SDK on the application host. Specify `server` and a write `store` (HTTP or S3). Omit both to use a local daemon with the matching [Bard executable](https://github.com/jobop/bard/releases) on PATH.

Direct clients default to `x-app` and a per-client publisher. Set `publisher` explicitly for authenticated HTTP Stores, persistent outboxes or cross-process recovery. Stop the old writer and wait for convergence before takeover.

Use `with bard.session("plan") as scope:` and call `scope.publish(snapshot)` inside the block. On failure, check for `None` and inspect `scope.error`. Pass `strict=True` to propagate errors. The callback or block runs once even if Bard is unavailable in the default mode. Low-level APIs still throw. Use automatic revisions for single writers only. See [scoped calls](https://github.com/jobop/bard/blob/main/sdk/README.md#scoped-calls).

## Read from a trusted registry

For unauthenticated HTTP(S) reads, omit `store`. Each readable Session supplies its own URL. To publish, configure a write Store. Authenticated HTTP Stores and direct S3 require local credentials.

`reader = Bard("x-app", server="https://registry.example", publisher="reader")`

## Run a handoff with the local daemon

Install the [PyPI package](https://pypi.org/project/bard-session-sdk/) in a virtual environment. To reproduce a release, pin the version shown in its release notes.

```sh
python3 -m pip install bard-session-sdk
bard daemon --no-install
```

Keep the daemon running. In a second terminal in the same directory, use the same virtual environment. Save this as `handoff.py` and run `python3 handoff.py`.

```python
import json
from pathlib import Path
from time import sleep
from uuid import uuid4
from bard_sdk import Bard

source = Bard("x-product")
reader = Bard("x-review")
key = uuid4().hex
root = source.open(key)
published = source.publish(key, 1, {"retry_503": False})
job = source.dispatch(key, root)

# In a distributed application, pass these headers with the actual request.
active = reader.open("review-" + key, job["headers"])
session = published["session"]
for _ in range(50):
    if session in (reader.upstream(active).get("sessions") or {}):
        break
    sleep(0.2)
else:
    raise TimeoutError("Upstream not visible")

snapshot = reader.fetch(active, session)
data = json.loads(Path(snapshot["path"]).read_bytes())
print(data["retry_503"])
reader.finish("review-" + key, active)
# The synchronous call has returned its result to the caller.
source.receive(key, job)
source.finish(key, root)
```

The example prints `False`. Both roles run in one process to show how a dispatch carries context. In an asynchronous system, call `receive` only after the result arrives. The path returned by `fetch` is local to the reader.

[SDK guide](https://github.com/jobop/bard/blob/main/sdk/README.md) · [Cross-language example](https://github.com/jobop/bard/blob/main/samples/sdk/team.py) · [Configuration](https://github.com/jobop/bard/blob/main/docs/reference.md)
