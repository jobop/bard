# 接入 Bard

**Harness 插件**随 SDK 分发。安装 `@jobop/bard-sdk` 后运行 `npx bard-sdk install dsh`，也可选择 `pi` 或 `opencode`。按[配置示例](typescript/README.md#install-a-direct-plugin)设置 `BARD_SDK_CONFIG` 的绝对路径后重启宿主。直连使用 HTTP Store，也可配置 `"transport":"daemon"` 经本地 Daemon 发布。请勿同时启用旧插件和同一宿主的文件自动发布。仅在可信 Shell 中使用。

Daemon 模式下，先等 `bard topology` 返回 `stale=false` 且 `max_session_upload_bytes` 大于零，再启动宿主。刚建立本地连接时上传限制可能还未同步，首批快照可能失败。

开启 `publishSessions` 后，插件按模型输出从宿主提取当前会话或分支的全量用户和助手可见文本。纯本地工具调用跳过提取和上传。混合调用、未知工具和最终回复仍归档。工具名被业务覆盖时可设 `"skipLocalTools":false`。OpenCode 支持流式调用，会在非本地工具执行前读取一次，输出结束后补齐。会话打开时返回上传上限，旧版未返回时按 1 MiB 处理。自动归档超限时保留最近的完整消息，若最新一条也放不下就保留其末尾，并标记 `truncated: true`。业务手动发布的 JSON 不自动裁剪。[各插件名单和时机](typescript/README.md#full-visible-history)。

[English](#application-integration) · [版本与升级 · SDK versions](CHANGELOG.md) · [配置参考](../docs/reference.zh-CN.md) · [跨语言用例](../samples/sdk/team.py)

**不能部署本机 Daemon 时，可以用 [Python 或 TypeScript 直连](direct.md)。** 业务服务向 Server 登记调用和快照引用，直接访问 HTTP Session Store 或 [S3](direct.md#sdk-直连-s3)。应用侧无需安装 Bard 可执行文件。直连 S3 从 v0.1.2 开始支持。

已有 Daemon 的应用继续用默认接入方式。Daemon 管理发布身份、存储凭证、本机来源和目录缓存。两种模式可以在同一次协作中混用。

## v0.1.7

下面用 [Bard v0.1.7](https://github.com/jobop/bard/releases/tag/v0.1.7) 演示。把同一版本的 `bard` 放入 PATH，在项目目录启动 Daemon，保持终端运行。另开终端进入同一目录，按语言任选一种安装。

Use [Bard v0.1.7](https://github.com/jobop/bard/releases/tag/v0.1.7) for this example. Put `bard` on PATH and start the daemon. In another terminal in the same directory, choose one SDK below.

```sh
bard version
bard daemon --no-install
```

**Python 3.9+** · [PyPI](https://pypi.org/project/bard-session-sdk/0.1.7/) · [运行示例 · Run the example](python/README.md)

```sh
python3 -m pip install bard-session-sdk==0.1.7
```

**TypeScript / Node.js 22.13+** · [npm](https://www.npmjs.com/package/@jobop/bard-sdk/v/0.1.7) · [运行示例 · Run the example](typescript/README.md)

```sh
npm install --save-exact @jobop/bard-sdk@0.1.7
```

两个示例都用一个进程模拟派工和接收，依次执行 `open → publish → dispatch → open → upstream → fetch`。接收方只读取发现的上游记录，输出 `False` 或 `false`，表示 HTTP 503 不重试。跨服务时由业务传递 headers，调用方收到实际结果后才调用 `receive`。

Both examples use two roles in one process. The reader discovers the source, fetches its snapshot and prints `False` or `false` for the HTTP 503 retry rule. In production, forward the headers with the request and call `receive` when the result arrives.

## 跨语言集成验证

在仓库根目录运行以下命令，需要 Go、Python 3.9+ 和 Node.js 22.13+。测试启动独立的 Server、文件型 Store 和多个 Daemon，用 Python 派工、TypeScript 发布、另一个实例重试。它不请求模型。

```sh
go build -o bard ./cmd/bard
python3 -B scripts/sdk-test.py ./bard
```

### Python 调用方

```python
from bard_sdk import Bard

client = Bard("x-orchestrator", socket="/run/app/bard.sock")
root = client.open("ticket42")
job = client.dispatch("ticket42", root)
# Forward job["headers"] with the actual request. Keep job for the reply.
```

### TypeScript 接收方

```ts
import { Bard } from '@jobop/bard-sdk'

const client = new Bard({harness: 'x-worker', socket: '/run/worker/bard.sock'})
export async function worker(headers: Record<string, string>, revision: number, snapshot: unknown) {
  const active = await client.open('design42', headers)
  const publication = await client.publish('design42', revision, snapshot)
  await client.finish('design42', active)
  return publication.session
}
```

| 时机 | 接口 | 语义 |
| --- | --- | --- |
| 接到请求 | `open` | 提取 W3C Trace Context。没有父上下文时创建新 Trace |
| 派出任务 | `dispatch` | 返回要随 HTTP 请求、RPC metadata 或队列消息一起传递的 headers。重试派工可创建新 span |
| 调用方实际收到结果 | `receive` | 调用 `receipt = client.receive("ticket42", job)`。重复回执复用原事件。只有收到后再派出的工作才可能沿这条路径看到前序结果 |
| 人工续接 | `dispatch` 的 `after` 或 `resume` | 由应用保存对应回执的 `span`。新 Trace 由同一控制会话显式选择回执，见 [HITL](../docs/reference.zh-CN.md#人在环路hitl-下的跨-trace-交接) |
| 追加事件 | `append(alias, sequence, event)` | 序号从 1 开始且连续。不同副本共享同一个序列 |
| 发布正文 | `publish` | 完整 JSON，正整数修订号由同一业务来源单调递增，最大 2⁵³−1。默认上限 1 MiB |
| 结束执行 | `finish` | 记录本轮结束，无法证明调用方已收到结果，也不会续期 |
| 消费 | `upstream(active)`、`fetch(active, session)` | 按本次调用的因果关系查询。返回的 path 是验证后的消费端缓存路径 |

同一命名空间和发布身份下，别名标识同一份 Session。副本共用业务修订序列，旧修订或同修订更改字节、读者、描述或元数据会冲突。请复用原始字节重试，跨语言重新序列化可能改变摘要。原生文件由 Daemon 依据文件和 WAL 修改时间判断顺序，不要给同一个别名绑定多个独立原生来源。

**复用旧 Session。** 如果新一轮调用还需要之前的正文，派工前用更高的业务修订号重新发布快照并等待确认。即使正文相同，也应区分新一轮发布和失败重试。同修订重试、读取和重连都不会延长原期限。旧调用到期后不能借新快照恢复召回权限。

**失败处理。** SDK 通过子进程调用 `bard sdk`，默认等待 15 秒。事件成功表示本机已接收并检查点保存，目录异步可见。发布成功表示存储确认和目录登记都已返回。两者之间没有分布式事务。Store 写入成功但目录登记失败时，同一发布身份的其他 Daemon 可以用原修订、正文和元数据重试。有效期内 Store 返回首次写入的回执。发布失败时保留源数据并重试，确认前不要销毁唯一来源。业务自行捕获错误并决定降级。SDK 仅供可信宿主使用，Agent 工具通过 `bard upstream` 和 `bard fetch` 工作。

## 异步派工与回执

| 传输方式 | Python | TypeScript | 传给业务客户端的形式 |
| --- | --- | --- | --- |
| HTTP | `http_headers(job)` | `httpHeaders(job)` | 请求头字典 |
| gRPC | `grpc_metadata(job)` | `grpcMetadata(job)` | metadata 键值对 |
| Kafka | `kafka_headers(job)` | `kafkaHeaders(job)` | 键值对，传播字段的值为字节串 |

这些函数可以接收第二个参数来保留业务头并替换旧的传播字段。接收端将字典或键值对交给 `open`，也可以先用 `extract_headers` 或 `extractHeaders` 取出 `traceparent`、`tracestate`、`baggage`。重复的传播字段会被拒绝。业务 SDK 仍负责调用客户端、处理重试、确认消息和传输业务结果。

**一次派工对应一个任务。** 同一条消息重投时保留派工头、发布身份、Harness 和 Session 别名。接收端复用同一个调用标识。并发任务和有意发起的新尝试各自调用一次 `dispatch`。应用需要自行保证业务幂等。用派工的完整 `traceparent` 或独立业务键匹配结果，同一 Trace 里可能有多个待回执任务。

[实际 gRPC 与 Kafka 示例](../samples/sdk/transports.py)中，gRPC 只确认接单。调用方保存派工对象，在收到 Kafka 结果后用原派工对象调用 `receive`。调用方 Daemon 要保留或恢复对应的本地派工记录。跨 Trace 续接仍需显式选择回执。

## 派工端跨实例接续

当异步回执被路由到全新实例，原调用方的本地文件可能已经随沙箱一起销毁。[两次接管样例](../samples/sdk/takeover.py)演示从已登记的调用恢复。业务系统保存原来的 `root` 和 `job`，停止旧实例对该次调用的写入，再在新实例执行以下操作。

```python
client.recover("ticket42", job)
receipt = client.receive("ticket42", job)
next_job = client.dispatch("ticket42", root)
```

```ts
await client.recover("ticket42", job)
const receipt = await client.receive("ticket42", job)
const nextJob = await client.dispatch("ticket42", root)
```

`recover` 只恢复本次调用的生命周期记录。它不代表已收到业务结果。收到真实结果后才调用 `receive`。应用保存的调用对象可能带有业务 baggage，应安全保存。

- 需要相同的命名空间、发布身份、Harness 和别名，并传入保存过的调用对象。Daemon 用其 `span` 找到原始入口。复用 Session 或 Trace 不会自动恢复。
- Server 只返回该入口在有效期内的派工、回执和结束记录。重复接管不会延长 TTL。记录过期、尚未登记或存在冲突时恢复失败。
- 生命周期登记是异步的。计划销毁沙箱前，建议在最后一次状态变更后用更高修订号发布调用方快照并等待确认，确保调用记录随目录引用保存。突然退出可能丢失尚未送达的事件。
- 应用负责保证一个调用只有一个活跃写入方。接管不提供分布式锁或业务恰好一次执行保证。不同 Trace 仍通过显式 Span Link 关联。

## 事件追加

```python
worker.append("orders", 1, {"type": "created"})
worker.append("orders", 2, {"type": "checked"})
```

SDK 每次只传一条 JSON 事件。直连模式由 Store 处理追加，默认模式由 Daemon 从 Store 读取已有事件。两者共用同一套追加逻辑，生成含 `schema`、`harness`、`events` 的 `bard.events.v1` 快照，再走统一发布路径。最新序号原样重试保留原到期时间。跳号、旧序号、同序号内容冲突都会失败。一个别名固定使用快照或追加其中一种写法。已有序列过期后需从业务源恢复，不能跳过丢失的前缀。

**容量按完整快照计算**，默认 1 MiB。每次追加都会重写快照。高频长日志宜由业务存储保留，向 Bard 发布筛选后的快照或分段记录。

## 对接业务数据源

| 数据源接口 | Python | TypeScript | 行为 |
| --- | --- | --- | --- |
| `get(alias)` | `publish_from` | `publishFrom` | 取得业务修订号和快照后按当前模式发布 |
| `list(cursor)` | `publish_page` | `publishPage` | 返回 `aliases` 和 `next`。整页发布成功后再保存下一页游标。`null` 表示结束 |
| `watch(callback)` | `watch` | `watch` | 变更时通知具体别名，返回取消订阅函数。TypeScript 数据源应等待回调返回的 Promise |

按需实现对应接口。应用负责排序、断点续读和重试。补扫和订阅并用时，业务源需要保留变更以覆盖切换期间的写入。重复提交同一修订时请保持字节及元数据一致。

参考[运行时 Python 模块](../samples/sdk/runtime_source.py)、[TypeScript 模块](../samples/sdk/worker.mjs)和[宿主适配器](../samples/sdk/worker-host.mjs)。模块由可信宿主选择和加载，Daemon 不执行来源提供的代码。

## SDK 安装包

新版本会在 [GitHub Releases](https://github.com/jobop/bard/releases) 中列出安装命令、对应标签的文档和发布作业。SDK 接口变化、兼容性与迁移步骤记录在[版本与升级](CHANGELOG.md)。

推送新的 `vX.Y.Z` 标签时，[SDK 流水线](../.github/workflows/sdk.yml)会测试、打包、试装两个 SDK，分别检查 npm 和 PyPI，仅发布缺少的版本。普通分支推送只验证和打包。版本号写入临时构建目录，源文件中的开发版本不随发布修改。

| Git tag | npm | PyPI |
| --- | --- | --- |
| `v1.2.3` | `1.2.3`（latest） | `1.2.3` |
| `v1.2.4-rc.1` | `1.2.4-rc.1`（next） | `1.2.4rc1` |

预发布支持 `alpha.N`、`beta.N`、`rc.N`、`dev.N`。其他后缀无法保证两个平台的版本对应，SDK 打包会报错。先运行 `npm ci --prefix plugins`，再运行 `bash scripts/sdk-pack.sh dist v1.2.3` 可在本地试装，需 npm、pip、setuptools 和 wheel，输出目录应为空。补发时在 Actions 的 SDK 工作流选择原标签，指定 `npm`、`pypi` 或 `both`。默认 `none` 仅验证。

当 npm 上还没有 `@jobop/bard-sdk` 时，首发使用仓库密钥 `NPM_TOKEN`，不限版本。请在 npmjs.com 用有权创建该包的账号生成短期细粒度令牌，将 Packages and scopes 设为 Read and write，授权 `@jobop` 并勾选 Bypass 2FA。首发后在 npm 包设置中配置可信发布，再撤销令牌并删除密钥。后续 npm 和 PyPI 均使用 GitHub Actions 可信发布，设置仓库 `jobop/bard`、工作流 `sdk.yml`，环境名留空。npm 需允许直接执行 `npm publish`。已存在的版本会跳过，可信发布失败不会自动改用令牌。

npm 接受上传后，流水线会从公开仓库下载指定版本，用独立的空缓存与已验证的安装包逐字节比较。如果只看到 `0.0.0-stage` 占位版本，流水线会等待约五分钟。超时请先检查公开版本和账号的 Staged Packages，避免重复上传。

**补发旧标签的 npm 包**。如果原标签的工作流需要修复，在 `main` 运行新版 SDK 工作流，填写 `publish=npm` 和原 SDK 标签推送的运行 ID，例如下方的 `v0.1.1`。工作流核对仓库、标签提交和打包作业结果，复用仍在保留期内的安装包，不重打标签，不发布 PyPI。已发布的 npm 版本只验证公开下载，不重复上传。补发时不为旧产物生成指向 `main` 的构建证明。

```sh
gh workflow run sdk.yml -R jobop/bard --ref main -f publish=npm -f npm_run=50029769818
```

## 扩展点

| 目标 | 做法 |
| --- | --- |
| 从业务数据库取得快照 | Python 的 `publish_from` 或 TS 的 `publishFrom` 接受 `SessionSource.get(alias)`。业务决定何时读取或监听变更。由当前 SDK 客户端发布 |
| 接入新的运行环境 | 使用 `x-` 前缀，例如 `x-worker`。在应用中调用 `client.install(module, host)`。Python 通过模块名加载，TS 用可信模块 URL。模块导出 `install(host, client)`，见[示例](../samples/sdk/worker.mjs)。不要根据入站消息动态加载代码 |
| 自建存储服务 | 实现 [HTTP 协议](../docs/02-transfer.md)，或使用 [store.NewServer](store/store.go) 包装自己的 Get/Put 后端，复用五种认证和同一份 HTTP 协议。参见[独立 Store](../samples/sdk/custom-store/main.go)。原子比较修订号、保存元数据和正文、清理过期对象由后端负责 |
| 使用现成存储 | 运行 `bard store`，或为 SDK、Daemon 配置 S3。使用凭证鉴权的 HTTP Store 时可通过 `sdkReaders` 指定读者，发布开关沿用 `publishSessions` |

运行时模块由业务宿主加载。对于结构固定的 JSONL，Daemon 也支持[运行时字段映射](../docs/reference.zh-CN.md#扩展-harness)。内置客户端的自动探测、插件安装和专用原生格式解析仍使用[编译期适配器](../internal/harness/README.md)。跨服务调用需要应用或中间件传递 headers。当前 SDK 不会自动拦截任意消息总线。

## Application integration

For services without a local daemon use [direct HTTP integration](direct.md#direct-integration) from v0.1.1 or [direct S3](direct.md#direct-s3) from v0.1.2. In the default mode the Python and TypeScript bindings call the local daemon through `bard sdk` over a private socket. See [installation](#v013), [Python](python/README.md), [TypeScript](typescript/README.md) and [version history](CHANGELOG.md). Configure the daemon with a stable publisher, namespace, readers and storage. The application supplies a session alias and a monotonically increasing revision. A publication succeeds after the Store confirms the digest and the directory acknowledges the reference. Preserve the source on failure. A lower revision or any change to the bytes, readers or metadata at the same SDK revision is rejected. If registration fails after storage succeeds, another daemon sharing the publisher can retry the exact input and receive the original deadline while the stored snapshot remains valid. Use a shared source sequence across replicas.

When a new invocation relies on an older session, publish a higher revision before dispatch and wait for confirmation, even if the bytes are unchanged. Retrying the same revision, reading and reconnecting preserve the existing deadline. A new publication cannot reactivate an expired invocation.

Open an activation, dispatch with its W3C headers, forward those headers in the actual transport and record a receipt only after the caller receives the result. A worker finishing does not establish a receipt. Save the receipt span for explicit cross-trace continuation. The SDK exposes upstream discovery and scoped fetch by invocation. Event visibility is asynchronous. The default subprocess timeout is 15 seconds. Catch integration errors at the application boundary.

Load a trusted `install(host, client)` module at runtime to adapt business events using an `x-` harness name. For custom storage implement the HTTP protocol or use [store.Handler](store/store.go) behind a mutually authenticated TLS listener. Storage plugins run in a separate service. Keep storage credentials out of agents. See the [reference](../docs/reference.md) and [two-language example](../samples/sdk/team.py).

### Caller failover, runtime sources and custom Stores

Save the original activation and dispatch handles securely. Fence the old writer before calling `recover(alias, job)` on a fresh daemon with the same namespace, publisher, harness and alias. Use the original job for `receive` only after the actual result arrives. Reuse the original activation for the next dispatch. See [two takeovers](../samples/sdk/takeover.py). Recovery selects one activation by span and preserves the original deadlines. It fails when the anchor is missing, expired or ambiguous. Before planned shutdown, publish the latest caller state at a higher revision and await confirmation. An abrupt exit can lose unsent events. Applications enforce single-writer ownership and business idempotency.

For a trusted runtime source implement `get(alias)`. Optional `list(cursor)` returns `{aliases, next}` for `publishPage` or `publish_page`. Persist the next cursor only after success. Optional `watch(callback)` invokes the callback with an alias, waits for completion and returns an unsubscribe function. The host manages retry and ordering. See [Python](../samples/sdk/runtime_source.py) and [TypeScript](../samples/sdk/worker-host.mjs).

Implement `store.SessionStore` and call `store.NewServer` to share the built-in authentication and HTTP protocol. The [example](../samples/sdk/custom-store/main.go) uses volatile storage. A durable backend must atomically compare revisions and replace the complete envelope, preserving the previous value on conflict.

### Transports and event ingestion

Use `httpHeaders(job)`, `grpcMetadata(job)` or `kafkaHeaders(job)` in TypeScript and `http_headers`, `grpc_metadata` or `kafka_headers` in Python. Pass existing application headers as the optional second argument. HTTP returns a mapping. gRPC and Kafka return pairs, with binary context values for Kafka. Pass the mapping or pairs to `open`. Only `traceparent`, `tracestate` and `baggage` enter the SDK, with duplicate fields rejected.

Keep the dispatch object and correlate the result using the full dispatch traceparent or a business key. A trace can have multiple outstanding jobs. The caller daemon must retain or restore the dispatch history. See [gRPC with a Kafka reply](../samples/sdk/transports.py). Redelivery with the same carrier, publisher, harness and alias reuses the activation ID. Use a new dispatch for each branch or intentional retry. Applications handle business idempotency and broker acknowledgements.

Use `append(alias, sequence, event)` with consecutive numbers starting at one, shared across replicas. Only an identical retry of the latest event is idempotent. Keep snapshot and append aliases separate. The daemon, HTTP Store or direct S3 client reads the existing prefix and commits the complete `bard.events.v1` JSON snapshot, subject to the full upload limit (default 1 MiB). Keep long logs in your business store. Recover missing prefixes from your source.

### Publishing and upgrades

New [GitHub Releases](https://github.com/jobop/bard/releases) include pinned install commands, documentation for the tag and a link to the registry jobs. See [SDK versions](CHANGELOG.md) for API changes and migration notes.

The [SDK workflow](../.github/workflows/sdk.yml) builds, tests and installs both packages on a new version tag. It publishes only versions missing from each registry. Branch pushes never publish. The build updates temporary copies of the manifests. For a local check, run `npm ci --prefix plugins` followed by `bash scripts/sdk-pack.sh dist v1.2.3` with npm, pip, setuptools, wheel and an empty output directory.

Tag `v1.2.3` publishes both SDKs as `1.2.3`. Tag `v1.2.4-rc.1` publishes npm `1.2.4-rc.1` under `next` and PyPI `1.2.4rc1`. Supported prerelease suffixes are `alpha.N`, `beta.N`, `rc.N` and `dev.N`. Other suffixes fail SDK packaging. For a retry, dispatch the SDK workflow on the original tag with `npm`, `pypi` or `both`. The default `none` verifies only.

If `@jobop/bard-sdk` does not yet exist on npm, the workflow uses the repository secret `NPM_TOKEN` for the first publication at any version. On npmjs.com create a short-lived granular token with permission to create the package under `@jobop`, read and write access to that scope and Bypass 2FA enabled. After the first publication configure trusted publishing on the package, then revoke the token and delete the secret. Use GitHub Actions trusted publishing for both registries with `jobop/bard`, workflow `sdk.yml`, no environment and direct `npm publish` permission on npm. Published versions are skipped. A trusted publishing failure never falls back to the token.

After uploading, the workflow uses an empty cache to download the exact public npm version and compares its bytes with the verified package. If only the `0.0.0-stage` placeholder is visible, it waits about five minutes. On timeout check the public version and your Staged Packages before retrying.

To retry a tag whose workflow needs a fix, run SDK on `main` with `publish=npm` and `npm_run` set to the original SDK tag push run ID. See the [v0.1.1 command](#sdk-安装包). The workflow checks the repository, tag commit and verification job before reusing the unexpired package. If the version is already public, the retry verifies the download without uploading again. It leaves the tag and PyPI unchanged and omits provenance that would identify the retry on `main` as the build.
