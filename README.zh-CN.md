<div align="center">

# Bard

**跨 Coding Agent 的会话发现与按需读取**

[English](README.md) · 简体中文

[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-007d9c)](go.mod)
[![Node.js 22+](https://img.shields.io/badge/Node.js-22%2B-43853d)](plugins/package.json)
[![OpenTelemetry](https://img.shields.io/badge/Tracing-OpenTelemetry-425980)](docs/05-otel.md)

[快速开始](#快速开始) · [协作样例](samples/README.md) · [中文论文](book/zh/README.md) · [PDF](docs/editions/bard-zh-v4.pdf) · [参与贡献](#参与贡献)

</div>

多个 Coding Agent 协作时，需求、设计决策和测试结果往往分散在不同工具的会话里。接手的 Agent 如果只拿到一段摘要，遇到遗漏的约束就得重新调查。把所有历史都塞进模型窗口，又会挤占当前任务需要的空间。

**Bard 让接手的 Agent 找到与本次任务有关的上游会话，按需查阅原始记录。** 它通过插件观察实际委派和结果返回，自动建立会话之间的关系。Agent 可以先查看来源，再把选中的会话下载到本地，用已有的搜索工具读取相关片段。

Bard 支持 **DeepSeek Harness（dsh）、OpenCode 和 Pi**。每个工具继续保存自己的原生会话，你可以沿用现有的任务编排方式。

## 快速开始

下面在同一台机器上启动独立的 Server 和 Daemon，并接入一个已有的 Coding Agent。需要 Go 1.23+、Node.js 22+、npm，以及至少一个已配置模型的 Harness。后续命令都从仓库根目录执行。

```sh
git clone https://github.com/jobop/bard.git
cd bard
go build -o bard ./cmd/bard
```

### 1. 启动 Server

在第一个终端启动目录服务，保持进程运行。

```sh
./bard server --auth none --listen 127.0.0.1:8080
```

此配置使用明文 HTTP 且无认证，仅限可信单用户环境。跨机部署请先阅读[网络与访问配置](docs/08-trusted.md)。

### 2. 启动 Harness 所在机器上的 Daemon

在第二个终端连接 Server。保留你希望共享的会话来源，删掉其余参数。以下路径为三个工具的默认值。

```sh
./bard daemon --server 127.0.0.1:8080 \
  --pi-dir "$HOME/.pi/agent/sessions" \
  --opencode-db "$HOME/.local/share/opencode/opencode.db" \
  --dsh-dir "$HOME/.dsh/sessions"
```

只在本机使用时，可以用一条 `./bard daemon` 代替前两步。它内置目录服务，自动定位本机会话，无需单独启动 Server。

### 3. 安装插件和 Skill，启动 Harness

在第三个终端执行 `export PATH="$PWD:$PATH"`，让 Agent 能调用 `bard`。从下表选择所用工具，先安装一次，再启动新会话。仓库已包含[预构建的 npm 包](plugins/README.md)，同一台机器上的多个 Harness 可以共用一个 Daemon。

| Harness | 安装插件和 Skill | 启动 |
| --- | --- | --- |
| Pi | `npx --yes "file:$PWD/plugins/bard-otel-0.1.0.tgz" pi` | `pi` |
| OpenCode | `npx --yes "file:$PWD/plugins/bard-otel-0.1.0.tgz" opencode` | `opencode` |
| dsh | `npx --yes "file:$PWD/plugins/bard-otel-0.1.0.tgz" dsh` | `dsh headless "介绍一下这个项目"` |

安装后可切换到自己的项目目录再启动 Harness。已运行的 Harness 需要重启。dsh 默认安装到 `headless`，使用其他 profile 时在安装命令末尾加上名称，例如 `dsh tui`。

### 4. 验证接入

在 Harness 里发送一条消息，等几秒后在另一个终端运行以下命令。

```sh
./bard topology
```

- `stale: false` 表示目录缓存有效。`sessions` 中的 `harness` 应与启动的工具一致。
- 找到 `readable: true` 的记录，把它在 `sessions` 中的键代入 `./bard fetch NODE/ALIAS`。返回的 `path` 是已校验的本地会话文件。
- 要验证协作关系，让接入 Bard 的 Agent 委派任务，再让接手方通过 Shell 执行 `bard upstream`。单独打开两个窗口不会自动建立上下游关系。可参考[协作样例](samples/README.md)。

## 工作原理

![Server 维护目录，Daemon 直连传输快照或通过独立归档服务恢复](book/zh/assets/architecture.png)

- **按本次调用发现上游。** 插件通过 OpenTelemetry 上报事件。A 收到 B 的结果后派给 C，B 才能沿这条路径成为 C 的候选上游。仅凭 B 启动得早无法推断依赖。
- **按需取回会话。** Daemon 缓存目录信息，直接从源端或归档服务获取选中的快照，内容哈希一致时复用缓存。正文不经过目录 Server。
- **区分指令与数据。** 历史指令只作为证据，当前执行权另行判断。消费端 Harness 决定哪些片段进入模型窗口。

> [!IMPORTANT]
> 本机模式适用于可信的单用户环境。回环事件接收端无法验证本机进程身份。分享前请检查敏感信息，原生导出可能包含工具输出和私有元数据。删除目录登记无法收回已交付的副本。

## 文档与研究

| 目标 | 阅读入口 |
| --- | --- |
| 理解设计 | [中文论文](book/zh/README.md) · [English paper](book/en/README.md) · [双语下载](book/README.md) |
| 查看实验 | [重试规则](book/zh/handoff-study.md) · [11 种协作形态](book/zh/topology-study.md) · [大文件与窗口](book/zh/window-study.md) |
| 了解协议 | [拓扑发现](docs/01-topology.md) · [快照传输](docs/02-transfer.md) · [Agent CLI](docs/03-agent.md) |
| 跨机部署 | [本机与可信网络](docs/08-trusted.md) · [沙箱销毁前归档](docs/06-auto-publish.md) · [MySQL 集群](docs/04-cluster.md) |
| 配置与升级 | [操作指南](docs/09-operations.md) · [运行时发现](docs/05-otel.md) |

## 参与贡献

报告发现问题时，请附上 Harness 版本、最小复现步骤和预期的上游集合。用合成记录复现，避免公开凭证或私人会话。按改动范围在仓库根目录运行相关检查。

```sh
go vet ./...
go test -race ./...
(cd plugins && npm ci && npm test && npm run test:package)
bash samples/run.sh serial swarm
```

论文按对应章节维护在 [book/zh](book/zh) 和 [book/en](book/en)，调整目录时请同步更新 [SUMMARY.md](book/SUMMARY.md)。[GitBook Git Sync 配置](.gitbook.yaml)指向 `book/`，连接时选择 `main` 分支。[PDF 和 HTML](docs/editions) 按版本保存。
