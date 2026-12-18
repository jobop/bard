# Bard TypeScript SDK

Use Node.js 22.13+ with ES modules and the [Bard executable](https://github.com/jobop/bard/releases) for the same version. Put `bard` on PATH. By default the SDK calls the local daemon, which manages storage credentials and session discovery.

If you cannot run a local daemon, use [direct SDK integration](https://github.com/jobop/bard/blob/main/sdk/direct.md#direct-integration) with a matching Server and either an HTTP Session Store or [direct S3](https://github.com/jobop/bard/blob/main/sdk/direct.md#direct-s3). The application host needs no Bard executable. Direct S3 requires v0.1.2 or later. Upgrade the direct SDK and Server together. Reuse one client per activation. Direct lifecycle writes can reach any registry replica. Cross-replica reads can lag. Stop the previous writer and wait for convergence before using `recover(alias, delivery)` on another client.

## Install a direct plugin

With Node.js 22.13+ and a trusted local shell, install this SDK in your
application. Run only the command matching the target Harness.

```sh
npm install --save-exact @jobop/bard-sdk
npx bard-sdk install dsh
npx bard-sdk install pi
npx bard-sdk install opencode
```

DSH defaults to headless. Use `npx bard-sdk install dsh tui` for the TUI.
The installer uses the [standard plugin locations](https://github.com/jobop/bard/blob/main/plugins/README.md)
and copies a self-contained plugin and Skill. Reinstalling identical files
is safe. Different files, including an existing Daemon integration, cause a
conflict. Use separate config roots or back up and move the old plugin and
Skill before switching. This command never starts a daemon.

Save this example as `bard-direct.json` and replace its origins and publisher.
Use a private file accessible to both the Harness and the Node.js scripts.

```json
{
  "server": "http://127.0.0.1:7400",
  "store": "http://127.0.0.1:7401",
  "publisher": "my-agent",
  "publishSessions": false
}
```

Set `export BARD_SDK_CONFIG="$PWD/bard-direct.json"` before starting the
Harness. These adapters support the HTTP Session Store. The SDK's separate
S3 integration remains available to application code. Missing or invalid
configuration disables the plugin. Only enable `publishSessions` when the
service is allowed to archive visible user and assistant text. The plugin
keeps about 1 MiB of recent text per activation and publishes changed
snapshots on dispatch, turn completion or close. It skips oversized messages.
Each activation gets a new alias. Restarting does not restore prior history.

DSH and OpenCode use native subagent events. For an external worker, including
Pi, the caller forwards its SDK dispatch's W3C traceparent and optional baggage
as `BARD_TRACEPARENT` and `BARD_BAGGAGE` for that worker process. Use one
incoming delivery per process. The caller records a receipt only after actual
delivery. Running an arbitrary shell command does not record a handoff.

The model can use `node scripts/upstream.mjs` and
`node scripts/fetch.mjs NODE/ALIAS` from the installed Skill directory.
No snapshot is prefetched. An early lookup can miss a pending activation.
There is no polling. Fetch rechecks access online and prints JSON before
cleaning up the temporary file. Treat the shell as trusted. It can read
the configuration and change environment variables. Do not give an
untrusted shell credentials or use this integration as a security boundary.

### Custom Harness

Expose the directory containing `import.meta.resolve('@jobop/bard-sdk/skill')`
as a Skill, including its scripts directory. Use the same direct configuration
for the scripts and SDK client. The host owns event routing.

```javascript
import { Bard } from '@jobop/bard-sdk'
import { readFileSync } from 'node:fs'

const config = JSON.parse(readFileSync(process.env.BARD_SDK_CONFIG, 'utf8'))
const harness = 'x-worker'
const client = new Bard({ ...config, harness })
const hooks = await client.install('@jobop/bard-sdk/harness', {
  harness, publishSessions: config.publishSessions,
  registerBard: hooks => hooks
})
// Supply verified inbound headers from the transport on a worker.
await hooks.open('local-session', {}).ready
const shellEnv = { ...process.env, ...hooks.environment('local-session') }
// Pass shellEnv to this session's shell only. Close after the last task.
await hooks.close()
```

Forward visible text with `hooks.message(id, role, text)`. Call
`hooks.archive(id)` on turn end. Use `hooks.child(id, callId, childId)`
for a local subagent or forward the headers from
`await hooks.dispatch(id, callId)` for a remote worker. Only call
`await hooks.receive(id, callId)` for a verified result. Use
`await hooks.finish(id)` when a session ends.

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
