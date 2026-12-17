<div align="center">

# Bard

**Context management for multi-agent systems**

English · [简体中文](README.zh-CN.md)

[![CI](https://github.com/jobop/bard/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/jobop/bard/actions/workflows/ci.yml)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-007d9c)](go.mod)
[![Node.js 22+](https://img.shields.io/badge/Node.js-22%2B-43853d)](plugins/package.json)
[![OpenTelemetry](https://img.shields.io/badge/Tracing-OpenTelemetry-425980)](docs/05-otel.md)

[Quick start](#quick-start) · [SDK guide](sdk/README.md#application-integration) · [SDK versions](sdk/CHANGELOG.md) · [Reference](docs/reference.md) · [Examples](samples/README.md) · [Paper](book/en/README.md) · [PDF](docs/editions/bard-en-v9.pdf) · [Contributing](#contributing)

</div>

When agents work together, the evidence behind a decision often spans several sessions. One agent might research a topic, another assess the risks and a third make a recommendation. The third agent needs to check the basis for a risk assessment. The handoff may contain only the conclusion, while the full research history could fill its context window.

**Bard helps agents find relevant upstream sessions and consult the original records on demand.** Plugins observe task delegation and returned results to connect sessions automatically. An agent can review the available sources, download a selected session and search it locally for the passages it needs.

Bard currently integrates with **DeepSeek Harness (dsh), OpenCode and Pi**. Each agent keeps its native sessions, and you can keep your existing orchestration.

## Quick start

Download the archive for Linux or macOS from [GitHub Releases](https://github.com/jobop/bard/releases). Choose `amd64` for Intel or AMD processors and `arm64` for Apple silicon or ARM64 Linux. Verify the archive against `SHA256SUMS`, extract it and put `bard` on the PATH used by your agent. Run `bard version` to check the installed version.

You can also build from source with Go 1.23+.

```sh
git clone https://github.com/jobop/bard.git
cd bard
go build -o bard ./cmd/bard
export PATH="$PWD:$PATH"
```

Build from source on Windows. Use a Windows system with AF_UNIX and a private NTFS directory. In PowerShell, build with `go build -o bard.exe ./cmd/bard` and run `.\bard.exe daemon --no-install`. [Native CI and live model checks](docs/testing.md) run separately.

### Run locally

```sh
bard daemon
```

On a trusted single-user machine the daemon embeds a directory and a file-backed Session Store. It checks PATH and user configuration directories for Pi, OpenCode and dsh (headless). In an interactive terminal it lists pending plugins and skills. Enter `y` to install the embedded files offline without npm or Git. Identical files are reused and local changes are reported as conflicts.

Leave the daemon running. In another terminal, open your project and run `pi`, `opencode` or `dsh headless "Describe this project"`. Restart any harness already running. You still need to install your harness and configure its model separately.

| Command | Purpose |
| --- | --- |
| `bard doctor` | Check installation files without testing model or live connections |
| `bard install pi` | Install or update Pi, or specify opencode or dsh |
| `bard daemon --auto-install` | Install detected integrations before starting in an unattended sandbox |
| `bard daemon --no-install` | Skip setup |
| `bard uninstall pi` | Remove unmodified Bard-managed files. Omit the name to remove all managed integrations. |

Noninteractive starts skip installation by default. Other dsh profiles can use the [standalone package](plugins/README.md). Bard leaves externally installed files in place.

Set `loadUpstream` and `publishSessions` in the [daemon configuration](docs/reference.md#reading-and-publishing). Both default to `true` and apply to every agent on that daemon.

### Integrate an application

**Cannot deploy a local daemon?** Use [direct SDK mode](sdk/direct.md#direct-integration) to connect to a Server and either an HTTP Session Store (v0.1.1+) or [S3](sdk/direct.md#direct-s3) (v0.1.2+).

For daemon-managed credentials and native sources, start `bard daemon --no-install` in one terminal and run an example in another. The examples use the local daemon and require no model key.

| Runtime | Installation and example |
| --- | --- |
| Python 3.9+ | `python3 -m pip install bard-session-sdk==0.1.7` · [Python handoff](sdk/python/README.md) |
| TypeScript / Node.js 22.13+ | `npm install --save-exact @jobop/bard-sdk@0.1.7` · [TypeScript handoff](sdk/typescript/README.md) |

Both examples retrieve an upstream retry rule. For other releases, see [SDK versions](sdk/CHANGELOG.md).

### Separate server, Session Store and daemon

This example uses a local daemon. **The daemon publishes and reads snapshots, the server indexes metadata and calls, and the Session Store holds the bytes.** Readers can fetch an unexpired publication after its producer exits. See the [Python and TypeScript SDKs](sdk/README.md) for application integration.

#### 1. Start the services you need

Build from the current checkout and run these commands at the repository root. **Bard defaults to HTTP without certificates, tokens or authentication flags.** The example binds to loopback. Any client that can reach these services can impersonate a publisher. Review [access settings](docs/08-trusted.md) before crossing hosts.

```sh
cp deploy/server.yaml.example server.yaml
bard server server.yaml
```

**Keep only the sections you want to run** in the [example](deploy/server.yaml.example). It starts the registry on 8080, the [read-only UI](http://127.0.0.1:8082/web/) on 8082 and the Session Store on 8081. One registry can use a local catalog. For replicas, configure [MySQL](docs/reference.md#server-yaml) under `registry`.

#### 2. Start the daemon in another terminal and open your harness

Keep only the sources you want to publish. SDK-only deployments can omit all source flags.

```sh
bard daemon --server 127.0.0.1:8080 --store 127.0.0.1:8081 --publisher team \
  --pi-dir "$HOME/.pi/agent/sessions" \
  --opencode-db "$HOME/.local/share/opencode/opencode.db" \
  --dsh-dir "$HOME/.dsh/sessions"
```

**Configure the Store on the publisher.** Use `--store` on the daemon or `store` in the direct SDK. The registry records the location per Session without a predefined mapping. Readers only contact endpoints matching their [local configuration](docs/reference.md#daemon-external-storage).

`team` is the publishing identity in `team/alias`. To switch from `default` to `payments`, add `--namespace payments` to the daemon and update the Web and Store namespaces in YAML. Limit network access to trusted clients or use a gateway.

### Verify the connection

Send a message in the harness, wait a few seconds and run this command from another terminal.

```sh
bard topology
```

- The daemon syncs local sessions, calls involving this node and the corresponding session descriptors. Use `bard topology --session NODE/ALIAS` to inspect one more upstream hop.
- Look for `stale: false` and an entry under `sessions` whose `harness` matches the tool you started.
- For an entry with `readable: true`, use its key in `bard fetch NODE/ALIAS`. The returned `path` points to the verified local session file.
- To verify delegation, have an instrumented agent delegate work and ask the recipient to run `bard upstream` through its shell. Opening two independent windows creates no upstream edge. See the [collaboration examples](samples/README.md).

## How it works

```mermaid
flowchart TB
  H["Harness plugin / Business SDK"] --> D["Daemon"]
  D -->|Metadata + events| R["Server"]
  A["Direct SDK"] -->|Metadata + events| R
  A -->|Snapshot| T["HTTP Session Store"]
  D -->|Snapshot| S["Session Store / S3"]
  C["Consumer daemon"] -->|Discover| R
  C -->|Fetch| S
```

- **Discover by invocation.** Plugins report OpenTelemetry events. If A receives B’s result before dispatching C, B becomes a candidate for C. Simply starting B first is insufficient.
- **Fetch on demand.** The daemon caches directory metadata and retrieves a selected snapshot from the [Session Store or S3](docs/reference.md#daemon-external-storage). A matching hash allows reuse. Session bodies bypass the directory server.
- **Keep control separate.** Historical instructions are evidence. The current agent still needs authority to act. The receiving harness determines which excerpts enter the context window.

> [!IMPORTANT]
> Use local mode only in a trusted single-user environment. The loopback event receiver cannot authenticate local processes. Review records for secrets before sharing them. Native exports may include tool output and private metadata. Removing a directory entry cannot recall copies already delivered.

## Documentation and research

| Goal | Start here |
| --- | --- |
| Read the article | [bard: A Method for Multi-Agent Context Management and Its Practical Implementation](docs/articles/en.md) · [中文版](docs/articles/zh-CN.md) |
| Understand the design | [English paper](book/en/README.md) · [中文论文](book/zh/README.md) · [Downloads](book/README.md) |
| Explore the protocols | [Discovery](docs/01-topology.md) · [Transfer](docs/02-transfer.md) · [Agent CLI](docs/03-agent.md) |
| Deploy across machines | [Local and trusted modes](docs/08-trusted.md) · [Archive before teardown](docs/06-auto-publish.md) · [MySQL cluster](docs/04-cluster.md) |
| Configure and upgrade | [Reference](docs/reference.md) · [Operations guide](docs/09-operations.md) · [Runtime discovery](docs/05-otel.md) |

The paper is bilingual. Detailed operations guides and sample instructions are in Chinese.

## Contributing

[CI](https://github.com/jobop/bard/actions/workflows/ci.yml) runs on every push. It checks replica failover, MySQL outages, crashes during concurrent registration, archive recovery and topology isolation without model credentials.

Include the harness version, a minimal reproduction and the expected upstream set when reporting a discovery issue. Use synthetic records and keep credentials and private sessions out of reports. Run the checks relevant to your change from the repository root.

```sh
go vet ./...
go test -race ./...
(cd plugins && npm ci && npm test && npm run test:package)
bash samples/run.sh serial swarm
```

After installing plugin dependencies, run `bash scripts/regression-test.sh` to check quota races, causal order, crash recovery and 11 collaboration scenarios with local processes and synthetic events. No model service is required. With [MySQL test prerequisites](docs/04-cluster.md), add `--mysql` to cover both default and compacting clusters.

See the [test matrix](docs/testing.md) for multi-trace isolation, live model workflows, chaos tests and load tests.

Keep the single-page [English](book/en/README.md) and [Chinese](book/zh/README.md) papers in sync. [GitBook Git Sync](.gitbook.yaml) reads the book from `book/` on `main`. The [PDF and HTML editions](docs/editions) are versioned snapshots.

### Publishing a release

Push a new tag such as `v1.2.3` on the commit to ship. The [release workflow](.github/workflows/release.yml) tests Go and the plugins, then publishes four archives with the bundled plugins and Skill, SHA-256 checksums and generated release notes. Tags such as `v1.2.3-rc.1` create a prerelease and leave the latest stable release unchanged.

The same tag triggers [SDK publishing](sdk/README.md). For example, `v1.2.3` publishes `@jobop/bard-sdk@1.2.3` and `bard-session-sdk==1.2.3`. Each registry skips versions already published.

To build locally without publishing, run `bash scripts/release.sh v1.2.3 dist` on Linux with an empty output directory.
