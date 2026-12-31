# 接入 Bard

[English](README.md) · [直连与 S3](direct.md) · [版本与升级](CHANGELOG.md) · [配置参考](../docs/reference.zh-CN.md)

| 场景 | 接入方式 |
| --- | --- |
| 应用直接连接服务 | 发布时传 `server` 和 `store`，只读免认证 HTTP(S) 会话时只传 `server` |
| 应用已有本机 Daemon | 省略这两个参数，运行 [Python](python/README.md) 或 [TypeScript](typescript/README.md) 交接示例 |
| 已有 Pi、OpenCode 或 dsh | 使用 [Daemon](../README.zh-CN.md) 或 [SDK 插件](#插件)，同一来源只启用一种发布方式 |

## 第一次发布

已发布版本请按 [Release](https://github.com/jobop/bard/releases) 安装同版本的服务和 SDK。Python 包名为 `bard-session-sdk`，npm 包名为 `@jobop/bard-sdk`。

下面的简写适用于当前源码。使用[同一提交构建的包](direct.md)，先运行 `bard server --all`，再任选一个例子。成功时输出以 `/plan` 结尾的 Session ID。

```python
from bard_sdk import Bard

bard = Bard(server="http://127.0.0.1:8080", store="http://127.0.0.1:8081")
with bard.session("plan") as scope:
    result = scope.publish({"ready": True})
    if result is not None:
        print(result["session"])
bard.close()
```

```js
import { Bard } from '@jobop/bard-sdk'

const bard = new Bard({ server: 'http://127.0.0.1:8080', store: 'http://127.0.0.1:8081' })
await bard.withSession('plan', async scope => {
  const result = await scope.publish({ ready: true })
  if (result) console.log(result.session)
})
bard.close()
```

默认 Harness 是 `x-app`，每个直连客户端生成独立的临时发布身份。跨进程接续、持久化发件箱和 HTTP Store 鉴权需要显式指定相同的 `publisher`。使用 `session` 或 `withSession` 自动打开、结束调用。结果实际返回后才记录 `receive`。

## 会话接口与失败处理

`scope` 已绑定本次调用。用 `scope.dispatch()` 派工，拿到实际结果后再调用 `scope.receive(job)`。消费端用 `scope.upstream()` 查目录，用 `scope.fetch(sessionID)` 获取正文。

* 默认情况下，打开失败也会执行业务一次，此时 `scope.active` 为空。会话方法失败返回 Python 的 `None` 或 TypeScript 的 `undefined`，最近一次错误见 `scope.error`。结束失败不覆盖业务结果或异常。可传 `on_error` 或 `onError` 接收操作名和异常。同步等待仍受超时影响。
* 需要确认才继续的业务，请设置 `strict=True` 或 `strict: true`。直接调用 `bard.open`、`bard.publish` 等底层接口始终抛出错误。未确认时不能当作已交付，队列和重试规则见[故障恢复](direct.md)。
* 单写者使用 `scope.publish(snapshot)`，SDK 按本地时间生成递增修订号，同一客户端对同一别名串行发布。多副本、跨进程接管、时钟回拨后重启或精确重试时，请从第一笔写入起使用共享业务序列。Python 调用 `scope.publish(snapshot, revision=n)`，TypeScript 调用 `scope.publish(snapshot, {revision: n})`。同一别名不要混用两套编号。`append` 仍要求连续事件序号。

## 插件

**Harness 插件**随 SDK 分发。安装 `@jobop/bard-sdk` 后运行 `npx bard-sdk install dsh`，也可选择 `pi` 或 `opencode`。按[配置示例](typescript/README.md#install-a-direct-plugin)设置 `BARD_SDK_CONFIG` 的绝对路径后重启宿主。直连可用 HTTP Store 或 S3。S3 模式需让插件和 Skill 脚本都能加载 `@aws-sdk/client-s3`，例如在两者的共同上级目录安装。也可配置 `"transport":"daemon"` 经本地 Daemon 发布。请勿同时启用旧插件和同一宿主的文件自动发布。仅在可信 Shell 中使用。

Daemon 模式下，先等 `bard topology` 返回 `stale=false` 且 `max_session_upload_bytes` 大于零，再启动宿主。刚建立本地连接时上传限制可能还未同步，首批快照可能失败。

上报默认关闭。开启后，三个 SDK 插件默认用 `effective`。例如在 `BARD_SDK_CONFIG` 指向的 JSON 中任选一行对应的配置。

| 接入方式 | 配置示例 |
| --- | --- |
| 经本地 Daemon | `{"transport":"daemon","publishSessions":true}` |
| SDK 直连 | `{"server":"http://127.0.0.1:8080","store":"http://127.0.0.1:8081","publishSessions":true}` |

- **默认的 `effective`** 在宿主压缩前发布当前可见对话，压缩后保留宿主摘要和仍然有效的消息。正文和元数据中的 `through` 记录 DSH 事件序号、Pi 助手消息时间戳或 OpenCode 消息 ID。`summary: true` 表示宿主生成的摘要，其中可能包含原始工具记录里的敏感细节。视图不可用或超限时跳过本次更新，旧快照保留到原到期时间。
- **兼容配置 `"archiveView":"visible"`** 从事件或分支提取可见历史。超限时保留最近的完整消息，最新一条也放不下时保留其末尾，并标记 `truncated: true`。
- **完整原始文件** 由 Daemon 的 [`native: true`](../docs/09-operations.md#显式共享原生文件) 单独启用。手动调用 SDK 发布的 JSON 原样上传。

注册中心的 `maxSessionUploadBytes` 默认 1 MiB，按实际上传的 UTF-8 字节计算。纯本地工具调用跳过提取和上传。混合调用、未知工具和最终回复仍归档。业务覆盖了工具名时可设 `"skipLocalTools":false`。OpenCode 会在执行非本地工具前读取一次，输出结束后补齐。一次性进程退出过快可能丢失最后一次异步发布。[各插件的取数方式](typescript/README.md#effective-context-default)。

可在配置中用 `localTools` 覆盖本地工具名列表。传空数组时所有工具都触发上报判断。在同一进程内复用原生会话时，宿主应在新派工时显式向 `open` 传入新的 `traceparent`。适配器从最新的用户轮次重新开始。该判断依赖追加式历史，进程重启、分支改写或严格隔离场景需要由宿主传入本任务的历史。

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
| 人工续接 | `dispatch` 的 `after` 或 `resume` | 由应用保存对应回执的 `span`。新 Trace 由同一控制会话显式选择回执，见 [HITL](../docs/reference.zh-CN.md#人在环路hitl下的跨-trace-交接) |
| 追加事件 | `append(alias, sequence, event)` | 序号从 1 开始且连续。不同副本共享同一个序列 |
| 发布正文 | `publish` | 完整 JSON，正整数修订号由同一业务来源单调递增，最大 2⁵³−1。默认上限 1 MiB |
| 结束执行 | `finish` | 记录本轮结束，无法证明调用方已收到结果，也不会续期 |
| 消费 | `upstream(active)`、`fetch(active, session)` | 按本次调用的因果关系查询。返回的 path 是验证后的消费端缓存路径 |

同一命名空间和发布身份下，别名标识同一份 Session。副本共用业务修订序列，旧修订或同修订更改字节、读者、描述或元数据会冲突。请复用原始字节重试，跨语言重新序列化可能改变摘要。原生文件由 Daemon 依据文件和 WAL 修改时间判断顺序，不要给同一个别名绑定多个独立原生来源。

**复用旧 Session。** 如果新一轮调用还需要之前的正文，派工前用更高的业务修订号重新发布快照并等待确认。即使正文相同，也应区分新一轮发布和失败重试。同修订重试、读取和重连都不会延长原期限。旧调用到期后不能借新快照恢复召回权限。

**失败处理。** SDK 通过私有 Unix Socket 访问 Daemon。Windows Node.js 及缺少 AF_UNIX 的 Python 复用同版本的 `bard sdk --stream` 子进程。默认超时为 15 秒。事件成功表示本机已接收并检查点保存，目录异步可见。发布成功表示存储确认和目录登记都已返回。两者之间没有分布式事务。Store 写入成功但目录登记失败时，同一发布身份的其他 Daemon 可以用原修订、正文和元数据重试。有效期内 Store 返回首次写入的回执。发布失败时保留源数据并重试，确认前不要销毁唯一来源。底层调用由业务处理错误。SDK 仅供可信宿主使用，Agent 工具通过 `bard upstream` 和 `bard fetch` 工作。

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

## 扩展点

| 目标 | 做法 |
| --- | --- |
| 从业务数据库取得快照 | Python 的 `publish_from` 或 TS 的 `publishFrom` 接受 `SessionSource.get(alias)`。业务决定何时读取或监听变更。由当前 SDK 客户端发布 |
| 接入新的运行环境 | 使用 `x-` 前缀，例如 `x-worker`。在应用中调用 `client.install(module, host)`。Python 通过模块名加载，TS 用可信模块 URL。模块导出 `install(host, client)`，见[示例](../samples/sdk/worker.mjs)。不要根据入站消息动态加载代码 |
| 自建存储服务 | 实现 [HTTP 协议](../docs/02-transfer.md)，或使用 [store.NewServer](store/store.go) 包装自己的 Get/Put 后端，复用五种认证和同一份 HTTP 协议。参见[独立 Store](../samples/sdk/custom-store/main.go)。原子比较修订号、保存元数据和正文、清理过期对象由后端负责 |
| 使用现成存储 | 运行 `bard store`，或为 SDK、Daemon 配置 S3。使用凭证鉴权的 HTTP Store 时可通过 `sdkReaders` 指定读者，发布开关沿用 `publishSessions` |

运行时模块由业务宿主加载。对于结构固定的 JSONL，Daemon 也支持[运行时字段映射](../docs/reference.zh-CN.md#扩展-harness)。内置客户端的自动探测、插件安装和专用原生格式解析仍使用[编译期适配器](../internal/harness/README.md)。跨服务调用需要应用或中间件传递 headers。当前 SDK 不会自动拦截任意消息总线。
