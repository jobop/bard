# Bard 测试与复现

在一次性 Linux 环境中从仓库根目录执行。准备 Go 1.23+、Node.js 22+、npm、Bash、Python 3、OpenSSL 3、jq、ripgrep 和 zstd。先运行 `(cd plugins && npm ci)`。套件使用临时目录、测试证书和固定的本机端口，同一套件应串行运行。

## 按问题选择测试

| 验证目标 | 命令 | 验收依据 |
|---|---|---|
| 常规回归 | `bash scripts/regression-test.sh` | Go 竞态检查、插件、打包、故障恢复、11 种拓扑、跨 Trace 隔离和 300 份会话 |
| 拓扑与业务结果 | `bash samples/run.sh` | 从下载文件提取输入，计算每种拓扑的预期结果，在线和冷启动后各验一次。任务见 [tasks.mjs](../samples/tasks.mjs) |
| 跨 Trace 重入 | `bash samples/run.sh --isolation` | 四路独立派工、共用下游、全量与增量上报、原生文件、旧版本和归档 |
| 真实模型跑 11 种拓扑 | `bash samples/run.sh --full` | 上游执行签核工具，末端 Pi 读 Skill、查上游、下载并回答。可加场景名分批运行 |
| 盲审交接 | [blind-review.sh](../samples/README.md#盲审交接) | 脚本上报调用，两个真实 Pi 独立工作。核对 HB、可读来源、实际检索和快照内容 |
| 相同角色和工单 | `bash samples/run.sh --full --isolation` | 四个下游并发找回各自的随机签核码，同一个检查会话另按相反顺序重入四次 |
| 不同业务任务 | `bash samples/run.sh --full --business` | 库存、工资、装箱、退避。只向上游提供随机输入，独立计算器核对末端答案和签核码 |
| 跨 Harness | `bash samples/agents.sh serial`、`bash samples/agents.sh swarm gateway`、`bash samples/agents.sh swarm storage` | OpenCode、dsh、Pi 真实派工、代码验收、归档恢复 |
| 调用链读取开关 | `bash scripts/discovery-test.sh` | 同一 Trace 并发派工，HTTP 到 Shell 的多跳传递、缓存拒读、同一 Session 再次进入及兄弟分支隔离 |
| 读取和发布开关 | `bash scripts/memory-test.sh` | 保留调用关系，检查无可读正文、关闭后直接获取与热缓存命中被拒绝 |
| 同一 Trace 分支开关 | `bash scripts/memory-test.sh --baggage` | 共享 Daemon 和缓存，按调用 ID 复核读取状态、直接读取和指定哈希读取 |
| 下游 Session 增量 | `ROUNDS=3 bash scripts/memory-test.sh --live` | 同一批 5 × 1 MiB 原生记录，交替开关，另测一次不发布。真实 Pi 下游，逐次输出 JSON |
| 大正文 | `bash scripts/large-test.sh` | 1 或 5 份合成的 1 MiB 上游，真实 Pi 下游。检查下载、工具、答案与模型用量 |
| 端侧规模和进程故障 | `SESSIONS=1000 BODY_BYTES=16384 bash scripts/daemon-load.sh` | 合成原生文件经 OTLP 自动发布，核对文件变化，强杀重启和移除源文件后的可读性。输出 RSS 和耗时 |
| 大目录 | `BARD_LARGE_DIRECTORY=1 go test ./internal/daemon -run '^TestLargeDirectorySync$' -count=1 -timeout=10m -v` | 对照节点关联订阅与整个 Topic，检查更新、重启、传输量和 Go 堆 |
| 分层容灾 | `bash scripts/recovery-test.sh`、`bash scripts/integration.sh`、`bash scripts/retention-test.sh` | 断线补同步、过期、缓存降级、归档不可达等 |
| 双副本混沌 | `bash scripts/regression-test.sh --mysql` | 额外执行两种 [集群测试](04-cluster.md)，包括 MySQL 中断、只读、进程退出、失联副本补同步和最终收敛 |
| 服务端压测 | `WORKERS=8 NODES=128 DURATION=6s bash scripts/server-load.sh` | 每阶段输出请求数、错误数、吞吐、P95、P99、响应大小和收敛时间，结束后核对两个 SQLite 与 MySQL |

真实模型套件使用[本机网关](../samples/full/README.md)，需要设置 `BARD_TEST_MODEL_URL` 和 `BARD_TEST_MODEL`。网关负责凭据、并发限速和 429 退避。仅在隔离的环境中运行可调用 Shell 的模型。常规回归不产生模型费用。数据库套件启动独立的临时 MySQL，依赖与配置见[集群说明](04-cluster.md)。

## 如何测量读取上游后下游 Session 的大小

```sh
bash scripts/memory-test.sh
bash scripts/memory-test.sh --baggage
ROUNDS=3 bash scripts/memory-test.sh --live
ROUNDS=3 bash scripts/memory-test.sh --baggage --live
```

默认只检查协议和缓存。`--live` 需要 Pi 和真实模型网关。每次启动脚本时生成一套随机材料，**在同一次运行内配对比较**。上游是五份合成的 dsh 原生记录，每份恰好 1 MiB。每个角色的审批码只出现在自己的记录里。脚本通过 OTel 构造派工和回执，穿插 60 次普通工具调用，再派给 Pi。下游只知道工单号和要核对的角色。

**节点开关**。默认模式分别启动独立的目录、Daemon、内存归档和缓存，交替开关消费端的 `loadUpstream`。另加一组源端 `publishSessions=false`，不上传文件，仍检查五条前序关系。

**流量开关**。`--baggage` 让每轮的两个分支共享同一 Trace、同一组回执、同一消费端 Daemon 和缓存。Daemon 保持 `loadUpstream=true`。派工时为不同 Span 分别携带 `bard.load_upstream=true` 和 `false`。两次派工之间没有接收消费端回执。测试按轮交替先后顺序，逐个运行两个独立的消费进程，覆盖关闭分支遇到冷缓存和热缓存两种情况。每轮更换 Trace 和服务环境。脚本在采集每个分支的指标后，去掉 Baggage，仅凭调用 ID 复查策略。关闭分支即使指定了正确的快照哈希也应被拒绝。

启动 Pi 前删除合成源文件。两组使用相同的测试专用工具规则，只允许读取 Skill 和本次成功获取的文件。`blocked` 记录测试工具拦下的调用次数。该限制不提供操作系统级隔离，也不随 Bard 插件安装。

- 为减少自由搜索对测量的干扰，测试任务要求查一次 `bard upstream`，只检索 `bard fetch` 返回的文件。材料不可用时回答 UNKNOWN。这是测试提示，正式插件不注入指令。提示不能限制 Shell 的权限，务必使用无其他工作数据、无真实凭据的一次性沙箱。
- `session_bytes` 是下游原生 JSONL 文件的字节数，包括工具记录和消息元数据。`tool_bytes` 是工具返回的文本字节数。`cache_bytes` 是本地快照总大小，可能包含另一分支拉取的材料。`downloaded_bytes` 按本次成功且未命中缓存的 fetch 返回值累计正文大小，不计传输开销。`peak_tokens` 是单次模型请求最高用量。这些指标不能相加。
- `files` 统计通过 SHA-256 核对的不同快照，`verified_codes` 同时核对工具返回和最终回答中的角色与审批码。开启组未读齐或关闭组未返回预期结果时，脚本打印本轮指标后报错。`upstream_status` 由测试程序独立核对，`saw_status` 记录模型的工具结果是否出现该字段。
- 每轮用开启时的 `session_bytes` 减去关闭时的值，除以 1024 得到 KiB 差值。比较时一并检查任务答案和下载量。缺少必要信息时，模型可能提前结束或继续搜索，不能把两组视作同等质量的输出。

## 如何判断串任务

隔离测试中，所有任务共用一个 Topic、一个 Server、两个 Daemon 和相同的读取策略。每个任务从独立根调用产生 Trace ID，重复使用相同的角色名和工具调用名。测试程序掌握预期映射，Agent 只收到自己的调用环境和问题。Bard 未预置任务图。

1. 测试用 mTLS 转发器在临时目录记录 Server 接受的注册请求。独立重放全量和增量，检查每个节点的会话、字节数、哈希和 Harness，再核对根、派工和接收事件。注册不得包含随机签核码。
2. 按 Trace ID 与 Span ID 核对每次调用的上游集合。复用的下游不带调用键时必须报歧义。相同节点上的其他会话不能因为共用 Daemon 自动成为上游。
3. 真实消费者通过原始 CLI 执行命令。观察程序在 Shell 管道过滤前记录返回的会话 ID、版本和实际文件哈希。核对所读文件、工具结果、答案及其他任务的随机码。冷启动时只保留 Archive 和目录归档记录，消费者使用空缓存，按相同调用键逐项比对，不再调用模型。
4. SDK 负对照让同一个上游原生 Session 在新 Trace 中追加一条记录。原调用关系保持独立，但读取最新正文会看到两轮历史。已固定的本地文件须保持原字节，旧哈希请求不能被替换成新正文。

**调用关系的隔离范围和正文的隔离范围不同。** 有严格隔离需求时，为各任务使用独立原生 Session 并配置读取权限。Trace ID 不能充当访问凭据。如果需要按交付时刻恢复历史，还需保存当时的不可变快照。单机回环的故障注入也不能代表跨机网络分区或跨区延迟。
