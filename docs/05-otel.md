# 调用树记录委派，Span Link 区分串行与并行

A 发起 B 和 C 时，两种执行方式的调用树相同。只有 A 在派发 C 前收到 B 的结果，C 才能从这次派发发现 B。插件在派发时记录已收到的结果引用。Server 只连接有明确证据的调用，不使用注册顺序、时间戳或模型推理补边。这个 Happens-Before 条件只说明结果当时已返回，不能证明下游实际读过它。

## 启用

先升级所有 Server，再启用新版 Daemon 的监听。旧 Server 会拒绝新注册字段。在每个节点原有的 Daemon JSON 顶层添加以下字段，保留节点身份、证书和 Server 地址。

```json
{
  "otlpListen": "127.0.0.1:4318",
  "syncSeconds": 2
}
```

不配置监听时保持原行为。Daemon 嵌入官方 Collector OTLP HTTP Receiver，接受 /v1/traces 的 Protobuf 和 JSON。只允许回环 IP。插件使用 IPv4，端口需与本机配置一致。回环端口不鉴别本机进程，请在可信的单用户环境或隔离的网络命名空间内使用。多个本地 Daemon 分别使用不同端口。跨节点注册仍使用原有 mTLS。

在仓库根目录执行以下命令。

```sh
(cd plugins && npm ci && npm run build)
export BARD_OTLP_PORT=4318
```

- OpenCode 1.19.6 将 plugins/dist/opencode.js 复制到项目的 .opencode/plugins/bard.js 并重启。支持 shell.env 和原生 Task 的子会话元数据。
- Pi 0.73.1 通过 `pi -e "$PWD/plugins/dist/pi.js"` 加载。扩展在 Bash 工具命令前加入导出调用标识的语句。需要允许执行前修改命令的 Harness。
- dsh 0.3.0-rc.2 将 plugins/dist 下的 package.json 和 dsh.js 复制到所用 profile 的 node_modules/bard-otel/，在 cordis.patch.yml 中追加下面的条目。需要 shellEnv 服务。原生子会话使用 subagent/catalog，回执使用 agent/inbox/spliced 中的 subagent-settled。沙箱仍受原有执行策略限制。

```yaml
- insert:
    - id: bard-otel
      name: bard-otel
```

插件使用独立 OTel SDK Provider，元数据 Span 独立采样，保留应用自己的全局 Provider、Exporter 和请求头。Shell 子进程通过 BARD_TRACEPARENT 或 dsh 的 DSH_BARD_TRACEPARENT 继承 W3C traceparent 值。启动脚本需要保留变量并加载目标插件。每次派发对应一次子调用。一个 Shell 同时启动多个子进程且无法区分时，Server 放弃关联。没有共同上下文时只展示各自的会话。HTTP、RPC、MCP 和消息队列的自动适配尚未实现。

## 查看当前调用

```sh
bard topology | jq '{calls, sessions}'
bard upstream
bard upstream bob/check
```

动态 calls 以 TRACE/SPAN 为键，值含 caller、callee 和可选 prior。upstream 根据当前调用生成结果中的 edges。caller 对应 delegates，prior 对应 depends_on。并行分支互不列为上游。只注册会话且没有调用证据时，按会话查询得到空列表。

插件为工具 Shell 指定当前调用的 BARD_INVOCATION 或 DSH_BARD_INVOCATION。多次调用同一会话时，用 `bard upstream bob/check TRACE/SPAN` 指定实际的调用键。缓存尚未同步或证据缺失时可能查不到调用，先核对 topology 的 synced_at 和 stale。不要合并多次调用的历史。

## 发布边界

Daemon 仅提取 bard.discovery 作用域下的 bard.open、bard.dispatch 和 bard.receive。正文、提示词、工具参数及任意其他 Span 属性均不进入 Server。Daemon 用 bard.harness 和 gen_ai.conversation.id 匹配本地配置。未绑定的会话使用 otel- 加 SHA-256(harness + NUL + nativeId) 的前 32 个十六进制字符作为别名。未配置[自动发布](06-auto-publish.md)或尚无可用快照时显示 retrieval=observed、readable=false。拓扑协议不发送原生 ID，原生正文中仍可能包含它。

要让已授权节点获取正文，在源端 sessions 配置中为已有文件别名加入 nativeId。下例中的 ID 必须替换为真实原生会话 ID，路径必须指向对应的文件。OpenCode 需要导出文件。Daemon 不会根据遥测提供的路径读取文件。

