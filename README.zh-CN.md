<div align="center">

# Bard

**让接手工作的 Coding Agent 找回交接中遗漏的证据。**

[English](README.md) · 简体中文

[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-007d9c)](go.mod)
[![Node.js 22+](https://img.shields.io/badge/Node.js-22%2B-43853d)](plugins/package.json)
[![OpenTelemetry](https://img.shields.io/badge/Tracing-OpenTelemetry-425980)](docs/05-otel.md)

[快速开始](#快速开始) · [协作样例](samples/README.md) · [中文论文](book/zh/README.md) · [PDF](docs/editions/bard-zh-v3.pdf) · [参与贡献](#参与贡献)

</div>

交接只说了“网关异常时允许重试”。商户暂停服务返回 503 时，还能重试吗？通过 **Bard**，编写客户端的 Agent 可以找到网关负责人确认规则的那次会话，取回经过校验的快照，查阅原始条款。

Bard 是用 Go 编写的原型，支持 **DeepSeek Harness（dsh）、OpenCode 和 Pi**。各 Agent 保留自己的原生会话，调度器继续负责派工。Bard 根据实际调用发现候选来源，把选中的记录放到消费端本地。

## 快速开始

准备 Go 1.23+、Node.js 22+ 和 npm。运行样例还需要 Linux、Bash 和 OpenSSL 3。

```bash
git clone https://github.com/jobop/bard.git
cd bard
go build -o bard ./cmd/bard
export PATH="$PWD:$PATH"
(cd plugins && npm ci && npm run build)
```

### 无需模型密钥，先跑一次交接

```bash
bash samples/run.sh serial swarm
```

脚本临时启动一个目录服务、两个 Daemon 和一个归档服务，使用样例会话与真实 OpenTelemetry 事件验证直连读取和归档恢复。输出中的箭头从当前调用指向它的直接上游。运行 `bash samples/run.sh` 可覆盖全部 11 种形态。[真实模型验证](samples/full/README.md)需要配置模型网关。

### 接入自己的 Agent

在前台运行 `bard daemon`。单机模式内置内存目录，无需配置 Server、角色表或数据库。另开终端进入仓库根目录，再次把仓库路径加入 `PATH`，给每个参与协作的 Harness 加载相应插件。

| Harness | 构建后的插件加载方式 |
| --- | --- |
| Pi | 在仓库根目录运行 `pi -e "$PWD/plugins/dist/pi.js"`。 |
| OpenCode | 将 `plugins/dist/opencode.js` 复制到目标项目的 `.opencode/plugins/bard.js`，重启 OpenCode。 |
| dsh | 将 `plugins/dist/{package.json,dsh.js}` 复制到所用 profile 的 `node_modules/bard-otel/`，按[插件配置](docs/05-otel.md#启用)在 `cordis.patch.yml` 中注册 `bard-otel`。 |

给接手方安装 [Bard Skill](skills/bard/SKILL.md)。先启动 Daemon，再启动 Agent。在接手方已加载插件的 Shell 工具里执行以下命令，将 `alice/fix` 换成 `upstream` 返回的可读会话 ID。

```sh
bard upstream
bard fetch alice/fix
```

`fetch` 返回 JSON，包含本地文件路径 `path`、格式和内容哈希。按缺失的业务规则搜索文件，限制返回给模型的片段长度。如果上游列表为空，用 `bard local` 和 `bard topology` 检查会话与调用关系。同机启动的两个独立会话默认互不构成上游。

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
(cd plugins && npm test)
bash samples/run.sh serial swarm
```

论文按对应章节维护在 [book/zh](book/zh) 和 [book/en](book/en)，调整目录时请同步更新 [SUMMARY.md](book/SUMMARY.md)。[GitBook Git Sync 配置](.gitbook.yaml)指向 `book/`，连接时选择 `main` 分支。[PDF 和 HTML](docs/editions) 按版本保存。
