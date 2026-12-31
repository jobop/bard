# Bard TypeScript SDK

Node.js 22.13+ with ES modules. [Direct integration](https://github.com/jobop/bard/blob/main/sdk/direct.md#direct-integration) needs only the SDK on the application host. Specify `server` and a write `store` (HTTP or S3). Omit both to use a local daemon with the matching [Bard executable](https://github.com/jobop/bard/releases) on PATH.

Direct clients default to `x-app` and a per-client publisher. Set `publisher` explicitly for authenticated HTTP Stores, persistent outboxes or cross-process recovery. Stop the old writer and wait for convergence before takeover.

Use `await bard.withSession("plan", scope => scope.publish(snapshot))`. Failed scoped calls return `undefined` and set `scope.error`. Pass `strict: true` to propagate errors. The callback or block runs once even if Bard is unavailable in the default mode. Low-level APIs still throw. Use automatic revisions for single writers only. See [scoped calls](https://github.com/jobop/bard/blob/main/sdk/README.md#scoped-calls).

## Read from a trusted registry

For unauthenticated HTTP(S) reads, omit `store`. Each readable Session supplies its own URL. To publish, configure a write Store. Authenticated HTTP Stores and direct S3 require local credentials.

`const reader = await Bard.create({ server: 'https://registry.example', publisher: 'reader', harness: 'x-app' })`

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
Harness. Direct plugins accept an HTTP Store URL or an S3 configuration object. Install `@aws-sdk/client-s3` for S3. Set `localTools` to an array of tool names to override the local-only list. Alternatively, with
`bard` on PATH and a running local daemon, use
`{"transport":"daemon","publishSessions":true}` and optionally supply an
absolute `socket` path. Leave native automatic file/database publication
off for that Harness. The daemon enforces its own publishing and reader
policy. Do not load the older OTLP plugin alongside this one.
Before starting the Harness, wait for `bard topology` to report `stale=false`
and a positive `max_session_upload_bytes`. The socket can accept connections
before the upload limit arrives, causing early snapshot uploads to fail.

### Effective context (default)

With `publishSessions: true`, the DSH, Pi and OpenCode SDK plugins default
to `archiveView: "effective"` for both direct and daemon transports.
Use `{"transport":"daemon","publishSessions":true}` with a running daemon,
or enable publication in the direct configuration above.

The plugin publishes the host's retained user and assistant text, including
its summaries. It never asks another model to summarize. Before compaction
this view can still be large. A summary can repeat sensitive details from
the original history. Review what your host includes before sharing.

| Host | How the plugin selects the view | `through` in the snapshot |
| --- | --- | --- |
| DSH | Capture `deriveMessages()` at the assistant event, including compact checkpoints | Event sequence |
| Pi | Use `buildSessionContext()` on the current branch and add the pending assistant message | Assistant timestamp in ms |
| OpenCode | Stop at the triggering assistant and use the last successful compaction with its matching parent | Message ID |

The body and descriptor metadata carry `view: "effective"` and a string
`through`. Entries marked `summary: true` are host-generated summaries.
They may omit details. The cutoff identifies the captured output, with no
guarantee that a newer output has arrived. Keep the host alive until pending
uploads finish. In particular, OpenCode v1 can exit without awaiting events.

The plugin measures the serialized UTF-8 body against the registry's byte
limit. If it exceeds that limit, the warning gives the size and limit.
If the host cannot supply the view or it is too large, the plugin skips
that update and keeps the previous successful publication until expiry.
There is no fallback to a partial transcript. File-only daemon sources
cannot capture the live view. For the original event file use the daemon's
`native: true` setting on a separate source.

### Full visible history

Set `archiveView: "visible"` to retain the earlier behavior. Each eligible assistant
output publishes all available user and assistant text from the current
session or branch, including restored history. Tool results, reasoning,
attachments and system prompts are excluded. Each activation gets a new
alias. A host that passes a different traceparent to `open` on the same live
session starts a fresh activation. Snapshots resume at the latest new user
turn. This heuristic assumes an append-only history. After a restart or a
branch rewrite, supply a task-scoped history when isolation is required. For each activation,
one upload can run and one pending read can be replaced by a newer request.
Temporary serialization buffers still scale with the size of the history.

| Harness | Source and timing | Local tool names |
| --- | --- | --- |
| DSH | Read events through the assistant event. Tool preparation waits for the pending publication attempt. | read, write, edit, grep, glob, read_image, apply_patch |
| Pi | Read the active branch on assistant message_end and include the message awaiting persistence. | read, write, edit, grep, find, ls |
| OpenCode | Read session messages before nonlocal tools and again at assistant completion. Concurrent pre-tool reads share one request. | read, write, edit, grep, glob, apply_patch |

A nonempty list of only local calls skips history extraction and upload.
Mixed or unknown calls and text-only answers still publish. The next snapshot
includes earlier visible messages. Matching uses exact names. Set
`skipLocalTools: false` if a custom tool reuses one of those names for
delegation. This filter never suppresses call tracking.

The registry defaults to `maxSessionUploadBytes` of 1 MiB. Raise it for
larger JSON snapshots, up to 64 MiB. The SDK reads the byte limit from
`open` and assumes 1 MiB if absent. Only `visible` snapshots that exceed it
keep the newest complete messages and set `truncated: true`. If even the
latest message is too large, only its suffix is kept. The budget includes
JSON escaping and UTF-8 encoding. If no text fits, the plugin warns and
skips publication. Manual `publish` and `append` payloads remain unchanged.
Reads on other replicas may lag. Publication does not pin a version to a dispatch.

DSH and OpenCode use native subagent events. For an external worker, including
Pi, the caller forwards its SDK dispatch's W3C traceparent and optional baggage
as `BARD_TRACEPARENT` and `BARD_BAGGAGE` for a direct worker. For a daemon
host use `BARD_SDK_TRACEPARENT` instead of `BARD_TRACEPARENT`, which the
CLI reserves for scoped tool shells. Use one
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

For full snapshots call `await hooks.snapshot(id, read)` after an assistant
message. The callback returns an iterable of `{role, content}` messages or
a promise of one. Apply your host's local tool filter before calling it.
The original `hooks.message` and `hooks.archive` pair remains available for
hosts that supply individual events and keep a bounded recent transcript. Use `hooks.child(id, callId, childId)`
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
