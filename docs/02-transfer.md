# 2 · Session 文件传输 v2

下文以原有 mTLS 部署为例。[本机模式和可信网络模式](08-trusted.md)使用不同的接入方式。

Daemon 与归档服务采用相同的 HTTPS GET。只有归档服务接受 PUT。所有请求使用 TLS 1.3 双向认证，证书名分别为 NODE.TOPIC.bard 和 archive.TOPIC.bard。archive 为保留节点名。消费端只接受本地允许的归档地址。Server 只接收目录元数据。

## PUT /v2/sessions/NODE/ALIAS

请求体是完整文件字节，Content-Type 为 application/octet-stream，Bard-Meta 请求头为紧凑 JSON。以下用占位符表示摘要。

```json
{"harness":"dsh","provider":"dsh","format":"native-jsonl","size":168,"count":2,"version":"<64 hex>","readers":["bob"]}
```

- 原生模式按文件字节计算版本。dsh 压缩日志先解压。JSONL 完整记录保留原字节，未换行且无法解析的最后一行视为写入中，暂不发布。销毁沙箱前应结束写入并检查上传结果。OpenCode 可读取 messages 导出 JSON。[自动发布](06-auto-publish.md)通过只读 SQLite 查询生成该会话的消息和部件快照，哈希针对生成的 JSON。不会收集外部附件。
- 显式共享默认使用 visible-json。本机独立模式默认使用 evidence-json，额外包含筛选后的工具文本（role 为 tool）。两者都是 JSON 数组，包含 role、text、index、offset。旧 v1 对象直接取 records 数组。每个文件最多 64 MiB。
- 仅允许证书所属节点发布自身会话。服务端校验 size 和 SHA-256，成功返回 200 与版本字符串。按 Topic 和 Session 覆盖最近一份正文及 ACL。重复 PUT 同一版本可以更新 readers。成功后另行登记 [拓扑](01-topology.md)。两步不具备事务性，登记失败须重试。

## GET /v2/sessions/NODE/ALIAS?version=HASH

服务端复核证书、所属 Topic 和 readers。版本不符返回 409。成功返回 200、带双引号的 ETag、Content-Length 和二进制文件。消费端校验已有缓存后可发送 If-None-Match，源端鉴权通过且版本匹配才返回 304。错误包括 400 格式错误、403 拒绝、404 无归档、502 存储失败。旧版分页端点已移除。

下载写入本机私有目录中的临时文件。大小和摘要验证成功后才原子重命名。普通读取按 Topic、本机节点和 Session ID 确定可覆盖的 .snapshot 路径。显式指定 `--version HASH` 时，消费端按摘要分配独立路径，后续读取其他摘要不会覆盖它。单个 Daemon 串行处理同一会话的读取。拓扑刷新不触发正文下载。校验失败保留已有文件。已登记归档遇到连接错误、404 或 5xx 时，可回退到目录提供的同版本在线副本，源端复核权限。拒绝访问、过期或校验错误不回退。新发布的副本带有绝对截止时间，详见[保留策略](reference.zh-CN.md)。

## 参考实现

从仓库根目录执行 `go build -o bard ./cmd/bard` 和 `sh scripts/demo.sh` 后进入 .demo。目录已存在时在干净工作目录演示。分别运行以下进程。

```sh
../bard server server.json
../bard archive archive.json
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

Server 配置 archives（Topic 到 host:port 的映射），单机模式配置 catalog，集群模式配置 mysql，发布和消费节点配置 archive（对应 host:port）。示例见 [demo.sh](../scripts/demo.sh)。archive.json 中的 storage 可选以下两种。

```json
{"type":"memory"}
```

内存仅适合调试。服务重启丢失正文，目录条目可能仍存在，读取返回 404。没有自动淘汰。

```json
{"type":"s3","endpoint":"s3.us-east-1.amazonaws.com","region":"us-east-1","bucket":"my-private-bucket"}
```

预先创建私有桶。仅为 archive 进程设置 AWS_ACCESS_KEY_ID、AWS_SECRET_ACCESS_KEY 和可选的 AWS_SESSION_TOKEN。只需对应前缀的 GetObject、PutObject 权限。对象键为 bard/v1/TOPIC/NODE/ALIAS.json。默认 HTTPS，只有回环 IP 可配置 insecure=true。归档服务为校验 ACL 和版本仍会读取整个存储对象。304 省去归档到消费端的正文流量，S3 侧仍会产生读取。

## 上传前检查

Daemon 在发送 PUT 前，以解压或过滤后的实际请求体字节数与 Server 下发的 max_session_upload_bytes 比较。默认 1 MiB，等于上限可上传。超限直接失败，保留原文件和先前归档。不要自动截断或拆分上传。

此限制由 Daemon 执行，Server 只校验发布元数据。独立 Archive 不订阅中心策略，仍使用 64 MiB 文件硬上限。直接调用 Archive 或在策略变更尚未同步时，可能先写入对象再被 Server 拒绝登记。该策略不提供存储端的强制配额。
