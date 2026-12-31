# Bard SDK

[简体中文](README.zh-CN.md) · [Direct integration and S3](direct.md#direct-integration) · [Versions](CHANGELOG.md) · [Configuration](../docs/reference.md)

Use `pip install bard-session-sdk` or `npm install @jobop/bard-sdk`. Match your [release](https://github.com/jobop/bard/releases) to the server. For a local daemon, see the [Python](python/README.md) and [TypeScript](typescript/README.md) handoff examples. To read from unauthenticated HTTP(S) Stores, pass only `server`.

## First publication

The short forms below target this checkout. [Build the SDK from the same commit](direct.md), run `bard server --all` and choose one example. Expect a session ID ending in `/plan`.

```python
from bard_sdk import Bard

bard = Bard(server="http://127.0.0.1:8080", store="http://127.0.0.1:8081")
with bard.session("plan") as scope:
    result = scope.publish({"ready": True})
    if result is not None:
        print(result["session"])
bard.close()
```

```js
import { Bard } from '@jobop/bard-sdk'

const bard = new Bard({ server: 'http://127.0.0.1:8080', store: 'http://127.0.0.1:8081' })
await bard.withSession('plan', async scope => {
  const result = await scope.publish({ ready: true })
  if (result) console.log(result.session)
})
bard.close()
```

The default harness is `x-app`. A direct client gets a random publisher for its lifetime. Set a stable `publisher` for takeover, a persistent outbox or HTTP Store credentials. The helpers open and finish the activation around the block. Record `receive` only after the actual result arrives.

## Scoped calls

Use `scope.dispatch()`, then `scope.receive(job)` only after delivery. Use `scope.upstream()` and `scope.fetch(sessionID)` to read evidence.

* The application runs once even if opening fails. Check `scope.active` for the delivery and `scope.error` for the latest failure. Failed scoped methods return Python `None` or TypeScript `undefined`. Finish failures preserve the application result or exception. Pass `on_error` or `onError` to observe operation names and errors. Calls may still wait for a timeout.
* For required acknowledgements set `strict=True` or `strict: true`. Low-level calls such as `bard.publish` always propagate errors. An unconfirmed operation does not establish delivery.
* For a single writer, `scope.publish(snapshot)` serializes writes per alias and allocates increasing clock-based revisions within the client. For replicas, takeover, clock rollback across restarts or exact retries use a shared sequence from the start. Use `scope.publish(snapshot, revision=n)` in Python or `scope.publish(snapshot, {revision: n})` in TypeScript. Keep one numbering scheme per alias. Append still requires contiguous sequence numbers.

## Application integration

The [DSH, Pi and OpenCode plugins](typescript/README.md#effective-context-default) use the host's effective context by default when you enable `publishSessions`. This works with both direct and daemon transports. Use `archiveView: "visible"` for the earlier text history. Manual SDK publications keep the JSON you supply.

For services without a local daemon use [direct HTTP integration](direct.md#direct-integration) or [direct S3](direct.md#direct-s3). In the default mode the Python and TypeScript bindings call the local daemon over a private Unix socket. On Windows Node.js and Python without AF_UNIX, each client reuses a matching `bard sdk --stream` bridge. See [installation](#first-publication), [Python](python/README.md), [TypeScript](typescript/README.md) and [version history](CHANGELOG.md). Configure the daemon with a stable publisher, namespace, readers and storage. The application supplies a session alias and a monotonically increasing revision. A publication succeeds after the Store confirms the digest and the directory acknowledges the reference. Preserve the source on failure. A lower revision or any change to the bytes, readers or metadata at the same SDK revision is rejected. If registration fails after storage succeeds, another daemon sharing the publisher can retry the exact input and receive the original deadline while the stored snapshot remains valid. Use a shared source sequence across replicas.

When a new invocation relies on an older session, publish a higher revision before dispatch and wait for confirmation, even if the bytes are unchanged. Retrying the same revision, reading and reconnecting preserve the existing deadline. A new publication cannot reactivate an expired invocation.

Open an activation, dispatch with its W3C headers, forward those headers in the actual transport and record a receipt only after the caller receives the result. A worker finishing does not establish a receipt. Save the receipt span for explicit cross-trace continuation. The SDK exposes upstream discovery and scoped fetch by invocation. Event visibility is asynchronous. The default Daemon timeout is 15 seconds. Catch integration errors at the application boundary.

Load a trusted `install(host, client)` module at runtime to adapt business events using an `x-` harness name. For custom storage implement the HTTP protocol or use [store.Handler](store/store.go) behind a mutually authenticated TLS listener. Storage plugins run in a separate service. Keep storage credentials out of agents. See the [reference](../docs/reference.md) and [two-language example](../samples/sdk/team.py).

### Caller failover, runtime sources and custom Stores

Save the original activation and dispatch handles securely. Fence the old writer before calling `recover(alias, job)` on a fresh daemon with the same namespace, publisher, harness and alias. Use the original job for `receive` only after the actual result arrives. Reuse the original activation for the next dispatch. See [two takeovers](../samples/sdk/takeover.py). Recovery selects one activation by span and preserves the original deadlines. It fails when the anchor is missing, expired or ambiguous. Before planned shutdown, publish the latest caller state at a higher revision and await confirmation. An abrupt exit can lose unsent events. Applications enforce single-writer ownership and business idempotency.

For a trusted runtime source implement `get(alias)`. Optional `list(cursor)` returns `{aliases, next}` for `publishPage` or `publish_page`. Persist the next cursor only after success. Optional `watch(callback)` invokes the callback with an alias, waits for completion and returns an unsubscribe function. The host manages retry and ordering. See [Python](../samples/sdk/runtime_source.py) and [TypeScript](../samples/sdk/worker-host.mjs).

Implement `store.SessionStore` and call `store.NewServer` to share the built-in authentication and HTTP protocol. The [example](../samples/sdk/custom-store/main.go) uses volatile storage. A durable backend must atomically compare revisions and replace the complete envelope, preserving the previous value on conflict.

### Transports and event ingestion

Use `httpHeaders(job)`, `grpcMetadata(job)` or `kafkaHeaders(job)` in TypeScript and `http_headers`, `grpc_metadata` or `kafka_headers` in Python. Pass existing application headers as the optional second argument. HTTP returns a mapping. gRPC and Kafka return pairs, with binary context values for Kafka. Pass the mapping or pairs to `open`. Only `traceparent`, `tracestate` and `baggage` enter the SDK, with duplicate fields rejected.

Keep the dispatch object and correlate the result using the full dispatch traceparent or a business key. A trace can have multiple outstanding jobs. The caller daemon must retain or restore the dispatch history. See [gRPC with a Kafka reply](../samples/sdk/transports.py). Redelivery with the same carrier, publisher, harness and alias reuses the activation ID. Use a new dispatch for each branch or intentional retry. Applications handle business idempotency and broker acknowledgements.

Use `append(alias, sequence, event)` with consecutive numbers starting at one, shared across replicas. Only an identical retry of the latest event is idempotent. Keep snapshot and append aliases separate. The daemon, HTTP Store or direct S3 client reads the existing prefix and commits the complete `bard.events.v1` JSON snapshot, subject to the full upload limit (default 1 MiB). Keep long logs in your business store. Recover missing prefixes from your source.
