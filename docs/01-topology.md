# 1 · Session 拓扑注册与发现

下文以原有 mTLS 部署为例。[本机模式和可信网络模式](08-trusted.md)使用不同的接入方式。

Daemon 通过 HTTPS POST 调用 Server。TLS 1.3 双向认证，私有 CA 签发的节点证书仅含一个 DNS SAN，格式为 NODE.NAMESPACE.bard。中心证书为 registry.bard。Server 检查 nodes 中的节点与 Namespace 对应关系。默认使用 JSON，失败时返回非 200 状态和文本。普通 JSON 请求上限 1 MiB。大注册和大拓扑可以使用下文的分块格式。

| 路径 | 请求 | 成功响应 |
| --- | --- | --- |
| /register/delta | 按已确认的基线修改本节点元数据和事件 | true，基线失效返回 409 |
| /register | address、sessions 和可选 observations、stamp，整体替换本节点实时目录 | true |
| /renew?stamp=STAMP | null，约每 15 秒续租 | true |
| /publish | session 和 meta，登记已上传的 HTTP 快照 | true |
| /archive-check | 所属节点提交 session、version、预期 calls 或 snapshot_only=true | 仅依靠归档目录能否找回指定版本和依赖，返回布尔值 |
| /topology/related?since=VERSION | 默认，首次省略 since | 当前节点的关联视图 |
| /topology/lookup | `{"op":"topology","session":"alice/design"}` 或 `op=fetch` | 指定 Session 的入站调用与直接来源，fetch 仅取描述符 |
| /topology?since=VERSION | 兼容接口，首次省略 since | 当前身份可见的 Namespace 全图 |

### 按节点订阅，按调用选取上游

Server 在内存中按 Namespace 合并在线事件与有效归档证据，再按节点建立索引。同一轮目录变更的并发请求共用一次关联计算。Daemon 无需填写订阅列表。默认的 `related` 模式同步本机 Session、涉及本机的调用及其引用的会话描述。对于本机消费的调用，Server 还附带沿因果关系向前追溯所需的调用和描述符。同一条前序调用只同步一次，其他分支不随之展开。调用参与者包括派工方、接收方、已回执的前序来源和显式交付来源，便于确认回执和归档。子端先上报时，Server 只向同一追踪中有本地入口的节点提供待匹配的父调用标识。

例如 A 先后派给 B 和 C。若 A 在派给 C 前已收到 B 的回执，C 可以看到 A → C 及其前序来源 B。若 B 的入口只依赖同一次 A，回执已足以说明这条关系。若 B 还有独立的前序来源，订阅会包含继续追溯所需的调用记录。若回执晚于派工，B 不会因此补入 C 的该次调用。即使多个调用共用一个 Daemon，`bard upstream` 也只按当前调用选取上游。

`bard topology --session NODE/ALIAS` 在 Server 查询一个已知 Session 的各次入站调用，按调用键区分重入。它不递归展开，也不写入周期缓存。查阅某次交付时应核对调用键。该查询展示当前可用的描述符，不能还原历史正文。订阅范围只影响同步开销。查询仍受 Namespace、身份、过滤插件和正文读权限约束。

默认模式用可见记录生成节点版本。无关节点更新后仍会定时探测，视图未变时只返回确认与策略，不交换分组哈希。Server 在 Namespace 变化或过期时仍需重建关联索引。Web 保留经授权的 Namespace 视图。专用审计节点可配置 `"subscriptionMode": "full"`。切换范围后重新建立本地缓存。

### 增量目录同步

远端 Daemon 默认通过 `Accept: application/vnd.bard.directory.v2` 获取已经按当前访问者过滤的目录。Session 正文始终沿原有路径按需读取。版本检查、目录同步和上游查询都不会自动下载正文。

