# 接入 Bard

[English](#application-integration) · [配置参考](../docs/reference.zh-CN.md) · [跨语言用例](../samples/sdk/team.py)

应用向本机 Daemon 提交生命周期事件和 JSON 快照。Daemon 统一校验发布开关、身份、元数据、大小和到期策略，向 Session Store 写入正文，核对摘要后向 Server 登记引用。读取也经过 Daemon。SDK 无需 Server 地址、对象存储密钥或单独的写入实现。

## 在本机运行

从仓库根目录执行以下命令，需要 Go、Python 3.9+ 和 Node.js 22.13+。测试启动独立的 Server、文件型 Store 和三个 Daemon，用 Python 派工、TypeScript 发布、另一个实例重试。它不请求模型。

```sh
go build -o bard ./cmd/bard
python3 -B scripts/sdk-test.py ./bard
```

按[快速开始](../README.zh-CN.md)启动自己的 Daemon，把同一版本的 `bard` 放进 PATH。应用和 Daemon 使用同一个本地 socket。可以从源码安装两种绑定，选择需要的一种。

```sh
python3 -m pip install ./sdk/python
(cd sdk/typescript && npm pack)
npm install ./sdk/typescript/jobop-bard-sdk-0.1.0.tgz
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
| 发布正文 | `publish` | 完整 JSON，正整数修订号由同一业务来源单调递增，最大 2⁵³−1。默认上限 1 MiB |
| 结束执行 | `finish` | 记录本轮结束，无法证明调用方已收到结果，也不会续期 |
| 消费 | `upstream(active)`、`fetch(active, session)` | 按本次调用的因果关系查询。返回的 path 是验证后的消费端缓存路径 |

同一命名空间和发布身份下，别名标识同一份 Session。副本共用业务修订序列，旧修订或同修订更改字节、读者、描述或元数据会冲突。请复用原始字节重试，跨语言重新序列化可能改变摘要。原生文件由 Daemon 依据文件和 WAL 修改时间判断顺序，不要给同一个别名绑定多个独立原生来源。

**复用旧 Session。** 如果新一轮调用还需要之前的正文，派工前用更高的业务修订号重新发布快照并等待确认。即使正文相同，也应区分新一轮发布和失败重试。同修订重试、读取和重连都不会延长原期限。旧调用到期后不能借新快照恢复召回权限。

**失败处理。** SDK 通过子进程调用 `bard sdk`，默认等待 15 秒。事件成功表示本机已接收并检查点保存，目录异步可见。发布成功表示存储确认和目录登记都已返回。两者之间没有分布式事务。Store 写入成功但目录登记失败时，同一发布身份的其他 Daemon 可以用原修订、正文和元数据重试。有效期内 Store 返回首次写入的回执。发布失败时保留源数据并重试，确认前不要销毁唯一来源。业务自行捕获错误并决定降级。SDK 仅供可信宿主使用，Agent 工具通过 `bard upstream` 和 `bard fetch` 工作。

## 扩展点

| 目标 | 做法 |
| --- | --- |
| 从业务数据库取得快照 | Python 的 `publish_from` 或 TS 的 `publishFrom` 接受 `SessionSource.get(alias)`。业务决定何时读取或监听变更。数据仍提交给 Daemon |
| 接入新的运行环境 | 使用 `x-` 前缀，例如 `x-worker`。在应用中调用 `client.install(module, host)`。Python 通过模块名加载，TS 用可信模块 URL。模块导出 `install(host, client)`，见[示例](../samples/sdk/worker.mjs)。不要根据入站消息动态加载代码 |
| 自建存储服务 | 实现 [HTTP 协议](../docs/02-transfer.md)，或在独立 Go 服务中用 [store.Handler](store/store.go) 包装自己的 Get/Put 后端，配置验证客户端证书的 TLS 监听器。原子比较修订号、保存元数据和正文、清理过期对象由后端负责 |
| 使用现成存储 | 运行 `bard store`，或为 Daemon 配置 S3。通过 `sdkReaders` 指定 mTLS 读者，发布开关沿用 `publishSessions` |

运行时模块由业务宿主加载。内置客户端的自动探测、插件安装和专用原生格式解析仍使用[编译期适配器](../internal/harness/README.md)。跨服务调用需要应用或中间件传递 headers。当前 SDK 不会自动拦截任意消息总线。

## Application integration

The Python and TypeScript bindings call the local daemon through `bard sdk` over a private socket. Install from the checkout using the commands above. Configure the daemon with a stable publisher, namespace, readers and storage. The application supplies a session alias and a monotonically increasing revision. A publication succeeds after the Store confirms the digest and the directory acknowledges the reference. Preserve the source on failure. A lower revision or any change to the bytes, readers or metadata at the same SDK revision is rejected. If registration fails after storage succeeds, another daemon sharing the publisher can retry the exact input and receive the original deadline while the stored snapshot remains valid. Use a shared source sequence across replicas.

When a new invocation relies on an older session, publish a higher revision before dispatch and wait for confirmation, even if the bytes are unchanged. Retrying the same revision, reading and reconnecting preserve the existing deadline. A new publication cannot reactivate an expired invocation.

Open an activation, dispatch with its W3C headers, forward those headers in the actual transport and record a receipt only after the caller receives the result. A worker finishing does not establish a receipt. Save the receipt span for explicit cross-trace continuation. The SDK exposes upstream discovery and scoped fetch by invocation. Event visibility is asynchronous. The default subprocess timeout is 15 seconds. Catch integration errors at the application boundary.

Load a trusted `install(host, client)` module at runtime to adapt business events using an `x-` harness name. For custom storage implement the HTTP protocol or use [store.Handler](store/store.go) behind a mutually authenticated TLS listener. Storage plugins run in a separate service. Keep storage credentials out of agents. See the [reference](../docs/reference.md) and [two-language example](../samples/sdk/team.py).
