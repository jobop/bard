<div align="center">

# Bard

**Context management for multi-agent systems**

English · [简体中文](README.zh-CN.md)

[![CI](https://github.com/jobop/bard/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/jobop/bard/actions/workflows/ci.yml)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-007d9c)](go.mod)
[![Node.js 22+](https://img.shields.io/badge/Node.js-22%2B-43853d)](plugins/package.json)
[![OpenTelemetry](https://img.shields.io/badge/Tracing-OpenTelemetry-425980)](docs/05-otel.md)

[Quick start](#quick-start) · [SDK guide](sdk/README.md) · [SDK versions](sdk/CHANGELOG.md) · [Reference](docs/reference.md) · [Examples](samples/README.md) · [Paper](book/en/README.md) · [PDF](docs/editions/bard-en-v9.pdf) · [Contributing](#contributing)

</div>

When agents work together, the evidence behind a decision often spans several sessions. One agent might research a topic, another assess the risks and a third make a recommendation. The third agent needs to check the basis for a risk assessment. The handoff may contain only the conclusion, while the full research history could fill its context window.

**Bard helps agents find relevant upstream sessions and consult the original records on demand.** Plugins observe task delegation and returned results to connect sessions automatically. An agent can review the available sources, download a selected session and search it locally for the passages it needs.

Bard currently integrates with **DeepSeek Harness (dsh), OpenCode and Pi**. Each agent keeps its native sessions, and you can keep your existing orchestration.

## Quick start

| Use case | First step |
| --- | --- |
| Pi, OpenCode or dsh on one machine | Install Bard and run `bard daemon` |
| Team deployment | Start the services and point each daemon at them |
| Python or TypeScript application | [Install the SDK](sdk/README.md) to connect directly |

### Run locally

Download the archive for your platform from [Releases](https://github.com/jobop/bard/releases), verify `SHA256SUMS`, and put the executable on PATH. To build from source with Go 1.23+, run `go build -o bard ./cmd/bard` in the repository root. On Windows run `go build -o bard.exe ./cmd/bard` and use an AF_UNIX-capable system with a private NTFS directory.

```sh
bard daemon
```

Accept the plugin and Skill installation prompt, leave the daemon running and restart your harness. The harness supplies the model. The daemon includes a registry and a file-backed Store.

### Connect a team

These commands target the current source. For a released binary, follow its [tagged documentation](https://github.com/jobop/bard/releases).

```sh
# In an empty working directory
bard server --all
# In another terminal
bard daemon --server http://127.0.0.1:8080 --store http://127.0.0.1:8081
```

Open the [topology UI](http://127.0.0.1:8082/web/). For multiple hosts use [server YAML](docs/reference.md#server-yaml) and reachable addresses. Authentication is off by default. Restrict access to trusted networks.

**Providing a Store enables visible text publication for plugin-bound sessions.** Set explicit source flags to limit the harnesses. For read-only access to unauthenticated HTTP(S) Stores, supply only `--server`. See [installation and sharing options](docs/08-trusted.md).

### Verify the connection

Run `bard doctor --test` to inspect plugin files and verify an isolated handoff without a model. To check a live deployment, delegate a task from a harness, check `bard topology` for `stale: false` and run `bard upstream` in the receiving agent's shell. Opening unrelated windows does not create a call.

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

[Development and release guide](CONTRIBUTING.md) · [Test matrix](docs/testing.md)
