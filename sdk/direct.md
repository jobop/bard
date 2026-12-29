# SDK 直连 · Direct SDK

[English](#direct-integration) · [SDK](README.md) · [配置](../docs/reference.zh-CN.md#sdk-直连) · [Configuration](../docs/reference.md#direct-sdk)

**适用于不能运行 Daemon 的业务服务和临时沙箱。** 应用只安装语言包。平台提供 Bard Server。应用通过 HTTP Session Store 或[直连 S3](#sdk-直连-s3)传输正文，Server 只处理目录元数据和调用事件。应用自己负责把派工上下文传给接收方。

从 [GitHub Releases](https://github.com/jobop/bard/releases) 选择同一版本的服务与 SDK。常规安装任选一条。

```sh
python3 -m pip install bard-session-sdk
npm install @jobop/bard-sdk
```

如需从源码联调，请从同一提交构建 Server 和 SDK。使用 HTTP Store 时一并构建 Store。在仓库根目录执行以下命令。使用空输出目录、Python 虚拟环境、setuptools、wheel 和 Node.js 22.13+。

```sh
go build -o bard ./cmd/bard
bash scripts/sdk-pack.sh dist-direct
```

在业务环境按需安装构建出的包。主干未打标签时包内版本可能仍为 0.1.0，联调请直接指定本地文件。

```sh
python3 -m pip install --force-reinstall dist-direct/*.whl
npm install dist-direct/*.tgz
```

直连 SDK 从 `store` 读取服务入口，在 `/sdk/prepare` 声明位置，写入成功后向注册中心 `/publish`。消费端从可信注册中心获取每个 Session 的完整 URL。只回读免认证 HTTP(S) 时，Python 和 TypeScript 均可省略 `store`。注册中心可选配 `archives` 限制发布地址。

注册中心和 HTTP Store 可共用一个网关。两种 SDK 都支持将 `server` 设为 `https://gateway.example/bard/registry`，将 `store` 设为 `https://gateway.example/bard/store`。可信内网也可使用 `http://`。详见[网关配置](../docs/reference.zh-CN.md#通过网关访问注册中心和-store)。

## SDK 直连 S3

v0.1.2 起支持直连 S3。安装上文的 SDK 后，按语言安装可选依赖。

```sh
python3 -m pip install 'boto3>=1.36,<2'
npm install @aws-sdk/client-s3@^3.750.0
```

从 v0.1.5 起由 SDK 上报 S3 位置指纹，注册中心无需配置桶或 Store。请限制注册中心的网络访问。Server 无需桶凭证，业务进程通过 AWS SDK 凭证链获取自己的权限。

```sh
./bard server --listen 127.0.0.1:7400 --catalog ./direct-catalog.json
```

把下文示例的 `store` 地址替换为配置对象。下面展示两种语言中同一个发布方的配置，实际运行时选择一种。所有参与方使用相同桶、端点和命名空间。

```py
from bard_sdk import Bard

store = dict(type="s3", endpoint="s3.us-east-1.amazonaws.com",
             region="us-east-1", bucket="your-private-bucket")
client = Bard("x-orders", server="http://127.0.0.1:7400",
              publisher="orders", store=store)
```

```ts
import { Bard } from '@jobop/bard-sdk'

const client = await Bard.create({
  harness: 'x-orders', server: 'http://127.0.0.1:7400', publisher: 'orders',
  store: { type: 's3', endpoint: 's3.us-east-1.amazonaws.com',
           region: 'us-east-1', bucket: 'your-private-bucket' }
})
```

- `endpoint` 只写主机和可选端口。默认使用 HTTPS，只有回环 IP 可配置 `insecure: true`。HTTP Store 专用的认证参数不能用于 S3。客户端使用路径式寻址和 SigV4，区域默认为 `us-east-1`。
- SDK 直接使用 `PutObject` 和 `GetObject`。可配置工作负载身份或环境变量 `AWS_ACCESS_KEY_ID`、`AWS_SECRET_ACCESS_KEY` 和可选的 `AWS_SESSION_TOKEN`。按发布方前缀授权，限制读取范围。持有直接读桶权限的进程可以绕过 Bard 的读取检查。若业务不能持有桶权限，使用 HTTP Store。
- `publish`、`append`、`upstream` 和 `fetch` 调用方式不变。追加先读取已有事件，再上传完整记录，整体受 Server 大小限制。SDK 在每次回读前查询当前调用的上游，校验位置指纹、长度与 SHA-256。
- 直连 SDK 以 `bard/none/v2/NAMESPACE/PUBLISHER/ALIAS/REVISION-SHA256.json` 写入正文，读取 Daemon 记录时还需要相应的 `bard/none/v1/` 权限。混合接入请同步升级 Daemon。
- 目录只指向当前修订。延迟上传不会覆盖其他修订的正文。旧对象和未登记的上传由桶生命周期清理，保留期要覆盖最长 Session TTL 并留出余量。同一 Session 仍须由业务统一分配修订号，跨副本接管前等待目录收敛。

## 直连故障恢复

单机 Server 启用 `catalog` 后，调用流写入相邻的 `.streams.sqlite` 文件，写入成功才确认。用同一个目录和身份配置重启，可继续使用未过期的调用句柄。持久卷需同时保留目录文件、SQLite 数据库和 WAL。没有 `catalog` 或 MySQL 的内存部署无法跨重启恢复。

两种 SDK 可独立开启上游提示缓存和发布队列。下例的 `services` 沿用下文的 HTTP 地址或上文的 S3 配置。

```py
client = Bard("x-orders", publisher="orders", topology_cache_seconds=30,
              outbox_dir="./.private/bard-orders", **services)
confirmed = client.flush()
```

```ts
const client = await Bard.create({
  ...services, harness: 'x-orders', publisher: 'orders',
  topologyCacheSeconds: 30, outboxDir: './.private/bard-orders'
})
const confirmed = await client.flush()
```

| 故障 | 客户端行为 |
| --- | --- |
| 目录超时、断连或临时服务错误 | `upstream` 可返回同一调用的 `stale: true` 提示。只保留来源、层级和路径信息，`readable` 为 false。没有可用提示时请求失败 |
| 权限拒绝、调用不存在、读取关闭 | 不使用旧提示。每次 `fetch` 都要求在线确认 |
| 目录或存储暂时不可写 | 开启队列后，`publish` 和 `append` 在发送前落盘。网络错误会抛出带 `queued` 的异常。业务要捕获并区分未确认和成功 |
| 连接恢复、业务进程重启 | 使用相同目录和配置调用 `flush()`。同一别名按修订号顺序补报，遇错暂停该别名。其他别名可继续发送。全部成功时返回本次确认数 |

每个客户端最多并发发送 4 个不同别名的请求。临时失败或响应不完整时保留待发项。永久拒绝或过期时移除该项并报错。若错误指出 `queued job@2, blocked by job@1`，修订 2 仍在队列中。追加事件必须连续，修复被拒的事件 1 后，再调用 `flush()` 补发事件 2。

缓存仅在本进程持有，最多 128 个调用，每份最多 64 KiB，受服务端证据到期时间和客户端配置的共同限制。队列按客户端语言、服务地址、存储位置、命名空间、发布身份、Harness 和读者配置隔离。每个队列最多 256 项、64 MiB 有效载荷，最长等待 24 小时，离线时间计入 Session TTL。共享同一队列的发布方应只有一个活动写入者。

**队列保存明文正文。** 使用专属持久目录，POSIX 目录权限为 0700，Windows 使用当前用户私有 ACL。保护备份，勿将目录提交到 Git。关闭客户端保留未确认项。队列不代发 `open`、`dispatch` 等生命周期操作，也不生成虚假的业务回执。应用应在重连时主动调用 `flush()`，SDK 没有后台常驻线程。

## HTTP Store 本机验证

在两个终端分别启动平台服务。无认证模式仅限可信单用户测试。生产配置见[参考](../docs/reference.zh-CN.md#sdk-直连)。

```sh
./bard store --listen 127.0.0.1:7401 --storage file --path ./direct-store
```

```sh
./bard server --listen 127.0.0.1:7400 --catalog ./direct-catalog.json
```

下面两个例子相互独立。每个都模拟一次派工，接收方只收到 W3C headers。跨进程时用业务请求传输这些 headers，等真实结果到达调用方后再登记回执。

### Python

```python
from pathlib import Path
from uuid import uuid4
from bard_sdk import Bard

services = dict(server="http://127.0.0.1:7400", store="http://127.0.0.1:7401")
caller = Bard("x-orders", publisher="orders", **services)
worker = Bard("x-review", publisher="review", **services)
alias = uuid4().hex
try:
    root = caller.open(alias)
    caller.publish(alias, 1, {"retry_503": False})
    task = caller.dispatch(alias, root)
    active = worker.open(alias, task["headers"])
    source = worker.upstream(active)["recall"][0]["session"]
    snapshot = worker.fetch(active, source)
    print(Path(snapshot["path"]).read_text(encoding="utf-8"))
    worker.finish(alias, active)
    caller.receive(alias, task)
    caller.finish(alias, root)
finally:
    worker.close()
    caller.close()
```

### TypeScript / Node.js

```js
import { Bard } from '@jobop/bard-sdk'
import { randomUUID } from 'node:crypto'
import { readFile } from 'node:fs/promises'

const services = { server: 'http://127.0.0.1:7400', store: 'http://127.0.0.1:7401' }
const caller = await Bard.create({ ...services, publisher: 'orders', harness: 'x-orders' })
const worker = await Bard.create({ ...services, publisher: 'review', harness: 'x-review' })
const alias = randomUUID()
try {
  const root = await caller.open(alias)
  await caller.publish(alias, 1, { retry_503: false })
  const task = await caller.dispatch(alias, root)
  const active = await worker.open(alias, task.headers)
  const [source] = (await worker.upstream(active)).recall ?? []
  if (!source) throw Error('missing upstream')
  const snapshot = await worker.fetch(active, source.session)
  console.log(await readFile(snapshot.path, 'utf8'))
  await worker.finish(alias, active)
  await caller.receive(alias, task)
  await caller.finish(alias, root)
} finally {
  worker.close()
  caller.close()
}
```

两段示例均输出 `{"retry_503":false}`。直连的 `fetch` 会重新查询当前调用的可读上游并下载快照，校验大小、ETag 和 SHA-256，写入本机私有临时目录。请在任务结束后调用 `close()` 清理文件。需要长期保存时由应用另行管理。

## Direct integration

Both SDKs default to `namespace="default"`. Each namespace maintains its own revision sequence for a given session ID. Changing namespaces does not copy session data.

**Upgrade the Server, SDK, HTTP Store and participating daemons together when upgrading from v0.1.1.** Older clients lack the preconditions required to update existing sessions. Install the matching SDK from npm or PyPI using the commands above. Only the platform needs the Go binary for the Server and HTTP Session Store. Launch the two loopback services for a trusted local test. Run either example with Python 3.9+ or Node.js 22.13+ (save as `.mjs`). Both print `{"retry_503":false}`.

Forward the dispatch headers in your application transport. Record a receipt only after the result arrives. The caller SDK sequences dispatches and actual receipts per activation. Any Server can accept these writes. A read on another replica can lag. Reuse one active client per activation and fence the old writer before recovery. Upgrade the direct SDK and Server together to v0.1.5 for the new lifecycle protocol. Publishers write to their configured Store. Readers of unauthenticated HTTP(S) Stores can omit `store` and use the full URL for each Session returned by the trusted registry. Each fetch checks the active invocation again and verifies size, ETag and SHA-256 before writing a private temporary file. Keep the client alive until the file has been consumed. Call `close()` at the end of the task to remove downloads. See [direct SDK settings](../docs/reference.md#direct-sdk) for credentials, retry semantics and operational limits.

Both SDKs accept HTTP and HTTPS base URLs with independent gateway prefixes. For example, use `https://gateway.example/bard/registry` for `server` and `https://gateway.example/bard/store` for `store`. See [gateway configuration](../docs/reference.md#registry-and-store-behind-one-gateway).

### Direct S3

Direct S3 requires Server v0.1.2 or later and a matching SDK. Starting with v0.1.5, the publisher reports the S3 location fingerprint. Older servers require `archives.default` set to `s3`. The [Python and TypeScript examples](#sdk-直连-s3) show the optional dependencies and the `store` object. Run only Bard Server alongside your existing bucket. The application reads and writes S3 directly through the AWS SDK credential chain. Use a path-style S3 endpoint with a host and optional port, no URL scheme. Only loopback IPs accept plaintext. Restrict Server access to trusted networks or use a gateway.

Grant publishers GetObject and PutObject on their own `bard/none/v2/NAMESPACE/PUBLISHER/` prefix and consumers GetObject only on permitted sources. Daemon records use `bard/none/v1/`. Upgrade participating daemons together. Bucket policies control direct S3 access. Use an HTTP Store if applications cannot hold bucket credentials.

Each revision and digest maps to a separate key, so a late PUT cannot overwrite different data. The directory selects the current reference. Set bucket lifecycle expiration beyond the longest session TTL to collect superseded and unregistered objects. Use one revision sequence per session and wait for convergence before failover. Appends read the prefix and write the full bounded log. Fetch verifies current upstream access, location, length and SHA-256.

### Direct client recovery

Use the [Python and TypeScript recovery examples](#直连故障恢复) with matching builds. A standalone Server with `catalog` saves acknowledged streams alongside it in `.streams.sqlite`. Keep the catalog, database and WAL on persistent storage. Retain the original invocation handles.

Both options default to off. A positive `topology_cache_seconds` or `topologyCacheSeconds` enables memory-only hints for 1–3600 seconds, capped by the earliest evidence expiry. At most 128 entries of 64 KiB each are retained. A transient failure can return `stale: true` with unreadable sources for the same invocation. A denied or disabled request never uses that fallback. Fetch always requires live authorization.

Set `outbox_dir` or `outboxDir` to a private persistent directory. The SDK writes the original payload to SQLite before sending. A transient error raises a queued exception. Call `flush()` after reconnecting or restarting to replay pending publications. Each client sends up to four aliases concurrently. Writes to an alias drain its backlog in revision order. A failure pauses that alias while the others continue. Incomplete responses leave the item queued. Permanent rejections and expired items are removed and reported. If you see `queued job@2, blocked by job@1`, revision 2 is still pending. For an append, resubmit the corrected event 1 and call `flush()` to send event 2. There is no background retry loop. Lifecycle events are never synthesized. Each language and publisher configuration has a separate queue. Use a single active writer per queue. The limit is 256 items or 64 MiB of payloads, with a maximum age of 24 hours and no extension of the session lifetime. The directory contains plaintext session data. Use mode 0700 on POSIX or a private ACL on Windows.

## 回归验证 · Regression

```sh
python3 -B scripts/sdk-direct-test.py ./bard
```

[Python 调用方](../scripts/sdk-direct-test.py)和 [Node.js 接收方](../samples/sdk/direct-worker.mjs)先在找不到 CLI 且未启动 Daemon 的环境中交接，再启动一个 Daemon 验证混合接入。The test first removes the CLI from PATH and uses only the two services. It then adds a daemon participant and verifies retrieval after that daemon exits.

每次 push 都在 Linux、macOS 和 Windows 上执行上述测试。Linux 另有[双 Server 直连容灾用例](../docs/testing.md#sdk-直连与容灾)，可用 `bash scripts/cluster-test.sh --sdk-direct` 单独复现。

Each push runs the cross-language test on Linux, macOS and Windows. The Linux `mysql-sdk-direct` job also tests explicit caller takeover, writes during a database outage, a crash before replay and retrieval on the other replica after recovery. Run `bash scripts/cluster-test.sh --sdk-direct` with the [MySQL test prerequisites](../docs/testing.md).