```json
{
  "sessions": {
    "check": {
      "harness": "pi",
      "nativeId": "replace-with-native-session-id",
      "path": "/path/to/session.jsonl",
      "readers": ["alice"]
    }
  }
}
```

绑定在启动时加载。配置应在采集前生效。动态发现不会授权读取、执行或归档。拉取仍返回已发布的当前快照，不能按派发时刻截断历史。

## 事件生命周期

每个 open 是一次会话入口。dispatch 的父 Span 是调用方入口。子会话 open 和调用方 receive 都指向对应 dispatch。新版插件在同一个 open 内为 dispatch 和 receive 递增记录 bard.sequence。Server 只考虑有子会话 open 的派工，要求上次派工序号小于其回执序号，且回执序号小于本次派工序号。普通 Shell 仍传递 Trace 以发现新 Agent，没有子会话的命令无法成为候选。并发派工先启动的分支在另一次派工前尚未返回时，两者互不作为上游。结果是否有用，由消费 Agent 判断。旧插件仍按原有 Span Link 解析，受最近 16 条回执的限制。Server 检查 Trace、调用方和入口一致性，并按 Topic 隔离。窗口满时优先淘汰较早且未确认存在子会话的工具事件，保留本地发现或已由目录确认的调用。新近四分之一的记录留给仍可能乱序到达的事件。若较早记录全部受保护，退回先进先出。Daemon 在内存中最多保留 256 条观测，随注册整体替换。注册总量仍受 1 MiB 限制。租约失效、进程退出前导出失败、窗口淘汰或 Daemon 重启都可能使关系缺失。成功登记 HTTP 快照时，关联调用证据会与目录记录一起保存。后续未登记的变化仍可能丢失。

## 本地验证

`sh scripts/discovery-test.sh` 通过三份 SDK 实例、两个 Daemon 和一个 Server 验证动态上游、读取拒绝和授权直拉，运行前先在 plugins 目录执行 npm ci。另用三个真实客户端、模拟模型在本机进行了以下验证。每组是功能检查，不能用于估算生产可靠性或上下文节省量。

| 发起方式 | 新调用数 | dsh 的动态候选上游 |
| --- | ---: | --- |
| OpenCode 先等 Pi 返回再启动 dsh | 2 | OpenCode、Pi |
| OpenCode 同时派发两个 Bash 工具 | 2 | OpenCode |
| 相同串行流程，启动脚本清除传播变量 | 0 | 无 |
| Pi 先等 OpenCode 返回再启动 dsh | 2 | Pi、OpenCode |

另测 OpenCode 原生 Task，发现一条父子调用。dsh 作为跨 Harness Shell 发起方尚未通过沙箱端到端验证。

## 真实模型端到端验证

在同一台机器启动一个 Server、两个 Daemon。OpenCode 1.19.6 和 dsh 0.3.0-rc.2 连接 Alice，Pi 0.73.1 连接 Bob。三个客户端通过本机模型代理调用硅基流动的 `deepseek-ai/DeepSeek-V4.1-Flash`。代理负责模型名映射和认证，工具选择与回答由模型生成。测试预先指定分工、启动命令和顺序，给 Pi 明确的 CLI 使用提示。预先创建 dsh 会话并绑定原生文件，授权 Bob 读取。没有预设协作关系。

| 场景 | 实际观测 |
| --- | --- |
| 串行 | OpenCode 等 dsh 返回后启动 Pi。Pi 的 upstream 包含 OpenCode 和 dsh，只有 dsh 可读。Pi 通过 fetch 下载 55,635 字节原生快照，SHA-256 与发现时一致。 |
| 并行 | OpenCode 的两个 Bash 调用重叠 4,808 毫秒。Pi 查询上游时仅返回 OpenCode。同一 Topic 中的 dsh 仍有读取授权，但没有出现在本次上游列表。 |

串行任务要求 Pi 实现订单网关重试函数。dsh 的回复只确认策略并给出编号 CONTRACT-R7。Pi 从 dsh 原始输入中检索该编号，恢复具体规则后生成 Go 代码。独立测试遍历 HTTP 状态码 100–599。429 总计尝试 3 次，502 总计尝试 2 次，两者间隔均为 137 毫秒。其余状态码只尝试 1 次，间隔为 0。500 个输入全部通过。

每组各执行一次。500 个输入检查同一份生成代码。实验只验证指定分工下的发现、授权拉取和使用过程，没有测量自主发现工具的概率、可靠性或 Token 节省。
