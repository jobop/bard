# Bard Python SDK

Use Python 3.9+ and the [Bard executable](https://github.com/jobop/bard/releases) for the same version. Put `bard` on PATH. By default the SDK calls the local daemon, which manages storage credentials and session discovery.

If you cannot run a local daemon, use [direct SDK integration](https://github.com/jobop/bard/blob/main/sdk/direct.md#direct-integration) with a matching Server and either an HTTP Session Store or [direct S3](https://github.com/jobop/bard/blob/main/sdk/direct.md#direct-s3). The application host needs no Bard executable. Direct S3 requires v0.1.2 or later. Upgrade the direct SDK and Server together. Reuse one client per activation. Direct lifecycle writes can reach any registry replica. Cross-replica reads can lag. Stop the previous writer and wait for convergence before using `recover(alias, delivery)` on another client.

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
