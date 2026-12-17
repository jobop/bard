<div align="center">

# Bard

**面向多 Agent 协作的上下文管理**

[English](README.md) · 简体中文

[![CI](https://github.com/jobop/bard/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/jobop/bard/actions/workflows/ci.yml)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-007d9c)](go.mod)
[![Node.js 22+](https://img.shields.io/badge/Node.js-22%2B-43853d)](plugins/package.json)
[![OpenTelemetry](https://img.shields.io/badge/Tracing-OpenTelemetry-425980)](docs/05-otel.md)

[快速开始](#快速开始) · [配置参考](docs/reference.zh-CN.md) · [协作样例](samples/README.md) · [中文论文](book/zh/README.md) · [PDF](docs/editions/bard-zh-v9.pdf) · [参与贡献](#参与贡献)

</div>

多个 Agent 共同完成一项任务时，关键依据往往分散在各自的会话里。比如一个 Agent 负责调研，一个负责评估风险，另一个负责提出建议。写建议的 Agent 想核对某项风险判断的依据，交接摘要可能只保留了结论，而完整的调研记录又会占用大量上下文。

**Bard 帮助 Agent 发现与当前任务相关的上游会话，按需查阅原始记录。** 插件观察任务委派和结果返回，自动关联会话。接手的 Agent 可以先查看来源，再把选中的会话下载到本地，检索需要的片段。

Bard 目前支持 **DeepSeek Harness（dsh）、OpenCode 和 Pi**。每个 Agent 继续使用自己的原生会话，团队可以沿用现有的任务编排方式。

## 快速开始

从 [GitHub Releases](https://github.com/jobop/bard/releases) 下载 Linux 或 macOS 压缩包。Intel 和 AMD 处理器选 `amd64`，Apple 芯片和 ARM64 Linux 选 `arm64`。用 `SHA256SUMS` 核对文件，解压后将 `bard` 放到 Agent 能找到的 `PATH` 目录中，运行 `bard version` 查看版本。

v0.0.3 已包含 `--namespace`。也可以用 Go 1.23+ 从源码构建。

```sh
git clone https://github.com/jobop/bard.git
cd bard
go build -o bard ./cmd/bard
export PATH="$PWD:$PATH"
```

Windows 原生支持目前在 `main` 上验证，v0.0.3 未包含 Windows 安装包。Windows 需要支持 AF_UNIX 的系统和用户私有的 NTFS 目录。在 PowerShell 中从源码运行 `go build -o bard.exe ./cmd/bard`，然后执行 `.\bard.exe daemon --no-install`。三平台的[原生测试与真实模型验收](docs/testing.md)分开运行。

### 本机启动

```sh
bard daemon
```

在可信的单用户机器上，Daemon 内置目录服务。它会从 PATH 和用户配置目录查找 Pi、OpenCode 和 dsh（headless），首次在交互式终端启动时列出待安装的插件和 Skill。输入 `y` 后，Bard 从二进制内置资源安装，不需要 npm、Git 或联网。已有同版本文件会复用，遇到本地修改会提示冲突。

保持 Daemon 运行，在另一终端进入项目，启动 `pi`、`opencode` 或 `dsh headless "介绍一下这个项目"`。安装后需要重启已运行的 Harness。各 Harness 仍需自行安装并配置模型。

| 命令 | 用途 |
| --- | --- |
| `bard doctor` | 只检查接入文件，不验证模型或实时连接 |
| `bard install pi` | 单独安装或更新 Pi，也可指定 opencode 或 dsh |
| `bard daemon --auto-install` | 在无人值守的沙箱里安装检测到的组件后启动 |
| `bard daemon --no-install` | 跳过接入检查 |
| `bard uninstall pi` | 移除由 Bard 管理且内容未变的文件，省略名称可卸载全部 |

非交互式启动默认跳过安装。其他 dsh profile 可用[独立安装包](plugins/README.md)。已安装的外部文件不纳入 Bard 的卸载范围。

在 [Daemon 配置](docs/reference.zh-CN.md#读取与发布开关)中用 `loadUpstream` 控制读取上游，用 `publishSessions` 控制对外发布。两者默认均为 `true`，对共用该 Daemon 的所有 Agent 生效。

### 可选部署方式：独立 Server

以下两步替代上面的单机启动命令。在同一台机器的两个终端分别执行，之后照常启动 Harness。

#### 1. 启动 Server

在第一个终端启动目录服务，保持进程运行。

```sh
bard server --auth none --listen 127.0.0.1:8080
```

单个 Server 默认把在线注册信息和拓扑放在内存中，无需外接数据库。重启后，在线 Daemon 会重新注册。需要保留归档索引时，可用 `--catalog` 指定本地文件。[多副本部署](docs/reference.zh-CN.md)使用 MySQL 共享目录元数据，Session 正文仍保存在源节点或归档服务中。

在 Server 工作目录的 `.env` 中设置 `BARD_WEB_ENABLED=true` 并重启，可打开[只读拓扑页面](http://127.0.0.1:8080/web/)。默认关闭。参见 [Web、异常恢复与拓扑老化](docs/reference.zh-CN.md#web异常恢复与拓扑老化)。

此配置使用明文 HTTP 且无认证，仅限可信单用户环境。跨机部署请先阅读[网络与访问配置](docs/08-trusted.md)。

#### 2. 启动 Harness 所在机器上的 Daemon

在第二个终端连接 Server。保留你希望共享的会话来源，删掉其余参数。以下路径为三个工具的默认值。

```sh
bard daemon --server 127.0.0.1:8080 \
  --pi-dir "$HOME/.pi/agent/sessions" \
  --opencode-db "$HOME/.local/share/opencode/opencode.db" \
  --dsh-dir "$HOME/.dsh/sessions"
```

多个团队共用 Server 时，可在同一团队的 Daemon 启动命令中加 `--namespace payments`。省略时加入 `default`。不同 Namespace 分开注册和发现会话。无认证时客户端可以自行选择空间，敏感环境请使用 mTLS。见 [Namespace 配置](docs/reference.zh-CN.md#namespace)。

### 验证接入

在 Harness 里发送一条消息，等几秒后在另一个终端运行以下命令。

```sh
bard topology
```

- 默认只同步本机 Session、涉及本机的调用和相关会话描述。已知上游 ID 时，可用 `bard topology --session NODE/ALIAS` 再向前查一层。
- `stale: false` 表示目录缓存有效。`sessions` 中的 `harness` 应与启动的工具一致。
- 找到 `readable: true` 的记录，把它在 `sessions` 中的键代入 `bard fetch NODE/ALIAS`。返回的 `path` 是已校验的本地会话文件。
- 要验证协作关系，让接入 Bard 的 Agent 委派任务，再让接手方通过 Shell 执行 `bard upstream`。单独打开两个窗口不会自动建立上下游关系。可参考[协作样例](samples/README.md)。

## 工作原理

![Server 维护目录，Daemon 直连传输快照或通过独立归档服务恢复](book/zh/assets/architecture.png)

- **按本次调用发现上游。** 插件通过 OpenTelemetry 上报事件。A 收到 B 的结果后派给 C，B 才能沿这条路径成为 C 的候选上游。仅凭 B 启动得早无法推断依赖。
- **按需取回会话。** Daemon 缓存目录信息，从源端、[S3 或兼容 HTTP 服务](docs/reference.zh-CN.md#daemon-外部存储)获取选中的快照，内容哈希一致时复用缓存。正文不经过目录 Server。
- **区分指令与数据。** 历史指令只作为证据，当前执行权另行判断。消费端 Harness 决定哪些片段进入模型窗口。

> [!IMPORTANT]
> 本机模式适用于可信的单用户环境。回环事件接收端无法验证本机进程身份。分享前请检查敏感信息，原生导出可能包含工具输出和私有元数据。删除目录登记无法收回已交付的副本。

## 文档与研究

| 目标 | 阅读入口 |
| --- | --- |
| 阅读文章 | [bard：一种多agent上下文管理的方法和工程实践](docs/articles/zh-CN.md) · [English](docs/articles/en.md) |
| 理解设计 | [中文论文](book/zh/README.md) · [English paper](book/en/README.md) · [双语下载](book/README.md) |
| 了解协议 | [拓扑发现](docs/01-topology.md) · [快照传输](docs/02-transfer.md) · [Agent CLI](docs/03-agent.md) |
| 跨机部署 | [本机与可信网络](docs/08-trusted.md) · [沙箱销毁前归档](docs/06-auto-publish.md) · [MySQL 集群](docs/04-cluster.md) |
| 配置与升级 | [配置参考](docs/reference.zh-CN.md) · [操作指南](docs/09-operations.md) · [运行时发现](docs/05-otel.md) |

## 参与贡献

每次 push 都会触发 [CI](https://github.com/jobop/bard/actions/workflows/ci.yml)，自动检查双副本切换、MySQL 中断、并发注册期间的进程强杀、归档恢复和拓扑隔离。无需模型密钥。

报告发现问题时，请附上 Harness 版本、最小复现步骤和预期的上游集合。用合成记录复现，避免公开凭证或私人会话。按改动范围在仓库根目录运行相关检查。

```sh
go vet ./...
go test -race ./...
(cd plugins && npm ci && npm test && npm run test:package)
bash samples/run.sh serial swarm
```

安装插件依赖后，运行 `bash scripts/regression-test.sh` 可串行验证并发配额、因果顺序、崩溃恢复和 11 种协作拓扑。测试使用本地进程与合成事件，无需模型服务。具备 [MySQL 测试环境](docs/04-cluster.md) 时，加上 `--mysql` 可分别验证默认模式和开启删除标记清理的模式。

[测试与复现](docs/testing.md)列出了跨 Trace 隔离、真实模型任务、容灾、混沌和压测入口。

论文的[中文全文](book/zh/README.md)和[英文全文](book/en/README.md)各自维护在一个 Markdown 文件中，修改时请同步两个版本。[GitBook Git Sync 配置](.gitbook.yaml)指向 `book/`，连接时选择 `main` 分支。[PDF 和 HTML](docs/editions) 按版本保存。

### 发布版本

在要发布的提交上创建并推送新标签，例如 `v1.2.3`。[发布流水线](.github/workflows/release.yml) 通过 Go 和插件测试后，会自动发布四个内置插件和 Skill 的压缩包、SHA-256 校验文件及更新说明。`v1.2.3-rc.1` 这类标签会创建预发布版本，保留当前稳定版的 Latest 标记。

在 Linux 上运行 `bash scripts/release.sh v1.2.3 dist` 可以只做本地打包。输出目录应为空。
