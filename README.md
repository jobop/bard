<div align="center">

# Bard

**Recover the evidence behind a coding agent’s handoff.**

English · [简体中文](README.zh-CN.md)

[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-007d9c)](go.mod)
[![Node.js 22+](https://img.shields.io/badge/Node.js-22%2B-43853d)](plugins/package.json)
[![OpenTelemetry](https://img.shields.io/badge/Tracing-OpenTelemetry-425980)](docs/05-otel.md)

[Quick start](#quick-start) · [Examples](samples/README.md) · [Paper](book/en/README.md) · [PDF](docs/editions/bard-en-v3.pdf) · [Contributing](#contributing)

</div>

A handoff says “retry gateway failures.” Does that include a suspended merchant returning 503? **Bard** lets the agent writing the client find the session where the gateway owner settled that question, fetch a verified snapshot and search for the exact rule.

Bard is a Go prototype for **DeepSeek Harness (dsh), OpenCode and Pi**. Each agent keeps its own session. Your orchestrator controls the work. Bard discovers potential sources from actual calls and puts the selected records on disk.

## Quick start

Use Go 1.23+, Node.js 22+ and npm. Run the examples on Linux with Bash and OpenSSL 3.

```bash
git clone https://github.com/jobop/bard.git
cd bard
go build -o bard ./cmd/bard
export PATH="$PWD:$PATH"
(cd plugins && npm ci && npm run build)
```

### Try a handoff without a model key

```bash
bash samples/run.sh serial swarm
```

The runner starts a temporary directory server, two daemons and an archive. It uses sample sessions and real OpenTelemetry events to check direct reads and recovery. Each arrow points from the current invocation to its direct upstreams. Run `bash samples/run.sh` for all 11 patterns. The [live and full runs](samples/full/README.md) require a model gateway.

### Connect your agents

Run `bard daemon` in the foreground. On one machine it includes an in-memory directory. No server configuration, role map or database is required. In another terminal at the repository root, add the repository to `PATH` again and load the plugin for each participating harness.

| Harness | Load the plugin after building |
| --- | --- |
| Pi | Run `pi -e "$PWD/plugins/dist/pi.js"` from the repository root. |
| OpenCode | Copy `plugins/dist/opencode.js` to `.opencode/plugins/bard.js` in the target project and restart OpenCode. |
| dsh | Copy `plugins/dist/{package.json,dsh.js}` into the profile’s `node_modules/bard-otel/` directory. Register `bard-otel` in `cordis.patch.yml` with [the plugin configuration](docs/05-otel.md#启用). |

Install the [Bard skill](skills/bard/SKILL.md) in the receiving harness. Start agents after the daemon. In the receiving agent’s instrumented shell, run the following commands, replacing `alice/fix` with a readable ID returned by `upstream`.

```sh
bard upstream
bard fetch alice/fix
```

`fetch` returns JSON with a local `path`, format and content hash. Search that file for the missing decision and limit the excerpts returned to the model. If the list is empty, inspect `bard local` and `bard topology`. Two unrelated sessions on one machine have no upstream relationship by default.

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
(cd plugins && npm test)
bash samples/run.sh serial swarm
```

For paper edits, update the paired Markdown chapters in [book/en](book/en) and [book/zh](book/zh) and keep [SUMMARY.md](book/SUMMARY.md) in sync. [GitBook Git Sync](.gitbook.yaml) reads the book from `book/` on `main`. The [PDF and HTML editions](docs/editions) are versioned snapshots.
