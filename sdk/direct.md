# SDK 直连 · Direct SDK

[English](#direct-integration) · [SDK](README.md) · [配置](../docs/reference.zh-CN.md#sdk-直连) · [Configuration](../docs/reference.md#direct-sdk)

**适用于不能运行 Daemon 的业务服务和临时沙箱。** 应用只安装语言包。平台提供一个 Bard Server 和一个 HTTP Session Store。正文直接在应用与 Store 之间传输，Server 只处理目录元数据和调用事件。应用自己负责把派工上下文传给接收方。

**从 v0.1.1 起支持直连。** 部署同版本的 Server 和 HTTP Store，应用按语言任选一条安装命令。

```sh
python3 -m pip install bard-session-sdk==0.1.1
npm install --save-exact @jobop/bard-sdk@0.1.1
```

如需从源码联调，请从同一提交构建 Server、Store 和 SDK。在仓库根目录执行以下命令。使用空输出目录、Python 虚拟环境、setuptools、wheel 和 Node.js 22.13+。

```sh
go build -o bard ./cmd/bard
bash scripts/sdk-pack.sh dist-direct
```

在业务环境按需安装构建出的包。主干未打标签时包内版本可能仍为 0.1.0，联调请直接指定本地文件。

```sh
python3 -m pip install --force-reinstall dist-direct/*.whl
npm install dist-direct/*.tgz
```

## 本机验证

在两个终端分别启动平台服务。无认证模式仅限可信单用户测试。生产配置见[参考](../docs/reference.zh-CN.md#sdk-直连)。

```sh
./bard store --auth none --listen 127.0.0.1:7401 --storage file --path ./direct-store
```

```sh
./bard server --auth none --listen 127.0.0.1:7400 --store 127.0.0.1:7401 --catalog ./direct-catalog.json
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

**Available from v0.1.1.** Install the matching SDK from npm or PyPI using the commands above. Only the platform needs the Go binary for the Server and HTTP Session Store. Launch the two loopback services for a trusted local test. Run either example with Python 3.9+ or Node.js 22.13+ (save as `.mjs`). Both print `{"retry_503":false}`.

Forward the dispatch headers in your application transport. Record a receipt only after the result arrives. The Server manages causal order and discovery. The application sends bytes directly to the configured Store. Each fetch checks the active invocation again and verifies size, ETag and SHA-256 before writing a private temporary file. Keep the client alive until the file has been consumed. Call `close()` at the end of the task to remove downloads. See [direct SDK settings](../docs/reference.md#direct-sdk) for credentials, retry semantics and operational limits.

## 回归验证 · Regression

```sh
python3 -B scripts/sdk-direct-test.py ./bard
```

[Python 调用方](../scripts/sdk-direct-test.py)和 [Node.js 接收方](../samples/sdk/direct-worker.mjs)先在找不到 CLI 且未启动 Daemon 的环境中交接，再启动一个 Daemon 验证混合接入。The test first removes the CLI from PATH and uses only the two services. It then adds a daemon participant and verifies retrieval after that daemon exits.

每次 push 都在 Linux、macOS 和 Windows 上执行上述测试。Linux 另有[双 Server 直连容灾用例](../docs/testing.md#sdk-直连与容灾)，可用 `bash scripts/cluster-test.sh --sdk-direct` 单独复现。

Each push runs the cross-language test on Linux, macOS and Windows. The Linux `mysql-sdk-direct` job also tests explicit caller takeover, writes during a database outage, a crash before replay and retrieval on the other replica after recovery. Run `bash scripts/cluster-test.sh --sdk-direct` with the [MySQL test prerequisites](../docs/testing.md).
