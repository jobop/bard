# 子会话确认委派，回执顺序区分串行与并行

A 发起 B 和 C 时，两种执行方式的调用树相同。只有 A 在派发 C 前收到 B 的结果，C 才能从这次派发发现 B。插件在同一会话入口中记录派发和收到结果的逻辑顺序。Server 只连接有明确证据的调用，不使用注册顺序、时间戳或模型推理补边。这个 Happens-Before 条件只说明结果当时已返回，不能证明下游实际读过它。

## 脚本也能作为派工方

如果由脚本先后启动两个 Agent，脚本也要上报调用。参考[盲审样例](../samples/blind-review.mjs)，脚本用 `setup('script')` 创建入口，用 `dispatch` 为每次派工生成独立 Span，把对应的 `traceparent` 传给子进程，实际收到结果后再调用 `receive`。同一 Trace 只确定追踪范围，回执与派工的逻辑顺序决定前一次调用是否进入后一次的候选上游。

目录用 `script` 标记这个调用方。它只有调用记录，没有可拉取的 Session 正文。不要把排队成功当成收到执行结果。

## 跨 Trace 接续

调度方调用 `receive` 时获得对应回执的 W3C traceparent。把这个引用保存在**本次交付**对应的位置，例如消息分支或任务记录。重入时使用相同的调度方身份，让新的 SDK 实例创建独立的 Trace。以下省略真实的派工和等待过程，每个 `receive` 都必须在实际收到结果后调用。

```js
const development = previous.receive(controller, 'develop')
const approval = previous.receive(controller, 'approve')
await previous.flush()
const next = setup('script', process.env, {})
const headers = next.headers(controller, 'retell', {
  resumeFrom: development,
  after: approval,
})
await next.flush()
```

`resumeFrom` 只恢复同一个原生会话指定的上一轮。可选的 `after` 单独交付此后返回的一份结果。它们对应派工 Span 上带有 `bard.link=resume` 和 `bard.link=after` 的链接。服务端核对调用方会话、Harness、回执、原派工和重新打开的子会话。两份回执必须来自同一旧入口且按逻辑序号递增。恢复历史不会倒改旧调用的候选集。没有明确接续时按原规则隔离；普通 Span Link 无法扩大读取范围。

