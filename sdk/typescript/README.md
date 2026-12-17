# Bard TypeScript SDK

Use Node.js 22.13+ with ES modules and the [Bard executable](https://github.com/jobop/bard/releases) for the same version. Put `bard` on PATH. By default the SDK calls the local daemon, which manages storage credentials and session discovery.

If you cannot run a local daemon, use [direct SDK integration](https://github.com/jobop/bard/blob/main/sdk/direct.md#direct-integration) with a matching Server and either an HTTP Session Store or [direct S3](https://github.com/jobop/bard/blob/main/sdk/direct.md#direct-s3). The application host needs no Bard executable. Direct S3 requires v0.1.2 or later. Upgrade the direct SDK and Server together. Reuse one client per activation. Direct lifecycle writes can reach any registry replica. Cross-replica reads can lag. Stop the previous writer and wait for convergence before using `recover(alias, delivery)` on another client.

## Run a handoff with the local daemon

Install from [npm](https://www.npmjs.com/package/@jobop/bard-sdk) and pin the version used by your platform. For a local package, use the [build instructions](https://github.com/jobop/bard/blob/main/sdk/README.md).

```sh
npm install --save-exact @jobop/bard-sdk
bard daemon --no-install
```

Keep the daemon running. In a second terminal in the same directory, save this as `handoff.mjs` and run `node handoff.mjs`. The same ES module works in a TypeScript project.

```js
import { randomUUID } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import { setTimeout as sleep } from 'node:timers/promises'
import { Bard } from '@jobop/bard-sdk'

const source = new Bard({ harness: 'x-product' })
const reader = new Bard({ harness: 'x-review' })
const key = randomUUID()
const root = await source.open(key)
const { session } = await source.publish(key, 1, { retry_503: false })
const job = await source.dispatch(key, root)

// In a distributed application, pass these headers with the actual request.
const active = await reader.open('review-' + key, job.headers)
for (let i = 0; ; i++) {
  if ((await reader.upstream(active)).sessions?.[session]) break
  if (i >= 49) throw new Error('Upstream not visible')
  await sleep(200)
}
const snapshot = await reader.fetch(active, session)
const data = JSON.parse(await readFile(snapshot.path, 'utf8'))
console.log(data.retry_503)
await reader.finish('review-' + key, active)
// The synchronous call has returned its result to the caller.
await source.receive(key, job)
await source.finish(key, root)
```

The example prints `false`. Both roles run in one process to show how a dispatch carries context. In an asynchronous system, call `receive` only after the result arrives. The path returned by `fetch` is local to the reader.

[SDK guide](https://github.com/jobop/bard/blob/main/sdk/README.md) · [Cross-language example](https://github.com/jobop/bard/blob/main/samples/sdk/team.py) · [Configuration](https://github.com/jobop/bard/blob/main/docs/reference.md)
