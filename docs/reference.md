# Bard configuration reference

[简体中文](reference.zh-CN.md) · [Quick start](../README.md#quick-start)

## Choose what survives a restart

**Applications can use the [direct SDK](#direct-sdk) or a local daemon.** Plugins and native sources use the daemon. Both paths keep session content separate from directory metadata and call evidence. See [SDKs, runtime integrations and custom storage](../sdk/README.md).

| Deployment | Directory | Session content |
| --- | --- | --- |
| Local development | Embedded directory and catalog | Embedded file-backed Session Store |
| Long-running services | One server with optional catalog | HTTP Session Store or S3 |
| Temporary sandboxes | One Server with a local `catalog`, or MySQL | Upload to S3 or a durable HTTP archive before teardown |
| Replicas | Shared MySQL | Daemons use the same external storage |

Set `--publisher team` or `"publisher":"team"` to register `team/design` independently in a namespace. Replicas can share the identity with separate sockets and event stream files. Process exit does not expire a session. Reads still require Store verification. An in-memory directory loses references on restart.

## Server YAML

Run `bard server server.yaml` with any combination of sections from the [example](../deploy/server.yaml.example). Each section opens its own listener. All sections in one file run in one process and stop together if startup fails. For independent restarts, run the same command with separate files. Paths resolve from the working directory.

| Section | Service | Configuration |
| --- | --- | --- |
| `registry` | Directory | Use memory or persist with either `catalog` or `mysql`. Publishers provide the location. The `archives` allowlist is optional |
| `web` | [Read-only UI](http://127.0.0.1:8082/web/) | Set `server` to the registry’s `host:port`. No MySQL or Store credentials required |
| `store` | HTTP Session Store | Set `storage` to use `file`, `memory` or `s3`. Runs independently. Replicas can share a [Redis](#session-store-redis-version-index) or [MySQL version index](#session-store-mysql-version-index) |

**For a MySQL registry alone**, initialize the database with [the cluster instructions](04-cluster.md), set the password environment variable and save the following as `server.yaml` with your database address. Use a separate `stateDir` per replica.

```yaml
registry:
  listen: 127.0.0.1:8080
  mysql:
    cluster: production
    generation: 1
    address: mysql.internal:3306
    database: bard
    user: bard
    passwordEnv: BARD_MYSQL_PASSWORD
    stateDir: ./registry-state
    tls: true
```

MySQL TCP verifies certificates by default. For a private CA, set `ca` under `mysql`. Set `tls` to `false` only for a plaintext database on an isolated network. This affects only the database connection.

**Authentication is off by default.** In the current source, the registry, Web, Store and daemon use HTTP when you omit `auth` and credentials. Restrict network access. Any reachable client can impersonate a publisher. With v0.1.5, set `auth: {mode: none}` explicitly.

To enable mTLS, configure `auth: {mode: mtls}` and certificates. Top-level certificate settings or a `nodes` map still select mTLS when `auth` is omitted. Incomplete settings fail validation. Daemon `--server` and `--store` and Web `server` also accept an HTTPS gateway origin such as `https://registry.example.com`. In anonymous mode, clients verify the gateway certificate without presenting client certificates.

Standalone Web uses a fixed `publisher` (default `web`) and `namespace` (default `default`) regardless of browser parameters. For mTLS, allow this identity in the registry’s `nodes` and use Web and browser client certificates identifying the same viewer, e.g. `web.default.bard`. Web uses the same authentication mode to reach the registry. Its filtered view omits bodies, reader lists, metadata and local checkpoint recovery flags.

YAML uses only the configured sections and ignores `BARD_WEB_ENABLED`. The shared-port Web switch below applies only to JSON and command-line configurations.

## Namespace

**A namespace isolates both the graph and session content.** The session key is `(namespace, publisher/alias)`. Both `red` and `blue` can publish `source/work` starting at revision 1. Updating one leaves the other’s body, cache and revision unchanged. Writers sharing the same key across machines must coordinate revisions. The HTTP Store compares the revision and digest for that key and rejects stale writes with HTTP 409.

A daemon joins one collaboration space. The default is `default`. Use 1–48 lowercase letters, digits, underscores or hyphens, starting with a letter or digit. Reusing a node name, session ID, trace ID or span ID in another namespace does not merge histories. Span links resolve receipts only within the current namespace. Within a namespace, causal history and read permissions still apply.

```sh
# Embedded local directory
bard daemon --namespace payments

# Or connect to a shared registry and add the desired source flags
bard daemon --server 127.0.0.1:8080 --store 127.0.0.1:8081 --namespace payments
```

| Process | Configuration | Effect |
| --- | --- | --- |
| Daemon | `"namespace": "payments"` | Selects the namespace for registration, discovery, direct lookups, caches and archives. A metadata field named namespace cannot change routing |
| Daemon | `"subscriptionMode": "related"` | Syncs records related to this node by default. Use `full` for the visible directory within this namespace. Read permissions still apply |
| Server | `"nodes": {"alice":"payments"}` | mTLS maps a node name to one namespace. The client certificate must identify `alice.payments.bard` |
| Server | `"archives": {"payments":"s3"}` | Optional. If configured, only listed namespaces and their locations are accepted. In quick mode, `--namespace` selects the unauthenticated Web view and the mapping for a single `--store` |
| HTTP Archive | `"namespace": "payments"` | One namespace per instance. The mTLS certificate must identify `archive.payments.bard` |

**Trust boundary.** With `--auth none`, the registry routes by `Bard-Namespace` and `Bard-Node` without provisioning. Any reachable client can claim these labels. Use mTLS across trust boundaries and restrict S3 credentials and native file access. Switching namespaces rebuilds the local directory. Old files may remain until cache expiry. Keep native sources separate when isolation matters.

Unknown configuration fields cause startup to fail.

## Web, recovery and topology retention

The embedded UI for JSON and CLI startup is off by default. Put `BARD_WEB_ENABLED=true` in `.env` in the working directory of `bard server` and restart it. A process environment value takes precedence. The Server embeds the UI on its existing listener. The in-process directory in a standalone daemon has no Web listener.

Open [http://127.0.0.1:8080/web/](http://127.0.0.1:8080/web/) for the loopback example below. Search by session or invocation ID and select a call to inspect its upstreams and expiry. The UI checks the revision every three seconds, labels a disconnected view and supports pausing refresh. A recovered node loaded a local checkpoint at startup.

With mTLS, use a node client certificate in the browser. The UI honors the certificate namespace, visibility filters and reader flags. It omits bodies, addresses, custom metadata and reader lists. With `--auth none`, anyone with network access can see the configured Server namespace (default `default`). Use only on a trusted isolated network. The default viewer is `web`. The query parameter `?node=alice` selects a viewer only in unauthenticated mode.

An OTLP-enabled daemon atomically checkpoints its bounded events, native ID mappings and pending shells to a private `.state` file (0600) next to the socket before acknowledging batches. Keep the directory private and out of machine images. Reuse the same socket. Changes to the node, namespace, authentication configuration or registry list skip recovery. Corrupt checkpoints stop startup. Preserve a copy for diagnosis. An exclusive lock prevents overlapping socket owners. During a disconnect the cache is marked stale. On recovery the daemon requests changes since its last committed view. Events never received, evicted from the 16,384-event window or lost with ephemeral storage cannot be recovered this way. Archive and run `bard finalize` before teardown.

**Changing sources on restart.** Adding static sessions preserves existing calls and their original deadlines. The daemon applies the current readers, descriptions and metadata. Removing a source or changing its native ID, harness or path drops its local discovery records. Other sources in the same trace can still recover. When static sessions need more slots, the oldest automatic bindings are evicted first.

### Large directories and failed updates

A publisher caches file paths, signatures, hashes, sizes and deadlines in a rebuildable `.sources.db` beside the socket. Discovery reads new and changed files to compute hashes. Reads and archival reopen the source and check policy, expiry and content. The index holds no session bodies and cannot restore a lost file. The daemon can rebuild in memory when the index is unavailable. The subscriber's `.topology.db` and the Server's SQLite queue are independent.

Observations use a full report followed by deltas against an acknowledged stamp. Losing the base triggers a full observation replay. Each stored session is registered separately through /publish.

**Automatic node subscriptions** include local sessions, calls involving the node, the causal ancestors of local consumers and the descriptors referenced by those calls. The registry retains receipt history, explicit sources and pending parent hints. A change elsewhere in the namespace leaves the local version unchanged. Periodic probes continue. The Web UI keeps its authorized namespace view.

| Goal | Command or setting |
| --- | --- |
| Inspect the local subscription | `bard topology` |
| Select upstream candidates for this invocation | `bard upstream` |
| Inspect one more hop online | `bard topology --session NODE/ALIAS` lists incoming activations separately without expanding the subscription |
| Audit a whole namespace | Set `"subscriptionMode": "full"` in daemon JSON or pass `--subscription-mode full` at quick startup |

With an active invocation key, the CLI scopes `bard topology` to the same candidates as `bard upstream` and rejects fetches outside this set. Run node inventory and directory diagnostics from an operator shell without the invocation context. This guard reduces accidental reads. It cannot isolate processes sharing OS credentials or replace reader policies.

**Read the nearest relevant evidence first.** In A → B → D, one `bard upstream` on D lists B at depth 1 and A at depth 2 via B. The `recall` array orders candidates by shortest distance. The Skill recommends checking B first and stopping when the evidence is sufficient. D can fetch either readable session without switching invocations. Discovery transfers metadata only.

**Trace scope.** The incoming traceparent and the active invocation must agree on the trace. The registry ignores generic cross-trace links. A dispatcher can retain the receipt returned by `sdk.receive` and pass it as `resumeFrom` to a new `sdk.headers` call. This resumes one verified invocation of the same native session. Optional `after` delivers a later receipt from the same original dispatcher activation. See the [eight-turn sample](../samples/dev-squad/README.md). Within a trace, delegation, received results and delivered references determine the upstream set. The registry excludes cyclic activations and keeps legitimate re-entry. A reused native session can still contain earlier tasks. Use separate sessions when history must stay isolated.

For message-only deliveries, propagate the workflow context in `BARD_TRACEPARENT` alongside the delivered source references.

Calls share a flat cache on each daemon. Run `bard upstream` and use native file tools on the exact paths returned by `bard fetch` in this invocation. Cache hits still require authorization. Avoid paths from earlier calls.

**Cache access boundary**. Bard leaves existing directory permissions untouched and does not intercept native file tools. The Skill guides agents to use only paths returned for the current call. Processes running as the same OS user can still list the cache and read files directly. Disabling upstream loading or revoking access blocks new unauthorized Bard requests. Previously delivered files may remain accessible. Use separate caches and execution environments across trust boundaries.

The default subscription mode is `related`. Changing the mode invalidates the checkpoint. In related mode, a cache miss for `fetch` can resolve a known ID directly. Point lookups require row-local daemon processors. Use `full` for processors that depend on the whole namespace. Read permissions still apply.

Remote daemons store the authorized directory and its hashes in a private SQLite `.topology.db` beside the socket. Each update transfers only changed buckets and writes only changed rows in a WAL transaction. Interrupted transfers leave the previous view readable. Restart with the same namespace to resume. A different identity, namespace or postprocessor configuration requires a fresh view.

`upstream` follows exact predecessor keys from the active invocation in the local index. Explicit `topology` exports stream JSON. The indexed protocol limits each line to less than 16 MiB without a total directory byte cap. Reserve disk for the database, indexes and WAL. Custom processors requiring a complete graph still have a 128 MiB limit. Built-in `set` and `filter` support indexed sync. Empty namespaces release cached state during cleanup.


### Sessions can outlive calls

Both lifetimes default to three days. This server configuration keeps calls for three days and session snapshots for seven days.

```json
{"callTTLSeconds": 259200, "sessionTTLSeconds": 604800}
```

Both settings are in seconds, from 1 through 31536000. The server rejects a session lifetime shorter than the call lifetime. Each field defaults to three days when omitted or zero. For a shorter session TTL, explicitly set an equal or shorter call TTL. Keep policies identical across replicas and increase `mysql.generation` when changing them.

| Component | Deadline and reclamation |
| --- | --- |
| Directory | A call expires from dispatch or its linked open, regardless of receipt. A session expires from recorded participation. Requests trigger reclamation. SQL replicas retire rows asynchronously using tombstones |
| Daemon | Absolute deadlines also apply offline. Fetches reclaim expired cache files. Sync removes unrelated records |
| Session Store | Reads reject expired snapshots. Memory and file storage reclaim on access. Use bucket lifecycle rules for native S3. An indexed HTTP Store reclaims its own objects |
| Harness | The harness owns its native files, workspace and artifacts |

**Expiry is enforced on access even if physical deletion happens later.** Reads, late receipts, replay and reconnects require no heartbeat and cannot prolong a call. A new activation has its own clock. Publish a new business revision for fresh work. A previously published snapshot may have little time remaining when a new call starts.

An expired call cannot authorize scoped recall. The related subscription drops unrelated records on its next sync. A host with separate permission and a known ID can still fetch an unexpired snapshot. Keep clocks synchronized and allow enough time in S3 lifecycle rules.

### Failure isolation and saturation

**Harness dispatch, tool execution and result delivery proceed without a Bard acknowledgement.** Avoid gating business commands on a successful Bard CLI exit.

| Failure | Degraded behavior | Impact |
| --- | --- | --- |
| Plugin exception or unavailable daemon | Catch observer errors. Limit each plugin instance to 16 concurrent posts, 800 ms per request and a one-second cooldown on failure | Some observations can be lost |
| Full local window | Static and automatic bindings share 8,192 slots. Evict the oldest automatic binding first. Keep up to 16,384 observations per node | Earlier sessions can leave discovery. Native history remains |
| MySQL outage | Server persists updates locally and serves discovery with `degraded`, then replays in batches | Replicas may diverge. Archive confirmation pauses |
| Server outage | Try other replicas, use the unexpired stale view, then reconcile changed buckets after reconnect | Discovery may miss new upstreams |
| Store full or unreachable | Failed uploads create no new reference. Unverifiable cache hits fail | Retain source data and retry after recovery, including local reads |
| Full catalog or disk | Reject excess writes and preserve committed catalog entries | Keep source evidence and retry archival separately |

The `topology` command allows three seconds for response headers and 110 seconds overall. The `upstream` timeout is three seconds. `fetch` has a ten-second timeout. The Skill advises continuing with available evidence and identifying any missing prerequisite. An in-process plugin cannot isolate host crashes, exhausted system resources or a workflow that explicitly blocks on the CLI. Verify `bard finalize` independently before destroying an ephemeral source.

### Repeated calls to the same session

`bard upstream` selects candidates by invocation. The directory reports the latest published hash. If discovery happens after delivery, that hash may already describe later changes.

Given a trusted delivery digest, use `bard fetch NODE/ALIAS --version HASH`. A successful fetch gets a digest-specific cache path, so fetching H2 leaves a previously retrieved H1 intact. A source that has replaced H1 rejects a late request for it. Manage retained local copies according to your retention policy. Without a digest the cache remains replaceable. Bard does not automatically capture delivery hashes or push body deltas.

Run `bash scripts/recovery-test.sh` for crash recovery, offline dispatch, reconnection and cold expiry. Run `bash scripts/integration.sh` for snapshot isolation after retrieval.

## Human-in-the-loop (HITL) handoffs across traces

A user replies to an earlier implementation message and asks a new reviewer to check the work. **The chat application selects the receipt for the message the user replied to.** The reviewer starts a fresh trace, finds that implementation, and can follow its verified upstream calls to the design. The user never handles trace IDs. Chat history, thread IDs and business roles stay in the application.

| User action | Options for `sdk.headers` | History available to the new call |
| --- | --- | --- |
| Start an independent request | `{}` | No automatic cross-trace link, even with a reused session |
| Deliver one reply to a different session | `{ after: receipt }` | The selected call and its reachable ancestors, even on another harness |
| Resume a specific activation of the same native session | `{ resumeFrom: receipt }` | That activation's upstream calls |
| Resume and deliver one later result | `{ resumeFrom, after }` | The resumed history plus the later result alone. Both receipts must belong to the same original dispatcher activation |

**Integrate at the chat backend or orchestration script.** Connect to a local daemon with OTLP enabled. In a Node.js 22+ application, run `npm install /path/to/bard/plugins/bard-otel-0.1.0.tgz` using the package from this checkout. The application supplies `inbox` and `askAgent`.

```js
import { setup } from 'bard-otel/sdk.js'

async function onMessage({ controller, requestId, replyTo, text }, inbox, askAgent) {
  const ui = setup('script', process.env, {})
  const after = replyTo ? await inbox.authorizedReceipt(replyTo) : undefined
  let headers = {}
  try {
    headers = ui?.headers(controller, requestId, after ? { after } : {}) ?? {}
  } catch {
    // Discard a malformed receipt. Continue on a separate trace.
    headers = ui?.headers(controller, requestId, {}) ?? {}
  }
  try {
    const reply = await askAgent(text, headers)
    const receipt = ui?.receive(controller, requestId)
    await inbox.save(reply, receipt)
    return reply
  } finally {
    await ui?.flush()
  }
}
```

1. Assign a stable opaque `controller` to the conversation and a unique `requestId` to each dispatch. Keep the dispatcher's Bard node identity, namespace and `script` harness stable. The empty carrier `{}` starts a fresh trace per request.
2. Store each result and its receipt by tenant, thread and message ID. Check the user's access to that exact message before returning its receipt. Use the W3C `traceparent` returned by `receive`, which contains the trace and span IDs. A Span Link has no ID of its own. Never trust a client-supplied receipt or default to the latest message in a thread.
3. Forward the **new dispatch's** `traceparent` and optional `baggage` through `askAgent` to the worker. See [harness carriers](05-otel.md#启用). Call `receive` only after receiving an actual result. A launch or queue acknowledgment is insufficient. The SDK attaches the old receipt to the new dispatch span as a link tagged `bard.link=after`.
4. The server checks the original dispatch, child activation, receipt and dispatcher. Missing or expired evidence produces no cross-trace edge. The application can continue and ask the user for details. Read permissions and recall switches still apply. The reference identifies an invocation. Fetching returns the currently available snapshot, which may have changed since delivery.

Run `bash samples/trusted.sh --hitl` from the repository root with jq installed. The [local example](../samples/hitl.mjs) simulates five requests and verifies an earlier reply, two-hop recall, branch isolation and an independent request in a reused session.

## Bound the cache and archive

Pass a reference at handoff. Ordinary `fetch` replaces one file per session. Use `--version` to isolate a snapshot already obtained. The two paths can reuse verified bytes after the remote source confirms access and the digest. They occupy separate files so a replacement cannot modify a pinned copy.

Merge these **example values** into the respective JSON configurations. Each new limit below is disabled when omitted or zero. Enabling a quota preserves existing data.

| Process | Field | Example | Scope |
| --- | --- | ---: | --- |
| Daemon | `cacheMaxBytes` | 1073741824 | 1 GiB of committed snapshot files |
| Daemon | `cacheMaxFiles` | 4096 | Latest and pinned files combined |
| Daemon | `cacheIdleSeconds` | 86400 | Eligible for cleanup 1 day after the last successful fetch |
| Server | `maxArchivedSessions` | 1000 | Catalog entries across all namespaces |
| Server | `maxArchiveEvidence` | 512 | Observations per entry after merging and deduplication |
| Server | `mysql.tombstoneRevisions` | 10000 | Revision window for node deletion markers |
| Archive | `storage.maxBytes` | 268435456 | 256 MiB of serialized records in the memory store |
| Archive | `storage.maxSessions` | 1000 | Distinct sessions in the memory store |

Give each daemon its own private `cacheDir` for disposable copies. The daemon attempts a sweep of managed files on fetch, at most once per second, skipping busy fetches. Direct file reads do not renew the idle interval. The maximum interval is 31536000 seconds. Native sessions and archives are outside this sweep. Excess writes fail without evicting existing cache files. Reserve extra space for temporary files, process overhead and transfer buffers.

A full catalog allows replacements. Byte or evidence overflow returns HTTP 507 from the corresponding service. Evidence is never truncated to fit. The per-upload `maxSessionUploadBytes` limit applies independently. Upload precedes registration, so a failed registration can leave a new or overwritten object. Keep the source and retry `bard finalize` after resolving capacity issues. Destroy the sandbox only after confirmation.

Manage S3 capacity at the storage layer. For versioned buckets configure expiry of noncurrent versions and cleanup of incomplete multipart uploads. Check active references before deleting current objects. Bard does not yet reconcile or reclaim orphan objects. Memory quotas cannot be applied to S3.

Keep Server limits identical across MySQL replicas and increment `generation` when changing policy. Enabling tombstone cleanup requires DELETE on `bard_directory`. Each expiry batch removes up to 512 old markers outside the revision window. Replicas further behind rebuild from a consistent snapshot. This sweep removes markers for both expired nodes and expired archives.

## Try a separate archive on one machine

Use three terminals under the same account. Stop any other daemon using the default socket first. This example uses loopback and the default namespace. Use a trusted single-user machine. Any process with access to these plaintext HTTP endpoints can impersonate a node.

**Terminal 1 · Archive**

```sh
bard store
```

**Terminal 2 · Server**

```sh
mkdir -p "$HOME/.bard"
chmod 700 "$HOME/.bard"
bard server --listen 127.0.0.1:8080 \
  --catalog "$HOME/.bard/catalog.json"
```

**Terminal 3 · Daemon**

```sh
bard daemon --server 127.0.0.1:8080 --store 127.0.0.1:8081 \
  --pi-dir "$HOME/.pi/agent/sessions"
```

Alternatively, use `--dsh-dir "$HOME/.dsh/sessions"` or `--opencode-db "$HOME/.local/share/opencode/opencode.db"` on the last line. Start that agent with its plugin and send a test message, then follow the upload checks below. This in-memory archive loses its contents when the process stops. Configure S3 before uploading if the snapshots must survive restarts.

## Connect Server replicas to MySQL

1. Create a MySQL 8 database called `bard`. From the repository root, run `mysql bard < deploy/mysql.sql` as an administrator. Give the application user SELECT, INSERT and UPDATE on `bard_clusters` and `bard_directory`.
2. Copy the [complete server example](../deploy/server.json.example). Set the certificates, nodes and namespaces. Omit `archives` by default. Remove `catalog` when setting `mysql`. The following fragment belongs in the Server configuration.
3. Supply `BARD_MYSQL_PASSWORD` to each Server process and start it with `bard server /etc/bard/server.json`. Use the same writer, cluster name and policy on all replicas. Increase `generation` for policy changes and follow the [rolling upgrade guide](04-cluster.md).

```json
{
  "mysql": {
    "cluster": "production",
    "generation": 1,
    "address": "mysql-writer.internal:3306",
    "database": "bard",
    "user": "bard",
    "passwordEnv": "BARD_MYSQL_PASSWORD",
    "tls": true,
    "ca": "/etc/bard/mysql-ca.pem"
  }
}
```

Set `passwordEnv` to the name of an environment variable. TCP uses TLS with hostname verification by default and uses system roots if `mysql.ca` is omitted. **Only for plaintext MySQL on a trusted network, set `mysql.tls` to `false`.** This ignores `mysql.ca` and leaves database traffic unencrypted. Omitting `tls` or setting it to `true` never permits a fallback to plaintext. For a local database replace `address` with an absolute `socket` path. In the daemon configuration replace `server` with `"servers": ["registry-a.internal:7400", "registry-b.internal:7400"]`. Route traffic using `GET /readyz`. Monitor `GET /syncz` separately. It returns 503 on sync failure and includes `pending` and `last_success` (Unix seconds). Operate MySQL failover and backups separately.

Give each Server a private persistent `mysql.stateDir` (default `.bard-registry`). Registrations become visible after local SQLite commit. Each batch replicates up to 64 keys. Session descriptors and individual events occupy separate keys. At `mysql.maxPending` (default 16385), requests needing new queue entries receive 507. Existing queued keys can still update. An approved replica can restart offline with the same volume. First startup and policy changes require MySQL. Keep clocks synchronized and increment the policy generation on upgrade. During a shared outage, daemons with multiple addresses asynchronously report to the remaining replicas. Losing the local volume before replication can lose writes. Archive confirmation requires the shared store.

Networked daemons store their subscription in `.topology.db` beside the socket, with `.topology` for whole-graph postprocessors. Restart with matching identity, certificates, sources, filters and addresses to recover an unexpired stale view. Shared snapshots remain in the Session Store.

## Daemon external storage

Configure `storage` or `--store` on publishing and consuming daemons. Configured sources publish automatically. An events-only dispatcher can omit storage. Agents use `bard upstream` and `bard fetch`.

**Publishers supply the location.** Set `--store` or `storage.endpoint` on the daemon or `store` in a direct SDK. Use a stable service name and port for replicas. After a confirmed write, clients submit the HTTP `host:port` or S3 fingerprint through `/publish`. The registry stores and forwards metadata. Readers check the location against local configuration before using their credentials.

| Backend | Optional registry allowlist | Session data path |
| --- | --- | --- |
| Direct S3 | `"archives":{"demo":"s3"}` | Daemons read and write objects directly. No Archive process is required. |
| HTTP archive | `"archives":{"demo":"archive.internal:7401"}` | Daemons call `bard store` or a service implementing the [Bard v2 protocol](02-transfer.md). |

The server keeps directory metadata and call evidence only. Set `"catalog":"/var/lib/bard/catalog.json"` on a single server and make the directory writable. Replicas use MySQL. Different Sessions in one namespace may use different Stores by default. A live Session cannot switch locations. Keep the endpoint stable or use a new alias during migration.

### Direct S3

Merge these fields into both daemon configurations. Replace the bucket, region and endpoint. Use the same private bucket and endpoint on both sides. Supply a hostname and optional port. HTTPS is the default. Only loopback IPs with a port allow `insecure: true`.

```json
{
  "namespace": "demo",
  "storage": {
    "type": "s3",
    "endpoint": "s3.us-east-1.amazonaws.com",
    "region": "us-east-1",
    "bucket": "my-private-bard-bucket"
  }
}
```

Provide `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and optionally `AWS_SESSION_TOKEN` only to daemons accessing the bucket. The server and agents need no S3 credentials. The directory reports `retrieval` as `s3` and `address` as a location fingerprint. The daemon connects only to its local endpoint and rejects a fingerprint mismatch.

- Grant publishers `s3:PutObject` and `s3:GetObject` on their own prefix, such as `bard/v1/demo/alice/*`. Consumers need `s3:GetObject` only on permitted objects. Unauthenticated deployments use the separate `bard/none/v1/` prefix.
- **Bucket permissions govern direct access by credential holders.** Bard checks directory visibility, object readers and expiration. Limit IAM grants carefully because raw credentials can bypass Bard. Choose HTTP for centralized reader enforcement. Configure bucket lifecycle rules, including noncurrent versions on versioned buckets.
- Each session overwrites one object. Cache hits use HEAD to recheck the digest, readers and expiration. Legacy objects and large reader lists require GET. Run `bard finalize` before destroying a sandbox. Direct mode reads the full object back and verifies its contents.

### HTTP Store authentication

**The daemon uses top-level `auth` for the Server and `storage.auth` for the HTTP Store.** Omit `storage.auth` to inherit registry authentication and certificates. Set top-level `auth` on `bard store`. Its `storage` selects the backend. Choose one authentication mode per Store listener.

| Mode | Daemon `storage.auth` | Built-in Store `auth` |
| --- | --- | --- |
| `none` | `{"mode":"none"}` | `{"mode":"none"}` |
| `mtls` | `{"mode":"mtls","cert":"alice.pem","key":"alice.key","ca":"ca.pem"}` | `{"mode":"mtls"}` |
| `bearer` | `{"mode":"bearer","tokenEnv":"ALICE_TOKEN"}` | `{"mode":"bearer","clients":[{"publisher":"alice","tokenEnv":"ALICE_TOKEN"}]}` |
| `apiKey` | `{"mode":"apiKey","header":"X-Company-Key","valueEnv":"ALICE_KEY"}` | `{"mode":"apiKey","header":"X-Company-Key","clients":[{"publisher":"alice","valueEnv":"ALICE_KEY"}]}` |
| `basic` | `{"mode":"basic","username":"service-alice","passwordEnv":"ALICE_PASS"}` | `{"mode":"basic","clients":[{"publisher":"alice","username":"service-alice","passwordEnv":"ALICE_PASS"}]}` |

#### Registry mTLS with a Bearer Store

On the Server map both `alice` and `bob` to `demo` under `nodes`. Run `bard daemon alice.json`. Here `sdkReaders` grants Bob access to SDK publications. Native sources use their own `readers` lists.

```json
{
  "publisher": "alice",
  "namespace": "demo",
  "server": "registry.internal:7400",
  "auth": {"mode": "mtls"},
  "cert": "alice.demo.pem",
  "key": "alice.demo.key",
  "ca": "registry-ca.pem",
  "sdkReaders": ["bob"],
  "storage": {
    "type": "http",
    "endpoint": "https://store.internal:7401",
    "auth": {"mode": "bearer", "tokenEnv": "ALICE_TOKEN", "ca": "store-ca.pem"}
  }
}
```

Run `bard store store.json` with a server certificate valid for `store.internal`. The Store receives both tokens. Give Alice's daemon only `ALICE_TOKEN`. For Bob, replace the publisher, registry certificate, key and token variable and set his own reader policy.

```json
{
  "namespace": "demo",
  "listen": "0.0.0.0:7401",
  "cert": "store.pem",
  "key": "store.key",
  "auth": {
    "mode": "bearer",
    "clients": [
      {"publisher": "alice", "tokenEnv": "ALICE_TOKEN"},
      {"publisher": "bob", "tokenEnv": "BOB_TOKEN"}
    ]
  },
  "storage": {"type": "file", "path": "./sessions"}
}
```

#### Implementing an HTTP Store

- **Bearer, API key and Basic require HTTPS.** The daemon verifies the endpoint hostname and uses system roots or a private `storage.auth.ca`. Give the Store top-level `cert` and `key`. Registry client certificates stay on the control connection. Expect `Authorization: Bearer <token>`, a custom header (default `X-API-Key`) or `Authorization: Basic <base64(username:password)>`. Reserve Bard metadata, identity and HTTP control headers.
- Both processes load credentials from their environments at startup. Variable names may differ. Bind each credential to one publisher. To rotate, add a second credential for that publisher, restart the Store, update and restart the daemon, then remove the old credential and restart the Store. Keep secrets out of URLs, session files and metadata.
- Derive publisher and namespace from authenticated credentials. Return 401 for missing, incorrect or duplicate credentials. Enforce owner-only writes and owner or reader access on GET. Return 403 for insufficient permissions. Ignore caller-supplied `Bard-Node` for authenticated identity. With an anonymous registry, directory identities remain untrusted even when the Store enforces its own ACL.
- For mTLS use `archive.NAMESPACE.bard` and `PUBLISHER.NAMESPACE.bard` identities. Set top-level `cert`, `key` and `ca` on the Store. The daemon can provide all three separately under `storage.auth` or reuse existing registry mTLS certificates. `none` cannot enforce reader lists.
- An optional HTTP entry in `archives` uses `host:port`. With anonymous access or explicit `storage.auth`, daemon `endpoint` also accepts a matching URL, defaulting to 443 for HTTPS or 80 for HTTP. Paths, query strings, embedded credentials and redirects are unsupported.
- Uploads, append prefix reads, downloads, cache checks and `finalize` confirmations use the same credentials. See the [HTTP protocol](02-transfer.md#http-服务) and [end-to-end matrix](../scripts/store-auth-test.py).

### Compatible HTTP service

```json
{
  "namespace": "demo",
  "storage": {"type": "http", "endpoint": "archive.internal:7401"}
}
```

Implement `PUT /v2/sessions/NODE/ALIAS`, versioned GET and conditional GET. Use a host and port, or a URL as described under HTTP Store authentication. Bare addresses default to HTTP. With mTLS the certificate identity for the demo namespace is `archive.demo.bard`.

**HTTP Store uses compare-and-swap per session.** Writers sharing a backend and trust domain compete on `namespace + publisher/alias`, regardless of host or trace. Send the directory revision and SHA-256 in `Bard-Base-Revision` and `Bard-Base-Version`. Omitting both permits creation or exact replay only. A stale update receives 409. After a lost directory commit, retry the original publication before advancing. At most two bodies remain accessible. Independent local databases cannot coordinate writers. S3 behind HTTP requires conditional copies and writes. Direct SDK S3 uses its own bucket lifecycle.

**A successful PUT returns a JSON receipt.** Include the stored SHA-256 digest, revision and Unix timestamps. A bare digest is rejected. For a live SDK snapshot, an identical retry returns the original timestamps even when another daemon retries after directory failure. Changing the body, reader list or other metadata at the same SDK revision returns HTTP 409. Use a higher revision for changes. A custom Go backend must use `incoming.StoreConflict(current)` under the write lock and return `store.ErrConflict` without overwriting the row. The handler verifies retries.

```json
{"version":"<64 hex>","revision":42,"started_at":1800000000,"expires_at":1800259200}
```

### Session Store Redis version index

**Redis 5.0.14** passed concurrent write and recovery tests. For a native Redis 5 endpoint on a trusted network, set `tls: false` under the nested `redis` block, omit `user` and use `passwordEnv` if a password is required. Keep TLS verification enabled for a TLS proxy. Allow Lua scripts (`EVAL`, `EVALSHA`). The scripts pair plain `SET` with `EXPIREAT` for bodies and receipts and use `PEXPIRE` for upload leases. They do not require `SET ... EXAT`.

HTTP Store replicas can share one writable Redis endpoint and a private S3 bucket even when the bucket ignores conditional writes. Use either `store.redis` or `store.mysql`. The registry chooses its persistence independently. This loopback example starts only the Store. In production configure authentication, a stable service endpoint and a private persistent volume per replica.

```yaml
store:
  listen: 127.0.0.1:8081
  storage:
    type: s3
    endpoint: s3.us-east-1.amazonaws.com
    region: us-east-1
    bucket: my-private-bard-bucket
  redis:
    address: redis.internal:6379
    passwordEnv: BARD_STORE_REDIS_PASSWORD
    tls: true
    stateDir: ./store-state
    maxPending: 1000
```

- **Writes.** A Redis script compares and commits the version per namespace, publisher and alias. HTTP 200 means committed in Redis. A worker acquires a 15-second lease per Session, renews it every five seconds and asynchronously overwrites `bard/index/redis/v1/<digest>`. Only one conflicting update from the same base succeeds. Others receive 409. Keep other writers off this prefix. With bucket versioning enabled, configure lifecycle rules for noncurrent versions.
- **Outages.** The first boot requires Redis. During a later outage the replica can accept writes into its local SQLite queue and return 202. Poll the receipt on that replica. Publish only after commit. Replay checks the version again. During S3 outages the Store reads from Redis and retries uploads. A worker deletes expired objects.
- **Capacity and consistency.** Redis holds metadata and up to two compressed bodies per Session, current and previous. Size memory accordingly. Use a persistent single writer with `noeviction`. Choose AOF durability and failover settings for your loss budget. Redis Cluster sharding is unsupported. S3 alone cannot reconstruct a lost index. An in-flight PUT can still overwrite a newer object after lease loss. The Store verifies the digest, falls back to Redis on mismatch and schedules repair. Direct bucket reads lack this protection.
- **Connection.** Optional `user` and `passwordEnv` select the ACL user and password environment variable. TLS defaults on, with optional `ca`. Reserve `tls: false` for trusted tests. Set AWS credentials in the Store environment and allow GetObject, PutObject and DeleteObject. Direct S3 clients are unaffected.

### Session Store MySQL version index

For multiple HTTP Store replicas on a bucket without conditional writes, use MySQL to serialize updates. Run `bard server server.yaml` with the following section alone or alongside `registry` and `web` in the same [configuration](../deploy/server.yaml.example). This example binds to loopback. Configure [Store authentication](#http-store-authentication) across hosts.

```yaml
store:
  listen: 127.0.0.1:8081
  storage:
    type: s3
    endpoint: s3.us-east-1.amazonaws.com
    region: us-east-1
    bucket: my-private-bard-bucket
  mysql:
    address: index.internal:3306
    database: bard_index
    user: bard_store
    passwordEnv: BARD_STORE_MYSQL_PASSWORD
    stateDir: ./store-state
    maxPending: 1000
    tls: true
```

1. Create `bard_index` on MySQL 8 and run `mysql bard_index < deploy/store-mysql.sql` as an administrator. Grant the Store account SELECT, INSERT, UPDATE and DELETE on all three [tables](../deploy/store-mysql.sql), set the password environment variable and connect all replicas to the same writer.
2. Store and registry read independent `mysql` sections. They can share an instance and use separate databases, credentials, password variables and TLS settings. TCP verifies certificates by default. Configure `ca` within the relevant section for a private CA. Use `tls: false` only on an isolated plaintext network. An absolute `socket` path can replace `address`.
3. Use the same private bucket on all replicas. Provide AWS credentials via the environment and allow GetObject, PutObject and DeleteObject under `bard/index/v1/*`. Keep live objects out of early expiry rules. Configure noncurrent version lifecycle if bucket versioning is enabled. Point publishers and readers at the shared HTTP Store endpoint.

**Writes and recovery**

| HTTP result | Durable state | Client action |
| --- | --- | --- |
| 200 | MySQL committed the CAS and compressed body together, or verified an identical write | Publish the receipt. S3 upload runs asynchronously |
| 202 | The accepting replica committed to its SQLite WAL during an outage or read-only interval | Save `receipt_id` and poll `Location` on that replica before publishing |
| 409 / 410 | Conflict or expiry | Review the current version or deadline before retrying |
| 507 | Local queue full | Keep the request and retry later |

The CAS checks the base revision and digest per namespace and full session ID in each bucket and authentication partition. Replicas replay accepted writes with their original preconditions. The index references at most two bodies per session. Workers lease uploads in MySQL, write distinct keys to S3 and clear temporary bytes after acknowledgement. Obsolete bodies can be discarded before upload. Monitor backlog and MySQL disk space during prolonged S3 outages. Size MySQL `max_allowed_packet` for the largest body. Allow at least 160 MiB for a 64 MiB body including compression overhead, escaping and metadata.

**Offline receipts.** Mount a private persistent volume for each replica at `store.mysql.stateDir` (default `.bard-store`). First boot validates the schema online. A validated replica can restart offline with the same configuration. The queue holds up to 1000 pending items by default (`maxPending`) and 1 GiB of bodies and metadata. Losing the volume can lose uncommitted writes. With the original owner credentials, call `GET /v2/sessions/<publisher>/<alias>?receipt=<receipt_id>`. Pending requests return 202, committed ones return 200 with a nested `receipt`, conflicts return 409 and expired requests return 410. Terminal results remain local for 24 hours. Route polls to the accepting replica. Other replicas can return 404. Daemon and SDK clients require 200 for publication. Retry to register the result or flush the SDK outbox.

**Offline reads.** Only owners or trusted `auth.mode: none` callers can read an unexpired body by exact `?version=<sha256>` verified locally within 30 seconds. Responses include `Bard-Degraded: index-offline`. The cache holds at most 1024 entries and 64 MiB of bodies. Offline hits never extend the window. Unversioned reads, ACL-dependent readers, permission errors and schema errors cannot use this fallback.

**Migration.** Only S3-backed HTTP Stores support this index. Omitting the Store’s `mysql` section preserves existing behavior. Local file and memory backends cannot use the index. Native S3 and direct SDK S3 bypass it. Migrate or republish existing sessions before switching. Avoid mixing modes for the same session.

### S3 behind the standalone Archive service


Create a private bucket. Only Archive needs `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and optionally `AWS_SESSION_TOKEN`. For the mTLS namespace below grant GetObject and PutObject on `bard/v1/demo/*`. Adapt the bucket, region, endpoint and certificate paths in this complete `archive.json` example.

```json
{
  "namespace": "demo",
  "listen": "0.0.0.0:7401",
  "ca": "/etc/bard/bard-ca.pem",
  "cert": "/etc/bard/archive.demo.pem",
  "key": "/etc/bard/archive.demo.key",
  "storage": {
    "type": "s3",
    "endpoint": "s3.us-east-1.amazonaws.com",
    "region": "us-east-1",
    "bucket": "my-private-bard-bucket"
  }
}
```

Run `bard store /etc/bard/archive.json`. Supply the S3 hostname and optional port without a scheme. HTTPS is the default. Only loopback IPs allow `insecure: true`. For volatile storage replace the entire `storage` object with `{"type":"memory"}`. Changing backends does not migrate existing objects.

| Process | Matching settings |
| --- | --- |
| Server | A writable `catalog` file for a standalone directory or `mysql` for replicas |
| Source and consumer daemons | `"namespace": "demo"` and `"storage":{"type":"http","endpoint":"archive.internal:7401"}`. Both must be able to reach Archive |
| Archive | Use the same namespace and a certificate covering `archive.demo.bard`. Only Archive accesses the bucket |

JSON uses the same defaults as YAML. For mTLS, certificate names are `registry.bard`, `archive.NAMESPACE.bard` and `NODE.NAMESPACE.bard`. Match each daemon connection to its respective listener. Keep anonymous and authenticated data in separate storage. The [certificate fixture](../scripts/demo.sh) is for isolated tests.

## Automatic uploads and size limits

Merge this fragment into the publishing daemon's mTLS configuration. When a plugin reports a new session, the daemon locates it by native ID. This example grants bob in the same namespace access to the published Pi sessions.

```json
{
  "storage": {"type":"http", "endpoint":"archive.internal:7401"},
  "otlpListen": "127.0.0.1:4318",
  "autoPublish": {
    "pi": {
      "path": "/srv/job/.pi/agent/sessions",
      "readers": ["bob"]
    }
  }
}
```

- Changes to configured sources trigger automatic publication. Use absolute paths to directories for dsh and Pi and to a SQLite file for OpenCode. The default exports visible text. With `native: true`, snapshots can include prompts, tool results and secrets.
- The top-level Server field `maxSessionUploadBytes` defaults to 1048576 bytes (1 MiB) and accepts 1 to 67108864 bytes. The daemon checks the prepared upload body and rejects oversized uploads without truncating the original. This setting controls neither the model window nor a storage quota.
- `syncSeconds` controls directory refresh. Local mode uses one second. The `--server` shortcut defaults to two seconds. Omitting the JSON field or setting it to zero selects 15 seconds. Check `stale` and `max_session_upload_bytes` in `bard topology`. Stale policy blocks uploads.

## Reading and publishing

Both switches apply to every agent using this daemon. They accept only `true` or `false` and default to `true`. Restart the daemon after a change. No harness, plugin or skill configuration is required.

| Daemon JSON field | `true` | `false` |
| --- | --- | --- |
| `loadUpstream` | Allow on-demand upstream reads | Return no candidates and reject fetches |
| `publishSessions` | Publish configured sources under existing policies | Report call relationships only |

To read upstream sessions while keeping local sessions private, add these fields to the daemon configuration.

```json
{
  "loadUpstream": true,
  "publishSessions": false
}
```

For startup without a JSON file, use `bard daemon --load-upstream=true --publish-sessions=false`.

| `upstream_status` from `bard upstream` | Handling |
| --- | --- |
| `available` | Consider entries with `readable: true`. Fetches still depend on access and availability |
| `disabled` | Empty candidate set. Direct `bard fetch` also fails, even for a cached version |
| `no_readable_sessions` | The current call resolved but has no readable candidates. Sources may be absent, unpublished or restricted |

With publication off, the daemon skips static and automatic session reports, direct serving and automatic archiving. It rejects `upload` and `finalize`. Call observations still carry session identifiers and harness types for causal discovery. An unsynchronized directory or unknown invocation still produces an error. The skill stays installed and advises proceeding with available context or asking for essential missing details.

The switches do not revoke existing archives, clear older caches, delete native files or prevent access through shared directories. Use filesystem isolation, managed daemons and reader policies for access control. Outside an invocation, administrators can still inspect `bard topology`.

### Controlling upstream reads per call chain

A daemon can serve tasks with different read policies concurrently. A dispatcher can disable reads for a branch through [OpenTelemetry Baggage](https://opentelemetry.io/docs/concepts/signals/baggage/). If A delegates to B and C in parallel, send the following HTTP header only to B.

```http
baggage: bard.load_upstream=false
```

B and its delegate D inherit the restriction. C uses its node configuration. Bard identifies each invocation by `TRACE/SPAN`, so B and C can share a trace ID. A later invocation of B's session uses its own incoming context.

| Local `loadUpstream` | Invocation `bard.load_upstream` | Reads |
| --- | --- | --- |
| `false` | Any value or absent | Denied |
| `true` | `false` | Denied |
| `true` | `true` or absent | Subject to existing read permissions |

**Integration.** Upgrade the servers and archives first, then daemons, CLIs and plugins. The plugins propagate the setting alongside `traceparent` for shell delegation without harness configuration. Custom HTTP dispatchers must integrate the [repository JS SDK](../plugins/sdk.js) at both ends. The snippets below show the sender and receiver respectively.

```js
const headers = a.headers('review', 'job-b', { loadUpstream: false })
const response = await fetch(workerURL, { method: 'POST', headers })
```

```js
const b = setup('pi', process.env, request.headers)
b.open(nativeSessionId)
const childEnv = b.shell(nativeSessionId, 'job-d')
```

Here `a` is the sender's SDK instance. Create a receiver instance per request and merge `childEnv` into the environment when launching D. Call `a.receive('review', 'job-b')` only when the actual result arrives. Run `bash scripts/discovery-test.sh` to verify the [complete example](../plugins/baggage-fixture.js).

**First lookup.** A worker may call `bard upstream` before its caller confirms a shell delegation. If the daemon saw that invocation open locally in the last 10 seconds and the directory still lacks a match, it retries for up to 2.5 seconds. Concurrent misses share at most one extra sync per second. An unresolved lookup returns an error. The agent can continue and check again later. An incoming opt-out takes effect immediately. Run `bash scripts/memory-test.sh --baggage` to check the first lookup on both branches of a trace.

**Enforcement.** The SDK preserves an inherited `false` on subsequent delegations. The daemon returns `disabled` for `bard upstream` and rejects `bard fetch` even for cached files. Calls and receipts still register. Only the `upstream_disabled` boolean enters the directory. Forwarding just `traceparent` drops the setting, so the next invocation uses its local policy. Use node restrictions and reader permissions across trust boundaries.

The source daemon retains control over `publishSessions`. Publishing a later snapshot of a reused session can also expose earlier records. Bard does not support publication overrides through Baggage.

## Session disclosure

| mode on a sessions or autoPublish entry | Format | Scope |
|---|---|---|
| visible | visible-json | Visible user and assistant text. Default for configured sources and network shortcuts |
| evidence | evidence-json | Also includes selected tool output text. Excludes tool inputs, thinking blocks, images and private metadata. Default for the standalone daemon |
| native | native-json or native-jsonl | Native export, also available as legacy `"native":true` |

For example, add `"mode":"evidence"` to the pi entry above. Do not combine it with `"native":true`. Upgrade every Server, Archive, Daemon and plugin first. Use `BARD_LOCAL_MODE=visible bard daemon` for local dialogue only. Evidence mode replaces blocks matching common credential patterns with `[redacted]`. This may miss sensitive data or hide useful details. Review samples and readers before enabling network sharing.

## Verify before destroying a sandbox

Stop writes and wait for plugin events to flush. Find the session ID with `bard local` and substitute it for `NODE/ALIAS`.

```sh
bard local
bard topology
bard finalize NODE/ALIAS --call TRACE/SPAN --timeout 45s
```

Use actual invocation keys from `bard topology`. Repeat `--call` for every required invocation or use `--snapshot-only` for an independent snapshot. The default timeout is 45 seconds. Keep the sandbox on failure and check sync, size policy and archive health.

`finalize` reads and publishes the latest snapshot. The server reconstructs the requested invocations and their known upstreams from archived evidence alone. The daemon verifies the digest via HTTP conditional GET or full S3 read-back and checks the source again. Require exit code 0 and `confirmed: true`. Unobserved events cannot be verified. Finalize each required session separately. In-memory storage still loses data on restart.

Check the upload exit code, confirm `retrieval` is `http`, compare the directory's `version` with the upload result and verify the required calls are present. On an authorized consumer, run `bard fetch NODE/ALIAS` and inspect the returned file. Use a fresh cache and confirm `cached` is `false` when testing remote storage. The directory selects one revision per ID. The HTTP Store can also satisfy an outstanding request for the previous confirmed digest during an interrupted upload. Revocation cannot recall downloaded copies.

[Automatic publication](06-auto-publish.md) · [Archive protocol](02-transfer.md) · [Network and authentication](08-trusted.md) · [MySQL failover](04-cluster.md)

## Topology query cache

Related subscriptions share a namespace index with one visible revision per node. For the full JSON endpoint, each Server caches filtered JSON for full and unchanged responses in memory. The cache holds up to 1,024 views and 32 MiB of response buffers per process. It evicts the least recently used views and serves oversized responses without caching them. It requires no database migration or Daemon changes.

Every request still checks identity and record expiry. Views are scoped to the requesting node when mTLS, server filters or unresolved parent hints apply. Use a revision only with the same identity and namespace. Filters must produce deterministic results since cache hits skip filter execution. Directory updates and expiry invalidate reuse. A replica can still lag behind another replica during synchronization.

## Session metadata and topology plugins

Alice publishes research sessions. Bob wants upstream evidence from project red. Merge the following fragments into the corresponding mTLS configurations and restart each process. All chains are optional and run in array order.

**Publishing Daemon** adds a project, role and issue to registrations and archive publications.

```json
{
  "metadata": {"project":"red"},
  "otlpListen": "127.0.0.1:4318",
  "autoPublish": {
    "pi": {
      "path": "/srv/job/.pi/agent/sessions",
      "readers": ["bob"],
      "metadata": {"role":"research"}
    }
  },
  "reportPlugins": [
    {"name":"set","options":{"harness":"pi","values":{"issue":"B-42"}}}
  ]
}
```

For local use, try `bard daemon --metadata project=red --metadata role=research`. Later values win. Precedence from lowest to highest is top-level `metadata`, CLI flags, `sessions.<alias>.metadata` or `autoPublish.<harness>.metadata`, then `reportPlugins`. Inspect the result with `bard local`.

**Server** checks permissions and redacts descriptions and metadata from unreadable sessions before building each view. These rules apply only to bob and retain his own sessions so `bard upstream` can locate the current invocation.

```json
{
  "topologyFilters": [
    {"name":"filter","options":{"node":"bob","mode":"include","match":{"project":"red"},"keepLocal":true}},
    {"name":"set","options":{"node":"bob","match":{"role":"research"},"values":{"audience":"team"}}}
  ]
}
```

**Consuming Daemon** labels team sources after downloading a changed topology and before replacing its cache.

```json
{
  "topologyPostprocessors": [
    {"name":"set","options":{"match":{"audience":"team"},"values":{"local":"yes"}}}
  ]
}
```

On Bob's node, run `bard topology --session alice/ALIAS` with the actual session ID. Alice's Pi session should show `project`, `role`, `issue`, `audience` and `local`. The first three fields follow the descriptor through the session retention policy. The last two exist only in the respective views. Metadata edits leave the snapshot hash unchanged.

- `node` selects the reporting or requesting node and `namespace` selects the collaboration namespace. A mismatch skips that step. `match` requires exact equality on every specified field and combines with `harness`. The `set` plugin merges `values` into reports or readable sessions.
- Topology stages also support `filter`. Choose `include` or `exclude` and provide at least one of nonempty `match`, `harness` or boolean `readable`. Removing a session prunes related references. Keep read authorization separate from filtering. Never grant access based on self-reported metadata.
- Each session allows up to 32 string pairs and 2048 bytes of encoded JSON. Keys match `^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,63}$`. Values allow up to 256 bytes of UTF-8 without control characters. Keep secrets out of metadata.
- Keep filters identical across MySQL replicas and increment `mysql.generation` for policy changes. Processing errors block unfiltered responses. The Daemon marks the last good cache stale until a successful sync.

Built-ins ship in the binary. Custom Go extensions require registration and a rebuild. See the [developer guide](../internal/extension/README.md).

## Direct SDK

Use [Python or TypeScript without a local daemon](../sdk/direct.md#direct-integration). Use matching Server and SDK versions. Direct S3 requires v0.1.2 or later. Choose HTTP Store or S3 for session data. Without direct settings, the SDK keeps its local daemon transport. v0.1.0 only supports daemon mode.

| Python / TypeScript | Setting |
| --- | --- |
| `server`, `store` | Server HTTP(S) origin and either an HTTP(S) Store origin or an [S3 object](../sdk/direct.md#direct-s3). The SDK reports the location or fingerprint. Omit local socket options |
| `publisher`, `namespace`, `harness` | Stable publishing identity, namespace (default `default`) and harness name such as `x-worker`. Session IDs are `publisher/alias` |
| `tls` | Paths to Server `ca`, `cert`, `key`. With mTLS the expected name defaults to `registry.bard`. Override via `server_name` / `serverName` |
| `store_tls` / `storeTLS` | Inherits `tls`. mTLS expects `archive.NAMESPACE.bard`. Supply a separate CA-only configuration for an independent HTTPS service to avoid forwarding the registry client certificate |
| `store_auth` / `storeAuth` | HTTPS only. Pair of header name and complete value, for example `['Authorization', 'Bearer ' + token]`. Use a Basic authorization value or the configured X-* header for API keys |
| `readers` | Array of reader publishers. Requires trusted identities and an authenticated Store. Unauthenticated deployments cannot enforce identity isolation |
| `publish_sessions` / `publishSessions`, `load_upstream` / `loadUpstream` | Both default to true. Disable publishing or reading independently. The incoming `bard.load_upstream=false` opt-out still applies |
| `timeout` | Per HTTP request. Defaults to 15 seconds in Python and 15000 milliseconds in TypeScript |

The direct SDK assigns caller order locally. The Server accepts one event per `/sdk/lifecycle` request and accepts metadata only at `/sdk/prepare`. The client writes directly to the Store and registers the confirmed reference at `/publish`. HTTP Store append requires the [Store POST extension](02-transfer.md#post-v2sessionsnodealias).

**Direct S3** accepts `{"type":"s3","endpoint":"s3.us-east-1.amazonaws.com","bucket":"your-private-bucket","region":"us-east-1"}` as `store`. Install `boto3>=1.36,<2` for Python or `@aws-sdk/client-s3@^3.750.0` for TypeScript. Applications use the AWS credential chain directly without a separate HTTP Store. Omit HTTP Store TLS and auth settings. Restrict bucket access and set [lifecycle expiration](../sdk/direct.md#direct-s3). The v0.1.1 direct client supports only HTTP Store.

`/sdk/upstream` scopes discovery to the invocation and publisher, with the same Happens-Before logic and directory filters. Each fetch queries the Server and downloads a verified copy. Call `close()` to remove temporary downloads. Direct clients do not run daemon plugins. The two [recovery options](../sdk/direct.md#direct-client-recovery) default to off.

| Option | Behavior |
| --- | --- |
| `topology_cache_seconds` / `topologyCacheSeconds` | Set 1–3600 seconds for bounded discovery hints on transient failures. A stale response never authorizes a download |
| `outbox_dir` / `outboxDir` | Private SQLite directory for pending `publish` and `append` operations. Retry the same alias or call `flush()` on recovery. Protect this directory as session data |

An unconfirmed operation still raises an error. Handle it in the application before continuing other work.

**Direct lifecycle writes do not require replica affinity.** A opens an activation, dispatches B and C, receives B’s actual result and dispatches D. The caller SDK assigns 1, 2, 3 and 4 to those four operations. D can discover B’s result. C cannot. B’s `finish` never substitutes for A’s `receive`. Agents may run on separate machines. Sequence numbers are comparable only within a caller activation.

Each registry persists individual events by namespace, publisher and event content. Replays do not extend retention. A replica commits to its local SQLite WAL before acknowledging and asynchronously flushes batches to MySQL. Each replica polls committed changes and combines them with its own pending events to build the graph. A missing parent delays the edge. Reads through another replica can lag, so use bounded retries. Losing a replica’s private disk before replication can lose its unflushed events.

**Use one active writer per activation.** Save the original handles. Before changing application processes, fence the old writer and wait for convergence. Call `recover(alias, delivery)` on a fresh client, preferably with the most recent receipt or dispatch. Each client tracks up to 16,384 open and dispatch handles. A new activation can evict a whole least recently used activation. Recover unknown handles explicitly. Dispatch fails at capacity. Recovery only sees available history and cannot arbitrate simultaneous takeovers.

**Upgrading from v0.1.4** requires matching direct clients and Servers. Stop old writes, wait for healthy `/syncz` and zero pending entries on every replica, then increase registry `mysql.generation` across the cluster and switch replicas. Avoid mixed protocol versions. Existing entries keep their original expiry.

A standalone Server with `catalog` persists acknowledged registrations in `<catalog>.streams.sqlite`. Keep both files and any SQLite WAL on a persistent volume. A restart preserves the original deadlines. Without a catalog or MySQL, registrations exist only in memory.

## SDK failover and external Stores

- [Caller takeover](../sdk/README.md#caller-failover-runtime-sources-and-custom-stores) uses `recover(alias, job)` with the original delivery after stopping the old writer. Record actual results separately with `receive`.
- Runtime sources can provide `get`, cursor-based `list` and change subscription `watch`. Publications use the configured SDK transport.
- Implement `Get` and `Put` on `store.SessionStore` and use [store.NewServer](../sdk/store/store.go) for all five authentication modes. The [standalone example](../samples/sdk/custom-store/main.go) uses volatile storage.

## Add a harness

### Runtime JSONL mapping

Merge this fragment into the daemon configuration and restart. Use an unused `x-` name and call `open("memo", headers)` with the matching [SDK](../sdk/README.md) harness.

```json
{
  "autoPublish": {
    "x-notes": {
      "path": "/var/lib/notes",
      "jsonl": {"idField": "sid", "roleField": "actor", "textField": "value"}
    }
  }
}
```

The daemon looks for `memo.jsonl`. The first line must identify the session, for example `{"sid":"memo","actor":"assistant","value":"approved"}`. Subsequent rows may omit `sid`. A different session ID rejects the file. Map three distinct top-level string fields. Only mapped visible records can be published. Raw upload is disabled. Use the `session` returned by `open`. The daemon publishes this source automatically. Do not call `publish` or `append` for this harness.

### Other runtimes

For a runtime extension use a trusted [SDK module](../sdk/README.md) with an `x-` identifier and JSON snapshots. Built-in detection and native parsers use Go adapters.

The [adapter guide](../internal/harness/README.md) covers detection, plugin and Skill installation, and session sources. Built-in adapters ship with the Bard executable.
