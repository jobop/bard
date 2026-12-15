# 1 · Session 拓扑注册与发现

下文以原有 mTLS 部署为例。[本机模式和可信网络模式](08-trusted.md)使用不同的接入方式。

Daemon 通过 HTTPS POST 调用 Server。TLS 1.3 双向认证，私有 CA 签发的节点证书仅含一个 DNS SAN，格式为 NODE.TOPIC.bard。中心证书为 registry.bard。Server 检查 nodes 中的节点与 Topic 对应关系。请求和成功响应为 JSON，失败为非 200 状态和文本。注册与发布请求上限 1 MiB。

| 路径 | 请求 | 成功响应 |
| --- | --- | --- |
| /register | address、sessions 和可选 observations、stamp，整体替换本节点实时目录 | true |
| /renew?stamp=STAMP | null，约每 15 秒续租 | true |
| /publish | session 和 meta，登记已上传的 HTTP 快照 | true |
| /archive-check | 所属节点提交 session、version、预期 calls 或 snapshot_only=true | 仅依靠归档目录能否找回指定版本和依赖，返回布尔值 |
| /topology?since=VERSION | null，首次省略 since | 当前视图，或 version 与 unchanged=true |

## 注册实时会话

`harness` 标识生成会话的客户端，取值为 dsh、opencode 或 pi。同一模型可以运行在不同客户端中。`harnessVersion` 可省略，最多 128 字节。`format` 描述交付内容的编码，`retrieval` 描述读取方式。旧字段 `provider` 作为 harness 的兼容别名继续输出。输入支持其中任一字段，两者同时出现时必须相同。

会话标识为 NODE/ALIAS，两部分均匹配 `^[a-z0-9][a-z0-9_-]{0,47}$`。一次至多 128 项。服务端仅接受所属节点的会话。下例的 version 用占位符表示正文摘要。

```json
{"address":"127.0.0.1:17401","sessions":{"alice/fix":{
  "harness":"dsh","provider":"dsh","format":"native-jsonl","size":168,"version":"<64 hex>","count":2,"readers":["bob"]
}}}
```

集群模式下，Daemon 每次完整注册生成递增的 Unix 微秒值 `stamp`，同一次请求跨副本重试和补报沿用同一值。续租携带对应的 stamp，冲突返回 409。旧客户端省略时，Server 按接收时间标识注册，续租缺少版本校验。注册成功表示本副本已持久化并可查询。拓扑返回的 `degraded` 表示跨副本同步异常，`stale` 表示消费端目录可能过旧。详见[集群恢复](04-cluster.md)。

租约 45 秒。中心失去注册记录时返回 409 register again，Daemon 重新注册。Server 从同 Topic 的实时 observations 和归档证据 构建[动态 calls](05-otel.md)。仅注册会话不会创建协作关系。升级时删除旧 Server 配置中的 `edges` 字段，保留该字段会导致启动失败。

### 跨 Trace 来源

`publish` 观测的 parent 为发布者的 open。消费方 open 的可选 sources 数组保存发布事件的 TRACE/SPAN。只解析当前 Topic 内匹配的事件。目录 calls 中的 sources 则是去重后的 NODE/ALIAS。没有直接委派者时 caller 可省略，使用消费方的 open 作为调用键。详见[来源传播](05-otel.md)。

## 登记归档

上传得到版本确认后，发布方调用 /publish。Server 从节点身份确定 Topic，要求 address 与配置 archives[topic] 完全相同。Server 不下载或校验正文，信任发布节点的元数据声明。

```json
{"session":"alice/fix","meta":{"retrieval":"http","address":"127.0.0.1:17403",
 "harness":"dsh","provider":"dsh","format":"native-jsonl","size":168,"version":"<64 hex>","count":2,"readers":["bob"]}}
```

/publish 可附带 evidence 数组，格式同 observations，最多 256 条。提交者只能提供本节点事件，每个 Trace 必须包含目标会话及对应 Harness 的 open。Server 结合本 Topic 已知事件，保留与目标会话关联的调用及判定先后所需的回执。归档与实时观测按 Trace 和 Span 去重。

归档元数据写入 catalog 指定的独立文件，随服务重启恢复，不随租约删除。本地文件仅支持单个 Server 写入。集群模式将归档元数据写入共享 MySQL，见[集群部署](04-cluster.md)。若实时快照与归档的摘要、Harness、Harness 版本、格式或读者列表不同，在线期间显示实时条目，租约失效后显示最后归档。相同时优先归档。归档位置可发现不保证存储仍可用。

## 发现

完整拓扑响应可含 `pending_parents`，值为同一 Topic 下其他节点子会话中尚未匹配的 TRACE/SPAN 列表，仅返回本节点已有入口的 Trace。Daemon 用它确认本地待定派工，在缓存 CLI 视图前移除这个字段。只有关联成功的调用才进入 calls。该字段不携带读权限，也不产生额外的轮询接口。

同 Topic 可发现，只有所有者或 readers 成员才看到读取地址。目录隐藏读者列表。目录版本用于缓存比较，不能用作正文版本。示例为一项可读条目。

```json
{"version":"123-4","sessions":{"alice/fix":{"retrieval":"http","harness":"dsh","provider":"dsh",
 "format":"native-jsonl","size":168,"version":"<64 hex>","count":2,"readable":true,"address":"127.0.0.1:17403"}}}
```

版本改变时返回完整视图。Daemon 在本地加上 synced_at 与 stale。关系决定发现方向，不能授予读取或执行权。中心移除节点也不能收回旧的直连权限。需在源端更新 readers 并重启，已归档的内容须重新上传以同步权限。


正文版本是交付文件字节的 SHA-256。size 是字节数，format 标识 native-jsonl、native-json 或 visible-json。count 分别表示非空记录行数、导出消息数或文本段数，仅供预览。旧归档可能缺少 size 和 format。不得根据 count 推算文件偏移或模型窗口占用。

### 查询缓存

每台 Server 在内存中缓存已过滤的完整 JSON 和对应的 `unchanged` 响应。请求先通过身份和租约检查。目录版本变化、会话或调用到期、归档或备用读取地址失效，都会触发重新计算。单纯续租不会改变拓扑版本。降级状态不同的响应分开存放。查询路径不访问 MySQL 或 SQLite，跨副本可见性仍受后台同步进度影响。

启用 mTLS、配置服务端过滤插件，或存在尚未匹配的父调用时，缓存按请求节点隔离。其余情况下同一 Topic 内可共享结果。客户端应把版本当作不透明值，仅在同一身份与 Topic 下复用。过滤插件必须对同样的输入和配置返回相同结果，不应依赖每次查询都会执行。Web 继续单独生成受限视图。

每个 Server 最多缓存 1024 份视图，完整响应和条件响应合计最多占用 32 MiB 的字节缓冲区。超过上限时按最近最少使用顺序淘汰。单份超出预算时仍可正常返回。此预算不含构建中、发送中的临时对象，也不影响 Session 上传上限。

## 上报策略

Server 从配置 maxSessionUploadBytes 读取单份快照上限。省略时为 1048576，允许 1 至 67108864 字节。首次同步和条件同步都携带 max_session_upload_bytes，包括目录没有变更的响应。

```json
{"version":"123-4","unchanged":true,"max_session_upload_bytes":1048576}
```

Daemon 独立刷新该值，未取得有效策略或同步状态过期时拒绝 upload。升级时先更新 Server。/publish 对申报的 size 再次检查，缺失或超过上限的有效元数据返回 413。/register 仍可登记更大的直连会话。此策略与控制面请求体的 1 MiB 限制相互独立。
