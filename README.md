<div align="center">

# Bard

**Session discovery and on-demand retrieval across coding agents**

English · [简体中文](README.zh-CN.md)

[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-007d9c)](go.mod)
[![Node.js 22+](https://img.shields.io/badge/Node.js-22%2B-43853d)](plugins/package.json)
[![OpenTelemetry](https://img.shields.io/badge/Tracing-OpenTelemetry-425980)](docs/05-otel.md)

[Quick start](#quick-start) · [Examples](samples/README.md) · [Paper](book/en/README.md) · [PDF](docs/editions/bard-en-v4.pdf) · [Contributing](#contributing)

</div>

When several coding agents work together, requirements, design decisions and test results end up in separate sessions. A short handoff can leave the next agent investigating a constraint someone already resolved. Passing every transcript along consumes space the agent needs for its current task.

**Bard helps a coding agent find the upstream sessions relevant to its current assignment and consult the original records on demand.** Plugins observe delegations and returned results to connect sessions automatically. The agent can inspect the sources, fetch a selected session to disk and use its existing search tools to read relevant passages.

Bard supports **DeepSeek Harness (dsh), OpenCode and Pi**. Each tool keeps its native sessions, and you can keep your existing orchestration.

## Quick start

Run a separate server and daemon on one machine and connect an existing coding agent. You need Go 1.23+, Node.js 22+, npm and at least one harness with a configured model. Run the following commands from the repository root after cloning.

```sh
git clone https://github.com/jobop/bard.git
cd bard
go build -o bard ./cmd/bard
```

### 1. Start the server

Start the directory service in the first terminal and leave it running.

```sh
./bard server --auth none --listen 127.0.0.1:8080
```

This configuration uses unauthenticated HTTP. Use it only on a trusted single-user machine. For multiple hosts, review [network and access settings](docs/08-trusted.md) first.

### 2. Start the daemon on the harness host

In a second terminal, connect the daemon to the server. Keep only the source flags you want to share. These are the default paths for each harness.

```sh
./bard daemon --server 127.0.0.1:8080 \
  --pi-dir "$HOME/.pi/agent/sessions" \
  --opencode-db "$HOME/.local/share/opencode/opencode.db" \
  --dsh-dir "$HOME/.dsh/sessions"
```

For local use, you can replace steps 1 and 2 with `./bard daemon`. It embeds the directory and locates local sessions automatically.

### 3. Install the plugin and skill, then start your harness

In a third terminal, run `export PATH="$PWD:$PATH"` so the agent can invoke `bard`. Pick your harness below, install once and start a new session. The repository includes a [prebuilt npm package](plugins/README.md). Multiple harnesses on the same machine can share one daemon.

| Harness | Install the plugin and skill | Start |
| --- | --- | --- |
| Pi | `npx --yes "file:$PWD/plugins/bard-otel-0.1.0.tgz" pi` | `pi` |
| OpenCode | `npx --yes "file:$PWD/plugins/bard-otel-0.1.0.tgz" opencode` | `opencode` |
| dsh | `npx --yes "file:$PWD/plugins/bard-otel-0.1.0.tgz" dsh` | `dsh headless "Describe this project"` |

After installation you can switch to your project directory before launching the harness. Restart any running harness. The dsh installer defaults to the `headless` profile. Append the profile name to install into another one, for example `dsh tui`.

### 4. Verify the connection

Send a message in the harness, wait a few seconds and run this command from another terminal.

```sh
./bard topology
```

- Look for `stale: false` and an entry under `sessions` whose `harness` matches the tool you started.
- For an entry with `readable: true`, use its key in `./bard fetch NODE/ALIAS`. The returned `path` points to the verified local session file.
- To verify delegation, have an instrumented agent delegate work and ask the recipient to run `bard upstream` through its shell. Opening two independent windows creates no upstream edge. See the [collaboration examples](samples/README.md).

## How it works

![The directory tracks metadata. Session files move directly between daemons or via an optional archive.](book/en/assets/architecture.png)

- **Discover by invocation.** Plugins report OpenTelemetry events. If A receives B’s result before dispatching C, B becomes a candidate for C. Simply starting B first is insufficient.
- **Fetch on demand.** The daemon caches directory metadata and retrieves a selected snapshot directly from its source or archive. A matching hash allows reuse. Session bodies bypass the directory server.
- **Keep control separate.** Historical instructions are evidence. The current agent still needs authority to act. The receiving harness determines which excerpts enter the context window.

> [!IMPORTANT]
> Use local mode only in a trusted single-user environment. The loopback event receiver cannot authenticate local processes. Review records for secrets before sharing them. Native exports may include tool output and private metadata. Removing a directory entry cannot recall copies already delivered.

## Documentation and research

| Goal | Start here |
| --- | --- |
| Understand the design | [English paper](book/en/README.md) · [中文论文](book/zh/README.md) · [Downloads](book/README.md) |
| Review the experiments | [Retry rules](book/en/handoff-study.md) · [11 patterns](book/en/topology-study.md) · [Large sessions](book/en/window-study.md) |
| Explore the protocols | [Discovery](docs/01-topology.md) · [Transfer](docs/02-transfer.md) · [Agent CLI](docs/03-agent.md) |
| Deploy across machines | [Local and trusted modes](docs/08-trusted.md) · [Archive before teardown](docs/06-auto-publish.md) · [MySQL cluster](docs/04-cluster.md) |
| Configure and upgrade | [Operations guide](docs/09-operations.md) · [Runtime discovery](docs/05-otel.md) |

The paper is bilingual. Detailed operations guides and sample instructions are in Chinese.

## Contributing

Include the harness version, a minimal reproduction and the expected upstream set when reporting a discovery issue. Use synthetic records and keep credentials and private sessions out of reports. Run the checks relevant to your change from the repository root.

```sh
go vet ./...
go test -race ./...
(cd plugins && npm ci && npm test && npm run test:package)
bash samples/run.sh serial swarm
```

For paper edits, update the paired Markdown chapters in [book/en](book/en) and [book/zh](book/zh) and keep [SUMMARY.md](book/SUMMARY.md) in sync. [GitBook Git Sync](.gitbook.yaml) reads the book from `book/` on `main`. The [PDF and HTML editions](docs/editions) are versioned snapshots.
