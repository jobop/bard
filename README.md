# Bard

Bard 让不同的 Coding Agent 接续同一项工作。Server 维护协作目录，Daemon 支持直连和独立 HTTP 归档服务。Agent 通过 CLI 选择需要的证据。Go 原型支持 DeepSeek Harness（dsh）、OpenCode 和 Pi。

## 协作关系是指令，Session 是数据

协作关系表达谁委派给谁、谁接管任务、下一步依赖什么。会话保存此前的对话和证据。当前版本由管理员配置关系，Agent 自行判断如何使用证据。Bard 不执行任务，也不把历史指令提升为当前授权。

```text
                  Server
     注册 / 续租 ↗      ↖ 注册 / 续租
     拓扑同步   ↙        ↘ 拓扑同步
         Daemon A ← mTLS → Daemon B
            ↕                ↕
          CLI A            CLI B
            ↕                ↕
           dsh               Pi
```

假设 Alice 的 dsh 已经停了，Bob 的 Pi 接手测试排查。Pi 用 Shell 工具调用 `bard upstream`，在本地缓存中找到 Alice 的快照版本。随后调用 `bard read`，Bob 的 Daemon 直接向 Alice 的 Daemon 取指定页。Alice 的模型无需在线。只有工具实际返回给 Pi 的片段才可能进入模型窗口。Pi 可以把这些记录与工作区对照，独立判断还缺什么。

## 本地双节点演示

Linux 或 macOS，Go 1.23+，OpenSSL 3 和 jq。无需模型、API Key 或登录。脚本生成临时演示证书和合成会话，拒绝覆盖已有的 .demo 目录。以下命令从仓库根目录执行。

```sh
go build -o bard ./cmd/bard
sh scripts/demo.sh
cd .demo
../bard server server.json & server=$!
../bard --socket alice.sock daemon alice.json & alice=$!
export BARD_SOCKET="$PWD/bob.sock" BARD_SESSION=bob/check
../bard daemon bob.json & bob=$!
sleep 4
../bard local
../bard topology
../bard upstream
version=$(../bard upstream | jq -r '.sessions["alice/fix"].version')
../bard read alice/fix --version "$version" --size 1
kill "$server"
../bard read alice/fix --version "$version" --start 1
kill "$alice" "$bob"
```

脚本中的 Alice 与 Bob 共用操作系统用户，仅用于联调。真实使用应分离账号和私钥。将 bard 放入 Agent 的 PATH，设置 BARD_SOCKET 和 BARD_SESSION，按 Harness 的 Skill 加载方式引入 [Bard Skill](skills/bard/SKILL.md)。也可直接通过 Shell 工具调用 CLI。BARD_SESSION 是显式绑定的本机会话名，不会自动推断当前窗口。

## 拓扑缓存与正文独立更新

- 启动注册后首次同步，之后 Daemon 在后台按 `syncSeconds` 检查 Topic 版本，默认 15 秒，演示为 2 秒。版本相同时只返回确认，变化时替换完整可见视图。当前没有逐边增量或磁盘缓存。
- `topology`、`topology --since VERSION` 和 `upstream` 只读内存。同步失败或超过两个周期未成功，结果标记 `stale: true` 并保留 `synced_at`。冷启动尚未同步时报错。节点约每 15 秒续租，租约 45 秒。离线节点会在租约过期后退出新目录。
- `upstream` 返回直接上游。对 delegates、hands_off 沿入边找委派者或前任，对 depends_on、forked_from 沿出边找依赖或父会话。多分支分别按需取证，也可以通过 topology 直接定位有权读取的更早来源。
- `read` 不查询 Server，直连失败也不经中心中继。源端按客户端证书的 Topic、节点和源端 readers 复核权限。中心删除成员只影响目录，不能撤销已有直连凭证。撤权须在源端移除 readers 对应成员并重启源 Daemon。已交付副本无法收回。
- Daemon 周期检查显式配置的文件，修改后重新解析。当前版本及最近一个旧版本保存在源端内存，旧版本最多保留一分钟。连续更新可能提前淘汰旧快照。每段最多 4096 字符，每页 1–16 段。按 next 翻页，遇到 stale version 需重新确认版本。文件和解压后的内容各限 64 MiB。

## 接入真实会话

参考 [演示配置生成脚本](scripts/demo.sh)。在节点配置的 sessions 中设置别名、provider、path 和 readers。相对路径以 Daemon 工作目录为准。只发布经审查的记录，文本里也可能有密钥。当前提供用户和助手的文本视图，跳过工具结果与推理块，不提供原始文件下载。

| provider | 输入与范围 |
| --- | --- |
| dsh | [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness) 的 .jsonl 或 .jsonl.zstd，解析 user/message 与 assistant/message 事件。按日志顺序读取，不还原撤回和压缩后的界面状态 |
| opencode | `opencode session export SESSION_ID > export.json`，旧版用 `opencode export SESSION_ID`。读取 messages 中的可见 text。要获取后续消息需更新导出文件 |
| pi | Pi 会话 JSONL，沿最后一个完整条目的 parentId 回溯，排除旁支。若界面切换分支尚未写入新条目，视图可能不同 |

跨机需要互通地址，例如同一局域网或 VPN。listen 是监听地址，advertise 是对端可达的 host:port，server 为目录地址。使用独立私有 CA 签发单一 DNS SAN 证书，中心为 registry.bard，节点为 NODE.TOPIC.bard。每端只分发 CA 公钥证书、自身证书和私钥。演示 CA 私钥不得分发。当前不支持 NAT 穿透、证书吊销列表、同一节点内的 Agent 权限隔离或动态编排。旧 Python 配置需要按新示例迁移。

## 代码与验证

cmd/bard 是统一入口。internal/server 处理注册与拓扑，internal/daemon 负责同步、快照与点对点读取，internal/provider 分格式解析，internal/identity 和 internal/api 管理身份与协议。

```sh
go vet ./...
go test -race ./...
sh scripts/integration.sh
```

集成测试需端口 17400–17402 空闲，使用本机回环网络。适配器测试使用合成记录，尚未验证实际客户端全流程。

## 三类协议

1. [Session 拓扑注册与发现](docs/01-topology.md)管理在线租约、持久归档引用和目录版本。
2. [Session 上报与拉取](docs/02-transfer.md)定义快照上传和分页读取。独立的 `bard archive` 支持内存和 S3 兼容对象存储。可用 `sh scripts/archive-test.sh` 测试归档与恢复。
3. [Agent CLI 与 Skill](docs/03-agent.md)定义工具输入输出和上下文消费策略。

一次性沙箱可在销毁前执行 `bard upload NODE/ALIAS`。下游继续调用 `bard read`，正文不经过拓扑 Server。归档副本有独立的读者列表，撤权时还要重新上传更新后的权限。
