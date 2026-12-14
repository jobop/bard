# Bard

Bard 探索如何让不同的 AI Agent 接续同一项工作。每个 Agent 保留自己的原生会话（Session），接手者可以按授权回到原始记录，核对交接摘要里没有提到的细节。

当前为可本地运行的原型。支持 Codex、OpenCode 和 Antigravity CLI 的显式文件发布。先看[双节点演示](#双节点演示)。以下设计原则中的执行编排和历史关系重放尚未实现。

## 指令与数据分离

**协作关系是指令，Session 是数据。** 协作关系告诉 Agent 接下来由谁做什么、依赖谁的结果、何时可以继续。Session 记录此前发生了什么，供接手者判断下一步怎么做。

| | 指令面 · 协作关系 | 数据面 · Session |
| --- | --- | --- |
| 典型内容 | 委派、依赖、接管及其生效范围 | 对话原文、工具调用、输出和错误记录 |
| 何时传递 | 尽早同步可见的关系，变化时传递增量 | 接收方需要核对细节时，按版本和范围读取 |
| 如何生效 | 经授权确认的关系变更更新当前分工 | 读取记录提供判断依据，不改变当前分工或权限 |

两者通过**版本化引用**关联。交接时可以附上结论、仍然有效的约束、未决事项和指向具体 Session 快照的引用。即使源会话继续追加内容，接手者也能区分交接时所依据的记录与后续变化。

## 一次接管，两个独立的动作

假设 Codex 正在排查测试失败，额度耗尽时还没来得及写摘要。它的本地 Session 已经保存了测试命令和失败日志。

1. **变更协作关系。** 用户指定 OpenCode 接管排查，范围限于定位原因。OpenCode 从协作目录得知当前分工和相关 Session 的引用。此时，失败日志还没有进入它的模型窗口。
2. **按需读取证据。** OpenCode 对照当前工作区，发现无法复现失败。它经授权读取上游对测试命令和输出的描述，发现当时指定了不同的配置文件。接收端再决定将哪些片段放入上下文。

即使旧会话里写着「修复后直接提交」，这句话在本次接管中也只是一条历史记录。接手者仍须遵守当前「仅定位原因」的范围。反过来，只获得日志读取权的审查者，也不会因此成为任务负责人。

## 集中调度可以与分散保存并存

一个 Topic 聚合同一项工作，关系图描述参与其中的 Session。图中既有当前有效的协作指令，也可以保留「从哪个会话分叉」「曾由谁接管」等历史事实。重放历史记录时，已经失效的委派不会重新生效。

在跨机协作方案中，Server 维护共享关系及其版本，按权限生成目录。源节点的 Daemon 保留原生 Session，在读取时复核权限并返回指定片段。请求和响应可以经过 Server 中继，中心默认不持久化正文。接收端的 Agent 运行环境（Harness）负责选择和压缩材料。

发现权、读取权和执行权分别判断。源模型停止运行后，只要源节点的读取服务仍在线、记录仍可用且授权有效，接手者就能继续查证。若源节点离线，目录中的引用仍可标明材料出处，但不能保证原文可读。

## 双节点演示

Linux 或 macOS，Python 3.11+，运行时只用标准库。在仓库根目录执行。演示生成随机凭证和虚构会话，目录已存在时会拒绝覆盖。

```bash
python3 demo.py
python3 -m bard server .demo/server.json
```

另开两个终端，分别运行一条命令。两个 Daemon 都主动连接 Server，Agent 只访问本机的 Unix socket。

```bash
python3 -m bard --socket .demo/alice.sock daemon .demo/alice.json
python3 -m bard --socket .demo/bob.sock daemon .demo/bob.json
```

在第四个终端以 Bob 的身份查看目录并读取 Alice 发布的 Codex 快照。

```bash
export BARD_SOCKET="$PWD/.demo/bob.sock"
python3 -m bard local
python3 -m bard topology
version=$(python3 -m bard topology | python3 -c 'import json,sys; print(json.load(sys.stdin)["sessions"]["alice/fix"]["version"])')
python3 -m bard read alice/fix --version "$version" --size 1
python3 -m bard read alice/fix --version "$version" --start 1
```

目录里能看到 Alice 的 Antigravity 会话 `alice/review`，但 Bob 没有读取权。切换到 Alice 的 socket 可以反向读取 Bob 的 OpenCode 快照。按 Ctrl+C 停止各进程。可选用 `python3 -m pip install .` 安装 `bard` 命令。

## 发布自己的会话

先检查文件中的提示词、回答和敏感信息。Daemon 启动时只加载配置中逐项指定的文件，不扫描家目录。每项的键是会话别名，路径只留在本机。以下为节点配置中的一个例子。

```json
{
  "node": "alice",
  "host": "127.0.0.1",
  "port": 7400,
  "token": "<与服务端一致的独立随机令牌>",
  "sessions": {
    "fix": {"provider": "codex", "path": "/absolute/path/rollout.jsonl", "readers": ["bob"]}
  }
}
```

| provider | 输入 | 可分享的内容 |
| --- | --- | --- |
| codex | 显式选择的 Codex rollout JSONL | 完整换行记录中 response_item 的 user/assistant 消息文本 |
| opencode | [OpenCode](https://opencode.ai/docs/cli/commands/) 的 `opencode session export SESSION_ID > export.json`，旧版用 `opencode export SESSION_ID` | messages 中 info.role 和 parts 的可见 text，跳过 synthetic 和 ignored |
| antigravity | [Antigravity CLI](https://antigravity.google/docs/cli/headless/) 的 `agy -p "..." --output-format json > agy.json` 或 stream-json 文件 | 成功结束的最终回复。该命令会发起新运行，不导出旧 IDE 历史 |

暂不传输结构化工具调用、工具结果或推理块。自然语言中仍可能含有密钥和指令。适配测试使用合成文件，尚未逐版本验证真实客户端。

启动时将可分享文本冻结在源端内存中，按内容生成版本。文件上限 64 MiB，每条文本按 4096 字符拆分，每页 1–16 段。下一页用返回的 `next` 作为 `--start`，为 null 时结束。重新发布或撤权时修改配置并重启源 Daemon。旧版本不可用时重新获取目录，已交付的副本无法收回。

## 拓扑与信任边界

- Server 的 `nodes` 按节点标识指定 token 和 topic，每节点一个 Topic。用 `python3 -c 'import secrets; print(secrets.token_hex(32))'` 为每个节点生成独立凭证。配置文件应仅所有者可读。演示凭证只在本机使用。
- Server 的 `edges` 使用三元组 `[来源会话, 关系, 目标会话]`，关系可为 delegates、depends_on、hands_off、forked_from。当前由管理员配置，修改后重启 Server。只有双方都在线时才显示边。关系不授予读取或执行权。
- 同 Topic 节点可以发现全部在线发布项。Server 与源端均检查 readers，默认只有本节点可读。拓扑版本与正文版本独立。`topology --since VERSION` 在无变化时返回 unchanged，有变化时返回完整视图。Server 重启后由 Daemon 自动重新注册，断线期间仍可读取本机快照。
- 默认使用 127.0.0.1:7400。跨机必须为 Server 配置 host、cert 和 key，Daemon 配置匹配证书的 host 和受信任的 ca 文件。TLS 在 Server 终止，中继可见正文，系统信任 Server 正确标识请求方。中心没有正文持久化逻辑。
- 本机同一系统用户下的 Agent 共享节点权限，socket 父目录必须为当前用户所有且权限为 0700。需要隔离时使用不同系统用户。当前没有生产级限流、审计或多租户隔离，请在可信环境试用。

## 模块与测试

| 模块 | 职责 |
| --- | --- |
| bard/server.py、registry.py | 接受连接、认证、登记在线节点、生成目录和路由请求 |
| bard/daemon.py | 本地 socket、出站连接、心跳和重连 |
| bard/wire.py、protocol.py | 双向 JSON RPC、请求关联、帧限制和字段验证 |
| bard/providers/、sources.py | 每种格式独立解析，统一快照、分页和源端授权 |
| bard/__main__.py | CLI 参数和进程入口 |

运行 `python3 -m unittest discover -s tests -v`。TLS 测试需 OpenSSL 支持 -addext。测试使用临时目录与本机随机端口。