| 阶段 | 请求与处理 |
| --- | --- |
| 首次同步 | POST `/topology/related`，请求体为 `null`。Server 固定本次授权视图，按组发送非空记录 |
| 版本探测 | POST `/topology/related?since=VERSION`，请求体为 `null`。未变化时返回包含策略的 JSON 确认，需要更新时返回 204 |
| 增量更新 | 再次 POST `/topology/related`，携带上一次已提交的 1,024 项哈希数组。Server 只发送有差异的组，包括变空的组 |
| 断线或重启 | 同一配置下复用本地最后提交的哈希数组。没有可用检查点时重新同步订阅范围内的记录。请求可以切换到其他 Server 副本 |
| 本地读取 | Daemon 从 SQLite 查询当前调用和候选上游。指定 Session 时按主键查询。显式 `bard topology` 逐条输出本机缓存视图 |

**传输格式**。首行是目录头 JSON，包含可见版本、保留期限和上传策略。Session、调用和待确认父调用分别用 `s`、`c`、`p` 表示。对 `类型/标识` 计算 SHA-256，取前两个字节的大端整数模 1024 确定组号。每个组头依次给出组号、记录数和内容摘要，用空格分隔。组内记录按类型和标识排序，每行依次给出类型、标识、JSON 值，父调用的值为 `null`。组摘要覆盖全部记录行及其 LF 换行符。最后一行是 `end` 和整个视图的摘要。摘要算法为 SHA-256，结果用小写十六进制表示，输入为首行 JSON（不含 LF）与全部组摘要的顺序拼接。

**提交与恢复**。Daemon 在一个 SQLite WAL 事务中逐组核对内容。只对哈希发生变化的记录执行后处理和写入，并删除该组中不再出现的记录。同步中断、内容校验失败或插件报错时回滚，继续提供标为 `stale` 的旧视图。读请求在同一个已提交版本中完成。节点注册和续租独立于目录同步。

