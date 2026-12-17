# Bard configuration reference

[简体中文](reference.zh-CN.md) · [Quick start](../README.md#quick-start)

## Choose what survives a restart

The Server tracks session metadata and calls. Daemons can [store snapshots in S3 or use an HTTP service](#daemon-external-storage). These are independent choices. Even with MySQL, a temporary sandbox must upload its sessions before it exits if another agent will need them.

| Deployment | Directory | Session content |
| --- | --- | --- |
| Local development | In-memory directory inside `bard daemon` | Native harness files or database |
| Long-running hosts | One in-memory Server | Direct reads from the source daemon |
| Temporary sandboxes | One Server with a local `catalog`, or MySQL | Upload to S3 or a durable HTTP archive before teardown |
| Replicated directory | Servers share a writable MySQL endpoint | Live and archived reads can coexist |

A single Server needs no database. Online daemons register again after a restart. A local `catalog` preserves archive references and their recorded call evidence, excluding transient live state. OpenCode's SQLite database is a source for the daemon.

## Scope

A daemon joins one collaboration space. The default is `default`. Use 1–48 lowercase letters, digits, underscores or hyphens, starting with a letter or digit. Reusing a node name, session ID, trace ID or span ID in another scope does not merge histories. Span links resolve receipts only within the current scope. Within a scope, causal history and read permissions still apply.

```sh
# Embedded local directory
bard daemon --scope payments

# Or connect to a shared registry and add the desired source flags
bard daemon --server 127.0.0.1:8080 --scope payments
```

| Process | Configuration | Effect |
| --- | --- | --- |
| Daemon | `"scope": "payments"` | Selects the namespace for registration, discovery, direct lookups, caches and archives. A metadata field named scope cannot change routing |
| Daemon | `"subscriptionMode": "related"` | Syncs records related to this node by default. Use `full` for the visible directory within this scope. Read permissions still apply |
| Server | `"nodes": {"alice":"payments"}` | mTLS maps a node name to one scope. The client certificate must identify `alice.payments.bard` |
| Server | `"archives": {"payments":"s3"}` | Maps each scope to S3 or an HTTP archive. In quick mode, `--scope` selects the unauthenticated Web view and the mapping for a single `--archive` |
| HTTP Archive | `"scope": "payments"` | One scope per instance. The mTLS certificate must identify `archive.payments.bard` |

**Trust boundary.** With `--auth none`, the registry routes by `Bard-Scope` and `Bard-Node` without provisioning. Any reachable client can claim these labels. Use mTLS across trust boundaries and restrict S3 credentials and native file access. Switching scopes rebuilds the local directory. Old files may remain until cache expiry. Keep native sources separate when isolation matters.

### Upgrading from v0.0.2

| Previous setting or protocol | Replacement |
| --- | --- |
| `--topic`, `topic` (including plugin rules) | `--scope`, `scope` with the same value |
| `--topology-scope topic`, `"topologyScope":"topic"` | `--subscription-mode full`, `"subscriptionMode":"full"` |
| `"topologyScope":"related"` | Omit or set `"subscriptionMode":"related"` |
| HTTP header `Bard-Topic`, Web response field `topic` | `Bard-Scope`, `scope` |

Upgrade servers, daemons, archives and custom clients together. Old startup flags and configuration keys fail validation. The unauthenticated wire headers are incompatible. Keeping the same scope name preserves existing MySQL directory keys, object paths and matching certificates.

## Web, recovery and topology retention

The read-only UI is off by default. Put `BARD_WEB_ENABLED=true` in `.env` in the working directory of `bard server` and restart it. A process environment value takes precedence. The Server embeds the UI on its existing listener. The in-process directory in a standalone daemon has no Web listener.

Open [http://127.0.0.1:8080/web/](http://127.0.0.1:8080/web/) for the loopback example below. Search by session or invocation ID and select a call to inspect its upstreams and expiry. The UI checks the revision every three seconds, labels a disconnected view and supports pausing refresh. A recovered node loaded a local checkpoint at startup.

With mTLS, use a node client certificate in the browser. The UI honors the certificate scope, visibility filters and reader flags. It omits bodies, addresses, custom metadata and reader lists. With `--auth none`, anyone with network access can see the configured Server scope (default `default`). Use only on a trusted isolated network. The default viewer is `web`. The query parameter `?node=alice` selects a viewer only in unauthenticated mode.

An OTLP-enabled daemon atomically checkpoints its bounded events, native ID mappings and pending shells to a private `.state` file (0600) next to the socket before acknowledging batches. Keep the directory private and out of machine images. Reuse the same socket. Changes to the node, scope, authentication configuration or registry list skip recovery. Corrupt checkpoints stop startup. Preserve a copy for diagnosis. An exclusive lock prevents overlapping socket owners. During a disconnect the cache is marked stale. On recovery the daemon requests changes since its last committed view. Events never received, evicted from the 16,384-event window or lost with ephemeral storage cannot be recovered this way. Archive and run `bard finalize` before teardown.

**Changing sources on restart.** Adding static sessions preserves existing calls and their original deadlines. The daemon applies the current readers, descriptions and metadata. Removing a source or changing its native ID, harness or path drops its local discovery records. Other sources in the same trace can still recover. When static sessions need more slots, the oldest automatic bindings are evicted first.

**Upgrading older checkpoints.** Prefer starting once with the original configuration before editing sources. Older checkpoints store a single configuration digest. If the upgrade only adds static sessions, Bard attempts to reconstruct and verify the previous configuration. Unverifiable state is skipped. Overwritten history cannot be recovered from that file.

### Large directories and failed updates

A publisher caches file paths, signatures, hashes, sizes and deadlines in a rebuildable `.sources.db` beside the socket. Discovery reads new and changed files to compute hashes. Reads and archival reopen the source and check policy, expiry and content. The index holds no session bodies and cannot restore a lost file. The daemon can rebuild in memory when the index is unavailable. The subscriber's `.topology.db` and the Server's SQLite queue are independent.

After a full registration, the daemon sends changes against the last acknowledged stamp via `/register/delta`. The Server verifies the merged digest and base before commit. Small reports, missing bases and patches over 1 MiB can use full registration. Upgrade the Server before the daemons. Registrations above 1 MiB travel in verified blocks with a 6 MiB total limit. A rejected replacement leaves the last accepted registration on an independent 15-second renewal schedule. The limits of 8,192 sessions and 16,384 observations per node still apply.

**Automatic node subscriptions** include local sessions, calls involving the node, the causal ancestors of local consumers and the descriptors referenced by those calls. The registry retains receipt history, explicit sources and pending parent hints. A change elsewhere in the scope leaves the local version unchanged. Periodic probes continue. The Web UI keeps its authorized scope view.

| Goal | Command or setting |
| --- | --- |
| Inspect the local subscription | `bard topology` |
| Select upstream candidates for this invocation | `bard upstream` |
| Inspect one more hop online | `bard topology --session NODE/ALIAS` lists incoming activations separately without expanding the subscription |
| Audit a whole scope | Set `"subscriptionMode": "full"` in daemon JSON or pass `--subscription-mode full` at quick startup |

With an active invocation key, the CLI scopes `bard topology` to the same candidates as `bard upstream` and rejects fetches outside this set. Run node inventory and directory diagnostics from an operator shell without the invocation context. This guard reduces accidental reads. It cannot isolate processes sharing OS credentials or replace reader policies.

**Read the nearest relevant evidence first.** In A → B → D, one `bard upstream` on D lists B at depth 1 and A at depth 2 via B. The `recall` array orders candidates by shortest distance. The Skill recommends checking B first and stopping when the evidence is sufficient. D can fetch either readable session without switching invocations. Discovery transfers metadata only.

**Trace scope.** The incoming traceparent and the active invocation must agree on the trace. The registry ignores generic cross-trace links. A dispatcher can retain the receipt returned by `sdk.receive` and pass it as `resumeFrom` to a new `sdk.headers` call. This resumes one verified invocation of the same native session. Optional `after` delivers a later receipt from the same original dispatcher activation. See the [eight-turn sample](../samples/dev-squad/README.md). Within a trace, delegation, received results and delivered references determine the upstream set. The registry excludes cyclic activations and keeps legitimate re-entry. A reused native session can still contain earlier tasks. Use separate sessions when history must stay isolated.

Upgrade all servers first, then daemons and plugins. The first sync replaces older topology checkpoints. Native sessions are unaffected. For message-only deliveries, propagate the workflow context in `BARD_TRACEPARENT` alongside the delivered source references.

Calls share a flat cache on each daemon. Run `bard upstream` and use native file tools on the exact paths returned by `bard fetch` in this invocation. Cache hits still require authorization. Avoid paths from earlier calls.

**Cache access boundary**. Bard leaves existing directory permissions untouched and does not intercept native file tools. The Skill guides agents to use only paths returned for the current call. Processes running as the same OS user can still list the cache and read files directly. Disabling upstream loading or revoking access blocks new unauthorized Bard requests. Previously delivered files may remain accessible. Use separate caches and execution environments across trust boundaries.

The default subscription mode is `related`. Changing the mode invalidates the checkpoint. In related mode, a cache miss for `fetch` can resolve a known ID directly. Point lookups require row-local daemon processors. Use `full` for processors that depend on the whole scope. Read permissions still apply.

Remote daemons store the authorized directory and its hashes in a private SQLite `.topology.db` beside the socket. Each update transfers only changed buckets and writes only changed rows in a WAL transaction. Interrupted transfers leave the previous view readable. Restart with the same scope to resume. A different identity, scope or postprocessor configuration requires a fresh view.

`upstream` follows exact predecessor keys from the active invocation in the local index. Explicit `topology` exports stream JSON. The indexed protocol limits each line to less than 16 MiB without a total directory byte cap. Reserve disk for the database, indexes and WAL. Older servers and custom whole-graph processors use the legacy 128 MiB path. Built-in `set` and `filter` support indexed sync. Empty scopes release cached state during cleanup.


### One retention policy for calls and sessions

Set `"retentionSeconds": 259200` at the top level of the Server JSON. Valid values are 1–31536000 seconds. Zero or omission defaults to three days. Server distributes `retention_seconds` in topology responses and consumers enforce absolute `expires_at` deadlines. Keep clocks synchronized. Use the same policy across MySQL replicas and increase `mysql.generation` when upgrading. Upgrade all components together. Legacy `callTTLSeconds` is a compatibility fallback. `callIdleSeconds` no longer extends leases.

| Location | Data | Lifetime |
| --- | --- | --- |
| Server | Calls | Start at dispatch, or at the receiving open for a linked root. Expire with or without a receipt |
| Server | Sessions and archive references | Leave discovery on expiry. Periodic file catalog cleanup and revisioned MySQL deletion markers release entries |
| Daemon | Local exports | Opening, dispatching or publishing a source records a new participation time. Static bindings start on initial configuration load. Stop serving expired exports and retain bounded markers for configured aliases |
| Daemon | Latest and pinned downloads | Inherit the session deadline. An optional idle limit can shorten it. Direct reads never extend it |
| Archive | Memory and S3 bodies | Enforce the deadline carried on upload. Reclaim memory locally and configure bucket lifecycle for physical S3 objects and their versions |
| Harness | Native history and workspace | Owned by the harness and left intact |

Receipts determine causal order. Reads, heartbeats, retries, reconnects and late receipts cannot renew an invocation. A new activation can extend access to the same session without reviving earlier calls. Increase the limit in advance for long tasks. Policy changes do not rewrite existing downloads or archived objects. Migrate or clean up legacy copies without deadlines separately. Capacity limits may evict evidence before its deadline.

### Failure isolation and saturation

**Harness dispatch, tool execution and result delivery proceed without a Bard acknowledgement.** Avoid gating business commands on a successful Bard CLI exit.

| Failure | Degraded behavior | Impact |
| --- | --- | --- |
| Plugin exception or unavailable daemon | Catch observer errors. Limit each plugin instance to 16 concurrent posts, 800 ms per request and a one-second cooldown on failure | Some observations can be lost |
| Full local window | Static and automatic bindings share 8,192 slots. Evict the oldest automatic binding first. Keep up to 16,384 observations per node | Earlier sessions can leave discovery. Native history remains |
| MySQL outage | Server persists leases locally and serves discovery with `degraded`, then replays in batches | Replicas may diverge. Archive confirmation pauses |
| Server outage | Try other replicas, use the unexpired stale view, then reconcile changed buckets after reconnect | Discovery may miss new upstreams |
| Full or unavailable archive | Report failed writes. For transport errors, 404 or 5xx, try an authorized live copy of the same digest when available | No fallback on access denial, expiry, version conflict or failed verification |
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

1. Assign a stable opaque `controller` to the conversation and a unique `requestId` to each dispatch. Keep the dispatcher's Bard node identity, scope and `script` harness stable. The empty carrier `{}` starts a fresh trace per request.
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
| Server | `maxArchivedSessions` | 1000 | Catalog entries across all scopes |
| Server | `maxArchiveEvidence` | 512 | Observations per entry after merging and deduplication |
| Server | `mysql.tombstoneRevisions` | 10000 | Revision window for node deletion markers |
| Archive | `storage.maxBytes` | 268435456 | 256 MiB of serialized records in the memory store |
| Archive | `storage.maxSessions` | 1000 | Distinct sessions in the memory store |

Give each daemon its own private `cacheDir` for disposable copies. The daemon attempts a sweep of managed files at startup and every minute, skipping busy fetches. Direct file reads do not renew the idle interval. The maximum interval is 31536000 seconds. Native sessions and archives are outside this sweep. Excess writes fail without evicting existing cache files. Reserve extra space for temporary files, process overhead and transfer buffers.

A full catalog allows replacements. Byte or evidence overflow returns HTTP 507 from the corresponding service. Evidence is never truncated to fit. The per-upload `maxSessionUploadBytes` limit applies independently. Upload precedes registration, so a failed registration can leave a new or overwritten object. Keep the source and retry `bard finalize` after resolving capacity issues. Destroy the sandbox only after confirmation.

Manage S3 capacity at the storage layer. For versioned buckets configure expiry of noncurrent versions and cleanup of incomplete multipart uploads. Check active references before deleting current objects. Bard does not yet reconcile or reclaim orphan objects. Memory quotas cannot be applied to S3.

Keep Server limits identical across MySQL replicas and increment `generation` when changing policy. Enabling tombstone cleanup requires DELETE on `bard_directory`. Each lease expiry batch removes up to 512 old node markers outside the revision window. Replicas further behind rebuild from a consistent snapshot. This sweep removes markers for both expired nodes and expired archives.

## Try a separate archive on one machine

Use three terminals under the same account. Stop any other daemon using the default socket first. This example uses loopback and the default scope. Use `--auth none` only on a trusted single-user machine. Any process with access to these plaintext HTTP endpoints can impersonate a node.

**Terminal 1 · Archive**

```sh
bard archive --auth none --listen 127.0.0.1:8081
```

**Terminal 2 · Server**

```sh
mkdir -p "$HOME/.bard"
chmod 700 "$HOME/.bard"
bard server --auth none --listen 127.0.0.1:8080 \
  --archive 127.0.0.1:8081 --catalog "$HOME/.bard/catalog.json"
```

**Terminal 3 · Daemon**

```sh
bard daemon --server 127.0.0.1:8080 --archive 127.0.0.1:8081 \
  --pi-dir "$HOME/.pi/agent/sessions"
```

Alternatively, use `--dsh-dir "$HOME/.dsh/sessions"` or `--opencode-db "$HOME/.local/share/opencode/opencode.db"` on the last line. Start that agent with its plugin and send a test message, then follow the upload checks below. This in-memory archive loses its contents when the process stops. Configure S3 before uploading if the snapshots must survive restarts.

## Connect Server replicas to MySQL

1. Create a MySQL 8 database called `bard`. From the repository root, run `mysql bard < deploy/mysql.sql` as an administrator. Give the application user SELECT, INSERT and UPDATE on `bard_clusters` and `bard_directory`.
2. Copy the [complete server example](../deploy/server.json.example). Set the certificates, nodes and scopes. Remove `archives` if unused. Remove `catalog` when setting `mysql`. The following fragment belongs in the Server configuration.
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
    "ca": "/etc/bard/mysql-ca.pem"
  }
}
```

Set `passwordEnv` to the name of an environment variable. TCP uses TLS with hostname verification and uses system roots if `mysql.ca` is omitted. For a local database replace `address` with an absolute `socket` path. In the daemon configuration replace `server` with `"servers": ["registry-a.internal:7400", "registry-b.internal:7400"]`. Route traffic using `GET /readyz`. Monitor `GET /syncz` separately. It returns 503 on sync failure and includes `pending` and `last_success` (Unix seconds). Operate MySQL failover and backups separately.

For an existing v1 cluster, drain writes, back up the database and run the [lease cursor migration](../deploy/mysql-lease-upgrade.sql) once before raising `mysql.generation`. New installations use the complete schema. Each replica pulls directory and lease changes independently of its write queue. Every 60 seconds by default, `mysql.auditSeconds` triggers a comparison of keys, revisions, deadlines and content digests. Inspect `directory_revision`, `lease_revision` and `pending` on `/syncz`. Local acknowledgement allows temporary replica lag.

Give each Server a private persistent `mysql.stateDir` (default `.bard-registry`). Registrations become visible after local SQLite commit. Each batch replicates up to 64 nodes. Updates coalesce per node. At `mysql.maxPending` (default 10000), new nodes receive 507 while active nodes can still update. An approved replica can restart offline with the same volume. First startup and policy changes require MySQL. Keep clocks synchronized and increment the policy generation on upgrade. During a shared outage, daemons with multiple addresses asynchronously report to the remaining replicas. Losing the local volume before replication can lose writes. Archive confirmation requires the shared store.

Networked daemons store their subscription in `.topology.db` beside the socket, with `.topology` for legacy responses. Restart with matching identity, certificates, sources, filters and addresses to recover an unexpired stale view. Session bodies remain at their sources.

## Daemon external storage

Choose one `storage` backend in each publishing and consuming daemon's JSON configuration. Omitting storage keeps live peer reads available. Use `bard upload` or enable `autoArchive` on selected sources. Agents continue to use `bard upstream` and `bard fetch`.

| Backend | Server scope policy | Session data path |
| --- | --- | --- |
| Direct S3 | `"archives":{"demo":"s3"}` | Daemons read and write objects directly. No Archive process is required. |
| HTTP archive | `"archives":{"demo":"archive.internal:7401"}` | Daemons call `bard archive` or a service implementing the [Bard v2 protocol](02-transfer.md). |

The server keeps directory metadata and call evidence only. Set `"catalog":"/var/lib/bard/catalog.json"` on a single server and make the directory writable. Replicas use MySQL. Select one backend per scope. Upgrade the server before both daemons. Switching policies requires republishing archive references and does not migrate objects.

### Direct S3

Merge these fields into both daemon configurations. Replace the bucket, region and endpoint. Use the same private bucket and endpoint on both sides. Supply a hostname and optional port. HTTPS is the default. Only loopback IPs with a port allow `insecure: true`.

```json
{
  "scope": "demo",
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
- **Bucket permissions govern direct access by credential holders.** Bard checks directory visibility, object readers and expiration. Scope IAM grants carefully because raw credentials can bypass Bard. Choose HTTP for centralized reader enforcement. Configure bucket lifecycle rules, including noncurrent versions on versioned buckets.
- Each session overwrites one object. Cache hits use HEAD to recheck the digest, readers and expiration. Legacy objects and large reader lists require GET. Run `bard finalize` before destroying a sandbox. Direct mode reads the full object back and verifies its contents.

### Compatible HTTP service

```json
{
  "scope": "demo",
  "storage": {"type": "http", "endpoint": "archive.internal:7401"}
}
```

The legacy `"archive":"archive.internal:7401"` setting still works. Use only one form. Implement `PUT /v2/sessions/NODE/ALIAS`, versioned GET and conditional GET. Use a host and port without a scheme or path. The default is mTLS with the certificate identity `archive.demo.bard`. Plain HTTP requires `auth.mode=none` on a trusted isolated network.

### S3 behind the standalone Archive service


Create a private bucket. Only Archive needs `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and optionally `AWS_SESSION_TOKEN`. For the mTLS scope below grant GetObject and PutObject on `bard/v1/demo/*`. Adapt the bucket, region, endpoint and certificate paths in this complete `archive.json` example.

```json
{
  "scope": "demo",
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

Run `bard archive /etc/bard/archive.json`. Supply the S3 hostname and optional port without a scheme. HTTPS is the default. Only loopback IPs allow `insecure: true`. For volatile storage replace the entire `storage` object with `{"type":"memory"}`. Changing backends does not migrate existing objects.

| Process | Matching settings |
| --- | --- |
| Server | `"archives": {"demo": "archive.internal:7401"}`, plus a writable `catalog` file for a standalone directory or `mysql` for replicas |
| Source and consumer daemons | `"scope": "demo"` and `"archive": "archive.internal:7401"`. Both must be able to reach Archive |
| Archive | Use the same scope and a certificate covering `archive.demo.bard`. Only Archive accesses the bucket |

JSON configurations default to mTLS. Certificate names are `registry.bard`, `archive.SCOPE.bard` and `NODE.SCOPE.bard`. Use the same authentication mode across the deployment. When moving from the unauthenticated loopback example to mTLS, switch all processes together and use separate storage. The [certificate fixture](../scripts/demo.sh) is for isolated tests.

## Automatic uploads and size limits

Merge this fragment into the publishing daemon's mTLS configuration. When a plugin reports a new session, the daemon locates it by native ID. This example grants bob in the same scope access to the published Pi sessions.

```json
{
  "storage": {"type":"http", "endpoint":"archive.internal:7401"},
  "otlpListen": "127.0.0.1:4318",
  "autoPublish": {
    "pi": {
      "path": "/srv/job/.pi/agent/sessions",
      "readers": ["bob"],
      "autoArchive": true
    }
  }
}
```

- `autoArchive` defaults to off. When enabled, a background upload follows two observations of the same version. Use absolute paths to directories for dsh and Pi and to a SQLite file for OpenCode. The default exports visible text. With `native: true`, snapshots can include prompts, tool results and secrets.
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

Check the upload exit code, confirm `retrieval` is `http`, compare the directory's `version` with the upload result and verify the required calls are present. On an authorized consumer, run `bard fetch NODE/ALIAS` and inspect the returned file. Use a fresh cache and confirm `cached` is `false` when testing remote storage. Only the latest successful snapshot is served for an ID. Revocation cannot recall downloaded copies.

[Automatic publication](06-auto-publish.md) · [Archive protocol](02-transfer.md) · [Network and authentication](08-trusted.md) · [MySQL failover](04-cluster.md)

## Topology query cache

Related subscriptions share a scope index with one visible revision per node. For the legacy endpoint, each Server caches filtered JSON for full and unchanged responses in memory. The cache holds up to 1,024 views and 32 MiB of response buffers per process. It evicts the least recently used views and serves oversized responses without caching them. It requires no database migration or Daemon changes.

Every request still checks identity and lease validity. Views are scoped to the requesting node when mTLS, server filters or unresolved parent hints apply. Use a revision only with the same identity and Scope. Filters must produce deterministic results since cache hits skip filter execution. Directory updates and expiry invalidate reuse. Heartbeat renewal alone preserves the view. A replica can still lag behind another replica during synchronization.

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

On Bob's node, run `bard topology --session alice/ALIAS` with the actual session ID. Alice's Pi session should show `project`, `role`, `issue`, `audience` and `local`. The first three fields follow the descriptor through the existing directory leases and archive retention rules. The last two exist only in the respective views. Metadata edits leave the snapshot hash unchanged.

- `node` selects the reporting or requesting node and `scope` selects the collaboration scope. A mismatch skips that step. `match` requires exact equality on every specified field and combines with `harness`. The `set` plugin merges `values` into reports or readable sessions.
- Topology stages also support `filter`. Choose `include` or `exclude` and provide at least one of nonempty `match`, `harness` or boolean `readable`. Removing a session prunes related references. Keep read authorization separate from filtering. Never grant access based on self-reported metadata.
- Each session allows up to 32 string pairs and 2048 bytes of encoded JSON. Keys match `^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,63}$`. Values allow up to 256 bytes of UTF-8 without control characters. Keep secrets out of metadata.
- Upgrade Server, Archive and all Daemons before enabling the fields. Keep filters identical across MySQL replicas and increment `mysql.generation` for policy changes. Processing errors block unfiltered responses. The Daemon marks the last good cache stale until a successful sync.

Built-ins ship in the binary. Custom Go extensions require registration and a rebuild. See the [developer guide](../internal/extension/README.md).

## Add a harness

The [adapter guide](../internal/harness/README.md) covers detection, plugin and Skill installation, and session sources. Built-in adapters ship with the Bard executable.