**用户把一条消息交给新的 Agent 时**，聊天服务按被回复的消息取回回执，单独传入 `{ after: receipt }`。新调用可以沿该结果继续发现其上游。接入代码及边界见 [HITL 配置参考](reference.zh-CN.md#人在环路hitl下的跨-trace-交接)。

消费者继续使用新派工的 `traceparent` 和当前调用键。目录只在 `parent_calls` 中沿验证过的 `resume` 或 `handoff` 键跨 Trace 回溯，访问策略、关闭召回和 TTL 仍然生效。不要持久化整段提示词，也不要按 Session ID 合并全部调用。参考[开发小队样例](../samples/dev-squad/README.md)。

## 启用

日常使用建议通过[仓库内的预构建安装包](../plugins/README.md)安装插件与 Skill。已完成安装的用户可以跳过下方手动构建步骤，避免同一 Harness 重复加载插件。

本机开发可直接运行 [bard daemon](08-trusted.md)，跳过 JSON 配置。先启动 Daemon，再启动 Harness。插件默认读取 Unix Socket 旁的 .otlp 文件，多实例可以设置 BARD_SOCKET 或显式指定 BARD_OTLP_PORT。

已有跨机部署先升级所有 Server，再升级 Daemon，最后重新构建并安装插件。只更新 Server 无法过滤旧插件已经生成的 Shell Span。旧 Server 会拒绝新注册字段。在每个节点原有的 Daemon JSON 顶层添加以下字段，保留发布方名称和 Server 地址。

```json
{
  "otlpListen": "127.0.0.1:4318",
  "syncSeconds": 2
}
```

不配置监听时保持原行为。Daemon 嵌入官方 Collector OTLP HTTP Receiver，在同一端口接受 /v1/traces 和 /v1/logs 的 Protobuf 和 JSON。只允许回环 IP。插件使用 IPv4，端口需与本机配置一致。回环端口不鉴别本机进程，请在可信的单用户环境或隔离的网络命名空间内使用。多个本地 Daemon 分别使用不同端口。跨节点注册使用 HTTP 或 HTTPS 网关。

### 从源码构建并手动安装

在仓库根目录执行以下命令。

```sh
(cd plugins && npm ci && npm run build)
```

- OpenCode 1.19.6 将 plugins/dist/opencode.js 复制到项目的 .opencode/plugins/bard.js 并重启。支持 shell.env 和原生 Task 的子会话元数据。
- Pi 0.73.1 通过 `pi -e "$PWD/plugins/dist/pi.js"` 加载。扩展在 Bash 工具命令前加入导出调用标识的语句。需要允许执行前修改命令的 Harness。
- dsh 0.3.0-rc.2 将 plugins/dist 下的 package.json 和 dsh.js 复制到所用 profile 的 node_modules/bard-otel/，在 cordis.patch.yml 中追加下面的条目。需要 shellEnv 服务。原生子会话使用 subagent/catalog，回执使用 agent/inbox/spliced 中的 subagent-settled。沙箱仍受原有执行策略限制。

```yaml
- insert:
    - id: bard-otel
      name: bard-otel
```

插件使用独立 OTel SDK Provider，元数据 Span 独立采样，保留应用自己的全局 Provider、Exporter 和请求头。Shell 子进程通过 BARD_TRACEPARENT 或 dsh 的 DSH_BARD_TRACEPARENT 继承 W3C traceparent 值。启动脚本需要保留变量并加载目标插件。每次派发最多关联一个子会话。一个 Shell 同时启动多个子进程且无法区分时，Server 放弃关联。没有共同上下文时只展示各自的会话。HTTP、RPC、MCP 和消息队列需要调用方显式接入。

### 调用链中的读取策略

派工时可以使用 `sdk.headers(id, call, { loadUpstream: false })` 生成 HTTP 请求头，或用 `sdk.shell(id, call, { loadUpstream: false })` 生成子进程环境。每次派工使用唯一的 call ID。首次创建派工时确定策略。Shell 使用 `BARD_BAGGAGE`，dsh 使用 `DSH_BARD_BAGGAGE`，与对应的 Trace 和 Invocation 一起传递。插件只转发 `bard.load_upstream` 的布尔值。收到重复值时，任一合法的 `false` 都会关闭读取。无效值及超过 8192 字节的 Baggage 头不生效。

接收端将关闭标记写入本次 `open` 事件，目录按派工标识关联。调用目录中已记录的关闭标记不能通过传入 `true` 解除。调用链中的读取策略不改变因果顺序。参见[配置参考](reference.zh-CN.md#按调用链控制上游读取)。

## 查看当前调用

```sh
bard topology | jq '{calls, sessions}'
bard upstream
bard upstream bob/check
```

动态 calls 以 TRACE/SPAN 为键，值含 callee、可选 caller、prior、sources 和用于追溯前序调用的 parent_calls。upstream 根据当前调用生成结果中的 edges。caller 对应 delegates，prior 和 sources 对应 depends_on。并行分支互不列为上游。只注册会话且没有调用证据时，按会话查询得到空列表。

插件为工具 Shell 指定当前调用的 BARD_INVOCATION 或 DSH_BARD_INVOCATION。多次调用同一会话时，用 `bard upstream bob/check TRACE/SPAN` 指定实际的调用键。缓存尚未同步或证据缺失时可能查不到调用，先核对 topology 的 synced_at 和 stale。不要合并多次调用的历史。

## 消息与共享空间可以携带多个来源

有些接续没有直接委派者。发布端用插件 SDK 的 `publish(nativeSessionId)` 生成一个带本地会话入口的发布事件，并把返回的 W3C traceparent 随消息或产物版本记录送到消费端。它只标记一次证据发布，不会自动上传 Session 正文。消费端适配器从实际收到的消息或实际读过的版本中提取引用，启动插件前将这些值用逗号拼接到 `BARD_SOURCE_CONTEXTS`。不要把所有频道的来源写入全局环境变量。

```js
// Producer adapter, after setting BARD_OTLP_PORT.
const producer = setup('dsh')
const source = producer.publish(nativeSessionId)
await producer.flush()
await channel.send({ artifactVersion, source })
```

消费端应传播业务请求的 Trace。已有委派时保留原派工的 `BARD_TRACEPARENT`。只有消息或文件交付时，可用该工作流实际收到的一条发布上下文延续 Trace，同时把它放入来源列表。多方发布应沿用同一工作流入口分发的 W3C 上下文。不要把独立任务的 Trace ID 改写成同一个值。

```js
// Continue the workflow carried by this delivery.
const env = {
  BARD_TRACEPARENT: delivery.source,
  BARD_SOURCE_CONTEXTS: [delivery.source, ...otherDeliveredSources].join(','),
}
```

插件只为首次 open 附加同 Trace 的 Span Links，最多 16 条。没有传入 Trace 时，单独提供来源列表不会把新任务接到其他 Trace。Daemon 和 Server 也分别校验来源 Trace。Server 核对发布事件、所属会话入口和 Harness。只有来源时以消费方 open 为调用键，避免多个订阅者共用一个调用。普通派工仍以派工 Span 为键。

例如 A 委派 B，B 再委派 C。C 执行 `bard upstream` 就能看到第一层的 B 和经 B 到达的第二层 A。若 C 同时直接收到了 A 的发布引用，A 按最短路径列入第一层。正文读取仍受 readers 限制。

完整示例见 [mesh、pubsub 与 blackboard](../samples/cases.mjs)。升级前请更新所有 Server 和 Daemon，旧版无法解码新的来源字段。

## 发布边界

在 Trace 中，Daemon 仅提取 bard.discovery 作用域下的 bard.open、bard.dispatch、bard.receive 和 bard.publish。正文、提示词、工具参数及任意其他 Span 属性均不进入 Server。Daemon 用 bard.harness 和 gen_ai.conversation.id 匹配本地配置。未绑定的会话使用 otel- 加 SHA-256(harness + NUL + nativeId) 的前 32 个十六进制字符作为别名。未配置[自动发布](06-auto-publish.md)或尚无可用快照时显示 retrieval=observed、readable=false。拓扑协议不发送原生 ID，原生正文中仍可能包含它。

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

每个 open 是一次会话入口。原生子 Agent 委派直接生成 dispatch，结果返回时生成 receive。两者都带有当前入口的逻辑序号。Server 要求同一 Trace、调用方和入口，并检查上次派工早于回执、回执早于本次派工。只有先启动但尚未返回的并行分支不会进入上游。业务相关性由消费端判断。旧版的 Span Link 仍可解析。

### Shell 结果交付

进程启动、提交任务和拿到结果是三个不同的事件。子会话出现后可建立委派关系。仅收到一个任务编号、后台命令退出或工具成功返回，均不会产生结果回执。同步启动脚本在拿到实际结果后，将 `bard receipt` 的输出作为同一次工具返回的最后一行。

```sh
# This command must wait for the final result.
run_worker_and_wait "$@" && bard receipt
```

`run_worker_and_wait` 代表业务方已有的同步命令。不要跟在只负责入队或启动后台进程的命令后面。标记绑定当前 traceparent，插件收到匹配的结果后才推进回执序号。标记只承载协作语义，无法证明业务结果真实或授权执行。无标记、错误、标记被裁剪或跨调用重放均不会确认。异步适配器应保留调用 ID，在父 Agent 实际取到结果时调用 SDK 的 `receive(sessionId, callId)`。原生子会话使用自身交付事件，无需追加标记。

Pi 和 OpenCode 启动下一跳前清空继承的 dsh 变量和来源标识。dsh 使用配对的专用变量，CLI 读取当前调用时不会把空入口替换为祖先入口。升级插件后重启 Harness，旧插件仍可能错误地把工具结束当成交付。

### Shell 先传播标识，确认后才登记

1. 插件给 Shell 注入 W3C traceparent，使用非记录型上下文。插件不分析命令名，也不为普通命令创建完整的派工和回执 Span。通过本机 OTLP Logs 的 bard.shell 作用域批量暂存 Trace ID、Span ID、调用入口 ID 和派发及回执序号。回执重复携带派发信息，允许乱序到达。
2. 本地出现匹配的子会话 open 时，Daemon 确认派工。跨节点时，Server 将尚未匹配的子会话父标识捎带在同 Namespace、同 Trace 的调用方目录响应中。源 Daemon 必须匹配本机暂存的完整 Trace 和 Span，才会登记派工及已收到的回执。确认时间不改变原始先后顺序。
3. 未确认记录不触发重新注册，不进入调用证据或归档证据摘要。每个 Daemon 最多暂存 4096 条，最后一次有效更新后保留约 10 分钟，容量不足时先淘汰最早加入的记录。跨节点发现需要等待目录同步和重新注册，可能多等几个同步周期。若首次查询过早，请稍后重查。父节点过早销毁或事件丢失会导致漏识别。
4. 该过滤只影响拓扑事件。Shell 行为可能仍会写进 Harness 的原生会话。开启自动发布时，正文变化仍可触发快照更新、元数据登记和已授权的归档上传。

Daemon 最多保留 16384 条正式观测，普通 JSON 注册上限为 1 MiB，分块注册上限为 6 MiB。记录到期、插件导出失败、窗口淘汰或检查点丢失都可能使关系缺失。参见[异常恢复与拓扑老化](reference.zh-CN.md#web异常恢复与拓扑老化)。关联调用证据随归档目录保存。自动归档会在看到相关调用变化后补登记，正文版本相同时复用已确认的上传。销毁前需确认归档和预期关系均已登记。

## 本地验证

`bash scripts/cluster-test.sh` 检查 MySQL 中两个节点的注册载荷。三个会话、两次委派且均已返回，中间穿插 300 次普通 Shell，最终只有 3 条 open、2 条 dispatch、2 条 receive。这里统计的是注册记录中的事件数，不代表网络请求数。`sh scripts/discovery-test.sh` 复用同一组会话分别验证串行和并行。`sh scripts/automatic-test.sh` 验证停掉实时节点后的恢复。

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
| 并行 | OpenCode 的两个 Bash 调用重叠 4,808 毫秒。Pi 查询上游时仅返回 OpenCode。同一 Namespace 中的 dsh 仍有读取授权，但没有出现在本次上游列表。 |

串行任务要求 Pi 实现订单网关重试函数。dsh 的回复只确认策略并给出编号 CONTRACT-R7。Pi 从 dsh 原始输入中检索该编号，恢复具体规则后生成 Go 代码。独立测试遍历 HTTP 状态码 100–599。429 总计尝试 3 次，502 总计尝试 2 次，两者间隔均为 137 毫秒。其余状态码只尝试 1 次，间隔为 0。500 个输入全部通过。

每组各执行一次。500 个输入检查同一份生成代码。实验只验证指定分工下的发现、授权拉取和使用过程，没有测量自主发现工具的概率、可靠性或 Token 节省。