**资源边界**。新协议限制单行小于 16 MiB，不设整份目录的字节上限。需要为 SQLite 文件、索引和 WAL 预留磁盘空间。Server 在目录变化时仍会构造授权视图并计算各组摘要。内置 `set` 和 `filter` 支持逐条处理。升级时请同步更新[协作空间配置和协议](reference.zh-CN.md#namespace)。兼容协议与依赖整张视图的自定义后处理器仍需完整解析，限制为 128 MiB。

**复现大目录测试**。在仓库根目录执行下列命令。测试启动独立消费进程，向本机 Server 注册 620 个节点，每个节点 100 个 Session。先验证默认只同步本机 100 条记录，其他节点删除一条记录仅返回确认。再切到 `full` 模式验证全图同步、重启和差异传输。输出包含响应体字节数和每 10 毫秒采样的 Go 堆对象字节峰值。堆采样不包含 SQLite 的全部原生内存、文件缓存和发布端内存。

```sh
BARD_LARGE_DIRECTORY=1 go test ./internal/daemon -run '^TestLargeDirectorySync$' -count=1 -timeout=10m -v
```

### 增量注册

首次注册使用完整报告。后续请求可携带上一份已确认的 `base`、新 `stamp` 和重建后完整报告的 `digest`。会话按 ID 更新或删除（`upsert`、`remove`），事件按原数组下标升序移除再追加（`drop`、`append`）。摘要覆盖发布端数据，排除 Server 写入的过期时间。Server 在提交时再次检查基线，旧补丁不能覆盖新状态。

补丁超过 1 MiB、旧服务不支持、基线失效或响应丢失后双方进度不同，Daemon 可重新提交完整报告。拒绝授权和一般校验失败不会触发降级。增量只优化注册传输，副本持久化仍以节点为单位。与 Session 正文的按哈希获取、消费端目录同步分别处理。

### 分块注册

超过 1 MiB 的注册使用 `Content-Type: application/vnd.bard.pages.v1`，携带全部数据块，整体上限 6 MiB。Server 校验全部内容后一次性替换，单节点仍限制 8192 个会话和 16384 条观测。新上报失败时，Daemon 每 15 秒独立续租最近一次成功的注册。租约丢失时重新注册。

首部为 4 字节大端无符号整数和 32 字节 SHA-256 原始值，分别表示完整 JSON 的字节数和摘要。随后按顺序发送各块，每块以相同格式给出长度和摘要，再追加对应字节。每块 64 至 512 KiB，尾块可以更小。接收端按总长度结束，并拒绝多余数据。

升级时先更新 Server，再更新 Daemon。旧客户端仍可用 JSON 查询，旧 Server 无法接收分块注册。

## 注册实时会话

`harness` 标识生成会话的客户端，取值为 dsh、opencode 或 pi。同一模型可以运行在不同客户端中。`harnessVersion` 可省略，最多 128 字节。`format` 描述交付内容的编码，`retrieval` 描述读取方式。旧字段 `provider` 作为 harness 的兼容别名继续输出。输入支持其中任一字段，两者同时出现时必须相同。

会话标识为 NODE/ALIAS，两部分均匹配 `^[a-z0-9][a-z0-9_-]{0,47}$`。一次至多 8192 项。服务端仅接受所属节点的会话。下例的 version 用占位符表示正文摘要。

```json
{"address":"127.0.0.1:17401","sessions":{"alice/fix":{
  "harness":"dsh","provider":"dsh","format":"native-jsonl","size":168,"version":"<64 hex>","count":2,"readers":["bob"]
}}}
```

集群模式下，Daemon 每次完整注册生成递增的 Unix 微秒值 `stamp`，同一次请求跨副本重试和补报沿用同一值。续租携带对应的 stamp，冲突返回 409。旧客户端省略时，Server 按接收时间标识注册，续租缺少版本校验。注册成功表示本副本已持久化并可查询。拓扑返回的 `degraded` 表示跨副本同步异常，`stale` 表示消费端目录可能过旧。详见[集群恢复](04-cluster.md)。

租约 45 秒。中心失去注册记录时返回 409 register again，Daemon 重新注册。Server 从同 Namespace 的实时 observations 和归档证据 构建[动态 calls](05-otel.md)。仅注册会话不会创建协作关系。升级时删除旧 Server 配置中的 `edges` 字段，保留该字段会导致启动失败。

### 召回只沿当前 Trace 的因果关系展开

Trace ID 划定一次协作的范围。派工、已接收的回执和实际交付的同 Trace 来源决定当前调用的候选上游。两个并行分支即使共享 Trace ID，也不会仅凭启动顺序互相成为上游。普通跨 Trace 的 Span Link 不生成边。跨 Trace 需要[校验过的接续或交付回执](05-otel.md#跨-trace-接续)，可由脚本或人机交互系统提供。

Server 以每次会话入口的 Trace ID 和 open Span ID 区分调用轮次，检查派工、回执依赖和显式来源构成的有向图。自引用不产生边。对于能回到同一入口的依赖环，Server 排除环内调用，保留其他分支。A₁ → B₁ → A₂ 可以成立，A₂ 和 A₁ 是两次调用。只按 Session ID 合并节点会丢失这个区别。

每条调用的 `parent_calls` 保存继续向前追溯所需的前序调用键。Server 从已验证的入口、回执与交付引用生成这些键。Daemon 按调用键逐层访问，遇到失效或被过滤的前序关系就停止沿此路径展开。即使同一 Trace 中的 B 被调用两次，D 也只能经过与本次派工相连的那次 B 继续追溯。相同 Session 在召回列表中只占一项，距离取最短路径。

`publish` 的 parent 为发布者的 open。消费方 open 的 sources 保存实际收到的发布事件 TRACE/SPAN。目录 calls 中的 sources 是去重后的 NODE/ALIAS。只有来源时，消费方使用自身 open 作为调用键。详见[来源传播](05-otel.md)。

## 登记归档

上传得到版本确认后，发布方调用 /publish。Server 从节点身份确定 Namespace。HTTP 归档的 address 必须匹配 archives[namespace]。直连对象存储时将 archives[namespace] 设为 `s3`，要求 retrieval 为 `s3`，address 为 `s3:` 加 64 位十六进制位置指纹。Server 不下载或校验正文，信任发布节点的元数据声明。

```json
{"session":"alice/fix","meta":{"retrieval":"http","address":"127.0.0.1:17403",
 "harness":"dsh","provider":"dsh","format":"native-jsonl","size":168,"version":"<64 hex>","count":2,"readers":["bob"]}}
```

/publish 可附带 evidence 数组，格式同 observations，最多 16384 条。提交者只能提供本节点事件，每个 Trace 必须包含目标会话及对应 Harness 的 open。Server 结合本 Namespace 已知事件，保留与目标会话关联的调用及判定先后所需的回执。归档与实时观测按 Trace 和 Span 去重。

归档元数据写入 catalog 指定的独立文件，随服务重启恢复，不随租约删除。本地文件仅支持单个 Server 写入。集群模式将归档元数据写入共享 MySQL，见[集群部署](04-cluster.md)。若实时快照与归档的摘要、Harness、Harness 版本、格式或读者列表不同，在线期间显示实时条目，租约失效后显示最后归档。相同时优先归档。归档位置可发现不保证存储仍可用。

## 发现

完整拓扑响应可含 `pending_parents`，值为同一 Namespace 下其他节点子会话中尚未匹配的 TRACE/SPAN 列表，仅返回本节点已有入口的 Trace。Daemon 用它确认本地待定派工，在缓存 CLI 视图前移除这个字段。只有关联成功的调用才进入 calls。该字段不携带读权限，也不产生额外的轮询接口。

同 Namespace 可发现，只有所有者或 readers 成员才看到读取地址。目录隐藏读者列表。目录版本用于缓存比较，不能用作正文版本。示例为一项可读条目。

```json
{"version":"123-4","sessions":{"alice/fix":{"retrieval":"http","harness":"dsh","provider":"dsh",
 "format":"native-jsonl","size":168,"version":"<64 hex>","count":2,"readable":true,"address":"127.0.0.1:17403"}}}
```

版本改变时返回完整视图。Daemon 在本地加上 synced_at 与 stale。关系决定发现方向，不能授予读取或执行权。中心移除节点也不能收回旧的直连权限。需在源端更新 readers 并重启，已归档的内容须重新上传以同步权限。


正文版本是交付文件字节的 SHA-256。size 是字节数，format 标识 native-jsonl、native-json 或 visible-json。count 分别表示非空记录行数、导出消息数或文本段数，仅供预览。旧归档可能缺少 size 和 format。不得根据 count 推算文件偏移或模型窗口占用。

### 查询缓存

每台 Server 在内存中保存视图版本和过期时间。兼容接口还缓存已过滤的完整 JSON 和对应的 `unchanged` 响应。请求先通过身份和租约检查。目录版本变化、会话或调用到期、归档或备用读取地址失效，都会触发重新计算。单纯续租不会改变拓扑版本。降级状态不同的响应分开存放。查询路径不访问 MySQL 或 SQLite，跨副本可见性仍受后台同步进度影响。

启用 mTLS、配置服务端过滤插件，或存在尚未匹配的父调用时，缓存按请求节点隔离。全图兼容接口在其余情况下可在同一 Namespace 内共享结果。关联订阅始终按节点隔离。客户端应把版本当作不透明值，仅在同一身份与 Namespace 下复用。过滤插件必须对同样的输入和配置返回相同结果，不应依赖每次查询都会执行。Web 继续单独生成受限视图。

每个 Server 最多缓存 1024 份视图，完整响应和条件响应合计最多占用 32 MiB 的字节缓冲区。超过上限时按最近最少使用顺序淘汰。单份超出预算时仍可正常返回。此预算不含构建中、发送中的临时对象，也不影响 Session 上传上限。

## 上报策略

Server 从配置 maxSessionUploadBytes 读取单份快照上限。省略时为 1048576，允许 1 至 67108864 字节。首次同步和条件同步都携带 max_session_upload_bytes，包括目录没有变更的响应。

```json
{"version":"123-4","unchanged":true,"max_session_upload_bytes":1048576}
```

Daemon 独立刷新该值，未取得有效策略或同步状态过期时拒绝 upload。升级时先更新 Server。/publish 对申报的 size 再次检查，缺失或超过上限的有效元数据返回 413。/register 仍可登记更大的直连会话。此策略独立于目录注册和拓扑同步的大小限制。
