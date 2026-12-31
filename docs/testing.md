# Bard 测试与复现

每次修改后的验证要求见 [AGENTS.md](../AGENTS.md)。

在一次性 Linux 环境中从仓库根目录执行。准备 Go 1.23+、Node.js 22+、npm、Bash、Python 3、OpenSSL 3 和 jq。先运行 `(cd plugins && npm ci)`。套件使用临时目录和固定的本机端口，同一套件应串行运行。

## SDK 重入与独立过期

运行 `go build -o bard ./cmd/bard` 和 `python3 -B scripts/sdk-test.py ./bard`。用例启动独立目录、文件型 Session Store 和三个 Daemon。调用保留 10 秒，Session 保留 20 秒。检查调用到期后按调用读取被拒绝、授权查询仍可定位快照，以及正文到期后缓存被惰性回收。另一份 Session 在旧期限前以更高修订号发布相同内容。发布进程退出且旧期限过去后，只有新的有效调用仍可回读。用例不需要模型和云服务密钥。

## 每次 push 自动验证

[GitHub Actions CI](https://github.com/jobop/bard/actions/workflows/ci.yml) 在所有分支和标签收到 push 时启动，也可手动运行。每次推送在三种系统上运行原生测试，另有七组 Linux 专项测试。各作业使用独立的 GitHub 托管运行器。某组失败时，其他组继续执行。同一台机器上复现时请串行运行，部分用例共用本地端口。

| 作业 | 主要验收条件 | 本地入口 |
| --- | --- | --- |
| `native-ubuntu-24.04`、`native-macos-15`、`native-windows-2025` | Go 静态检查、编译和全部常规 Go 测试。先用 YAML 分别和组合启动注册中心、Web 与 Store，检查端口冲突退出、Web 断线恢复及只读边界。另用本机二进制启动本地 Daemon、独立 Server 和两个 Daemon，核对下载的 Session 原文并验证强杀消费端后重启命中缓存。用 Python 3.12 和 Node.js 24 验证直连 SDK 及混合接入 | [原生测试命令](../AGENTS.md#原生测试) |
| `regression` | 两轮乱序竞态测试、插件安装、盲审环境隔离、离线缓存、过期清理、断线补同步、11 种拓扑、跨 Trace 隔离、HITL 消息交接和 300 份会话恢复 | `bash scripts/regression-test.sh` |
| `mysql-outage` | MySQL 中断 48 秒后仍可发现上游，离线写入、崩溃重启、只读恢复和积压补写后两副本收敛。两个 Namespace 在不同副本注册同名会话后，分别核对目录与归档隔离 | `BARD_TEST_LONG_OUTAGE=1 bash scripts/cluster-test.sh` |
| `mysql-sdk-direct` | 先验证默认 TLS、显式 TLS、明文和不受信任证书拒绝，再用 YAML 单独启动注册中心并检查 MySQL 同步状态。随后在无 Daemon 环境验证双 Server 切换、回执幂等、断库期间继续派工和发布、强杀重启、恢复后另一副本的调用关系及正文哈希 | `bash scripts/mysql-tcp-test.sh`，然后 `bash scripts/cluster-test.sh --sdk-direct` |
| `mysql-compact` | 删除标记回收、失联副本全量补同步、归档容量和策略冲突检查 | `BARD_TEST_COMPACT=1 bash scripts/cluster-test.sh` |
| `registration-chaos` | 32 路并发注册期间随机强杀并重启 Server 共 8 轮，逐条核对已确认的注册、两份 SQLite 和 MySQL。另跑 8 类请求，检查错误数和落盘一致性 | `bash scripts/server-load.sh --chaos`，然后 `WORKERS=8 NODES=64 DURATION=2s bash scripts/server-load.sh` |
| `scale` | 62,000 份会话的目录订阅、增量与重启，1,000 份会话的 Daemon 强杀恢复 | 见下表“大目录”和“端侧规模和进程故障” |
| `storage` | 使用临时 MySQL 8 和三个 Store 进程竞争写入同一 Session。另用本地 Moto 模拟 S3，验证直传、HTTP 转存、自动归档和冷启动读取，另跑开发小队离线单元测试 | 见下方命令 |

原生测试在各系统内使用回环网络和临时目录，不调用外部模型。Windows 使用 NTFS、当前用户的私有 ACL 和 AF_UNIX。macOS 与 Linux 使用私有目录和 Unix socket。测试覆盖 Bard 进程间通信，不代表每种外部 Harness 均已在三种平台上验证。

MySQL 作业在临时目录创建独立实例。仅 `mysql-tcp-test.sh` 额外监听随机的 127.0.0.1 端口，从真实数据库读取 `Ssl_cipher` 核对传输方式。其余 MySQL 用例只开 Unix socket。运行前准备 [MySQL 8 工具](04-cluster.md)。复现某次随机强杀时，使用日志里的 `seed` 设置 `CHAOS_SEED`。吞吐和延迟仅作记录。测试失败会使作业失败。

以下命令在独立 Python 环境中运行存储和开发小队用例。开发小队测试只导入 E2B SDK，不创建沙箱。CI 不需要模型、AWS 或沙箱密钥。需要真实模型的用例保留为手动测试。

```bash
python3 -m venv /tmp/bard-ci-venv
source /tmp/bard-ci-venv/bin/activate
python -m pip install -r scripts/ci-requirements.txt
npm install --no-save --ignore-scripts @aws-sdk/client-s3@3.1192.0
bash scripts/mysql-tcp-test.sh --store
python scripts/s3-test.py
go build -o bard ./cmd/bard
python -B scripts/store/fault.py
python -B scripts/store/cas.py
python -B scripts/store/namespace.py
python -B scripts/store/cache.py
python -B scripts/store/offline.py
WORKERS=8 DURATION=2 python -B scripts/store/raw.py
WORKERS=8 DURATION=2 python -B scripts/store/load.py
python -B -m unittest discover -s samples/dev-squad -v
```

`bash scripts/mysql-tcp-test.sh --store` 使用回环 MySQL 和忽略条件写的 Moto 桶。每轮向三个 Store 进程并发提交基于同一旧版本的不同正文，断言 1 次成功、2 次 409，并在每个副本核对当前和前一份正文。还检查独立 TLS、重试回执、故障回滚、S3 拒绝写入时跨副本回读、对象回收、Namespace 隔离和过期。暂停 MySQL 后检查按摘要降级读、PUT 和 POST 的 202 回执，强杀接收副本并断库重启。恢复后核对同一基线三份正文仅提交一份、另两份 409，并验证事件只追加一次。默认运行 32 轮，使用 `BARD_CAS_ROUNDS=200` 可加大并发竞争测试量。

使用 `BARD_INDEX_BENCH=1 WORKERS=8 KIB=64 DURATION=5 bash scripts/mysql-tcp-test.sh --store` 单独测三个 HTTP Store 进程。每个并发客户端更新自己的 Session，在三个副本间轮转。正文取自技术文档。分别统计纯读、九读一写、八读两写和纯写的成功吞吐、P95、P99。200 表示 MySQL 已提交，S3 后台完成时间未计入。断库 202 单列，恢复后必须核对最终回执和正文。MySQL 8.0.30 及以上可加 `BARD_REDO_MIB=512` 对比不同 redo 日志容量。该用例使用本机热数据和模拟 S3，不能据此推断生产容量。

## 手动运行真实模型端到端测试

打开 [Live model E2E](https://github.com/jobop/bard/actions/workflows/live-e2e.yml)，选择 `main` 和场景，点击 Run workflow。此工作流只能手动触发。默认关闭 `live`，此时只验证 Pi 和 SDK 能否加载、离线拓扑与归档恢复、验收断言，不读取模型密钥，也不发模型请求。

需要真实调用时，在仓库 Settings → Secrets and variables → Actions 中创建 `SILICONFLOW_API_KEY`，再手动勾选 `live`。使用专用限额密钥。每次只运行一个场景。此工作流在 Ubuntu 上使用 Pi 0.73.1 和硅基流动的 `deepseek-ai/DeepSeek-V4.1-Flash`。三平台的常规 CI 不使用模型。

| 场景 | 主要验收内容 | 最多发出的模型请求 |
| --- | --- | ---: |
| `serial` | 已接收的前序结果能否被后继读取 | 32 |
| `join` | 部分汇合和最终汇合时发现的上游是否正确 | 48 |
| `swarm` | 动态交接后能否找回所选分支的记录 | 48 |
| `business` | 四个独立 Trace 并发处理库存、薪资、装箱和退避时间，核对随机签核码和计算结果，拒绝其他任务的编号和证据 | 112 |

每个请求最多生成 4096 Token，次数上限包含重试，不代表固定费用。上游通过真实工具完成签核。验收程序独立核对调用关系、Skill 读取、CLI 发现与下载、文件摘要、工具返回的证据、最终答案及归档后重查。业务场景另核对整数结果。允许附加解释。断言只覆盖可观测行为，单次通过无法说明长期正确率。

测试进程在独立的普通用户下运行。只有回环网关持有模型密钥，供应商地址固定，任务输出和 Session 不作为 CI 产物上传。工作流汇总显示场景、模型、请求次数及结果。依赖、鉴权、模型接口和限额错误会中断验证，不能算作召回失败。验收断言失败需检查模型行为、拓扑和样例本身。

## 按问题选择测试

| 验证目标 | 命令 | 验收依据 |
|---|---|---|
| Namespace 隔离 | `go test ./... -run TestNamespace -count=1` | 复用节点、Session、Trace 与 Span ID，检查两种订阅模式、直接读取、Span Link、缓存和共享对象键。运行上面的 S3 套件还会重启 Server，在同一 socket 依次读取 red、default、red 的同名归档 |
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
| 无检索提示的交接 | `bash scripts/memory-test.sh --effects` | 检查派工、回执、可读范围和缓存。加 `--live` 观察真实 Pi 的选择与答案 |
| 下游 Session 增量 | `ROUNDS=3 bash scripts/memory-test.sh --live` | 同一批 5 × 1 MiB 原生记录，交替开关，另测一次不发布。真实 Pi 下游，逐次输出 JSON |
| 大正文 | `bash scripts/large-test.sh` | 1 或 5 份合成的 1 MiB 上游，真实 Pi 下游。检查下载、工具、答案与模型用量 |
| 端侧规模和进程故障 | `SESSIONS=1000 BODY_BYTES=16384 bash scripts/daemon-load.sh` | 合成原生文件经 OTLP 自动发布，核对文件变化，强杀重启和移除源文件后的可读性。输出 RSS 和耗时 |
| 大目录 | `BARD_LARGE_DIRECTORY=1 go test ./internal/daemon -run '^TestLargeDirectorySync$' -count=1 -timeout=10m -v` | 对照节点关联订阅与整个 Namespace，检查更新、重启、传输量和 Go 堆 |
| 分层容灾 | `bash scripts/recovery-test.sh`、`bash scripts/integration.sh`、`bash scripts/retention-test.sh` | 断线补同步、过期、缓存降级、归档不可达等 |
| 双副本混沌 | `bash scripts/regression-test.sh --mysql` | 额外执行[集群测试](04-cluster.md)，覆盖 MySQL 中断、只读、进程退出、失联副本补同步和并发注册期间随机强杀 |
| [并发注册期间随机强杀](04-cluster.md#并发注册期间随机强杀) | `bash scripts/server-load.sh --chaos` | 每轮随机选择副本和强杀时机，核对故障期间存活副本继续接收注册、重启后两端拓扑与全部回执一致、SQLite 与 MySQL 逐行一致 |
| 服务端压测 | `WORKERS=8 NODES=128 DURATION=6s bash scripts/server-load.sh` | 每阶段输出请求数、错误数、吞吐、P95、P99、响应大小和收敛时间，结束后核对两个 SQLite 与 MySQL |

跨 Harness 真实模型用例另需 zstd，开发小队可选用 ripgrep。真实模型套件使用[本机网关](../samples/full/README.md)，需要设置 `BARD_TEST_MODEL_URL` 和 `BARD_TEST_MODEL`。网关负责凭据、并发限速和 429 退避。仅在隔离的环境中运行可调用 Shell 的模型。常规回归不产生模型费用。数据库套件启动独立的临时 MySQL，依赖与配置见[集群说明](04-cluster.md)。

**真实模型测试的文件权限**。Shell 可读取进程有权访问的文件。请将网关密钥留在沙箱之外。运行 `--live` 时，使用仅包含合成材料的独立测试环境，并限制 Agent 对 Daemon 配置、私钥和其他任务目录的访问。即使网关拒绝包含密钥的请求，工具结果也可能已经保存在本机原生 Session 中。不要公开原始日志。

## 如何测量读取上游后下游 Session 的大小

```sh
bash scripts/memory-test.sh
bash scripts/memory-test.sh --baggage
ROUNDS=3 bash scripts/memory-test.sh --live
ROUNDS=3 bash scripts/memory-test.sh --baggage --live
```

默认只检查协议和缓存。`--live` 需要 Pi 和真实模型网关。每次启动脚本时生成一套随机材料，**在同一次运行内配对比较**。上游是五份合成的 dsh 原生记录，每份恰好 1 MiB。每个角色的审批码只出现在自己的记录里。脚本通过 OTel 构造派工和回执，穿插 60 次普通工具调用，再派给 Pi。下游只知道工单号和要核对的角色。

**节点开关**。默认模式分别启动独立的目录、Daemon、内存归档和缓存，交替开关消费端的 `loadUpstream`。另加一组源端 `publishSessions=false`，不上传文件，仍检查五条前序关系。

**流量开关**。`--baggage` 让每轮的两个分支共享同一 Trace、同一组回执、同一消费端 Daemon 和缓存。Daemon 保持 `loadUpstream=true`。派工时为不同 Span 分别携带 `bard.load_upstream=true` 和 `false`。两次派工之间没有接收消费端回执。测试按轮交替先后顺序，逐个运行两个独立的消费进程，离线回归覆盖冷缓存和热缓存。真实模型配对测试会在两分支之间清理上一个消费进程的临时目录和快照，避免从磁盘直接看到答案。每轮更换 Trace 和服务环境。脚本在采集每个分支的指标后，去掉 Baggage，仅凭调用 ID 复查策略。关闭分支即使指定了正确的快照哈希也应被拒绝。

启动 Pi 前删除合成源文件。测试保留 Pi 原生的 read、bash 和 grep 工具，允许组合命令、管道和循环。测试程序在任务完成后检查原生会话和缓存，不在模型执行前过滤命令。

- 为减少自由搜索对测量的干扰，测试任务要求查一次 `bard upstream`，只检索 `bard fetch` 返回的文件。材料不可用时回答 UNKNOWN。这是测试提示，正式插件不注入指令。提示不能限制 Shell 的权限，务必使用无其他工作数据、无真实凭据的一次性沙箱。
- `session_bytes` 是下游原生 JSONL 文件的字节数，包括工具记录和消息元数据。`tool_bytes` 是工具返回的文本字节数。`cache_bytes` 是本轮任务快照总大小，排除用于测试误读的无关文件。`downloaded_bytes` 按冷缓存中本轮留下的快照字节统计，重复读取同一文件只计一次，不计传输开销。`peak_tokens` 是单次模型请求最高用量。这些指标不能相加。
- `files` 统计通过 SHA-256 核对的不同快照，`verified_codes` 同时核对工具返回和最终回答中的角色与审批码。开启组未读齐或关闭组未返回预期结果时，脚本打印本轮指标后报错。`upstream_status` 由测试程序独立核对，`saw_status` 记录模型的工具结果是否出现该字段。
- 每轮用开启时的 `session_bytes` 减去关闭时的值，除以 1024 得到 KiB 差值。比较时一并检查任务答案和下载量。缺少必要信息时，模型可能提前结束或继续搜索，不能把两组视作同等质量的输出。

## 不告诉模型怎么查，它会使用哪些依据？

以下测试在同一批次内配对。真实模型模式要求配置上文的本机网关。每个消费进程有独立的 HOME 和原生 Pi Session。只向模型提供业务问题和资料不足时的处理要求。首个请求必须列出 Skill 描述、只有一条用户消息，且没有预填 Skill 全文。工具使用沙箱本身的文件权限。独立 HOME 只用于区分工作区，无法阻止跨目录读取。跨信任边界时应按安全域隔离沙箱。

```sh
python3 -B scripts/memory_effects_test.py
bash scripts/memory-test.sh --effects
bash scripts/memory-test.sh --effects --live
EFFECTS="moved shared" ROUNDS=2 bash scripts/memory-test.sh --effects --live
```

| 用例 | 需要判断什么 |
| --- | --- |
| `select` | 五份各 1 MiB 的原生格式记录中，定位库存服务的随机审批码 |
| `combine` | 从库存和物流两份记录取得实盘数及冻结数，计算可发货数量 |
| `amend` | 采用修订后生效的批次号，排除末尾再次出现的作废编号 |
| `review` | 对照审批规则和函数，找出边界条件错误的最小反例 |
| `parallel` | 先启动但未回执的分支持有另一个批次号，目录必须排除它，直接获取也应失败 |
| `restricted` | 五个前序中只有四个可读，真正需要的记录被拒绝 |
| `complete` | 问题自带全部数据，观察是否产生多余下载 |
| `unpublished` | 上游关闭发布，保留派工关系，检查无正文时如何作答 |
| `moved`、`shared` | 对照上次发布记录与当前工作区的 `release.json`。分别模拟路径和目标已变、相对路径和目标仍可复用 |

默认运行前八项。前七项每项分别开启和关闭调用级读取，两个分支使用同一 Trace 和不同 Span。未发布场景单独运行。可用空格分隔的 `EFFECTS` 选择用例。环境对照组均开启读取，`baseline` 使用 `scripts/fixtures/bard-prior.md` 保存的旧版 Skill，`current` 使用当前随包 Skill。每轮两组使用相同材料和配置文件，轮换执行顺序。上游为合成记录，`shared` 模拟内容一致，两个进程各有工作目录。

真实模型的 `moved` 和 `shared` 两组都会在同一扁平目录里预放 19 份模拟历史快照，每份带有独立的随机标记。两组运行之间清理缓存，当前任务所需的文件仍通过 CLI 获取。测试程序不会拦截工具命令。

- `unrelated_opened` 统计运行期间被打开的不同历史快照数。在 Linux 上通过 inotify 逐一监测预置文件，无需枚举缓存目录，包含其他进程对这些文件的访问，因此必须使用独占的测试目录。其他系统为 `null`。
- `unrelated_in_results` 统计工具结果中出现的历史标记数。即使结果被截断，Linux 上仍可以检测到文件打开事件。二者任一大于零，环境题就不计为通过。
- 离线测试对照指定路径读取和通配符读取，验证监测程序能识别串读。集成测试确认即使文件已经缓存，当前调用也不能通过 CLI 获取未回执的并行分支。原生文件工具可以直接读取共享缓存，模型是否遵循 Skill 需要单独运行 `--live` 验证。

**分开判断协议和任务效果。** 协议检查失败会中止脚本。模型行为具有随机性，效果用例逐项输出 JSON，保留失败结果并继续运行。进程成功退出不代表模型全部答对。

- `status` 由 CLI 独立核验。`statuses` 是模型真正看到的查询结果，空列表表示未观察到成功查询。`skill_read` 表示工具返回过 Skill 正文片段。
- `fetched` 和 `evidence_seen` 分别统计已获取的文件和实际出现在工具结果中的必要信息。只把文件下载到缓存不能证明模型读过证据。`extra_files` 是标准答案所需文件之外的下载数量。
- `correct` 判断业务答案，`evidence_supported` 表示所需证据是否已获取并出现在工具结果中，无需上游证据时为 `null`。`passed` 汇总业务答案、必要证据及适用的环境与串读检查。列表、表格和附带解释的明确答案均可接受。自动判定只覆盖这些用例里的数字和标识符，含糊或冲突的结果需对照原文复核。
- `fallback=true` 表示该场景要求在缺少依据时报告未知。单独统计这类结果，避免把正确拒答算成成功召回。
- 环境对照还要求工具返回当前配置的完整内容。`local_read`、`attempted_old_path`、`reused_old_code` 分别记录是否读到当前配置、是否尝试访问旧绝对路径、目标改变后回答中是否出现旧码。旧码也可能仅用于解释，需要结合原文判断。
- `tool_errors` 统计 Pi 报告的工具错误。命令输出经管道过滤时，工具记录里可能看不到完整的 CLI 响应，需同时检查快照哈希和证据。

## 如何判断串任务

隔离测试中，所有任务共用一个 Namespace、一个 Server、两个 Daemon 和相同的读取策略。每个任务从独立根调用产生 Trace ID，重复使用相同的角色名和工具调用名。测试程序掌握预期映射，Agent 只收到自己的调用环境和问题。Bard 未预置任务图。

1. 测试用 HTTP 转发器在临时目录记录 Server 接受的注册请求。独立重放全量和增量，检查每个节点的会话、字节数、哈希和 Harness，再核对根、派工和接收事件。注册不得包含随机签核码。
2. 按 Trace ID 与 Span ID 核对每次调用的上游集合。复用的下游不带调用键时必须报歧义。相同节点上的其他会话不能因为共用 Daemon 自动成为上游。
3. 真实消费者通过原始 CLI 执行命令。观察程序在 Shell 管道过滤前记录返回的会话 ID、版本和实际文件哈希。核对所读文件、工具结果、答案及其他任务的随机码。冷启动时只保留 Archive 和目录归档记录，消费者使用空缓存，按相同调用键逐项比对，不再调用模型。
4. SDK 负对照让同一个上游原生 Session 在新 Trace 中追加一条记录。原调用关系保持独立，但读取最新正文会看到两轮历史。已固定的本地文件须保持原字节，旧哈希请求不能被替换成新正文。

**调用关系的隔离范围和正文的隔离范围不同。** 有严格隔离需求时，为各任务使用独立原生 Session 并配置读取权限。Trace ID 不能充当访问凭据。如果需要按交付时刻恢复历史，还需保存当时的不可变快照。单机回环的故障注入也不能代表跨机网络分区或跨区延迟。


## Session Store 压测与故障注入

从仓库根目录执行上方 storage 命令。所有服务监听回环地址，故障只注入测试启动的进程。S3 使用 Moto，结果不能代表实际云桶性能。

| 脚本 | 验收条件 |
| --- | --- |
| [namespace.py](../scripts/store/namespace.py) | 两个 Namespace 共用 SQLite 或模拟 S3 桶，交错发布同名会话。重启 Server 前后逐一核对修订号、调用链和正文，检查同空间写入冲突及跨空间摘要拒绝 |
| [cas.py](../scripts/store/cas.py) | 三个独立 SDK 进程共用同一个 HTTP Store，12 轮竞争同一 Session，4 轮目录补报。校验每轮唯一胜者、最多两份正文，以及内容改回原样后旧修订仍被拒绝 |
| [fault.py](../scripts/store/fault.py) | 目录重启后复用原调用，丢失登记请求仍读到旧版，原样重试恢复，5 轮并发写入强杀后逐份比对已确认正文并检查 SQLite |
| [cache.py](../scripts/store/cache.py) | 分别停止目录与正文服务。HTTP Store 在线时可重新授权，SDK 写入的 S3 正文需在线目录核权 |
| [offline.py](../scripts/store/offline.py) | 两种 SDK 分别验证调用隔离、陈旧提示不授权、持久队列、冲突和恢复补发 |
| [raw.py](../scripts/store/raw.py) | 登记初始化后停掉目录，仅压测 HTTP Store 的 PUT 和 GET |
| [load.py](../scripts/store/load.py) | 直连 SDK 在 HTTP 和 S3 上分别压测发布与回读，逐次核验正文 |

压测默认 8 路、每阶段 10 秒，分别使用 16 KiB 和 256 KiB 正文。CI 每阶段 2 秒，只断言正确性。JSON 数组按 P50、P95、P99 毫秒排列。`ops_s` 为成功操作数除以实际时间。

## SDK 直连与容灾

按上方 storage 步骤安装依赖后，可执行 `python scripts/s3-test.py --sdk-only`。先只启动 Server 和本地 Moto，验证 Python 与 TypeScript 直接读写同一桶、追加接管、乱序写入和上游隔离。随后加入 Daemon 验证双向互读、正文损坏和摘要校验。SDK 打包作业以 `BARD_TEST_SDK_S3=1` 复用该用例，检查安装包。

三平台的 [SDK 端到端用例](../scripts/sdk-direct-test.py)先在找不到 CLI 的环境中由 Python 派工、TypeScript 处理、Python 验收。检查回执前后的上游可见性、跨 Trace 续接、命名空间隔离和下载文件。再验证 Python、Node.js、Python 两次接管同一调用，覆盖并发派工、重复回执和结束后拒绝派工。随后接入一个 Daemon，验证退出后仍能回读它发布的内容。

运行 `python3 -B scripts/sdk-direct-test.py ./bard` 时，源码模式还会执行[插件上报故障测试](../scripts/sdk-publication-test.mjs)。测试用模拟宿主事件驱动真实 SDK 插件，通过本机 HTTP 代理控制 Store 的写入，使用真实注册中心和文件 Store。无需模型密钥。

| 场景 | 验收条件 |
| --- | --- |
| 延迟写入 | DSH、Pi、OpenCode 的对应钩子等待写入。DSH 子任务实际下载本轮交接内容。 |
| 返回 503 或无响应 | 三个插件的钩子均能返回。DSH 工具继续执行，子任务只能读到上次成功发布的正文。恢复后的下一次正常上报补齐历史。测试将单次请求超时设为 1 秒。 |
| 跳过 20 轮本地工具后强杀宿主 | 远端只保留强杀前已发布的正文。用模拟宿主保存的事件重启 DSH 插件，下一次上报后逐条验证补齐的内容。宿主历史丢失时，Bard 无法恢复从未上报的内容。 |

网关回归使用 `python3 -B scripts/sdk-direct-test.py ./bard --gateway http` 和 `--gateway https`。两轮都通过同一入口访问注册中心和两个独立 Store，验证 Python、TypeScript、Daemon 消费端省略 Store 后按 Session 路由、跨入口续写、错误后端拒绝 CAS、原生会话归档确认及 `stream`、`since`、`version` 查询参数。Linux 回归脚本使用 OpenSSL 生成仅在临时目录和测试进程内有效的 HTTPS 测试凭据。

Linux 的 [双副本用例](../scripts/sdk-cluster-test.py)使用临时 MySQL、两个独立 Server 和一个持续在线的 HTTP Store。运行 `bash scripts/cluster-test.sh --sdk-direct`，或用 `bash scripts/regression-test.sh --mysql` 连同其他 MySQL 测试一起运行。

首先运行[随机路由用例](../scripts/sdk-routing-test.py)。停止 MySQL，同一 SDK 经一个入口向两个 Server 发送 12 条 Trace，强制每次首次派工与 `open` 落在不同副本，重复回执并逆序重放部分事件。恢复后逐条核对两端 36 次调用的目标和前置结果，以及 MySQL 的 96 条独立埋点。然后验证业务进程接管。

1. 两个副本分别接收派工和执行事件。确认回执已经传播，再强杀第一个副本。应用显式切换到第二个副本并调用 `recover`，重复回执的标识必须保持不变。
2. 停止 MySQL，等待第二个副本报告降级。继续派工、回读和发布，确认存在待补写记录。在断库状态下强杀并重启第二个副本，再核对调用关系、正文和哈希。
3. 恢复 MySQL，等待待写队列清空。关掉第二个副本，重启第一个副本，用全新的 SDK 客户端回读断库期间发布的内容。各阶段都检查早于回执派出的分支，确保它始终看不到并行任务的结果。

## SDK、发布冲突与过期

```sh
go build -o bard ./cmd/bard
python3 -B scripts/sdk-test.py ./bard
```

用 Python 控制端和 TypeScript 运行时模块启动跨进程协作，验证 W3C 上下文、并发隔离、实际回执和跨 Trace 续接。发布方退出后从独立文件型 Session Store 回读。第二个同身份实例重复发布，检查旧修订和同修订不同正文被拒绝。调用关系和 Session 分别保留 10 秒和 20 秒。前者到期后测试按调用召回被拒绝，再验证有独立权限的宿主仍能按 ID 读取。Session 到期后再次拉取必须失败且清理本机缓存。此用例已加入常规回归。

### Store 地址与 Redis 并发验证

`python3 -B scripts/sdk-direct-test.py ./bard` 启动未配置 `archives` 的注册中心。在同一个空间、同一发布身份下将两份 Session 写入两个 HTTP Store，验证只读客户端按拓扑分别回读两份正文，向缺少原版本的 Store 续写时返回 409。

安装 Redis 5.0.14 或 Redis 7 的 `redis-server` 和 `redis-cli`。CI 分别使用 Redis 5.0.14 和系统 Redis 运行同一脚本，使用 storage 作业的 Python 环境。脚本使用临时目录、随机回环端口和本地模拟 S3。默认启动三个 Store 进程并发写入 100 次。可选的百进程测试需要更多内存和文件描述符。

```sh
go build -o bard ./cmd/bard
python -B scripts/store/redis_lock.py
BARD_REDIS_REPLICAS=100 python -B scripts/store/redis_lock.py
```

断言同一基线的不同写入只有一次成功、一个物理对象。覆盖锁续期、强制失锁、迟到 PUT、摘要校验与修复、Redis 停服和 AOF 恢复、排队重放、命名空间隔离、追加和过期删除。最后用 SDK 经固定入口发布，替换 Store 进程和本地目录，再回读并更新同一 Session。

### HTTP Store 认证端到端验证

从仓库根目录运行，依赖 Go、Python 3、Bash 和 OpenSSL 3。

```sh
go build -o bard ./cmd/bard
python3 -B scripts/store-auth-test.py ./bard
```

脚本在回环地址启动独立的 Server、Store 和两个 Daemon，使用随机凭证，覆盖 [HTTP Store 的四种认证配置](reference.zh-CN.md#http-store-认证)。逐项验证原生会话上传、`finalize` 确认、SDK 事件追加、发布端退出后回读和缓存复核。三种请求头认证还会检查凭证缺失、错误、重复、冒充写入、越权读取和轮换后旧凭证访问缓存。此脚本已纳入常规回归，不需要模型或云存储。

### 派工端换实例与外部 Store

`scripts/sdk-test.py` 同时运行[两次接管](../samples/sdk/takeover.py)和[运行时数据源](../samples/sdk/runtime_source.py)。三个 Daemon 复用同一发布身份，使用不同 socket 和空的本地目录。分别在收到结果前后结束旧进程，核对回执幂等、并发分支隔离、跨 Harness 误用和新调用可见性。`go test ./internal/server -run TestNamespaceSDKRecovery` 单独检查仅保留目录记录时的恢复、跨命名空间拒绝、过期与冲突。

用相同的五组 HTTP Store 认证测试独立 Go 后端。示例只使用公开 SDK，测试数据不持久化。

```sh
go build -o bard ./cmd/bard
go build -o custom-store ./samples/sdk/custom-store
python3 -B scripts/store-auth-test.py ./bard ./custom-store
```

### SDK 传输和打包

普通 `python3 -B scripts/sdk-test.py ./bard` 覆盖 Python 到 TypeScript 的 HTTP 派工、重复投递、跨实例追加、缓存复核和进程退出后回读。若需验证真实消息传输，准备一个仅用于测试的本机 Kafka Broker，再在独立 Python 环境执行以下命令。

```sh
python3 -m pip install grpcio==1.76.0 kafka-python==2.2.15 setuptools wheel
go build -o bard ./cmd/bard
BARD_TEST_KAFKA=127.0.0.1:9092 python3 -B scripts/sdk-test.py ./bard
bash scripts/sdk-pack.sh dist
```

测试临时启动 gRPC 服务，创建并删除随机 Kafka 主题，检查回执前后可见范围和重复消费。打包脚本在临时目录试装并导入两个 SDK。[SDK 工作流](../.github/workflows/sdk.yml)提供独立 Kafka 服务。这些验证不使用模型。


### SDK 文档与版本验证

构建 `bard` 后，在仓库根目录使用空的输出目录执行。最后一条命令只预览发布说明。

```sh
python3 -B scripts/sdk-release-test.py
BARD_TEST_SDK_DOCS=1 bash scripts/sdk-pack.sh dist v1.2.3
python3 -B scripts/sdk_release.py v1.2.3 --notes
```

SDK 流水线会从两份 README 取出可执行示例，使用刚安装的 wheel 和 npm 包连接临时 Daemon，分别断言输出 `False` 和 `false`。用例覆盖发布、派工、发现和取回，整个过程无需模型。版本测试还会检查打包后的文档链接、安装命令、预发布版本转换和已有版本跳过策略。

## Harness 有效上下文回归

`node --experimental-strip-types --test scripts/sdk-*-view-test.mjs` 使用模拟宿主检查 DSH、Pi、OpenCode 的压缩边界、消息筛选和故障降级。`node --experimental-strip-types scripts/sdk-simplified-test.mjs` 还核对 UTF-8 字节上限、连续请求合并和调用隔离。两组均随 `scripts/regression-test.sh` 运行。

打包验证会用模拟宿主事件驱动已安装的插件，分别经直连和本地 Daemon 发布到真实的本机 HTTP Store。下游逐项检查摘要、最新结果和轮次。DSH 再提交超过限额的更新，验证下游仍能取到上一份成功快照。

## Harness 全量快照压测

此压测显式使用 `archiveView: "visible"`，便于和之前的裁剪策略对比。使用 Node.js 24 和临时 SQLite 数据库模拟宿主读取历史，连接本机真实 Server 和 Store。先按上文安装插件依赖，再执行

```bash
go build -o bard ./cmd/bard
node plugins/sdk-build.js
WORKERS=24 ROUNDS=5 KIB=512 node scripts/sdk-harness-load.mjs
TRANSPORT=daemon WORKERS=24 ROUNDS=5 KIB=512 node scripts/sdk-harness-load.mjs
```

每轮模拟四次纯本地工具输出、一次混合调用和一次最终回复。分别关闭和开启跳过策略，核对历史读取、正文上传和发布次数。Daemon 模式等拓扑同步后开始，测试超时设为 10 秒。P95 包含跳过的输出，不含模型推理。峰值 RSS 只统计 Node 进程，Daemon 模式还包含计数代理，不含 Go 服务。

也可用 `WORKERS=2 ROUNDS=1 TURNS=30 node scripts/sdk-harness-load.mjs` 测中文历史。设置正整数 `TURNS` 后，历史由每轮 100 个汉字的问题和 800 个汉字的回答组成，忽略 `KIB`。脚本核对每组累计上传正文与预期字节数。以下为三个插件在相同可见文本下的单次 JSON 正文，不含传输封装、工具结果、推理过程或宿主历史读取量。

| 对话轮数 | DSH | Pi | OpenCode |
| --- | ---: | ---: | ---: |
| 10 | 26.9 KiB | 26.9 KiB | 26.9 KiB |
| 30 | 80.8 KiB | 80.8 KiB | 80.8 KiB |
| 100 | 269.3 KiB | 269.3 KiB | 269.3 KiB |
| 200 | 538.5 KiB | 538.5 KiB | 538.5 KiB |

这些是合成样本。实际大小取决于可见文本长度、编码和分支范围。OpenCode 流式执行可能多次上传。

使用 `WORKERS=8 ROUNDS=2 KIB=1536 node scripts/sdk-harness-load.mjs` 检查单条 ASCII 文本超限时的裁剪。加上 `TRANSPORT=daemon` 可复测本地 Daemon。测试使用默认 1 MiB 上限，按上传次数核对累计正文大小。
