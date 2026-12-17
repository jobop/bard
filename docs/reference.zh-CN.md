# Bard 配置参考

[简体中文](reference.zh-CN.md) · [English](reference.md) · [返回快速开始](../README.zh-CN.md#快速开始)

## 先决定哪些数据需要保留

**应用可选择[SDK 直连](#sdk-直连)或本机 Daemon。** Harness 插件和原生会话采集通过 Daemon 接入。两种路径都将正文放在独立存储中，Server 维护目录和协作关系。详见 [SDK、运行时接入和自定义存储](../sdk/README.md)。

| 需求 | 目录 | Session 正文 |
| --- | --- | --- |
| 单机协作 | Daemon 内置目录和 catalog | 内置文件型 Session Store |
| 常驻服务 | 单 Server，可配置 catalog | 独立 HTTP Store 或 S3 |
| 沙箱退出后仍能接手 | 单个 Server 配置 `catalog`，或用 MySQL | 退出前直传 S3 或上传到持久化 HTTP 归档服务 |
| 多副本 | 共享 MySQL | 各 Daemon 访问同一份外部存储 |

使用 `--publisher team` 或 JSON 的 `"publisher":"team"` 指定发布身份。`team/design` 在 Namespace 内独立登记。多个 Daemon 可以共享发布身份，必须使用不同的 socket 和观测流文件。发布方退出不会使会话失效。每次读取仍要通过 Store 校验。仅用内存目录时，进程退出会丢失引用。

## Server YAML

用 `bard server server.yaml` 启动。复制[完整示例](../deploy/server.yaml.example)，按部署需要保留任意一段或多段。每段独立监听，同一文件中的服务共用进程。任一服务启动失败，整个进程退出。需要独立重启时，拆成多份文件，分别运行同一条命令。相对路径以进程工作目录为准。

| 保留的段 | 启动的服务 | 需要配置的内容 |
| --- | --- | --- |
| `registry` | 注册中心 | 可以只用内存，持久化时选 `catalog` 或 `mysql`。发布方上报 Store 位置。`archives` 是可选的地址白名单 |
| `web` | [只读拓扑页面](http://127.0.0.1:8082/web/) | `server` 填已有注册中心的 `host:port`。只读拓扑，无需 MySQL 和 Store 凭据 |
| `store` | HTTP Session Store | 在 `storage` 下选择 `file`、`memory` 或 `s3`。可独立运行。多个 Store 副本可选择 [Redis](#session-store-的-redis-版本索引) 或 [MySQL 版本索引](#session-store-的-mysql-版本索引) |

**仅启动使用 MySQL 的注册中心**时，可以将下面的配置单独保存为 `server.yaml`。先按[集群部署说明](04-cluster.md)初始化数据库，替换地址并设置密码环境变量。各副本使用独立的 `stateDir`。

```yaml
registry:
  listen: 127.0.0.1:8080
  mysql:
    cluster: production
    generation: 1
    address: mysql.internal:3306
    database: bard
    user: bard
    passwordEnv: BARD_MYSQL_PASSWORD
    stateDir: ./registry-state
    tls: true
```

MySQL TCP 默认校验证书。私有 CA 在 `mysql` 下填写 `ca` 路径。仅当受信网络中的数据库只支持明文时，将上面的 `tls` 改成 `false`。这只影响注册中心到数据库的连接。

**默认免认证。** 当前源码中，注册中心、Web、Session Store 和 Daemon 都可以省略 `auth`，直接使用 HTTP。请限制网络访问，所有可达客户端都能冒用发布身份。v0.1.5 仍需显式设置 `auth: {mode: none}`。

如需双向 TLS，配置 `auth: {mode: mtls}` 和证书。已有顶层证书或 `nodes` 配置时，省略 `auth` 仍按双向 TLS 校验，配置不完整会报错。Daemon 的 `--server`、`--store` 和 Web 的 `server` 可填写 HTTPS 网关地址，如 `https://registry.example.com`。免认证时客户端校验网关证书，无需客户端证书。

独立 Web 使用固定的 `publisher`（默认 `web`）和 `namespace`（默认 `default`），忽略浏览器传入的身份。启用 mTLS 时，注册中心的 `nodes` 需允许该身份，Web 证书和浏览器客户端证书均需标识该身份，例如 `web.default.bard`。Web 使用同一认证模式连接注册中心。页面展示已过滤的拓扑，不展示正文、读者、元数据或本机检查点恢复标记。

YAML 只按配置段启动服务，不读取 `BARD_WEB_ENABLED`。以下共用注册中心端口的 Web 开关仅适用于 JSON 和命令行参数启动方式。

## Namespace

**Namespace 同时隔离拓扑和会话正文。** 会话的唯一键是 `(namespace, publisher/alias)`。例如 `red` 和 `blue` 都可以发布 `source/work`，各自从修订号 1 开始。更新一边不会改动另一边的正文、缓存或修订号。多台机器在同一空间更新同一个 ID 时，必须共用修订序列。HTTP Store 在该键上比较修订号和摘要，过时写入返回 409。

每个 Daemon 加入一个协作空间。省略 `namespace` 时使用 `default`。名称长 1–48 个字符，首字符为小写英文字母或数字，其余还允许 `_` 和 `-`。同一空间内仍按调用关系和读取权限选择上游。不同空间即使复用节点名、Session ID、Trace ID 和 Span ID，也不会合并调用链。跨 Trace 的 Span Link 只能关联当前空间的回执。

```sh
# 本机内置目录
bard daemon --namespace payments

# 或连接共享 Server，跨机时替换为实际地址，按需追加会话来源参数
bard daemon --server 127.0.0.1:8080 --store 127.0.0.1:8081 --namespace payments
```

| 配置位置 | 设置 | 作用 |
| --- | --- | --- |
| Daemon | `"namespace": "payments"` | 注册、发现、按 ID 补查、快照缓存与归档使用相同空间。元数据中同名字段不改变路由 |
| Daemon | `"subscriptionMode": "related"` | 默认只同步本机相关目录。选 `full` 同步本空间可见全图，读取权限不变 |
| Server | `"nodes": {"alice":"payments"}` | mTLS 下节点名映射到一个空间。客户端证书需匹配 `alice.payments.bard` |
| Server | `"archives": {"payments":"s3"}` | 可选。配置后只接受列出的空间和对应位置。快捷启动的 `--namespace` 只选择无认证 Web 展示的空间及单个 `--store` 的映射 |
| HTTP Archive | `"namespace": "payments"` | 一个实例服务一个空间。mTLS 证书需匹配 `archive.payments.bard` |

**信任边界。** `--auth none` 时 Server 根据 `Bard-Namespace` 和 `Bard-Node` 路由，无需预建空间。可达客户端可以冒用这些标签。跨信任域请启用 mTLS，并限制直接访问 S3 的凭据和原生文件权限。切换空间后 Daemon 重新同步目录，旧缓存文件仍可能保留到过期。不要把同一个原生会话来源同时发布到需要隔离的空间。

配置文件包含未知字段时，进程会报错并停止启动。

## Web、异常恢复与拓扑老化

**JSON 或命令行方式的内嵌 Web** 默认关闭。`bard server` 读取工作目录下 `.env` 中的 `BARD_WEB_ENABLED`，进程环境变量优先。修改后重启 Server。页面和静态资源嵌入二进制，共用 Server 的端口。内置于单机 Daemon 的目录不开放 Web。

```dotenv
BARD_WEB_ENABLED=true
```

使用回环地址的示例可访问 [http://127.0.0.1:8080/web/](http://127.0.0.1:8080/web/)。在下方的独立归档示例中，先将开关写入启动 Server 的工作目录。页面每 3 秒检查版本，可暂停刷新、搜索会话或调用 ID，选择一次调用查看委派、前序结果、显式来源和过期时间。断线时保留最后一份视图并提示连接中断。节点的恢复标记表示本次启动读到了本地检查点。

mTLS 部署使用浏览器的节点客户端证书，按证书所属 Namespace、读取权限及 Server 过滤规则展示。页面不返回正文、地址、自定义元数据或读者名单。`--auth none` 下任何可达客户端都能查看 Server 配置的 Namespace（默认 `default`），仅限隔离的可信环境。Web 使用 `web` 作为默认节点标识，可通过 `?node=alice` 切换无认证视角。该参数在 mTLS 模式下无效。

**恢复**。启用 OTLP 的 Daemon 将有限的发现事件、原生会话 ID 映射和待确认 Shell 记录原子保存到 socket 旁的 `.state` 文件（0600），在写入落盘后才确认事件批次。保护整个私有目录，不要将它打进镜像。使用相同 socket 重启，保持节点、Namespace、认证配置和 Server 列表不变。上述身份或服务范围改变时跳过旧状态。文件损坏时启动报错，先保留副本供排查。进程锁防止两个 Daemon 共用同一 socket。断线期间缓存标记为 `stale`，重连后按最近一次成功提交的哈希补同步。同步沿用版本轮询，无需派工方参与。未送达、已从 16384 条观测窗口淘汰或随临时磁盘丢失的事件无法靠检查点恢复。沙箱销毁前仍需归档并执行 `bard finalize`。

**调整来源后重启**。增加静态 Session 会保留已有调用和原到期时间。调整读者、描述或元数据时，Daemon 依据新配置发布。删除来源、改变原生 ID、Harness 或路径会清除相应来源的本地发现记录。同一条 Trace 内的其他来源可以继续恢复。静态配置占用更多名额时，先淘汰最旧的自动绑定。

### 大目录与注册失败

发布端在 socket 旁维护可重建的 `.sources.db`，保存来源路径、文件特征、摘要、大小和有效期。目录首次扫描或文件变化时读取内容计算摘要，平时仅保留描述信息。读取或归档时再打开来源、校验权限、有效期和哈希。索引不保存正文，来源文件丢失后不能用它恢复正文。索引打不开时可在内存重建。与消费端 `.topology.db` 和 Server 的 SQLite 写队列相互独立。

首次发送观测集，之后基于已确认的 stamp [增量上报](01-topology.md#增量注册)。缺少基线时重发完整观测集。Session 在 Store 写入成功后通过独立的 /publish 登记。

**默认按节点订阅**。Daemon 自动同步本机 Session、涉及本机的调用、本机消费方的因果前序调用以及这些调用引用的元数据。前序回执、显式来源和待确认父调用都保留。其他节点更新时，若本机可见内容没有变化，定期探测只返回确认。Web 仍可查看授权范围内的 Namespace 全图。

| 目的 | 操作 |
| --- | --- |
| 查看本机缓存 | `bard topology` |
| 查看当前调用的候选上游 | `bard upstream` |
| 向前追查一层 | `bard topology --session NODE/ALIAS`，在线返回该 Session 的各次入站调用，不扩展本机订阅 |
| 在审计节点缓存整个 Namespace | Daemon JSON 设置 `"subscriptionMode": "full"`，快捷启动使用 `--subscription-mode full` |

插件提供非空调用键时，`bard topology` 只显示本次上游，`fetch` 拒绝其他调用的来源。节点级诊断请在不带调用键的管理终端运行。该约束不能替代文件隔离和身份认证，详见[Agent CLI](03-agent.md)。

**近处优先，逐层回读**。A → B → D 时，D 执行一次 `bard upstream` 就能感知两层上游。`recall` 先列 B（`depth=1`），再列 A（`depth=2`，`via=B`）。Skill 引导 Agent 优先读取最近的相关证据，足够时停止。查询不会下载正文，D 可用原调用键按需获取任一可读候选。见[返回示例](03-agent.md#先看拓扑按需读取正文)。

**跨轮接续**。Agent 的调用键和传入的 traceparent 必须属于同一 Trace。普通跨 Trace 引用不参与建图。调度方可用 [OTel 回执链接](05-otel.md#跨-trace-接续) 精确恢复同一原生 Session 的一次调用，并可另行交付之后的结果。仅复用 Session ID 不会合并历史。同一 Trace 内仍需匹配本次调用的派工、已接收结果或来源交付。Server 按调用轮次剔除环。复用同一份原生 Session 仍可能在正文里看到早期任务记录。需要隔离历史时请分开原生会话。

仅通过来源交接时需同时传播 `BARD_TRACEPARENT`，见[来源传播](05-otel.md)。

同一 Daemon 的不同调用共享扁平缓存。每次先执行 `bard upstream`，再用 `bard fetch` 获取文件路径。缓存命中仍需复核访问权限。用 Harness 原生工具读取或检索本次返回的确切路径，避免复用先前调用的路径。

**缓存访问边界**。Bard 不修改已有缓存目录权限，也不拦截 Harness 的文件工具。Skill 引导 Agent 仅检索当前调用返回的文件。同一系统用户仍可以直接列目录和读取已缓存的文件。关闭上游读取或撤销权限后，Bard 会拒绝新的未授权请求，已交付的文件仍可能可读。不同信任域应使用独立的缓存和运行环境。

订阅模式默认为 `related`。切换订阅模式会使旧检查点失效。默认范围内，已知 ID 的 `fetch` 在缓存未命中时单独查询描述符。按 ID 补查要求端侧后处理器支持逐条处理。依赖全 Namespace 的自定义后处理器应选用 `full`。所有路径都保留读取权限检查。

远端 Daemon 在 socket 旁创建私有的 `.topology.db`，保存按当前身份过滤的目录及同步进度。SQLite WAL 允许增量写入期间继续读取上一次成功提交的视图。首轮同步后，只传输内容发生变化的组，按记录更新。断线重启也可复用已提交进度。身份、Namespace 或后处理配置变化时重新同步。

`upstream` 按调用键沿因果依赖访问本地索引中的前序记录。`topology` 逐条输出当前缓存的目录。目录协议不再限制整体 128 MiB，单行小于 16 MiB。请为数据库、索引和 WAL 预留空间。依赖完整目录的自定义后处理器仍有 128 MiB 限制。内置 `set` 和 `filter` 支持新协议。Server 定期回收空 Namespace。详见[拓扑同步协议](01-topology.md)。


### Session 可以比调用关系保留得更久

Server 默认保留调用关系和 Session 各 3 天。以下配置让调用关系保留 3 天，Session 保留 7 天。

```json
{"callTTLSeconds": 259200, "sessionTTLSeconds": 604800}
```

两个值以秒为单位，范围为 1 到 31536000。Server 拒绝 Session 保留期短于调用关系的配置。两个字段各自默认为 3 天，省略或填 0 时使用默认值。若 Session 保留不足 3 天，需同时设置更短或相等的调用期限。所有 MySQL 副本须使用一致策略，变更策略时递增 `mysql.generation`。

| 位置 | 何时失效 | 如何回收 |
| --- | --- | --- |
| Server 调用关系 | 从派工开始计算。显式来源交接从对应 open 开始计算 | 到期退出因果召回。未完成的调用同样处理 |
| Server 会话目录 | 按发布时记录的参与时间加 Session TTL | 请求触发目录清理。集群异步清理本地记录和共享数据库，并用删除标记同步副本 |
| Daemon | 按目录给出的绝对截止时间过滤调用和快照，离线也适用 | 拉取时顺带清理过期缓存。拓扑同步清理已退出订阅的记录 |
| Session Store | 过期后拒绝回读 | 内存和文件后端按读写清理，原生 S3 依赖桶生命周期，启用 MySQL 版本索引时由 Store 回收对象 |
| Harness | 由各自的运行环境管理 | Bard 不删除原生会话、工作区和产物 |

**过期立即生效，物理删除可以稍后发生。** 读取、迟到的回执和重连不会续期，无需心跳。新一轮派工有独立起点。原生会话重新参与协作时，发布端会更新快照期限。SDK 的同一修订重试沿用原截止时间。新一轮仍需要旧材料时，业务应发布新一轮的有效快照。保留期不保证一份很早发布的旧快照覆盖之后发生的所有新调用。

调用关系过期后，Agent 无法再沿该调用召回。默认关联视图在下一次同步时移除不再相关的条目。有独立读取权限的宿主仍可用已知 ID 查询未过期的 Session。更长的保留期不会扩大召回范围。S3 生命周期须覆盖所需保留期，并给时钟偏差留余量。

### 分层容灾与容量耗尽

**Harness 的派工、工具执行和结果返回不依赖 Bard 确认。** 不要在业务启动或结果返回脚本中使用 `bard ... && 主命令` 一类强依赖。

| 故障或容量限制 | 自动降级行为 | 影响 |
| --- | --- | --- |
| 插件异常、Daemon 缺失或卡住 | 观察回调捕获异常。每个插件实例最多 16 个并发上报，请求限时 800 毫秒，失败后冷却 1 秒 | 新事件可能丢失，不能据此推断上游 |
| 端侧会话窗口已满 | 静态和自动绑定共用 8192 个名额，自动绑定优先移除最早的自动条目。单节点观测窗口为 16384 条 | 较早的 Session 可能提前退出发现，原生文件保留 |
| MySQL 不可用 | Server 本机落盘后继续注册和发现，返回 `degraded`，恢复后批量同步 | 副本可能暂时分歧，暂停归档确认 |
| Server 不可达 | 尝试其他副本。全部失败时使用未过期的本地视图并标记 `stale`，恢复后按组补同步 | 无法及时发现新上游 |
| Session Store 满或不可用 | 写入失败时不登记新正文。无法验证时拒绝返回缓存 | 保留源数据，恢复后重试。同机读取也遵循此规则 |
| 目录或磁盘配额已满 | 归档和目录拒绝超额请求，保留已提交的目录。缓存拒绝超额写入 | 保留原生材料，处理容量后再归档 |

`topology` 最多等待 3 秒接收响应头，完整导出限时 110 秒。`upstream` 查询最多等待 3 秒，`fetch` 最多等待 10 秒。Skill 指导 Agent 在材料足够时直接继续，必要依据缺失时说明缺口。宿主进程自身崩溃、系统资源耗尽和业务方显式阻塞等待 CLI 不在插件隔离范围内。归档确认独立于业务成功，沙箱销毁前必须检查 `bard finalize` 的确认结果。

### 同一个 Session 再次被调用时读取哪一份记录

`bard upstream` 按调用标识筛选候选。目录中的 `version` 是最近公布的内容哈希。第一次查询可能晚于实际交接，不能从当前哈希反推出当时的内容。

如果交接方已提供可信的交付哈希，使用 `bard fetch NODE/ALIAS --version HASH`。成功时缓存路径按哈希隔离，第二轮获取 H2 不会改写第一轮已取得的 H1。源端只保留最新快照时，H1 首次读取过晚会返回版本失效。新的下载副本遵循会话截止时间。未指定哈希时仍使用可替换的最新缓存。当前没有自动记录每次交付对应的哈希，也没有后台推送正文增量。

通过 `bash scripts/recovery-test.sh` 复现崩溃、断线派工、重连和冷启动老化。通过 `bash scripts/integration.sh` 检查两份已取得的快照互不覆盖。

## 人在环路（HITL）下的跨 Trace 交接

用户在群里回复开发的某条消息，请一位新加入的测试 Agent 复核。开发之后又发了别的消息。**由聊天系统按用户回复的那一条消息选取回执**，测试就能从新 Trace 找到那次开发调用，并沿已确认的上游继续查找产品需求。人不需要复制 Trace ID，Bard 也不需要群聊记录、Thread ID 或角色字段。

| 用户动作 | 调用方传给 `sdk.headers` 的选项 | 新调用可以发现的历史 |
| --- | --- | --- |
| 独立提问 | `{}` | 不自动关联旧 Trace，即使复用了 Session |
| 回复一条结果，交给另一份 Session | `{ after: receipt }` | 被选中的调用及其可追溯上游，可换 Agent 和 Harness |
| 恢复同一原生 Session 的指定轮次 | `{ resumeFrom: receipt }` | 该轮次已有的上游 |
| 恢复旧轮次并补交一条较晚的结果 | `{ resumeFrom, after }` | 旧轮次的上游和补交的结果。两份回执须来自同一旧入口，补交结果不递归展开 |

**接入点在聊天服务或编排脚本**。它在本机连接启用 OTLP 的 Daemon。Node.js 22+ 项目可从仓库安装 `npm install /path/to/bard/plugins/bard-otel-0.1.0.tgz`。以下示例中 `inbox` 和 `askAgent` 由应用实现。

```js
import { setup } from 'bard-otel/sdk.js'

async function onMessage({ controller, requestId, replyTo, text }, inbox, askAgent) {
  const ui = setup('script', process.env, {})
  const after = replyTo ? await inbox.authorizedReceipt(replyTo) : undefined
  let headers = {}
  try {
    headers = ui?.headers(controller, requestId, after ? { after } : {}) ?? {}
  } catch {
    // Discard a malformed receipt. Continue on a separate trace.
    headers = ui?.headers(controller, requestId, {}) ?? {}
  }
  try {
    const reply = await askAgent(text, headers)
    const receipt = ui?.receive(controller, requestId)
    await inbox.save(reply, receipt)
    return reply
  } finally {
    await ui?.flush()
  }
}
```

1. 应用为会话分配稳定、不含业务含义的 `controller`，每次派工使用新的 `requestId`。同一调度方保持相同的 Bard 节点身份、Namespace 和 `script` 类型。第三个参数 `{}` 让每次请求新建 Trace。
2. `inbox` 按租户、线程和消息 ID 保存结果与回执的对应关系。先校验当前用户对所选消息的权限，只取该消息的回执。回执是 `receive` 返回的 W3C `traceparent`，包含 Trace ID 和 Span ID。Span Link 没有独立 ID。不要接受客户端自填的回执，也不要默认取线程中最后一条。
3. `askAgent` 将**新派工**的 `traceparent` 和可选的 `baggage` 传给下游，[按 Harness 设置环境变量](05-otel.md#启用)。只有实际收到结果才调用 `receive`。任务入队或进程启动不能算作结果。SDK 将旧回执放在新派工 Span 的 `bard.link=after` 链接里。
4. Server 校验原派工、子调用、回执与调度方。缺少有效证据或回执过期时，不建立这条跨 Trace 关系。业务仍可继续，界面可提示用户补充材料。读取权限与召回开关照常生效。引用定位调用，`fetch` 返回当前可读快照，无法冻结交付时的正文。

在仓库根目录运行 `bash samples/trusted.sh --hitl`（需要 jq）。[本地用例](../samples/hitl.mjs)模拟五次请求，验证选择较早的消息、跨两跳读取、排除旁支，以及复用 Session 时不会自动接续。

## 控制缓存和归档容量

一次交付只需要传递引用。普通 `fetch` 每个 Session 更新一个文件。需要隔离已取得的版本时再传 `--version`。两条路径可以复用已校验的正文，远端仍需确认访问权限和哈希。为了防止覆盖，两条路径各自占用磁盘空间。

下表给出一组小规模部署的示例值。按进程合并到各自的 JSON 配置。**以下新增字段省略或填零时关闭对应限制**，不会自动清空已有数据。

| 进程 | 字段 | 示例 | 行为 |
| --- | --- | ---: | --- |
| Daemon | `cacheMaxBytes` | 1073741824 | 已提交的缓存快照合计 1 GiB |
| Daemon | `cacheMaxFiles` | 4096 | 普通和指定哈希的缓存文件合计上限 |
| Daemon | `cacheIdleSeconds` | 86400 | 从最后一次成功获取算起，闲置 1 天后可清理 |
| Server | `maxArchivedSessions` | 1000 | 整个目录的归档条目上限，所有 Namespace 共用 |
| Server | `maxArchiveEvidence` | 512 | 每个归档条目合并去重后最多保留的观测条数 |
| Server | `mysql.tombstoneRevisions` | 10000 | 按目录修订号保留节点删除标记 |
| Archive | `storage.maxBytes` | 268435456 | 内存后端保存的序列化记录合计 256 MiB |
| Archive | `storage.maxSessions` | 1000 | 内存后端保存的不同会话数上限 |

每个 Daemon 使用独立的私有 `cacheDir`，只存可重新获取的副本。带期限的缓存文件在拉取时顺带清理，每秒最多一次，正在获取时跳过。直接打开文件不会续期。最长可设 31536000 秒。原生 Session 和归档不会随缓存删除。缓存满时拒绝超额写入，旧缓存保留。临时文件、进程开销和传输缓冲区需要额外空间。

归档条数满后可以更新已有条目。超出总字节数或单条证据限制时相应服务返回 HTTP 507，不截断证据。Server 的单次上传限制 `maxSessionUploadBytes` 独立生效。正文上传和目录登记分两步完成，登记失败时正文可能已经写入或覆盖。请保留源文件，解决容量问题后重新执行 `bard finalize`，确认成功再销毁沙箱。

S3 需在存储端管理容量。开启桶版本控制时，设置非当前版本过期和未完成分段上传清理。删除当前对象前先核对有效引用。Bard 暂不自动对账或回收无引用对象。内存后端的容量字段不能用于 S3。

MySQL 副本需要统一 Server 限制并在策略变化时递增 `generation`。启用删除标记清理还需授予应用账号对 `bard_directory` 的 DELETE 权限。清理过期记录时，最多清理 512 个超过修订窗口的旧删除标记。落后超过窗口的副本从一致性快照重建目录。此机制清理过期节点和过期归档的删除标记。

## 在本机试用独立归档

下面三条启动命令分别在三个终端执行，使用回环地址、默认 Namespace 和同一用户。先停掉占用默认 socket 的其他 Daemon。示例只用于可信的单用户机器，默认使用明文 HTTP，任何可达进程都能冒用节点身份。

**终端一 · Archive**

```sh
bard store
```

**终端二 · Server**

```sh
mkdir -p "$HOME/.bard"
chmod 700 "$HOME/.bard"
bard server --listen 127.0.0.1:8080 \
  --catalog "$HOME/.bard/catalog.json"
```

**终端三 · Daemon**

```sh
bard daemon --server 127.0.0.1:8080 --store 127.0.0.1:8081 \
  --pi-dir "$HOME/.pi/agent/sessions"
```

按需将最后一行换成 `--dsh-dir "$HOME/.dsh/sessions"` 或 `--opencode-db "$HOME/.local/share/opencode/opencode.db"`。启动对应 Agent，发一条测试消息。确认插件已加载后执行下文的上传检查。这里的 Archive 只使用内存，进程退出后正文丢失。要跨重启保留正文，请在上传前改用 S3。

## 多副本 Server 接入 MySQL

1. 准备 MySQL 8 数据库 `bard`。在仓库根目录用管理员账号执行 `mysql bard < deploy/mysql.sql`。默认配置下应用账号只需对 `bard_clusters` 和 `bard_directory` 拥有 SELECT、INSERT、UPDATE 权限。
2. 复制[完整 Server 配置](../deploy/server.json.example)，调整证书、节点与 Namespace。默认省略 `archives`。启用 `mysql` 时移除 `catalog`。以下是 Server 配置中的字段。
3. 为每个 Server 进程注入 `BARD_MYSQL_PASSWORD`，再执行 `bard server /etc/bard/server.json`。多个副本使用同一个写入口、集群名和策略。修改策略时递增 `generation`，按[集群指南](04-cluster.md)滚动更新。

```json
{
  "mysql": {
    "cluster": "production",
    "generation": 1,
    "address": "mysql-writer.internal:3306",
    "database": "bard",
    "user": "bard",
    "passwordEnv": "BARD_MYSQL_PASSWORD",
    "tls": true,
    "ca": "/etc/bard/mysql-ca.pem"
  }
}
```

`passwordEnv` 填环境变量名。TCP 默认使用 TLS 并校验主机名，省略 `mysql.ca` 时使用系统信任根。**仅对可信内网的明文 MySQL，将上例的 `mysql.tls` 设为 `false`。** 此时忽略 `mysql.ca`，数据库流量不加密。省略 `tls` 或设为 `true` 时，证书错误不会触发明文降级。本机可用绝对路径 `socket` 替代 `address`。在 Daemon 配置里用 `"servers": ["registry-a.internal:7400", "registry-b.internal:7400"]` 替换 `server`。负载均衡使用 `GET /readyz`。监控使用 `GET /syncz`，数据库同步异常时返回 503，同时报告 `pending` 和 `last_success`。MySQL 自身的主备切换和备份由部署方负责。

每个 Server 使用专属的 `mysql.stateDir` 持久卷，默认 `.bard-registry`。SQLite 本地提交后注册立即可查，后台每批最多 64 个键。会话描述和每条独立埋点分别占用待写键，`mysql.maxPending` 默认 16385，达到门槛后新键返回 507，已有键可更新。保留本地文件的已验证副本可断库重启。首次启动和策略变更需连接 MySQL。保持节点时钟同步，升级时增加策略代次。断库期间多地址 Daemon 向其他副本异步补报。丢失未同步的本地磁盘可能丢失写入。归档确认仍需共享存储可用，详见[恢复流程](04-cluster.md)。

跨机 Daemon 用 `.topology.db` 保存订阅目录，全图后处理器使用 `.topology` 文件。身份、证书、来源、过滤配置和服务地址匹配时，重启可使用未过期视图。共享快照保存在 Session Store。

## Daemon 外部存储

跨机发布和读取都需要配置 `storage` 或 `--store`。已绑定来源自动上传。只上报事件的调度器可省略存储。Agent 使用 `bard upstream` 和 `bard fetch`。

**地址由发布端提供。** Daemon 用 `--store` 或 `storage.endpoint`，直连 SDK 用 `store`。多副本填写稳定域名和端口。写入成功后，客户端通过 `/publish` 登记 HTTP 的 `host:port` 或 S3 位置指纹。注册中心只保存和转发元数据。消费端核对本地配置后才会使用自己的凭证读取正文。协议细节见[地址传递](02-transfer.md#session-地址如何传递)。

| 方式 | 可选的注册中心地址白名单 | 正文传输路径 |
| --- | --- | --- |
| S3 直连 | `"archives":{"demo":"s3"}` | Daemon 直接上传和下载对象，无须启动 Archive |
| HTTP 归档 | `"archives":{"demo":"archive.internal:7401"}` | Daemon 调用符合 [Bard v2 协议](02-transfer.md) 的自建服务或 `bard store` |

Server 仅保存目录元数据和调用证据。单机在 Server 配置中加 `"catalog":"/var/lib/bard/catalog.json"` 并确保目录可写。集群使用 MySQL。默认允许同一空间的不同 Session 使用不同 Store。同一个未过期的 Session 不能更换地址。迁移时请保持服务入口稳定或使用新别名。

### 直连 S3

将下面的字段合入两端 Daemon 的配置，替换桶名、区域和地址。两端使用相同的私有桶和端点。端点只填主机名和可选端口，默认 HTTPS。仅回环 IP 加端口可设置 `insecure: true`。

```json
{
  "namespace": "demo",
  "storage": {
    "type": "s3",
    "endpoint": "s3.us-east-1.amazonaws.com",
    "region": "us-east-1",
    "bucket": "my-private-bard-bucket"
  }
}
```

只给需要访问桶的 Daemon 注入 `AWS_ACCESS_KEY_ID`、`AWS_SECRET_ACCESS_KEY` 和可选的 `AWS_SESSION_TOKEN`。Server 和 Agent 不需要桶凭证。目录的 `retrieval` 为 `s3`，`address` 为存储位置的指纹。Daemon 只连接本地配置的端点，指纹不匹配时拒绝读取。

- 发布端对自己的前缀授予 `s3:PutObject` 和 `s3:GetObject`，例如 `bard/v1/demo/alice/*`。消费端只需对获准读取的对象授予 `s3:GetObject`。无认证模式使用独立前缀 `bard/none/v1/`。
- **桶权限决定持有凭证的人能直接访问哪些数据。** Bard 会复核目录权限、对象读者和过期时间。原始桶凭证可绕过 Bard，请限制 IAM 权限。需要集中执行读者策略时选择 HTTP 归档。按保留策略配置桶生命周期，启用版本控制的桶也要清理非当前版本。
- 每个 Session 覆盖同一个对象。缓存命中时，Daemon 通过 HEAD 核对摘要、读者和过期时间。旧对象或读者列表过长时回退到 GET。销毁沙箱前执行 `bard finalize`，直连模式会完整回读并校验内容。

### HTTP Store 认证

**Daemon 顶层 `auth` 控制连接 Server 的认证方式。`storage.auth` 单独控制访问 HTTP Store 的方式。** 省略 `storage.auth` 时沿用顶层认证及证书。`bard store` 使用自己的顶层 `auth`，其 `storage` 用于指定正文后端。每个 Store 监听地址选择一种模式。

| 模式 | Daemon 的 `storage.auth` | 自带 Store 的 `auth` |
| --- | --- | --- |
| `none` | `{"mode":"none"}` | `{"mode":"none"}` |
| `mtls` | `{"mode":"mtls","cert":"alice.pem","key":"alice.key","ca":"ca.pem"}` | `{"mode":"mtls"}` |
| `bearer` | `{"mode":"bearer","tokenEnv":"ALICE_TOKEN"}` | `{"mode":"bearer","clients":[{"publisher":"alice","tokenEnv":"ALICE_TOKEN"}]}` |
| `apiKey` | `{"mode":"apiKey","header":"X-Company-Key","valueEnv":"ALICE_KEY"}` | `{"mode":"apiKey","header":"X-Company-Key","clients":[{"publisher":"alice","valueEnv":"ALICE_KEY"}]}` |
| `basic` | `{"mode":"basic","username":"service-alice","passwordEnv":"ALICE_PASS"}` | `{"mode":"basic","clients":[{"publisher":"alice","username":"service-alice","passwordEnv":"ALICE_PASS"}]}` |

#### Server 用 mTLS，Store 用 Bearer

在 Server 的 `nodes` 中把 `alice` 和 `bob` 绑定到 `demo`。用 `bard daemon alice.json` 启动发布端。下面的 `sdkReaders` 允许 Bob 读取 Alice 通过 SDK 发布的会话。原生来源各自配置 `readers`。

```json
{
  "publisher": "alice",
  "namespace": "demo",
  "server": "registry.internal:7400",
  "auth": {"mode": "mtls"},
  "cert": "alice.demo.pem",
  "key": "alice.demo.key",
  "ca": "registry-ca.pem",
  "sdkReaders": ["bob"],
  "storage": {
    "type": "http",
    "endpoint": "https://store.internal:7401",
    "auth": {"mode": "bearer", "tokenEnv": "ALICE_TOKEN", "ca": "store-ca.pem"}
  }
}
```

用 `bard store store.json` 启动 Store。它的服务端证书须覆盖 `store.internal`。Store 进程能读取两份令牌，Alice 的 Daemon 只需要 `ALICE_TOKEN`。Bob 的 Daemon 将发布身份、注册证书、私钥和令牌环境变量换成自己的，并按需调整 `sdkReaders`。

```json
{
  "namespace": "demo",
  "listen": "0.0.0.0:7401",
  "cert": "store.pem",
  "key": "store.key",
  "auth": {
    "mode": "bearer",
    "clients": [
      {"publisher": "alice", "tokenEnv": "ALICE_TOKEN"},
      {"publisher": "bob", "tokenEnv": "BOB_TOKEN"}
    ]
  },
  "storage": {"type": "file", "path": "./sessions"}
}
```

#### 自建服务需要实现什么

- **Bearer、API Key 和 Basic 均走 HTTPS**。Daemon 默认校验系统信任链和 endpoint 主机名。私有 CA 放在 `storage.auth.ca`。自带 Store 顶层提供 `cert` 和 `key`。Daemon 不发送注册用的客户端证书。三种方式分别发送 `Authorization: Bearer <token>`、自定义请求头（默认 `X-API-Key`）、`Authorization: Basic <base64(username:password)>`。API Key 不能占用 Bard 身份、元数据或 HTTP 控制头。
- 进程启动时从环境变量读取凭证。两端变量名可不同，值须匹配。每份凭证只能绑定一个发布身份。轮换时可先为同一身份增加新凭证，重启 Store，再更新 Daemon 并重启，最后删除旧凭证并重启 Store。不要把密钥放入 URL、会话或元数据。
- 自建服务从已验证的凭证确定发布身份和命名空间。凭证缺失、错误或重复返回 401。只能向自己名下的 Session 写入，读取受所有者和 `readers` 限制，越权返回 403。伪造 `Bard-Node` 不能更改身份。Server 使用 `none` 时目录身份仍不可信，Store 会独立复核正文权限。
- mTLS 方式沿用 `archive.NAMESPACE.bard` 和 `PUBLISHER.NAMESPACE.bard`。Store 顶层需要 `cert`、`key`、`ca`。Daemon 可以在 `storage.auth` 单独提供整套证书，也可省略三项复用已有 mTLS 证书。`none` 不能设置 Store 读者名单。
- Server 如需限制 HTTP 入口，在 `archives` 填写 `host:port`。免认证或显式配置 `storage.auth` 时，Daemon 的 `endpoint` 也可以使用与认证匹配的 URL，HTTPS 默认 443，HTTP 默认 80。不支持路径前缀、查询参数、用户信息和重定向。
- 上传、追加时读取已有事件、下载、缓存复核和 `finalize` 确认都使用相同凭证。自建服务还需实现下文的[读写协议](02-transfer.md#http-服务)。[端到端用例](../scripts/store-auth-test.py)覆盖全部五种方式。

### 使用兼容 HTTP 服务

```json
{
  "namespace": "demo",
  "storage": {"type": "http", "endpoint": "archive.internal:7401"}
}
```

HTTP 服务须支持 `PUT /v2/sessions/NODE/ALIAS`、带版本的 GET 和条件 GET。默认填写 `host:port` 走 HTTP，也可填写 HTTPS 网关地址。启用双向 TLS 时，demo 空间的服务证书名为 `archive.demo.bard`。

**HTTP Store 按 Session 执行 CAS。** 同一个共享后端和认证域中，键为 `Namespace + 发布身份/别名`。Daemon 和直连 SDK 以目录的旧修订号及 SHA-256 为写入条件。不同的新正文竞争同一个版本时只有一份成功，其他请求收到 409。若 Store 写入后目录登记失败，原样重试补报。每个 Session 最多保留两份正文，见[协议与恢复边界](02-transfer.md#按-session-比较并交换cas)。独立的本地库不能跨机协调。新旧客户端混用时，缺少写入条件的请求只能创建或原样重试。

**PUT 成功时须返回 JSON 回执。** 回执包含已存正文的 SHA-256、修订号和 Unix 秒级时间戳。仅返回摘要字符串会被拒绝。在 SDK 快照有效期内，即使目录登记失败且另一台 Daemon 接手，相同请求也须返回首次写入的时间。相同修订更改正文、读者名单或其他元数据会返回 409，修改时请提高修订号。自建 Go 后端在原子写入时检查 `incoming.StoreConflict(current)`，命中后保留原记录并返回 `store.ErrConflict`，由 Handler 核对重试。

```json
{"version":"<64 hex>","revision":42,"started_at":1800000000,"expires_at":1800259200}
```

### Session Store 的 Redis 版本索引

**Redis 5.0.14** 已通过并发写入与故障恢复测试。在可信网络内直连原生 Redis 5 时，在 `store` 下的 `redis` 区块内设置 `tls: false`，省略 `user`。有密码时用 `passwordEnv` 指向环境变量。通过 TLS 代理连接时保留默认的 TLS 校验。服务必须允许 Lua 脚本（`EVAL`、`EVALSHA`）。脚本用普通 `SET` 配合 `EXPIREAT` 设置正文和回执期限，用 `PEXPIRE` 控制上传锁，无需 `SET ... EXAT`。

多个 HTTP Store 副本共享一个可写 Redis 和一个私有桶。适用于不支持条件写、希望每个 Session 只占一个 S3 键的场景。该模式不需要 MySQL，`store.redis` 与 `store.mysql` 互斥，注册中心独立选择持久化方式。下面的 HTTP 监听仅供本机验证。生产环境应配置认证，副本共用稳定的服务入口，各自挂载独立的持久卷。

```yaml
store:
  listen: 127.0.0.1:8081
  storage:
    type: s3
    endpoint: s3.us-east-1.amazonaws.com
    region: us-east-1
    bucket: my-private-bard-bucket
  redis:
    address: redis.internal:6379
    passwordEnv: BARD_STORE_REDIS_PASSWORD
    tls: true
    stateDir: ./store-state
    maxPending: 1000
```

- **写入和并发。** Redis 脚本按空间、发布者和别名比较并更新版本。HTTP 200 表示 Redis 已提交，后台按 Session 获取 15 秒锁，每 5 秒续锁，异步覆盖 `bard/index/redis/v1/<摘要>`。同一旧版本的不同更新只有一个成功，其余返回 409。不要混用其他写入者。桶开启版本控制时，仍需配置历史版本生命周期。
- **故障。** 首次启动要能访问 Redis。之后 Redis 不可达时，副本可将请求写入本地 SQLite 队列，返回 202 和回执地址。在原副本查询最终结果，提交前不能登记新版本。恢复后重放仍需通过版本检查。S3 故障时从 Redis 回读，恢复后补写。Session 到期后后台删除对象。
- **容量与一致性。** Redis 保存版本、策略和最多两份压缩正文（当前及前一份），需按实际正文规模规划内存。使用持久化、单写入口和 `noeviction`，根据可接受的丢失窗口配置 AOF 和故障切换。Redis Cluster 分片暂不支持。Redis 数据丢失后无法仅靠桶重建索引。失锁前发出的 PUT 仍可能延迟覆盖物理对象。Store 按摘要核对，发现不符会从 Redis 返回正确正文并安排修复。绕过 Store 直读桶没有此保证。
- **连接。** `user` 可选，`passwordEnv` 指向环境变量名。TLS 默认开启，私有 CA 用 `ca`，可信测试环境可显式设置 `tls: false`。Store 通过环境读取 S3 凭证，需要 GetObject、PutObject 和 DeleteObject 权限。此配置不改变 SDK 或 Daemon 直连 S3 的行为。

### Session Store 的 MySQL 版本索引

多个 HTTP Store 副本写入同一个桶时，如果对象存储不支持条件写，可以让 MySQL 决定哪个写入生效。仍用一份 [server.yaml](../deploy/server.yaml.example) 和 `bard server server.yaml`。以下示例只启动 Store。需要注册中心或 Web 时，在同一文件保留对应的顶层段。示例仅绑定本机，跨机请配置 [Store 认证](#http-store-认证)。

```yaml
store:
  listen: 127.0.0.1:8081
  storage:
    type: s3
    endpoint: s3.us-east-1.amazonaws.com
    region: us-east-1
    bucket: my-private-bard-bucket
  mysql:
    address: index.internal:3306
    database: bard_index
    user: bard_store
    passwordEnv: BARD_STORE_MYSQL_PASSWORD
    stateDir: ./store-state
    maxPending: 1000
    tls: true
```

1. 在 MySQL 8 创建数据库 `bard_index`，由管理员执行 `mysql bard_index < deploy/store-mysql.sql`。[建表脚本](../deploy/store-mysql.sql) 创建版本索引、对象记录和补交回执三张表。给 Store 账号授予这三张表的 SELECT、INSERT、UPDATE、DELETE 权限，设置密码环境变量。每个副本连接同一个可写入口。
2. `store` 和 `registry` 分别读取各自的 `mysql` 段。可共用 MySQL 实例，账号、数据库、密码环境变量和 TLS 设置独立。TCP 默认启用 TLS 并校验证书，私有 CA 可在对应的 `mysql` 下配置 `ca`。仅在隔离网络中将该段的 `tls` 改为 `false` 以使用明文。也可以用绝对路径 `socket` 替代 `address`。
3. 所有 Store 副本使用同一私有桶。通过环境变量提供 AWS 凭据，允许对 `bard/index/v1/*` 执行 GetObject、PutObject 和 DeleteObject。不要提前过期仍在引用的对象。开启桶版本控制时另配非当前版本的生命周期。发布方和消费方都指向 HTTP Store 的统一入口。

**写入与恢复**

| HTTP 结果 | 持久化位置 | 调用方处理 |
| --- | --- | --- |
| 200 | MySQL 已在同一事务内提交 CAS 和压缩正文，或已确认相同写入 | 可以用回执登记目录。S3 上传异步完成 |
| 202 | MySQL 不可达或只读时，接收副本的 SQLite WAL 已落盘 | 保存 `receipt_id`。按 `Location` 向同一副本查询，暂缓登记 |
| 409 / 410 | 版本冲突或已过期 | 核对当前版本或有效期，避免自动覆盖 |
| 507 | 本地队列已满 | 保留原请求，稍后重试 |

同一桶和认证分区内按 Namespace 和完整 Session ID 比较旧修订号及摘要。多个副本可接收不同正文，恢复时逐条用原始前提竞争提交。每个 Session 最多引用当前和上一份正文。后台从 MySQL 领取任务，按独立对象键上传到 S3，确认后清空临时正文。上传前被淘汰的正文可直接回收。S3 持续不可用会增加 MySQL 的空间占用，需监控积压量和磁盘容量。按最大正文配置 MySQL 的 `max_allowed_packet`，64 MiB 正文建议至少 160 MiB，给压缩、转义和元数据留出空间。

**断库回执**。每个副本单独挂载私有持久卷 `store.mysql.stateDir`（默认 `.bard-store`）。首次启动需验证 MySQL 表结构，已验证副本可在同一配置下断库重启。默认上限为 1000 条待提交记录（`maxPending`），正文和元数据合计最多 1 GiB。202 只保证本机持久化，丢失磁盘可能丢失未补交的数据。所有者使用原认证请求 `GET /v2/sessions/<publisher>/<alias>?receipt=<receipt_id>`。202 表示仍在等待，200 的 `receipt` 是提交回执，冲突返回 409，过期返回 410。最终状态在本机保留 24 小时。其他副本可能返回 404。配置负载均衡时需保证查询回到接收副本。Daemon 和 SDK 只认可 200，目录登记需要重试或通过 SDK 发件箱补发。

**断库回读**。仅所有者或可信的 `auth.mode: none` 可以按精确的 `?version=<sha256>` 回读本机最近 30 秒内核验且未过期的正文。响应包含 `Bard-Degraded: index-offline`。缓存最多 1024 条、64 MiB 正文，断库命中不会延长有效期。未指定版本的读取、依赖读者名单的访问、权限或表结构错误均不启用降级。

**切换前请注意。** 该索引只用于 S3 后端的 HTTP Store。省略 Store 的 `mysql` 段沿用原存储方式。独立文件或内存后端无法共用此索引。原生 S3 和 SDK 直连 S3 不经过它。现有对象不会自动迁移，切换时需重新发布或迁移，避免不同模式混写同一 Session。

### 通过独立 Archive 连接 S3


先创建私有桶。只给 Archive 进程提供 `AWS_ACCESS_KEY_ID`、`AWS_SECRET_ACCESS_KEY` 和可选的 `AWS_SESSION_TOKEN`。双向 TLS 模式下，对 `bard/v1/demo/*` 授予 GetObject 和 PutObject 即可。以下是完整的 `archive.json` 示例，使用 Namespace `demo`。替换桶名、区域、服务地址和证书路径。

```json
{
  "namespace": "demo",
  "listen": "0.0.0.0:7401",
  "ca": "/etc/bard/bard-ca.pem",
  "cert": "/etc/bard/archive.demo.pem",
  "key": "/etc/bard/archive.demo.key",
  "storage": {
    "type": "s3",
    "endpoint": "s3.us-east-1.amazonaws.com",
    "region": "us-east-1",
    "bucket": "my-private-bard-bucket"
  }
}
```

运行 `bard store /etc/bard/archive.json`。S3 的 `endpoint` 填主机名和可选端口，默认使用 HTTPS。仅回环 IP 可设置 `insecure: true`。切换为内存后端时将整个 `storage` 换成 `{"type":"memory"}`。切换后端不会迁移旧对象。

| 进程 | 必须对齐的配置 |
| --- | --- |
| Server | 单机提供可写的 `catalog` 路径，集群使用 `mysql` |
| 发布端与消费端 Daemon | `"namespace": "demo"` 和 `"storage":{"type":"http","endpoint":"archive.internal:7401"}`。双方都要能访问该地址 |
| Archive | 使用相同 Namespace，证书包含 `archive.demo.bard`。只有 Archive 直接访问桶 |

JSON 与 YAML 的认证默认值相同。启用双向 TLS 时，证书身份分别为 `registry.bard`、`archive.NAMESPACE.bard` 和 `NODE.NAMESPACE.bard`。Daemon 连接 Server 和连接 Store 时分别匹配对端认证。无认证数据和认证数据使用独立的存储空间。[证书示例](../scripts/demo.sh)仅供隔离测试。

## 自动上传与大小限制

把以下字段合入发布端的双向 TLS Daemon 配置。新会话打开时，插件通知 Daemon 按原生 ID 在指定目录查找。示例允许同一 Namespace 下的 bob 读取 Pi 会话。

```json
{
  "storage": {"type":"http", "endpoint":"archive.internal:7401"},
  "otlpListen": "127.0.0.1:4318",
  "autoPublish": {
    "pi": {
      "path": "/srv/job/.pi/agent/sessions",
      "readers": ["bob"]
    }
  }
}
```

- 已绑定来源的内容变化时自动上传。使用绝对路径，dsh 和 Pi 指向目录，OpenCode 指向 SQLite 文件。默认发布可见文本，`native: true` 还可能包含工具输出、提示词和密钥。
- Server 顶层的 `maxSessionUploadBytes` 默认是 1048576 字节（1 MiB），允许 1 至 67108864 字节。Daemon 按待上传正文检查，超过上限会失败并保留原文件。此值不限制模型窗口，也不提供存储端配额。
- `syncSeconds` 控制目录刷新周期。本机模式为 1 秒，带 `--server` 的快捷启动默认 2 秒，JSON 配置省略或填 0 时为 15 秒。检查 `bard topology` 返回的 `stale` 和 `max_session_upload_bytes`。策略过期时不能上传。

## 读取与发布开关

两个开关只在 Daemon 启动时读取，对接入该 Daemon 的所有 Agent 生效。只接受 `true` 或 `false`，省略时默认为 `true`。修改后重启 Daemon 即可，Harness、插件和 Skill 无需配置。

| Daemon JSON 字段 | `true` | `false` |
| --- | --- | --- |
| `loadUpstream` | 允许按需读取上游 | 不返回候选，拒绝获取正文 |
| `publishSessions` | 按已有来源和策略发布本机 Session | 只上报调用关系 |

例如，允许读取上游，同时关闭本机发布，可在 Daemon 配置中加入以下两个字段。

```json
{
  "loadUpstream": true,
  "publishSessions": false
}
```

直接启动时也可用 `bard daemon --load-upstream=true --publish-sessions=false`。启动参数和 JSON 配置文件二选一。

| `bard upstream` 的 `upstream_status` | 含义与处理 |
| --- | --- |
| `available` | 至少一项标为 `readable: true`。根据任务选择来源。实际获取仍受在线状态和权限影响 |
| `disabled` | 读取关闭。返回空候选，直接 `bard fetch` 也会失败，包括已缓存版本 |
| `no_readable_sessions` | 已解析当前调用，暂时没有可读来源。未发布、无权限或没有上游都可能出现此状态 |

关闭发布后，Daemon 不发布静态或自动发现的正文元数据，不提供直读，不执行归档，并拒绝 `upload` 和 `finalize`。插件仍上报协作事件，目录可能保留会话标识与 Harness 类型。串行和并行的因果关系不受影响。未同步或找不到当前调用仍会报告查询错误。Skill 保持安装，指导 Agent 在无材料时继续处理，必要时询问缺失信息。

**使用范围。** 这些开关不会撤回已上传的归档、清除已有缓存、删除原生文件或阻止直接访问共享目录。需要隔离时，使用独立的文件权限、受控的 Daemon 和读取策略。调用外的管理命令 `bard topology` 仍可检查目录。

### 按调用链控制上游读取

同一个 Daemon 可以同时服务允许读取和禁止读取的任务。派工方通过 [OpenTelemetry Baggage](https://opentelemetry.io/docs/concepts/signals/baggage/) 在选定分支上关闭读取。假设 A 并发委派 B 和 C，只给 B 的请求添加下面的 HTTP 头。

```http
baggage: bard.load_upstream=false
```

B 和它继续委派的 D 都会收到关闭标记。C 沿用节点配置。Bard 用本次调用的 `TRACE/SPAN` 识别分支，因此 B 和 C 可以共享 Trace ID。稍后复用 B 的 Session 时，新调用按新收到的上下文执行。

| 本地 `loadUpstream` | 本次调用的 `bard.load_upstream` | 读取行为 |
| --- | --- | --- |
| `false` | 任意值或缺省 | 禁止读取 |
| `true` | `false` | 禁止读取 |
| `true` | `true` 或缺省 | 仍须满足原有读取权限 |

**接入方式。** 先升级 Server 和归档服务，再升级 Daemon、CLI 和插件。Shell 派工由插件随 `traceparent` 传递标记，无需调整 Harness 配置。自定义 HTTP 调度器需在两端接入仓库的 [JS SDK](../plugins/sdk.js)。下面分别展示发送端和接收端的调用。

```js
const headers = a.headers('review', 'job-b', { loadUpstream: false })
const response = await fetch(workerURL, { method: 'POST', headers })
```

```js
const b = setup('pi', process.env, request.headers)
b.open(nativeSessionId)
const childEnv = b.shell(nativeSessionId, 'job-d')
```

其中 `a` 为发送端 SDK 实例。接收端为每次请求创建实例，启动 D 时把 `childEnv` 合并到子进程环境。只在收到实际结果后调用 `a.receive('review', 'job-b')`。可运行 `bash scripts/discovery-test.sh` 验证[完整示例](../plugins/baggage-fixture.js)。

**首次查询。** 新分支可能在源端确认派工前调用 `bard upstream`。本机最近 10 秒内观察到该调用、但目录还没有对应项时，Daemon 会在最多 2.5 秒内重试查询。并发请求共享刷新，每秒最多触发一次额外同步。超过等待时间仍未匹配时，CLI 返回错误，Agent 可以继续手头任务，稍后再查。传入的关闭标记立即生效。运行 `bash scripts/memory-test.sh --baggage` 可验证同一 Trace 内两个分支的首次查询。

**执行边界。** 收到 `false` 后，SDK 会在后续委派中保留它。Daemon 对 `bard upstream` 返回 `disabled`，并拒绝 `bard fetch`，包括热缓存。调用关系和回执照常登记，目录只记录布尔标记 `upstream_disabled`，不保存原始 Baggage。仅传 `traceparent` 会丢失开关，此时新调用按节点配置执行。跨信任边界请使用节点限制和读取权限。

`publishSessions` 仍由源 Daemon 决定。同一 Session 可能被多次调用，后一次发布完整快照也会包含早先的记录。Bard 不支持通过 Baggage 切换发布策略。

## Session 发布范围

| sessions 或 autoPublish 中的 mode | 快照格式 | 内容 |
|---|---|---|
| visible | visible-json | 用户与助手可见文本。显式配置和跨机快捷启动保持此默认值 |
| evidence | evidence-json | 增加工具返回的文本，排除工具输入、思考块、图片和私有元数据。无参数本机 Daemon 默认使用 |
| native | native-json 或 native-jsonl | 原生导出，兼容旧配置 `"native":true` |

例如在上面的 pi 条目里设置 `"mode":"evidence"`。不要和 `"native":true` 混用。启用前升级所有 Server、Archive、Daemon 和插件。本机只需对话时使用 `BARD_LOCAL_MODE=visible bard daemon`。证据模式会将含常见密钥、认证头或私钥特征的文本块替换为 `[redacted]`。过滤可能遗漏敏感信息，也可能遮掉有用内容。跨节点共享前检查样本和读者范围。

## 销毁沙箱前验证

停止写入并等插件导出事件。用 `bard local` 找到会话标识，将下面的 `NODE/ALIAS` 换成实际值。

```sh
bard local
bard topology
bard finalize NODE/ALIAS --call TRACE/SPAN --timeout 45s
```

从 `bard topology` 的 calls 中选择接续依赖的实际调用键。可以重复传入 `--call`。如只需正文，用 `--snapshot-only` 替代所有 `--call`。默认超时 45 秒。超时或失败时保留沙箱，检查目录同步、上传限制和归档状态。

`finalize` 重新读取本地快照，上传并登记，再由 Server 仅用归档记录重建指定调用及当前已知的上游。最后 Daemon 通过 HTTP 条件 GET 或 S3 完整回读核对摘要，并检查源内容是否变化。只有退出码为 0 且 `confirmed` 为 true 才表示本次核对成功。未观测到的事件无法核对。对每份必需的上游正文分别执行。内存归档重启后仍会丢失数据。

确认上传成功，目录里该会话的 `retrieval` 为 `http`，`version` 与上传结果匹配，接续依赖的调用关系也已登记。在授权消费端执行 `bard fetch NODE/ALIAS`，核对返回路径中的内容。验证外部存储时使用空缓存，检查 `cached` 为 `false`。目录只登记当前修订。HTTP Store 还能在登记中断时按摘要返回上一份已确认正文。归档也无法追回已被下载的材料。

[自动发布](06-auto-publish.md) · [归档协议](02-transfer.md) · [网络与认证](08-trusted.md) · [MySQL 故障切换](04-cluster.md)

## 拓扑查询缓存

关联订阅按 Namespace 共用调用索引，按节点保留可见版本。对于全量 JSON 接口，每个 Server 在内存中保留过滤后的全量响应和版本未变化的响应，最多 1024 份视图，字节缓冲区合计上限 32 MiB。达到上限时淘汰最近最少使用的视图，单份超限仍可直接返回。无需迁移数据库或修改 Daemon。

每次请求仍要检查身份与记录有效期。启用 mTLS、配置服务端过滤插件或存在未匹配的父调用时，按请求节点隔离视图。版本仅供同一身份和 Namespace 复用。缓存命中会跳过插件执行，插件应对相同输入和配置产生相同结果。目录变化和记录到期会使旧视图失效。副本之间仍可能存在同步延迟。

## 自定义 Session 元数据与拓扑

假设 Alice 负责调研，Bob 只想看 red 项目的上游。把下面三段分别合入现有双向 TLS 配置，重启相应进程。所有插件均可选，按数组顺序执行。

**发布端 Daemon** 在注册和归档时添加项目、角色和工单号。

```json
{
  "metadata": {"project":"red"},
  "otlpListen": "127.0.0.1:4318",
  "autoPublish": {
    "pi": {
      "path": "/srv/job/.pi/agent/sessions",
      "readers": ["bob"],
      "metadata": {"role":"research"}
    }
  },
  "reportPlugins": [
    {"name":"set","options":{"harness":"pi","values":{"issue":"B-42"}}}
  ]
}
```

也可以直接运行 `bard daemon --metadata project=red --metadata role=research`。重复键由后者覆盖。优先级从低到高为顶层 `metadata`、命令行、`sessions.<alias>.metadata` 或 `autoPublish.<harness>.metadata`、`reportPlugins`。用 `bard local` 核对实际值。

**Server** 先检查权限并移除不可读会话的描述和元数据，再为请求者生成视图。下面的规则只影响 bob，保留他自己的会话，便于 `bard upstream` 定位当前调用。

```json
{
  "topologyFilters": [
    {"name":"filter","options":{"node":"bob","mode":"include","match":{"project":"red"},"keepLocal":true}},
    {"name":"set","options":{"node":"bob","match":{"role":"research"},"values":{"audience":"team"}}}
  ]
}
```

**消费端 Daemon** 收到新拓扑后、更新缓存前，给团队来源加本地标记。

```json
{
  "topologyPostprocessors": [
    {"name":"set","options":{"match":{"audience":"team"},"values":{"local":"yes"}}}
  ]
}
```

在 Bob 端用 `bard topology --session alice/ALIAS` 查看该 Pi 会话，替换为真实 ID 后，应看到 `project`、`role`、`issue`、`audience` 和 `local`。只有前三项随 Session 描述符存入目录和归档，沿用相应的 TTL 与持久化策略。后两项仅存在于相应视图中。修改这些字段不会改变正文哈希。

- `node` 匹配上报者或请求者，`namespace` 限定协作范围。两者不匹配时跳过该步骤。`match` 要求所有指定字段精确匹配，可与 `harness` 组合。`set` 写入 `values`，在拓扑中只修改可读项。
- `filter` 仅用于拓扑，支持 `include`、`exclude`，至少指定一个条件（非空 `match`、`harness`、布尔值 `readable`）。删除 Session 会同步清理相关引用。过滤不能替代读取权限，来源自报的标签不能用于授予访问权。
- 每个 Session 最多 32 对字符串，JSON 编码后总计不超过 2048 字节。键匹配 `^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,63}$`，值为无控制字符的 UTF-8 文本，最多 256 字节。请勿写入密钥。
- MySQL 集群的过滤配置应在各副本保持一致，修改时递增 `mysql.generation`。处理失败时不会返回未过滤的结果，Daemon 保留上一份有效缓存并标记过期。

内置插件随二进制分发。自定义 Go 扩展需注册并重新构建，参见[开发指南](../internal/extension/README.md)。

## SDK 直连

适合不能部署 Daemon 的业务服务。请使用相同版本的 SDK 和 Server。正文可选择 HTTP Store 或 S3（v0.1.2 起），见[可运行的 Python 和 TypeScript 示例](../sdk/direct.md)。省略直连参数时仍通过本机 Daemon。v0.1.0 仅提供 Daemon 模式。

| Python / TypeScript | 配置含义 |
| --- | --- |
| `server`、`store` | Server 的 HTTP(S) 根地址。`store` 可传 HTTP(S) 根地址或 [S3 配置对象](../sdk/direct.md#sdk-直连-s3)。客户端上报地址或位置指纹。不能混用本机 socket |
| `publisher`、`namespace`、`harness` | 稳定发布身份、命名空间（默认 `default`）、Harness 名。自定义名称可用 `x-worker`。Session 标识为 `publisher/alias` |
| `tls` | Server 的 `ca`、`cert`、`key` 文件路径。mTLS 服务名默认 `registry.bard`，可通过 `server_name` / `serverName` 指定 |
| `store_tls` / `storeTLS` | 默认沿用 `tls`。mTLS 服务名默认 `archive.NAMESPACE.bard`。独立 HTTPS 配置应单独提供 CA，避免将 Server 客户端证书发送给其他服务 |
| `store_auth` / `storeAuth` | 仅 HTTPS。传入两个元素，分别为 `Authorization` 或 `X-*` 头名和完整头值，例如 Python 的 `("Authorization", "Bearer " + os.environ["STORE_TOKEN"])`。Basic 使用对应的 Basic 头，API Key 使用配置的头名 |
| `readers` | 授权读取者的发布身份数组。要求可信身份和已认证的 Store。关闭认证的部署无法提供身份隔离 |
| `publish_sessions` / `publishSessions`、`load_upstream` / `loadUpstream` | 默认都为 true。可分别禁止正文发布或上游读取。流量携带的 `bard.load_upstream=false` 仍生效 |
| `timeout` | 单次 HTTP 请求超时。Python 默认 15 秒，TypeScript 默认 15000 毫秒 |

直连 SDK 在本地记录派工和回执顺序，每次通过 `/sdk/lifecycle` 上报一个事件。`/sdk/prepare` 只接收描述、大小、修订号和摘要等元数据。SDK 向 Store 写入正文，收到回执后向 `/publish` 登记。HTTP Store 追加需要 [POST 扩展](02-transfer.md#post-v2sessionsnodealias)。

**直连 S3** 时配置 `store` 为 `{"type":"s3","endpoint":"s3.us-east-1.amazonaws.com","bucket":"your-private-bucket","region":"us-east-1"}`。Python 安装 `boto3>=1.36,<2`，TypeScript 安装 `@aws-sdk/client-s3@^3.750.0`。应用通过 AWS 凭证链读写桶，无需部署 HTTP Store。不要传入 HTTP Store 的 TLS 或认证参数。请限制应用的桶权限，配置[对象生命周期](../sdk/direct.md#sdk-直连-s3)。v0.1.1 仅支持直连 HTTP Store。

`/sdk/upstream` 以本次调用和发布身份为边界，使用同一套 Happens-Before 和目录过滤逻辑。每次 `fetch` 都重新发现并下载。任务结束后调用 `close()` 清理临时文件。直连不运行 Daemon 插件。默认不缓存、不排队，服务不可用时仍抛错。

| 可选配置 | 行为 |
| --- | --- |
| `topology_cache_seconds` / `topologyCacheSeconds` | 0 关闭，1–3600 秒启用。只在临时网络故障或可重试状态码时返回 `stale: true` 的上游提示，禁止据此回读正文 |
| `outbox_dir` / `outboxDir` | 私有本地目录。先把 `publish`、`append` 持久化到 SQLite，临时故障保留待发项。重新提交同一别名时按序回放，也可在恢复后调用 `flush()` 补发全部 |

见[离线恢复示例](../sdk/direct.md#直连故障恢复)。队列中含原始正文，按敏感数据保护。排队后仍会报告未确认，宿主应捕获错误并处理降级。

**直连 SDK 的生命周期写入无需会话保持。** 调用方 A 用同一个客户端执行 `open`，派发 B，再派发 C。收到 B 的实际结果后，A 调用 `receive`，随后派发 D。A 在本次激活内为这四个操作依次编号 1、2、3、4。B 的结果可供 D 召回，C 看不到它。B 的 `finish` 不能代替 A 的 `receive`。其他 Agent 可以运行在不同机器，序号仅在同一次激活内比较。

注册中心按 Namespace、发布方和事件内容独立保存埋点，重复上报不延长原截止时间。副本先提交本地 SQLite WAL，再异步刷入 MySQL。各副本定时拉取已提交的变更，结合本机待写事件构建拓扑。缺少父事件时暂不建立对应关系。跨副本查询可能短暂缺少上游，调用方可限时重试。断库后丢失接收副本和未同步的持久卷，可能丢失该副本独有的埋点。

**同一次激活只允许一个活跃写入方。** 保存原始句柄。切换业务进程前停止旧写入方，等副本收敛，再在新客户端用 `recover(alias, delivery)` 恢复。优先使用最新回执或派工句柄。SDK 最多记住 16,384 个激活及派工句柄，打开新激活时可淘汰最久未用的整组历史。未知句柄需要恢复，容量耗尽时派工会报错。恢复接口只读取已可见的历史，无法仲裁并发接管。

**从 v0.1.4 升级**时直连 SDK 与 Server 需使用同一版协议。停止旧写入，确认所有副本 `/syncz` 正常且 `pending=0`，再统一提高注册中心的 `mysql.generation` 并切换副本。不要混用新旧协议。历史记录仍按原期限到期。

单机 Server 配置 `catalog` 后使用相邻的 `<catalog>.streams.sqlite` 保存已确认的调用流，重启时恢复原调用和到期时间。目录及 SQLite 文件需在同一持久卷，停服备份时一并保留 WAL 文件。省略 `catalog` 且未配置 MySQL 时只使用内存。

## SDK 接管与外部存储

- [调用方接管](../sdk/README.md#派工端跨实例接续)使用 `recover(alias, job)` 恢复同一调用尚有效的派工与回执。应用须停止旧写入方并保留原调用对象。`receive` 仍以真实回执为准。
- [业务数据源](../sdk/README.md#对接业务数据源)支持 `get`、游标分页 `list` 及变更订阅 `watch`。正文按 SDK 选定的接入方式发布。
- 自建 Go 后端实现 `store.SessionStore` 的 `Get` 和 `Put`，调用 [store.NewServer](../sdk/store/store.go) 复用五种认证。示例见[独立服务](../samples/sdk/custom-store/main.go)。示例使用临时内存，不持久化。

## 扩展 Harness

### 从 JSONL 接入自定义 Harness

将以下片段合并到 Daemon 配置并重启。选取未使用的 `x-` 名称，在应用中用同名 [SDK](../sdk/README.md) 调用 `open("memo", headers)`。

```json
{
  "autoPublish": {
    "x-notes": {
      "path": "/var/lib/notes",
      "jsonl": {"idField": "sid", "roleField": "actor", "textField": "value"}
    }
  }
}
```

Daemon 查找 `memo.jsonl`。首行如 `{"sid":"memo","actor":"assistant","value":"已通过"}`。后续记录可省略 `sid`，混入其他会话 ID 时整份拒绝。三个字段名须各不相同，使用顶层字符串字段。只发布映射后的可见记录，禁止原样上传。通过 `open` 返回的 `session` 定位正文。这个来源由 Daemon 发布，客户端不再为它调用 `publish` 或 `append`。

### 接入其他运行环境

业务运行时可用 [SDK](../sdk/README.md) 加载可信模块，使用 `x-名称` 和标准 JSON，避免重新编译 Daemon。内置原生文件解析和自动探测仍由 Go 适配器提供。

[适配器开发指南](../internal/harness/README.md)说明如何接入新的探测机制、插件、Skill 和 Session 来源。内置适配器随 Bard 一起构建。
