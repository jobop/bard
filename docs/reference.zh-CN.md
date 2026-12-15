# Bard 配置参考

[简体中文](reference.zh-CN.md) · [English](reference.md) · [返回快速开始](../README.zh-CN.md#快速开始)

## 先决定哪些数据需要保留

Server 管理会话目录和调用关系，Archive 保存上传的 Session 快照。两种存储可以分别选择。给 Server 接上 MySQL 后，沙箱销毁前仍要上传需要保留的正文。

| 需求 | 目录 | Session 正文 |
| --- | --- | --- |
| 同一台机器临时协作 | `bard daemon` 内置内存目录 | Harness 原生文件或数据库 |
| 多台常驻机器 | 单个 Server 的内存目录 | 消费端直接从源 Daemon 读取 |
| 沙箱退出后仍能接手 | 单个 Server 配置 `catalog`，或用 MySQL | 退出前上传到 Archive，持久化选 S3 |
| 多副本目录与故障切换 | 多个 Server 共享同一个 MySQL 可写入口 | 按需组合源节点直读与 Archive |

单 Server 默认无需数据库。重启后在线 Daemon 会重新注册。只有归档引用和随归档保存的调用证据写入本地 `catalog`，它不保存全部在线状态。OpenCode 使用的 SQLite 是会话来源，无需给 Bard Server 安装 SQLite。

## 在本机试用独立归档

下面三条启动命令分别在三个终端执行，使用回环地址、默认 Topic 和同一用户。先停掉占用默认 socket 的其他 Daemon。示例只用于可信的单用户机器，`--auth none` 使用明文 HTTP，任何可达进程都能冒用节点身份。

**终端一 · Archive**

```sh
bard archive --auth none --listen 127.0.0.1:8081
```

**终端二 · Server**

```sh
mkdir -p "$HOME/.bard"
chmod 700 "$HOME/.bard"
bard server --auth none --listen 127.0.0.1:8080 \
  --archive 127.0.0.1:8081 --catalog "$HOME/.bard/catalog.json"
```

**终端三 · Daemon**

```sh
bard daemon --server 127.0.0.1:8080 --archive 127.0.0.1:8081 \
  --pi-dir "$HOME/.pi/agent/sessions"
```

按需将最后一行换成 `--dsh-dir "$HOME/.dsh/sessions"` 或 `--opencode-db "$HOME/.local/share/opencode/opencode.db"`。启动对应 Agent，发一条测试消息。确认插件已加载后执行下文的上传检查。这里的 Archive 只使用内存，进程退出后正文丢失。要跨重启保留正文，请在上传前改用 S3。

## 多副本 Server 接入 MySQL

1. 准备 MySQL 8 数据库 `bard`。在仓库根目录用管理员账号执行 `mysql bard < deploy/mysql.sql`。应用账号只需对 `bard_clusters` 和 `bard_directory` 拥有 SELECT、INSERT、UPDATE 权限。
2. 复制[完整 Server 配置](../deploy/server.json.example)，调整证书、节点与 Topic。没有归档服务时移除 `archives`。启用 `mysql` 时移除 `catalog`。以下是 Server 配置中的字段。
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
    "ca": "/etc/bard/mysql-ca.pem"
  }
}
```

`passwordEnv` 填环境变量名。TCP 使用 TLS 并校验主机名，省略 `mysql.ca` 时使用系统信任根。本机可用绝对路径 `socket` 替代 `address`。在 Daemon 配置里用 `"servers": ["registry-a.internal:7400", "registry-b.internal:7400"]` 替换 `server`。每个副本分别检查 `GET /readyz`，失去数据库同步时应停止向该副本分发请求。MySQL 自身的主备切换和备份由部署方负责。

## 把 Session 存到 S3 兼容对象存储

先创建私有桶。只给 Archive 进程提供 `AWS_ACCESS_KEY_ID`、`AWS_SECRET_ACCESS_KEY` 和可选的 `AWS_SESSION_TOKEN`。双向 TLS 模式下，对 `bard/v1/demo/*` 授予 GetObject 和 PutObject 即可。以下是完整的 `archive.json` 示例，使用 Topic `demo`。替换桶名、区域、服务地址和证书路径。

```json
{
  "topic": "demo",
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

运行 `bard archive /etc/bard/archive.json`。S3 的 `endpoint` 填主机名和可选端口，默认使用 HTTPS。仅回环 IP 可设置 `insecure: true`。切换为内存后端时将整个 `storage` 换成 `{"type":"memory"}`。切换后端不会迁移旧对象。

| 进程 | 必须对齐的配置 |
| --- | --- |
| Server | `"archives": {"demo": "archive.internal:7401"}`。单机同时提供可写的 `catalog` 路径，集群使用 `mysql` |
| 发布端与消费端 Daemon | `"topic": "demo"` 和 `"archive": "archive.internal:7401"`。双方都要能访问该地址 |
| Archive | 使用相同 Topic，证书包含 `archive.demo.bard`。只有 Archive 直接访问桶 |

JSON 配置默认启用双向 TLS。证书身份分别为 `registry.bard`、`archive.TOPIC.bard` 和 `NODE.TOPIC.bard`。三种进程的认证模式必须一致。上面的回环演示使用无认证模式，切换到双向 TLS 时必须一起更换配置和存储空间。[证书示例](../scripts/demo.sh)仅供隔离测试。

## 自动上传与大小限制

把以下字段合入发布端的双向 TLS Daemon 配置。新会话打开时，插件通知 Daemon 按原生 ID 在指定目录查找。示例允许同一 Topic 下的 bob 读取 Pi 会话。

```json
{
  "archive": "archive.internal:7401",
  "otlpListen": "127.0.0.1:4318",
  "autoPublish": {
    "pi": {
      "path": "/srv/job/.pi/agent/sessions",
      "readers": ["bob"],
      "autoArchive": true
    }
  }
}
```

- `autoArchive` 默认关闭。开启后，Daemon 连续两轮观察到相同版本才在后台上传。使用绝对路径，dsh 和 Pi 指向目录，OpenCode 指向 SQLite 文件。默认发布可见文本，`native: true` 还可能包含工具输出、提示词和密钥。
- Server 顶层的 `maxSessionUploadBytes` 默认是 1048576 字节（1 MiB），允许 1 至 67108864 字节。Daemon 按待上传正文检查，超过上限会失败并保留原文件。此值不限制模型窗口，也不提供存储端配额。
- `syncSeconds` 控制目录刷新周期。本机模式为 1 秒，带 `--server` 的快捷启动默认 2 秒，JSON 配置省略或填 0 时为 15 秒。检查 `bard topology` 返回的 `stale` 和 `max_session_upload_bytes`。策略过期时不能上传。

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

`finalize` 重新读取本地快照，上传并登记，再由 Server 仅用归档记录重建指定调用及当前已知的上游。最后 Daemon 对归档执行条件 GET 核对摘要，并检查源内容是否变化。只有退出码为 0 且 `confirmed` 为 true 才表示本次核对成功。未观测到的事件无法核对。对每份必需的上游正文分别执行。内存归档重启后仍会丢失数据。

确认上传成功，目录里该会话的 `retrieval` 为 `http`，`version` 与上传结果匹配，接续依赖的调用关系也已登记。在授权消费端执行 `bard fetch NODE/ALIAS`，核对返回路径中的内容。验证外部存储时使用空缓存，检查 `cached` 为 `false`。同一标识只提供最近一次成功上传的快照。归档也无法追回已被下载的材料。

[自动发布](06-auto-publish.md) · [归档协议](02-transfer.md) · [网络与认证](08-trusted.md) · [MySQL 故障切换](04-cluster.md)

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
    {"name":"set","options":{"node":"bob","match":{"role":"research"},"values":{"scope":"team"}}}
  ]
}
```

**消费端 Daemon** 收到新拓扑后、更新缓存前，给团队来源加本地标记。

```json
{
  "topologyPostprocessors": [
    {"name":"set","options":{"match":{"scope":"team"},"values":{"local":"yes"}}}
  ]
}
```

在 Bob 端用 `bard topology` 查看该 Pi 会话，应看到 `project`、`role`、`issue`、`scope` 和 `local`。只有前三项随 Session 描述符存入目录和归档，沿用原有租约与持久化策略。后两项仅存在于相应视图中。修改这些字段不会改变正文哈希。

- `node` 匹配上报者或请求者，`topic` 限定协作范围。两者不匹配时跳过该步骤。`match` 要求所有指定字段精确匹配，可与 `harness` 组合。`set` 写入 `values`，在拓扑中只修改可读项。
- `filter` 仅用于拓扑，支持 `include`、`exclude`，至少指定一个条件（非空 `match`、`harness`、布尔值 `readable`）。删除 Session 会同步清理相关引用。过滤不能替代读取权限，来源自报的标签不能用于授予访问权。
- 每个 Session 最多 32 对字符串，JSON 编码后总计不超过 2048 字节。键匹配 `^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,63}$`，值为无控制字符的 UTF-8 文本，最多 256 字节。请勿写入密钥。
- 新旧版本混用时先升级 Server、Archive 和所有 Daemon，再启用字段。MySQL 集群的过滤配置应在各副本保持一致，修改时递增 `mysql.generation`。处理失败时不会返回未过滤的结果，Daemon 保留上一份有效缓存并标记过期。

内置插件随二进制分发。自定义 Go 扩展需注册并重新构建，参见[开发指南](../internal/extension/README.md)。

## 扩展 Harness

[适配器开发指南](../internal/harness/README.md)说明如何接入新的探测机制、插件、Skill 和 Session 来源。内置适配器随 Bard 一起构建。
