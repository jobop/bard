# 2 · Session 文件传输 v2

请先将服务限制在[可信网络](08-trusted.md)内。

Daemon 可以[直连 S3 或配置 HTTP 服务](reference.zh-CN.md#daemon-外部存储)。[Python 和 TypeScript SDK](../sdk/direct.md#sdk-直连-s3) 也可独立使用这两种方式。发起读写的客户端负责上传、下载和版本校验。Server 只接收元数据与调用证据。

## Session 地址如何传递

发布端 Daemon 从 `--store` 或 `storage.endpoint` 读取 HTTP 入口，直连 SDK 从 `store` 读取。SDK 先在 `/sdk/prepare` 提交位置和描述。两种客户端都在写入确认后，通过 `/publish` 提交 `meta.retrieval`、`meta.address`、摘要和有效期。注册中心不拼接 URL、不探测存储，也不接收存储凭证。HTTP 地址为完整基础 URL，如 `https://storage.example/team/api`。消费端直接在该地址后追加下文的 GET 路径。仅本地配置匹配该入口时附加相应凭证。一个 Namespace 下不同 Session 可以使用不同 Store。

HTTP 路径是 Bard 的应用协议。后端对象键由 Store 自己管理。使用 [Redis 版本索引](reference.zh-CN.md#session-store-的-redis-版本索引) 时，同一个 Session 始终写同一个 S3 键，客户端仍通过 HTTP Store 回读。

## S3 直连

发布端和消费端使用本地配置的 S3 客户端。目录中的位置指纹为 `s3:` 加 SHA-256，输入依次为小写布尔值 insecure、小写 endpoint 和 bucket，字段之间以一个 NUL 字节分隔。目录不下发 S3 凭证或可跳转的 URL。

Daemon 写入的 v1 对象格式与独立 Archive 的 S3 后端一致。每个对象包含 session、meta 和 Base64 编码的 data。对象键为 `bard/none/v1/NAMESPACE/NODE/ALIAS.json`。上传时按单个对象覆盖正文和读者列表。缓存命中可用 HEAD 获取 Bard-Policy 用户元数据，缺少可解析策略时执行 GET。读取时核对过期时间、读者和 SHA-256。S3 自身的 ETag 不作为正文版本。

直连 SDK 使用 `s3_blob: true` 标记原始正文。对象键为 `bard/none/v2/NAMESPACE/NODE/ALIAS/REVISION-SHA256.json`。SDK 和 Daemon 均可读取两种格式。目录只登记当前修订，客户端按登记的大小和摘要验收正文。过期、被替换及登记失败的对象由桶生命周期回收，保留期应长于最长 Session TTL。S3 的 IAM 策略独立于目录权限，应按身份收窄可读写的前缀。

## HTTP 服务

Daemon 和[直连 SDK](../sdk/direct.md) 都可以作为客户端发起 PUT 和 GET，只有 Session Store 提供正文服务。支持[四种 HTTP Store 认证配置](reference.zh-CN.md#http-store-认证)，可以独立于目录服务配置。NODE 表示发布身份。消费方仅连接本地配置的地址。可用 [Go 扩展接口](../sdk/store/store.go) 实现自定义后端。

## POST /v2/sessions/NODE/ALIAS

直连 SDK 的 `append` 使用这个扩展。请求头沿用 PUT 的 `Bard-Meta`，其中 `size` 和 `version` 对应本次单条 JSON 事件，`format` 为 `session-json`，`revision` 是从 1 开始的连续序号。`Bard-Max-Bytes` 为 Server 给出的完整快照字节上限，Store 还应执行自身容量限制。只允许所有者追加。

Store 读取已有前缀，生成完整的 `bard.events.v1` 快照，按修订号进行条件写入。相同最新事件重试保留原截止时间。返回 PUT 回执并额外提供完整快照的 `size`，`version` 对应完整快照。上限按重建后的总大小检查。自建服务只实现 PUT、GET 时可用直连 `publish`，不能用直连 `append`。

异步 Store 返回 202 时只表示本机已接收。按 `Location` 回到同一副本查票据，提交后的 GET 在 `receipt` 字段返回回执。重试原 PUT 或 POST 收到 200 时，回执字段直接位于响应顶层。两种情况下，POST 的回执都包含完整快照的字节数 `size`。

### 按 Session 比较并交换（CAS）

在共享的 HTTP Store 和同一认证域内，CAS 的键是 `Namespace + Session ID`。Session ID 为 `NODE/ALIAS`，其中 NODE 是逻辑发布身份。机器、Trace 和调用轮次不参与分键。多台机器要使用同一份权威存储。不同机器上的独立 SQLite 或内存库无法互相协调。

直连 SDK 通过 `/sdk/prepare` 获取目录的 `base_revision` 和 `base_version`。Daemon 使用单会话查询。PUT 和 POST 的请求头 `Bard-Base-Revision` 与 `Bard-Base-Version` 携带这两个旧值。新正文的修订号与 SHA-256 仍放在 `Bard-Meta` 中。两项旧值都为空表示仅创建，缺一项、格式错误或重复请求头返回 400。

| 情况 | 行为 |
| --- | --- |
| 首次创建 | 只在没有有效记录时写入 |
| 更新已存在的 Session | 在写入的同一个原子操作里检查旧修订号和旧摘要。任一不符返回 409 |
| 多个写入者从相同旧值出发，提交不同的新正文 | 只有一份能成功。冲突方重新读取已登记版本，按业务语义合并或放弃，再发布新的修订 |
| Store 成功但目录登记被中断 | 按旧摘要仍可读取目录引用的正文。使用相同身份、修订、内容及元数据重试，取得原回执并完成登记。在补报前，不同的新修订会被拒绝 |

**每个 Session 最多保留两份不同的正文。** HTTP 路径不变，GET 用 `?version=HASH` 选择正文。读者同时受当前版本和所选版本的权限及有效期限制。没有历史枚举接口。新版本回读不需要解码旧正文。旧版通常在下次成功轮换或过期时回收。

- SQLite 把小型元数据与按键和摘要定位的正文分开，在一次写事务内完成比较、写入和淘汰。内存后端在同一把锁内轮换两个位置，两份正文都计入字节配额。
- HTTP Store 的 S3 后端使用固定的主对象和一个 `.previous` 备份键，依赖对象服务正确实现条件复制和条件写入。未配置版本索引时，若备份复制成功而主对象写入失败，当前正文仍可读，但更早一版可能已被覆盖。需要保证失败后仍能读到两版时，使用已有的 MySQL 或 Redis 版本索引。桶自身开启版本控制时，仍需配置非当前版本生命周期。SDK 直连 S3 沿用前文的对象键和回收规则。
- 自建 Go 后端通过 `store.NewServer` 接入时，Handler 为只支持 Get/Put 的后端封装最多两份正文。后端必须在同一事务内验证写入条件，详见下文。

CAS 只约束 Store 的写入。目录副本异步同步，读取落后副本可能遇到冲突。SDK 自动使用上传准备阶段看到的版本，业务仍负责协调更早的读改写过程。若发布方和补报材料永久丢失，后续写入可能需要等待当前记录到期。

## PUT /v2/sessions/NODE/ALIAS

请求体是完整文件字节，Content-Type 为 application/octet-stream，Bard-Meta 请求头为紧凑 JSON。以下用占位符表示摘要。

```json
{"harness":"dsh","provider":"dsh","format":"native-jsonl","revision":42,"started_at":1800000000,"expires_at":1800259200,"size":168,"count":2,"version":"<64 hex>","readers":["bob"]}
```

- 原生模式按文件字节计算版本。dsh 压缩日志先解压。JSONL 完整记录保留原字节，未换行且无法解析的最后一行视为写入中，暂不发布。销毁沙箱前应结束写入并检查上传结果。OpenCode 可读取 messages 导出 JSON。[自动发布](06-auto-publish.md)通过只读 SQLite 查询生成该会话的消息和部件快照，哈希针对生成的 JSON。不会收集外部附件。
- 显式共享默认使用 visible-json。本机独立模式默认使用 evidence-json，额外包含筛选后的工具文本（role 为 tool）。两者都是 JSON 数组，包含 role、text、index、offset。旧 v1 对象直接取 records 数组。每个文件最多 64 MiB。
### 写入回执

仅允许发布者写自己的 Session。Store 核对文件长度和 SHA-256 后，原子保存正文、读者名单、修订号与期限。成功返回 HTTP 200 和实际写入的 JSON 回执。时间均为 Unix 秒，以下字段必须齐全。

```json
{"version":"<64 hex>","revision":42,"started_at":1800000000,"expires_at":1800259200}
```

Daemon 核对摘要、修订号和时间后才登记[目录引用](01-topology.md)。目录到期时间取存储截止时间与 Server 策略上限中较早的值。正文写入与目录登记分别提交。若登记失败，SDK 调用方应保留原始输入并重试发布，允许同一发布身份的其他副本接手。

| 仍有有效快照时收到的请求 | Store 行为 |
| --- | --- |
| 更低修订，或同一正修订号对应不同摘要 | 返回 409，保留现有记录 |
| SDK 的 session-json 同修订、正文和元数据一致，仅时间不同 | 复用首次写入回执，保留原截止时间 |
| SDK 同修订更改读者、描述或其他元数据 | 返回 409，业务需提高修订号 |
| 基准匹配且修订号更高 | 允许发布新快照，即使正文相同 |
| 原生来源在新调用中重用未修改的文件 | 允许同一文件修订和摘要更新参与时间与读者 |

自建 Go 后端应在原子写入时执行 `incoming.StoreConflict(current)`，记录不存在或过期时传入 `store.Meta{}`，写入条件 `StoreBase` 不落盘。命中时保留原记录并返回 `store.ErrConflict`，由 Handler 核对 SDK 重试。自行实现 HTTP 协议时需提供相同语义。快照过期并回收后，此接口不保留永久的历史修订号。

## GET /v2/sessions/NODE/ALIAS?version=HASH

服务端复核调用方身份、所属 Namespace 和 readers。版本不符返回 409。成功返回 200、带双引号的 ETag、Content-Length 和二进制文件。消费端校验已有缓存后可发送 If-None-Match，源端鉴权通过且版本匹配才返回 304。错误包括 400 格式错误、403 拒绝、404 无归档、410 已过期、422 对象损坏、502 存储失败。旧版分页端点已移除。

下载写入本机私有目录中的临时文件。大小和摘要验证成功后才原子重命名。普通读取按 Namespace、本机节点和 Session ID 确定可覆盖的 .snapshot 路径。显式指定 `--version HASH` 时，消费端按摘要分配独立路径，后续读取其他摘要不会覆盖它。单个 Daemon 串行处理同一会话的读取。拓扑刷新不触发正文下载。校验失败保留已有文件。Store 拒绝、不可用或版本冲突时，本次读取失败。新发布的副本带有绝对截止时间，详见[保留策略](reference.zh-CN.md)。

### 追加事件时读取前缀

发布方从第二条事件起，通过不带 `version` 的 GET 获取自己的最新 `session-json` 快照。兼容服务应在所有者的 200 响应中同时提供带引号的 SHA-256 `ETag` 和十进制正整数 `Bard-Event-Revision`，两者与正文来自同一份记录。读取前校验身份、命名空间、读者名单和有效期。Go 后端可以使用 [store.Handler](../sdk/store/store.go)。

Daemon 校验字节数、摘要、事件数和 Harness。`{"schema":"bard.events.v1","harness":"x-orders","events":[{"type":"created"}]}` 对应序号 1。追加使用同一个 PUT 协议，目标端必须原子比较修订号，防止多个发布副本静默覆盖彼此的结果。

## 参考实现

从仓库根目录执行 `go build -o bard ./cmd/bard` 和 `sh scripts/demo.sh` 后进入 .demo。目录已存在时在干净工作目录演示。分别运行以下进程。

```sh
../bard server server.json
../bard store archive.json
../bard --socket alice.sock daemon alice.json
../bard --socket bob.sock daemon bob.json
```

在另一个终端的 .demo 下执行以下命令。演示环境同步周期为 2 秒，确认 retrieval 已为 http 后可停止 Alice 再读取。

```sh
../bard --socket alice.sock upload alice/fix
sleep 3
../bard --socket bob.sock topology
../bard --socket bob.sock fetch alice/fix
```

注册中心单机持久化可配置 `catalog`，集群模式配置 `mysql`。发布和消费节点分别配置 `storage`。如需限制发布地址，注册中心可选配 `archives`。示例见 [demo.sh](../scripts/demo.sh)。archive.json 中的 storage 可选以下两种。

```json
{"type":"memory"}
```

内存仅适合调试。服务重启丢失正文，目录条目可能仍存在，读取返回 404。过期记录会自动回收。

```json
{"type":"s3","endpoint":"s3.us-east-1.amazonaws.com","region":"us-east-1","bucket":"my-private-bucket"}
```

预先创建私有桶。仅为 archive 进程设置 AWS_ACCESS_KEY_ID、AWS_SECRET_ACCESS_KEY 和可选的 AWS_SESSION_TOKEN。只需对应前缀的 GetObject、PutObject 权限。对象键为 bard/v1/NAMESPACE/NODE/ALIAS.json。默认 HTTPS，只有回环 IP 可配置 insecure=true。归档服务为校验 ACL 和版本仍会读取整个存储对象。304 省去归档到消费端的正文流量，S3 侧仍会产生读取。

## 上传前检查

Daemon 在发送 PUT 前，以解压或过滤后的实际请求体字节数与 Server 下发的 max_session_upload_bytes 比较。默认 1 MiB，等于上限可上传。超限直接失败，保留原文件和先前归档。不要自动截断或拆分上传。

此限制由 Daemon 执行，Server 只校验发布元数据。独立 Archive 不订阅中心策略，仍使用 64 MiB 文件硬上限。直接调用 Archive 或在策略变更尚未同步时，可能先写入对象再被 Server 拒绝登记。该策略不提供存储端的强制配额。
