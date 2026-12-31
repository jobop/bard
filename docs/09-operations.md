# Bard 操作指南

[项目首页](../README.zh-CN.md) · [英文首页](../README.md)

## 本机快速启动

按[快速开始](../README.zh-CN.md#快速开始)安装 Bard。运行 `bard daemon`，按提示安装插件后再启动 Harness。使用发行包无需安装 Go 或 npm。

## 常见接入问题

| 现象 | 先检查什么 |
| --- | --- |
| `doctor --test` 通过但看不到业务会话 | 自检使用独立环境。执行 `bard topology` 检查真实连接和 `stale`，再用 `bard local` 检查来源绑定 |
| 能看到会话但没有上游 | 独立启动的窗口没有派工关系。检查请求是否传递了本次派工的 `traceparent` 和 `baggage` |
| 只需回读却上传了本地会话 | 免认证 HTTP(S) 回读只需要 `--server`。需要配置凭证时加 `--publish-sessions=false` |
| Agent 重启后发布身份变化 | 保留 socket 旁的 `.node` 文件，或在启动时显式指定 `--publisher`。SDK 跨实例接续也需要稳定发布身份 |
| 远程下载失败 | 在消费端检查发布方登记的完整地址是否可达，尤其注意回环地址、网关前缀和凭证 |

## 运行协作拓扑样例

[11 组可运行样例](../samples/README.md)覆盖链式、星型、树型、网状、发布订阅、共享空间，以及串行、汇合、反馈、Swarm 交接和辩论复核。默认使用真实 OTel SDK、两个 Daemon、Server 和 Archive，不调用模型。加 `--live` 可用真实 Pi 验证末端的证据消费。加 [`--full`](../samples/full/README.md) 让每个角色调用模型，逐项检查工具记录、调用关系、证据内容和归档恢复。跨 Harness 另有 OpenCode、dsh、Pi 的串行与 Swarm 实验。

```bash
(cd plugins && npm ci)
bash samples/run.sh serial swarm
```

## 协作关系是指令，Session 是数据

协作关系表达谁委派给谁、谁接管任务、下一步依赖什么。会话保存此前的对话和证据。启用 [OpenTelemetry 动态发现](05-otel.md)后，插件观测实际调用，Server 按调用构建关系。没有调用证据时，上游列表为空。Agent 自行判断如何使用证据。Bard 不执行任务，也不把历史指令提升为当前授权。

```text
                  Server
     事件与引用 ↗      ↖ 事件与引用
     拓扑同步   ↙        ↘ 拓扑同步
     Daemon A → Session Store ← Daemon B
            ↕                ↕
          CLI A            CLI B
            ↕                ↕
           dsh               Pi
```

假设 Alice 的 dsh 已经停了，Bob 的 Pi 接手测试排查。Pi 用 Shell 工具调用 `bard upstream`，在本地缓存中找到 Alice 的快照版本。随后调用 `bard fetch`，Bob 的 Daemon 将整个授权快照下载到本地。Pi 得到文件路径，再自行搜索、阅读相关片段。Alice 的模型无需在线。只有工具实际返回给 Pi 的片段才可能进入模型窗口。Pi 可以把这些记录与工作区对照，独立判断还缺什么。

可在 sessions 的单条配置或 autoPublish 的来源配置里填写 `description` 描述 Agent 职责。消费端可先看职责再选取快照。参见[大文件接续实验](07-large-sessions.md)。

## 运行时发现调用关系

普通 Shell 命令只在本机暂存关联标识。出现匹配的子会话后，Daemon 才向 Server 登记这次派工和回执。原生子 Agent 委派直接登记。升级时依次更新 Server、Daemon 和插件。

无参数本机模式已开启发现。使用 JSON 配置时，在 Daemon 配置中加入 `"otlpListen":"127.0.0.1:4318"`，按[插件安装说明](05-otel.md)加载对应插件，插件默认从本机 socket 旁读取端口。使用 `bard topology` 查看动态 `calls`。用 `bard upstream` 按距离查询当前调用可参考的因果上游。标记为 `observed` 的会话仅供发现，发布正文仍需源端授权。

可以按 Harness 配置一次 [自动发布与沙箱归档](06-auto-publish.md)。插件发现新会话后，Daemon 从指定目录或 SQLite 生成快照，无需预填每个 Session ID。文档包含真实模型的三 Agent 接续实验和复现步骤。

可用 Node.js 22+ 和现有 Go 演示依赖运行双节点验证，无需模型密钥。

```sh
(cd plugins && npm ci && npm run build && npm test)
sh scripts/discovery-test.sh
```

## 集群部署

Server 支持多副本同时服务。集群模式使用 MySQL 共享调用记录和 Session 目录，每个副本按版本增量更新本地缓存。Daemon 可配置多个 Server 地址自动切换。参见[部署和故障演练](04-cluster.md)及[配置示例](../deploy/server.json.example)。单机模式无需数据库。

## 本地双节点演示

Linux 或 macOS，Go 1.23+，Node.js 22+，jq。无需模型、API Key 或登录。此处只用回环 HTTP，脚本生成合成会话，拒绝覆盖已有的 .demo 目录。以下命令从仓库根目录执行。

```sh
go build -o bard ./cmd/bard
(cd plugins && npm ci)
sh scripts/demo.sh
cd .demo
(
jq '.otlpListen="127.0.0.1:19431"|.sessions.review.nativeId="review"|.sessions.fix.nativeId="fix"' alice.json > a.cfg
jq '.otlpListen="127.0.0.1:19432"|.sessions.check.nativeId="demo"' bob.json > b.cfg
../bard store archive.json & store=$!
../bard server server.json & server=$!
../bard --socket alice.sock daemon a.cfg & alice=$!
export BARD_SOCKET="$PWD/bob.sock" BARD_SESSION=bob/check
../bard daemon b.cfg & bob=$!
trap 'kill "$server" "$alice" "$bob" "$store" 2>/dev/null || true' EXIT
sleep 3
node ../plugins/fixture.js
# 等 Bob 同步到上游目录，再演示注册中心停机后的回读。
for n in $(seq 1 30); do
  ../bard topology | jq -e '.sessions["alice/fix"].readable == true' >/dev/null && break
  sleep 1
done
../bard topology | jq -e '.sessions["alice/fix"].readable == true' >/dev/null || exit 1
../bard local
../bard topology
../bard upstream
file=$(../bard fetch alice/fix | jq -er '.path')
jq -r '.type' "$file" | tail -n 10
kill "$server"
../bard fetch alice/fix
)
```

演示通过真实 OTel SDK 发送合成调用事件，不调用模型。脚本中的 Alice 与 Bob 共用操作系统用户，仅用于联调。跨机使用前请限制网络访问。将 bard 放入 Agent 的 PATH，设置 BARD_SOCKET 和 BARD_SESSION，按 Harness 的 Skill 加载方式引入 [Bard Skill](../skills/bard/SKILL.md)。也可直接通过 Shell 工具调用 CLI。BARD_SESSION 是显式绑定的本机会话名，不会自动推断当前窗口。

## 按 Session ID 读取最新内容

Agent 用 `bard upstream` 选择会话，随后执行 `bard fetch alice/fix`。Daemon 根据摘要判断是否下载正文。重复读取仍会向 Store 确认内容可用。打开的文件描述符继续读取原内容，重新打开同一路径可能读到新内容。

`harness` 标明会话由哪个客户端产生，`harnessVersion` 可选，由发布方填写。旧配置的 `provider` 仍可使用。升级时先更新所有 Server，再更新 Daemon，旧 Server 会拒绝含新字段的注册请求。

## 拓扑缓存与正文独立更新

- 启动注册后首次同步，之后 Daemon 在后台按 `syncSeconds` 检查 Namespace 版本。JSON 省略该参数时为 15 秒，本机快速启动为 1 秒，跨机快速启动为 2 秒。版本相同时只返回确认，变化时替换完整可见视图。跨机 Daemon 把已过滤视图存入 socket 旁的 .topology 文件。正文另有本地文件缓存。
- `topology` 只读内存。`upstream` 带具体调用标识且本地无法解析时可触发一次限频刷新。同步失败或超过两个周期未成功，结果标记 `stale: true` 并保留 `synced_at`。重启后已有匹配的磁盘视图时可离线查询，结果标记 stale，首次重连执行完整同步。没有可用视图时返回尚未同步。Server 仅数据库同步中断时使用 degraded 标记，仍可注册和查询。Session 与调用默认各保留三天，按绝对截止时间过滤。可单独延长 Session 保留期。
- `upstream` 返回因果上游。`recall` 按最短距离排列，`delegates` 指向委派的接收者，`depends_on` 标明已收到的前序结果或显式来源。先查最近的相关记录，缺少依据时再逐层读取。
- 关联订阅下，缺失描述符时 Daemon 可以按 ID 补查。免认证 HTTP(S) 回读跟随注册中心下发的地址。受保护的 Store 与 S3 需要本机凭证。读者变更后须重新发布权限。已下载的副本无法收回。
- Daemon 周期检查显式配置的文件，修改后重新解析。源端只保留当前快照。若目录同步落后于源端，等待下次同步再取。文件和解压后的内容各限 64 MiB。

## 显式绑定真实会话

参考 [演示配置生成脚本](../scripts/demo.sh)。在节点配置的 sessions 中设置别名、harness、path。只有使用凭证鉴权的 HTTP Store 才能设置 readers。相对路径以 Daemon 工作目录为准。只发布经审查的记录，文本里也可能有密钥。默认仅发布可见文本，跳过工具结果与推理块。下表描述默认模式。

| harness | 输入与范围 |
| --- | --- |
| dsh | [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness) 的 .jsonl 或 .jsonl.zstd，解析 user/message 与 assistant/message 事件。按日志顺序读取，不还原撤回和压缩后的界面状态 |
| opencode | `opencode session export SESSION_ID > export.json`，旧版用 `opencode export SESSION_ID`。读取 messages 中的可见 text。要获取后续消息需更新导出文件 |
| pi | Pi 会话 JSONL，沿最后一个完整条目的 parentId 回溯，排除旁支。若界面切换分支尚未写入新条目，视图可能不同 |

### 长会话接入

在运行中的 DSH、Pi 或 OpenCode 使用 [SDK 插件](../sdk/README.zh-CN.md#插件)，设置 `"publishSessions":true`。默认发布宿主保留的摘要和仍有效的可见消息。走本地 Daemon 时加 `"transport":"daemon"`。仅有离线文件或数据库时，上表中的解析结果无法保证等同于宿主当前上下文，不标为 `effective`。

### 显式共享原生文件

在发布节点的 sessions 中逐个启用。例如以下配置允许 bob 获取 dsh 的原生记录。

```json
{"sessions":{"fix":{"harness":"dsh","path":"dsh.jsonl","native":true,"readers":["bob"]}}}
```

**启用前检查完整文件。** 原生模式会包含工具记录、提示词、内部元数据和 Pi 其他分支等文件中已有的数据。外部日志仅保留引用。dsh 的 .zstd 先解压，Pi 和 dsh 保留完整 JSONL 记录，OpenCode 保留导出 JSON 格式。

`bard fetch alice/fix` 只输出路径、格式、版本等元数据。缓存默认位于 socket 路径加 .cache 的目录，可通过 Daemon 的 cacheDir 指定。Agent 必须能访问同一路径，沙箱可将该私有目录只读挂载到相同位置。每个会话使用固定路径。内容相同则复用，变化时校验通过后原子覆盖。旧版按哈希命名的缓存需自行清理。再次 fetch 仍会向来源复核权限，已经交付的文件可以直接离线阅读。

跨机时，消费端要能访问注册中心和所需 Session 的 Store。Daemon 之间无需互相开放入站端口。配置中用 `publisher` 指定发布身份，用 `server` 指定注册中心地址，用 `storage` 指定正文存储。限制服务的网络访问。

## 代码与验证

cmd/bard 是统一入口。internal/server 处理注册与拓扑，internal/daemon 负责同步、发布与 Session Store 读取，internal/provider 分格式解析，internal/identity 和 internal/api 管理身份与协议。

```sh
go vet ./...
go test -race ./...
sh scripts/integration.sh
```

集成测试需端口 17400–17402 空闲，使用本机回环网络。适配器单元测试使用合成记录。另见[真实模型端到端验证](05-otel.md#真实模型端到端验证)。

## 三类协议

1. [Session 拓扑注册与发现](01-topology.md)管理观测事件、Session 引用和目录版本。
2. [Session 上报与拉取](02-transfer.md)定义整份快照的上传、校验和下载。Daemon 可直连 S3 或接入 HTTP，独立的 `bard store` 支持内存、文件和 S3。用 `sh scripts/archive-test.sh` 测试 HTTP。测试直连时准备回环地址上的 S3 测试服务、独立测试凭证和专用的 `bard-test` 桶，设置 `BARD_TEST_S3=127.0.0.1:9000` 并导出后执行 `sh scripts/archive-test.sh --direct-s3` 和 `sh scripts/automatic-test.sh --direct-s3`。脚本会覆盖测试桶中的示例对象。
3. [Agent CLI 与 Skill](03-agent.md)定义工具输入输出和上下文消费策略。

一次性沙箱可在销毁前执行 `bard upload NODE/ALIAS`。下游继续调用 `bard fetch`，正文不经过拓扑 Server。归档副本有独立的读者列表，撤权时还要重新上传更新后的权限。

## 设置单次 Session 上报上限

在 server.yaml 的 `registry` 段设置 `maxSessionUploadBytes: 1048576`，单位为字节。省略时默认 1 MiB，可设为 1 至 67108864。修改后重启 Server，Daemon 下次同步拓扑时自动更新。用 `bard topology | jq .max_session_upload_bytes` 核对当前值。

Daemon 按实际上传的文件大小检查，等于上限允许上传。超限时拒绝整份上传并报告大小，不截断。尚未同步或策略过期时暂停上传。自动发布、显式上传及业务 SDK 通过同一个 Daemon 执行大小检查。

同一上限按本次选定的正文计算。比如原始 JSONL 为 5 MiB，宿主有效上下文序列化后为 300 KiB，默认配置下只允许后者通过。SDK 直连也受注册中心限额约束。HTTP Store 另有 64 MiB 的协议硬上限，无需重复配置。原生文件自动归档超限后，内容或注册中心限额变化时才会再试。旧快照仍按原到期时间失效。
