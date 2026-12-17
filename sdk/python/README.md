# Bard Session SDK

Python 3.9+ bindings for the local [Bard daemon](https://github.com/jobop/bard). Install the matching Bard executable and put it on PATH. Your application only needs the local socket. Configure the registry, Store and credentials on the daemon.

```python
from bard_sdk import Bard, http_headers

client = Bard("x-worker", socket="/run/app/bard.sock")
root = client.open("order")
client.publish("order", 1, {"status": "ready"})
job = client.dispatch("order", root)
headers = http_headers(job)
```

Forward the headers on the actual request. Keep the dispatch object to record the result once the caller receives it. See [SDK integration and examples](https://github.com/jobop/bard/blob/main/sdk/README.md) and [configuration](https://github.com/jobop/bard/blob/main/docs/reference.md).
