# Bard configuration reference

[简体中文](reference.zh-CN.md) · [Quick start](../README.md#quick-start)

## Choose what survives a restart

The Server tracks session metadata and calls. Archive stores uploaded session snapshots. These are independent choices. Even with MySQL, a temporary sandbox must upload its sessions before it exits if another agent will need them.

| Deployment | Directory | Session content |
| --- | --- | --- |
| Local development | In-memory directory inside `bard daemon` | Native harness files or database |
| Long-running hosts | One in-memory Server | Direct reads from the source daemon |
| Temporary sandboxes | One Server with a local `catalog`, or MySQL | Upload to Archive before teardown. Choose S3 for persistence |
| Replicated directory | Servers share a writable MySQL endpoint | Source reads and Archive can coexist |

A single Server needs no database. Online daemons register again after a restart. A local `catalog` preserves archive references and their recorded call evidence, excluding transient live state. OpenCode's SQLite database is a source for the daemon.

## Try a separate archive on one machine

Use three terminals under the same account. Stop any other daemon using the default socket first. This example uses loopback and the default topic. Use `--auth none` only on a trusted single-user machine. Any process with access to these plaintext HTTP endpoints can impersonate a node.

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
2. Copy the [complete server example](../deploy/server.json.example). Set the certificates, nodes and topics. Remove `archives` if unused. Remove `catalog` when setting `mysql`. The following fragment belongs in the Server configuration.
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

Set `passwordEnv` to the name of an environment variable. TCP uses TLS with hostname verification and uses system roots if `mysql.ca` is omitted. For a local database replace `address` with an absolute `socket` path. In the daemon configuration replace `server` with `"servers": ["registry-a.internal:7400", "registry-b.internal:7400"]`. Probe each replica via `GET /readyz` and stop routing to replicas that lose database synchronization. Operate MySQL failover and backups separately.

## Store sessions in S3-compatible storage

Create a private bucket. Only Archive needs `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and optionally `AWS_SESSION_TOKEN`. For the mTLS topic below grant GetObject and PutObject on `bard/v1/demo/*`. Adapt the bucket, region, endpoint and certificate paths in this complete `archive.json` example.

```json
{
  "topic": "demo",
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
| Source and consumer daemons | `"topic": "demo"` and `"archive": "archive.internal:7401"`. Both must be able to reach Archive |
| Archive | Use the same topic and a certificate covering `archive.demo.bard`. Only Archive accesses the bucket |

JSON configurations default to mTLS. Certificate names are `registry.bard`, `archive.TOPIC.bard` and `NODE.TOPIC.bard`. Use the same authentication mode across the deployment. When moving from the unauthenticated loopback example to mTLS, switch all processes together and use separate storage. The [certificate fixture](../scripts/demo.sh) is for isolated tests.

## Automatic uploads and size limits

Merge this fragment into the publishing daemon's mTLS configuration. When a plugin reports a new session, the daemon locates it by native ID. This example grants bob in the same topic access to the published Pi sessions.

```json
{
  "archive": "archive.internal:7401",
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

`finalize` reads and publishes the latest snapshot. The server reconstructs the requested invocations and their known upstreams from archived evidence alone. The daemon verifies the digest via conditional GET and checks the source again. Require exit code 0 and `confirmed: true`. Unobserved events cannot be verified. Finalize each required session separately. In-memory storage still loses data on restart.

Check the upload exit code, confirm `retrieval` is `http`, compare the directory's `version` with the upload result and verify the required calls are present. On an authorized consumer, run `bard fetch NODE/ALIAS` and inspect the returned file. Use a fresh cache and confirm `cached` is `false` when testing remote storage. Only the latest successful snapshot is served for an ID. Revocation cannot recall downloaded copies.

[Automatic publication](06-auto-publish.md) · [Archive protocol](02-transfer.md) · [Network and authentication](08-trusted.md) · [MySQL failover](04-cluster.md)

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
    {"name":"set","options":{"node":"bob","match":{"role":"research"},"values":{"scope":"team"}}}
  ]
}
```

**Consuming Daemon** labels team sources after downloading a changed topology and before replacing its cache.

```json
{
  "topologyPostprocessors": [
    {"name":"set","options":{"match":{"scope":"team"},"values":{"local":"yes"}}}
  ]
}
```

On Bob's node, run `bard topology`. Alice's Pi session should show `project`, `role`, `issue`, `scope` and `local`. The first three fields follow the descriptor through the existing directory leases and archive retention rules. The last two exist only in the respective views. Metadata edits leave the snapshot hash unchanged.

- `node` selects the reporting or requesting node and `topic` selects the collaboration scope. A mismatch skips that step. `match` requires exact equality on every specified field and combines with `harness`. The `set` plugin merges `values` into reports or readable sessions.
- Topology stages also support `filter`. Choose `include` or `exclude` and provide at least one of nonempty `match`, `harness` or boolean `readable`. Removing a session prunes related references. Keep read authorization separate from filtering. Never grant access based on self-reported metadata.
- Each session allows up to 32 string pairs and 2048 bytes of encoded JSON. Keys match `^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,63}$`. Values allow up to 256 bytes of UTF-8 without control characters. Keep secrets out of metadata.
- Upgrade Server, Archive and all Daemons before enabling the fields. Keep filters identical across MySQL replicas and increment `mysql.generation` for policy changes. Processing errors block unfiltered responses. The Daemon marks the last good cache stale until a successful sync.

Built-ins ship in the binary. Custom Go extensions require registration and a rebuild. See the [developer guide](../internal/extension/README.md).

## Add a harness

The [adapter guide](../internal/harness/README.md) covers detection, plugin and Skill installation, and session sources. Built-in adapters ship with the Bard executable.
