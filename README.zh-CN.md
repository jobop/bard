<div align="center">

# Bard

**面向多 Agent 协作的上下文管理**

[English](README.md) · 简体中文

[![CI](https://github.com/jobop/bard/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/jobop/bard/actions/workflows/ci.yml)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-007d9c)](go.mod)
[![Node.js 22+](https://img.shields.io/badge/Node.js-22%2B-43853d)](plugins/package.json)
[![OpenTelemetry](https://img.shields.io/badge/Tracing-OpenTelemetry-425980)](docs/05-otel.md)

[快速开始](#快速开始) · [SDK 接入](sdk/README.zh-CN.md) · [版本与升级](sdk/CHANGELOG.md) · [配置参考](docs/reference.zh-CN.md) · [协作样例](samples/README.md) · [中文论文](book/zh/README.md) · [PDF](docs/editions/bard-zh-v9.pdf) · [参与贡献](#参与贡献)

</div>

多个 Agent 共同完成一项任务时，关键依据往往分散在各自的会话里。比如一个 Agent 负责调研，一个负责评估风险，另一个负责提出建议。写建议的 Agent 想核对某项风险判断的依据，交接摘要可能只保留了结论，而完整的调研记录又会占用大量上下文。

**Bard 帮助 Agent 发现与当前任务相关的上游会话，按需查阅原始记录。** 插件观察任务委派和结果返回，自动关联会话。接手的 Agent 可以先查看来源，再把选中的会话下载到本地，检索需要的片段。

Bard 目前支持 **DeepSeek Harness（dsh）、OpenCode 和 Pi**。每个 Agent 继续使用自己的原生会话，团队可以沿用现有的任务编排方式。

## 快速开始

| 使用场景 | 第一步 |
| --- | --- |
| 本机运行 Pi、OpenCode 或 dsh | 安装 Bard，运行 `bard daemon` |
| 团队共享会话 | 平台启动服务，成员给 Daemon 配置地址 |
| Python 或 TypeScript 应用 | [安装 SDK](sdk/README.zh-CN.md)，应用可以直连服务 |

### 在本机使用

从 [Releases](https://github.com/jobop/bard/releases) 下载与系统和处理器匹配的压缩包，核对 `SHA256SUMS`，解压后把可执行文件放入 PATH。也可以在源码根目录用 Go 1.23+ 执行 `go build -o bard ./cmd/bard`，Windows 使用 `go build -o bard.exe ./cmd/bard`，系统需支持 AF_UNIX，工作目录需为用户私有的 NTFS 目录。

```sh
bard daemon
```

按提示安装检测到的插件和 Skill，保持此终端运行，重新打开 Harness。模型由 Harness 自行配置。本机模式内置注册中心和文件存储，无需另装数据库。

### 团队接入

以下命令适用于当前源码。使用已发布版本时，请查看 [对应标签的说明](https://github.com/jobop/bard/releases)。

```sh
# 在空的工作目录中启动本机服务
bard server --all
# 在另一个终端连接
bard daemon --server http://127.0.0.1:8080 --store http://127.0.0.1:8081
```

打开[拓扑页面](http://127.0.0.1:8082/web/)。跨机部署请使用[服务端 YAML](docs/reference.zh-CN.md#server-yaml)，将回环地址替换为客户端可访问的地址。默认免认证，仅在可信网络内使用。

**提供 Store 地址后，远程 Daemon 默认发布插件绑定会话的可见文本。** 指定来源参数可限制到特定 Harness。只读免认证 HTTP(S) 会话时只传 `--server`。见[共享范围与安装选项](docs/08-trusted.md)。

### 验证接入

运行 `bard doctor --test` 检查插件文件，并在临时环境完成一次无模型交接。检查真实部署时，在 Harness 中派工，再运行 `bard topology`，确认 `stale: false`。让接手的 Agent 执行 `bard upstream` 查看上游。独立打开两个窗口不会自动建立调用关系。

## 文档与研究

| 目标 | 阅读入口 |
| --- | --- |
| 阅读文章 | [bard：一种多agent上下文管理的方法和工程实践](docs/articles/zh-CN.md) · [English](docs/articles/en.md) |
| 理解设计 | [中文论文](book/zh/README.md) · [English paper](book/en/README.md) · [双语下载](book/README.md) |
| 了解协议 | [拓扑发现](docs/01-topology.md) · [快照传输](docs/02-transfer.md) · [Agent CLI](docs/03-agent.md) |
| 跨机部署 | [本机与可信网络](docs/08-trusted.md) · [沙箱销毁前归档](docs/06-auto-publish.md) · [MySQL 集群](docs/04-cluster.md) |
| 配置与升级 | [配置参考](docs/reference.zh-CN.md) · [操作指南](docs/09-operations.md) · [运行时发现](docs/05-otel.md) |

## 参与贡献

[贡献与发布](CONTRIBUTING.zh-CN.md) · [测试矩阵](docs/testing.md)
