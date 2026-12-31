# SDK 版本与升级 · SDK versions and upgrades

[接入指南 · Guide](README.md) · [发布历史 · Releases](https://github.com/jobop/bard/releases) · [发布记录 · Registry jobs](https://github.com/jobop/bard/actions/workflows/sdk.yml)

[发布维护 · Release maintenance](RELEASING.md)

## [v0.1.14](https://github.com/jobop/bard/releases/tag/v0.1.14)

DSH、Pi、OpenCode 的 SDK 插件开启上报后，默认发布宿主压缩后仍有效的可见上下文。直连和本地 Daemon 均适用。升级时如需原先的可见历史和超限裁剪策略，显式设置 `"archiveView":"visible"`。

With publishing enabled, the DSH, Pi and OpenCode SDK plugins now default to the host's effective context on both transports. Set `"archiveView":"visible"` to retain the earlier text history and clipping behavior.

## [v0.1.13](https://github.com/jobop/bard/releases/tag/v0.1.13)

直连 SDK 复用同一调用时，`recover` 会合并已有派工和回执。发件箱按会话有序补发，单个会话失败时其他会话仍可继续。升级不需要迁移队列或新增配置。

Direct SDKs merge dispatch and receipt history on repeated activation recovery. The outbox replays each session in order and lets other sessions continue when one fails. Existing queues and settings work unchanged.

## [v0.1.12](https://github.com/jobop/bard/releases/tag/v0.1.12)

会话接口默认降级，可用 `strict` 恢复严格报错。需要完整 Delivery 时先检查会话对象的 `active`。单写者支持自动修订号。升级本地 SDK 时同步更新 Bard，原生 Daemon 插件统一使用 `bard install`，SDK 独立插件继续使用 `npx bard-sdk install`。

Scoped helpers now tolerate Bard failures by default. Set `strict` to propagate errors. Check the scope’s `active` delivery before using low-level calls. Single writers can omit revisions. Upgrade the local binary alongside the SDK. Use `bard install` for native Daemon plugins or `npx bard-sdk install` for standalone SDK plugins.

## [v0.1.11](https://github.com/jobop/bard/releases/tag/v0.1.11)

直连 SDK 默认使用 `x-app` 和临时发布身份。跨实例接续、持久化发件箱及 HTTP Store 鉴权请显式指定 `publisher`。Python 的 `session` 与 TypeScript 的 `withSession` 可自动打开和结束调用。

**升级前**删除显式免认证配置块和注册中心的 `--store` 参数。远程 Daemon 同时配置 `--server`、`--store` 时会自动发现并发布插件绑定会话的可见文本。仅回读时省略 `--store` 或指定 `--publish-sessions=false`。

Direct SDKs default to `x-app` and a per-client publisher. Set `publisher` for takeover, durable outboxes or HTTP Store credentials. Python's `session` and TypeScript's `withSession` open and finish activations automatically.

**Before upgrading**, remove explicit anonymous authentication blocks and the registry's `--store` flag. Remote daemons with both `--server` and `--store` now discover and publish visible text from plugin-bound sessions. For read-only use, omit `--store` or pass `--publish-sessions=false`.

## [v0.1.10](https://github.com/jobop/bard/releases/tag/v0.1.10)

支持带路径的 HTTP(S) 网关。只读客户端可从注册中心发现每个 Session 的免认证 HTTP(S) Store。

HTTP(S) gateway prefixes and per-session discovery for anonymous HTTP(S) reads are supported.

## [v0.1.9](https://github.com/jobop/bard/releases/tag/v0.1.9)

自动快照使用注册中心公布的上传大小限制。Automatic snapshots respect the upload limit advertised by the registry.

## [v0.1.8](https://github.com/jobop/bard/releases/tag/v0.1.8)

TypeScript SDK 新增 `npx bard-sdk install dsh`，也支持 `pi` 和 `opencode`。插件随包提供按需查询的 Skill 和脚本，直连 HTTP Store。自动归档默认关闭。请在可信环境中按[配置说明](typescript/README.md#install-a-direct-plugin)设置 `BARD_SDK_CONFIG`。现有 Daemon 安装方式不变。

The TypeScript SDK now bundles direct plugins and an on-demand Skill for DSH, Pi and OpenCode. Use a trusted shell with an HTTP Store and follow the [setup guide](typescript/README.md#install-a-direct-plugin). Archiving is opt-in. Existing daemon installations are unchanged.

## [v0.1.7](https://github.com/jobop/bard/releases/tag/v0.1.7)

**升级时请同时更新 Server、Daemon 和直连 SDK。** Bard 使用 HTTP，无需客户端证书。远程 HTTP Store 可通过 HTTPS 网关使用 Bearer、API Key 或 Basic。S3 直连使用桶权限，不支持 `readers`。MySQL 注册中心需要[初始化新表并重新登记](../docs/reference.zh-CN.md#server-yaml)。

**Upgrade the Server, daemon and direct SDK together.** Bard now serves HTTP. Remove client certificates. Remote Store credentials require an HTTPS gateway. Direct S3 uses bucket permissions and rejects `readers`. MySQL registries need [new tables and fresh registrations](../docs/reference.md#server-yaml).

## [v0.1.5](https://github.com/jobop/bard/releases/tag/v0.1.5)

Daemon 和直连 SDK 在发布 Session 时上报存储位置。注册中心可省略 `archives`，消费端仍核对可信入口。HTTP Store 的 S3 后端可选 Redis 或 MySQL 版本索引，支持多副本并发写、故障排队和恢复重放。

**升级前请暂停写入。** 注册中心改为同步独立调用事件。等待所有副本同步完成、积压归零，再提高 MySQL 集群的 `generation`，同步升级 Server 和直连 SDK。详见[升级说明](https://github.com/jobop/bard/blob/v0.1.5/docs/reference.zh-CN.md#sdk-直连)。

Daemons and direct SDKs publish each Session’s storage location. The registry can omit `archives`. Readers still verify their trusted endpoint. HTTP Stores backed by S3 can use Redis or MySQL for version checks, concurrent writes and outage recovery.

**Pause writes before upgrading.** The registry now replicates individual lifecycle events. Wait for every replica to synchronize and drain its queue, increase the MySQL cluster `generation`, then upgrade the Server and direct SDKs together. See the [upgrade guide](https://github.com/jobop/bard/blob/v0.1.5/docs/reference.md#direct-sdk).

## [v0.1.4](https://github.com/jobop/bard/releases/tag/v0.1.4)

[Server YAML](../docs/reference.zh-CN.md#server-yaml) 支持按需启动注册中心、只读 Web 和 Session Store。使用 `bard server server.yaml` 启动文件中配置的服务。Python 和 TypeScript SDK 接口保持不变。

[Server YAML](../docs/reference.md#server-yaml) lets you run the registry, read-only Web UI and Session Store independently or together. Run `bard server server.yaml` to start the configured services. The Python and TypeScript SDK APIs are unchanged.

## [v0.1.3](https://github.com/jobop/bard/releases/tag/v0.1.3)

新增 [MySQL TCP 连接配置](../docs/reference.zh-CN.md#多副本-server-接入-mysql)。默认继续校验证书，只有显式设置 `mysql.tls=false` 才会使用明文 TCP。Python 与 TypeScript SDK 接口保持不变。

[MySQL TCP settings](../docs/reference.md#connect-server-replicas-to-mysql) retain certificate verification by default. Plaintext TCP requires an explicit `mysql.tls=false`. Python and TypeScript SDK APIs are unchanged.

## [v0.1.2](https://github.com/jobop/bard/releases/tag/v0.1.2)

HTTP Store 按 Session 原子校验旧修订号和摘要。请一起升级 SDK、Daemon、Server 和 Store。旧客户端没有写入条件，无法修改已有正文。收到 409 时先确认上一笔发布是否完成，再处理冲突。

HTTP Store updates now compare the expected session revision and SHA-256 atomically. Upgrade all components together. Older clients can create or replay identical publications only. Resolve conflicts before retrying a rejected update.

新增[调用恢复和离线补报](direct.md#直连故障恢复)。单机 Server 需持久化 `catalog` 及其配套数据库。升级 HTTP Store 后再开启 SDK 的缓存与补报选项。

[Direct client recovery](direct.md#direct-client-recovery) adds optional discovery hints and a durable publication queue. Upgrade the HTTP Store and persist the standalone Server catalog and stream database before enabling these options.

Python 和 TypeScript 可[直接读写 S3](direct.md#sdk-直连-s3)。先升级 Server 和参与回读的 Daemon，再升级 SDK。已有 HTTP Store 配置继续生效。

Both SDKs can [read and write S3 directly](direct.md#direct-s3). Upgrade the Server and participating daemons before deploying the new SDK. Existing HTTP Store configurations continue to work.

## [v0.1.1](https://github.com/jobop/bard/releases/tag/v0.1.1)

| SDK | 安装 · Install |
| --- | --- |
| [Node.js 22.13+](https://www.npmjs.com/package/@jobop/bard-sdk/v/0.1.1) | `npm install --save-exact @jobop/bard-sdk@0.1.1` |
| [Python 3.9+](https://pypi.org/project/bard-session-sdk/0.1.1/) | `python3 -m pip install bard-session-sdk==0.1.1` |

[npm 发布记录 · npm publication](https://github.com/jobop/bard/actions/runs/50031962000)

[无 Daemon 直连](direct.md)支持 Python 和 TypeScript。先升级 Server 和 HTTP Store，再安装同版本 SDK。原有 Daemon 接入方式保持可用。v0.1.0 的安装包不含直连功能。

[Direct SDK mode](direct.md#direct-integration) adds Python and TypeScript clients for applications without a local daemon. Upgrade the Server and HTTP Store first. Install the matching SDK version. Existing daemon clients continue to work.

## 选择版本 · Choosing a version

1. 运行 `bard version`，在 GitHub Releases 找到对应标签。优先让 CLI、Daemon 和 SDK 使用同一版本。跨版本组合需要单独验证。
2. 查看该版本的发布记录，分别确认目标包已上架。GitHub Release、PyPI 和 npm 各自有独立的发布结果。需要复现旧版时，使用该标签下的源码和文档。
3. 在应用中锁定精确版本，保留依赖锁文件。升级时先用测试环境验证派工、实际回执、上游发现和读取，再切换业务流量。

Run `bard version` and choose the corresponding GitHub release. Prefer the same release for the CLI, daemon and SDK. Check each registry separately. Pin dependencies and keep the lockfile. Test dispatch, receipts, upstream discovery and reads before upgrading. Cross-version combinations require separate testing.

## [v0.1.0](https://github.com/jobop/bard/releases/tag/v0.1.0)

| 组件 · Component | 版本 · Version | 说明 · Notes |
| --- | --- | --- |
| Bard | [v0.1.0](https://github.com/jobop/bard/tree/v0.1.0) | Linux / macOS · amd64 / arm64 |
| Python 3.9+ | [bard-session-sdk 0.1.0](https://pypi.org/project/bard-session-sdk/0.1.0/) | `python3 -m pip install bard-session-sdk==0.1.0` |
| Node.js 22.13+ | [@jobop/bard-sdk 0.1.0 source](https://github.com/jobop/bard/tree/v0.1.0/sdk/typescript) | [从标签构建 · Build from tag](https://github.com/jobop/bard/blob/v0.1.1/sdk/README.md#v010) · [npm 首发记录 · Publication](https://github.com/jobop/bard/actions/runs/50018609306) |

首个随 Bard 标签管理的 SDK 版本。Python 和 TypeScript 共用本地 Daemon。两端均可派工、记录回执、发布快照或追加事件、发现上游并下载证据。新增的业务数据源可按页读取或订阅变更。跨实例接管时，先停止旧写入者并保留原派工句柄。

This release groups the Python and TypeScript SDKs under the Bard tag. Both use the local daemon for dispatch, receipts, snapshots, event ingestion, discovery and retrieval. Runtime sources support pagination and subscriptions. Fence the old writer and preserve the dispatch handle before takeover.

[跨语言协作 · Cross-language](https://github.com/jobop/bard/blob/v0.1.0/samples/sdk/team.py) · [跨实例接管 · Takeover](https://github.com/jobop/bard/blob/v0.1.0/samples/sdk/takeover.py) · [HTTP / gRPC / Kafka](https://github.com/jobop/bard/tree/v0.1.0/samples/sdk)
