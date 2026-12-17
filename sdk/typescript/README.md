# Bard TypeScript SDK

ES modules for Node.js 22.13+. Install the matching [Bard executable](https://github.com/jobop/bard), add it to PATH and start a local daemon. Configure the registry, Store and credentials on the daemon.

```ts
import { Bard, httpHeaders } from '@jobop/bard-sdk'

const client = new Bard({ harness: 'x-worker', socket: '/run/app/bard.sock' })
const root = await client.open('order')
await client.publish('order', 1, { status: 'ready' })
const job = await client.dispatch('order', root)
const headers = httpHeaders(job)
```

Send these headers with the actual request. Keep the dispatch object and call `client.receive('order', job)` only when the result arrives. See [integration and examples](https://github.com/jobop/bard/blob/main/sdk/README.md) and [configuration](https://github.com/jobop/bard/blob/main/docs/reference.md).
