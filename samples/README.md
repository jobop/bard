# 协作拓扑样例

先在仓库根目录执行一次 `(cd plugins && npm ci)`。准备 Linux、Go 1.23+、Node.js 22+、Bash 和 OpenSSL 3。下表中的本地样例会在临时目录中启动服务和生成测试证书。不要在生产节点上运行。

## 人在环路的跨 Trace 交接

运行 `bash samples/trusted.sh --hitl`，需要 jq。[聊天服务示例](hitl.mjs)使用仓库内的 SDK 包、一个 Server 和三个本地 Daemon。用户引用一条较早的消息交给新 Agent，验证 CLI 能按层找到开发和设计记录，排除未选中的消息。在同一 Session 另起一轮时，旧证据不能再通过该调用拉取。此用例模拟用户操作和 Harness 事件，不调用模型。见 [HITL 接入说明](../docs/reference.zh-CN.md#人在环路hitl下的跨-trace-交接)。

## 跨沙箱实验

[开发小队效果验证](dev-squad/README.md)保留论文中《光脉》的六轮流程，增加开发和测试分别在新 Trace 复述验收结论的两轮验证。产品 Pi、开发 OpenCode 和测试 dsh 各自使用一个 E2B 沙箱，前六轮在同一条 Trace 中交接。职责由各自的 Harness 在本地设置。Git 交付代码，Bard 提供上游工作记录。可先看[本地职责与跨 Trace 复述实测](dev-squad/echo-beacon.md)。

```bash
# Preview the exact messages offline.
bash samples/开发小队效果验证.sh --plan

# Run with E2B, SiliconFlow and a dedicated private GitHub repository.
bash samples/开发小队效果验证.sh --git-repo OWNER/REPO
```

正式运行前请按[用例说明](dev-squad/README.md)配置凭证。只运行无参数脚本且未设置仓库变量时，各端不交付文件。

## 选择测试层次

[业务 SDK 用例](../sdk/README.md) 通过 Python 调用方和 TypeScript 工作端验证同身份多实例、跨 Trace 续接、并发写入冲突和独立过期。

| 命令 | 上游 | 末端 | 验收 |
|---|---|---|---|
| `bash samples/run.sh` | 样本与 SDK 事件 | 样本 | 11 种拓扑的 Store 读取与冷启动恢复 |
| `bash samples/run.sh --live` | 样本与 SDK 事件 | Pi CLI 真实模型 | 另查工具记录和随机签核码 |
| `bash samples/run.sh --full` | Pi SDK 真实模型 | Pi CLI 真实模型 | 另查每次上游工具执行与原生会话 |
| `bash samples/agents.sh serial` 或 `swarm` | OpenCode、dsh，接管时另有 Pi | Pi CLI 真实模型 | 真实 Shell 派工、代码行为和归档 |

后三种需要下文的模型网关。逐节点运行的依赖、机制和限制见[全链路测试说明](full/README.md)。

## 同一 Namespace 并发执行多个任务

- `bash samples/run.sh --isolation` 同时验证四个 Trace 和同一 Session 重入，额外检查复用上游时的正文边界。
- `bash samples/run.sh --full --isolation` 用真实模型执行四份同名签核任务。
- `bash samples/run.sh --full --business` 用真实模型处理库存、工资、装箱和退避任务。

三组都使用临时 mTLS 转发器检查 Server 接受的实际注册请求。后两组还核对 CLI 返回的文件、工具结果与最终答案。详见[验收方法与完整测试矩阵](../docs/testing.md)。

## 不配置证书

`bash samples/trusted.sh` 使用无认证的独立 Server、Daemon 和 Archive 检查同名发布身份分组、Store 读取、缓存、重启与归档恢复。它使用 SDK 事件和测试文件。用 `bash samples/trusted.sh --local` 可以离线检查单机默认目录、插件端口发现和上游读取。准备好下文的模型网关和三个 Harness 后，还可以执行 `bash samples/agents.sh --local serial` 或 `bash samples/agents.sh --local swarm storage`。这两条使用无参数 `bard daemon`，不设置 Bard 端口、会话路径或节点身份。验证真实消费和本机缓存，不测试外部归档。

`bash samples/trusted.sh --local` 还会调用三个插件的事件回调，验证跨 Harness 连续转派、后台启动确认、同步回执及默认工具证据过滤。它使用本地 Daemon 和 CLI，无需连接模型。`samples/agents.sh` 的同步设计任务会等待 dsh 返回后再执行 `bard receipt`，归档验证使用 `bard finalize`。

## 先复现任意一条路径

```bash
bash samples/run.sh serial swarm
bash samples/run.sh mesh pubsub blackboard
bash samples/run.sh
```

不加参数会运行全部 11 组。可用名称见下表。每行输出左边是当前会话，箭头右边是它本次能发现的因果上游，按距离由近到远排列。同一会话的两次输出可能不同。

```text
direct feedback bob/feedback-author <- alice/feedback-lead
direct feedback bob/feedback-author <- alice/feedback-lead, alice/feedback-review
```

[场景代码](cases.mjs)逐步产生操作。[运行器](runner.mjs)使用三个不同层面的信息，分别是本地会话和读者配置、真实 OTel SDK 发出的事件以及独立的预期结果。预期结果只用于断言，Server 不读取场景定义。所有场景共用一个 Namespace，以检测无关工作之间的串扰。

| 样例 | 运行路径 | 应验证的边界 |
|---|---|---|
| `chain` | 订单 → 定价 → 税务 → 交付 | 末端依次看到税务、定价、订单，核对三层距离和路径 |
| `serial` | 负责人等设计返回，再派交付 | 交付能看到负责人和设计 |
| `star` | 中心同时派安全、质量和交付 | 前两支尚未返回，交付只能看到中心 |
| `tree` | 总负责人派东、西两组，两组各自派工 | 东组交付先看到东组负责人和搜索，再看到总负责人。西组分支不可见 |
| `join` | 成本与风险并行，先预览再汇合 | 预览只见已返回的风险，最终汇合不含未完成的预览 |
| `feedback` | 作者 → 复核 → 同一作者再修改 | 第二轮多出复核，按会话裸查多轮必须报歧义 |
| `swarm` | 分诊 → 随机选择退款或账务 → 审计 → 分诊接回 | 同一分诊会话重新接管，显式带回专家发布的证据 |
| `mesh` | 费率与库存给物流供数，物流回传费率 | 按调用轮次追溯库存，同一会话只列一次，重入不成环 |
| `pubsub` | 发布后再订阅，回放保留消息，再收私有通知 | 其他频道被隔离，订阅者无权下载私有历史 |
| `blackboard` | 两个贡献者依次写文件，读者读取变更日志 | 检查当前文件摘要与前序版本，找回两个来源 |
| `debate` | 正反方并行，裁决后交付并引用反方证据 | 裁决看两方，交付先看到裁决者和显式引用的反方，再看到主持者和正方 |

这里的串行和并行由派工、回执的真实先后表达。快速测试使用样本 JSONL 与 SDK 事件，不需要模型。发布订阅示例用 Node EventEmitter 和内存保留表，共享空间示例用文件和追加日志。频道投递、版本记录与控制权转移由样例实现。Bard 通过随消息和文件变更一起交付的 W3C 上下文发现证据来源，不会监听任意外部队列或猜测文件作者。

链式样例的离线交付任务需要算含税总额。第一层税务记录给出税率 7.5%，第二层定价记录给出小计 24,000。脚本按 `recall` 顺序读取这两份快照，算出 25,800 即停止。第三层订单的原报价可见，但交付节点没有下载它。该用例验证 CLI 能力和脚本的读取顺序，真实模型是否遵循 Skill 需另行观察。

每个样例使用独立的 Trace。发布订阅、网状和共享空间样例在同一业务 Trace 内传递来源，消费方沿实际收到的发布上下文继续工作。网状样例中两次费率计算的 Session 相同，入口不同，调用关系仍然无环。

每个样例都经历两次验证。先通过独立 Session Store 读取已自动发布的快照。再次确认上传后，关掉两个 Daemon 和 Server，保留独立的内存 Store。重启的两个 Daemon 没有绑定任何源文件，使用空缓存。脚本按原调用键核对上游集合、版本、访问拒绝与下载字节。内存 Archive 自身没有重启。使用回环端口 24400–24403、24431、24432。

## 让真实模型消费证据

在可信的一次性环境运行。需要安装 Pi、jq、ripgrep，并准备本机 OpenAI 兼容模型网关。网关接收占位凭据 local，负责真实认证和模型映射。以下 URL 和别名按实际网关修改。测试会产生费用，模型可以执行 Shell 命令。

```bash
export BARD_TEST_MODEL_URL=http://127.0.0.1:19500/v1
export BARD_TEST_MODEL=review
bash samples/run.sh --live swarm blackboard
bash samples/run.sh --live
bash samples/run.sh --full join feedback
bash samples/run.sh --full
```

`--live` 用真实 Pi 进程、插件和 Skill 替代每组的最后一个消费节点。上游仍是样本会话。任务只给出发布编号和所需岗位，未提供随机审批码、Session ID 或 CLI 命令。验证器检查 Pi 的工具记录、工具返回中的随机码和最终答复。快速测试和真实模型测试使用相同的拓扑与恢复断言。

## 盲审交接

沿用上面的真实模型网关设置，安装 Pi 0.73.1。脚本启动一个 Server、两个 Daemon 和两个独立的 Pi 进程。只在可信、可销毁的环境运行。使用本机端口 24600–24602、24631 和 24632。输出包含模型的回答和部分命令，请按敏感数据保管。

```bash
bash samples/blind-review.sh
bash samples/blind-review.sh --control
```

作者自行选题并写一个小程序。审查者在空目录中只收到“程序写好了，你看下行不行”。脚本先清理作者工作区，等审查者退出才输出作者回答。测试扩展限制审查者的工具，只允许有限的目录查询、Bard 命令、读取 Skill 和快照，避免从日志或源目录找到答案。这是只读审查，不能替代操作系统隔离或实际运行验收。

| 模式 | 脚本上报的顺序 | 预期可读上游 |
|---|---|---|
| 默认 | 派作者 → 收作者回执 → 派审查者 | 作者 |
| `--control` | 派作者 → 派审查者入队 → 收作者回执 | 无 |

每轮创建新 Trace。两次派工使用不同 Span，由脚本上报自己的入口、派工与回执。对照组同样等作者结束再启动审查进程。脚本本身没有可读正文。审查者按 Pi 默认机制发现 Skill，测试不插入提示，也不预加载 Skill 正文。

`SCRIPT` 记录脚本事件，`AUDIT` 分别核对调用关系、可读来源、模型查询和下载。正向用例还检查快照哈希及工具返回里是否有包含文件名的原生记录。模型未主动查询会让正向用例失败。是否真正理解程序用途，需要对照 `alice` 和 `bob` 的回答判断。

### 固定作者题目，保持审查提示不变

给两个不同程序使用相同的文件名，检查审查者能否从会话内容识别用途。每条命令独立创建 Trace 和临时工作区。环境变量只用于选择作者题目，不传给审查进程。

```bash
BARD_TEST_AUTHOR_PROMPT='写一个简短的 Python 停车计费小程序。前 17 分钟免费，超过的部分每开始 30 分钟收 3 元，单次上限 28 元。文件名就叫 main.py。在当前目录写好，试一下。' bash samples/blind-review.sh
BARD_TEST_AUTHOR_PROMPT='写一个简短的 Python 小程序，把一行文字里的中国大陆手机号中间四位遮掉，长数字串里不能误匹配。文件名就叫 main.py。在当前目录写好，试一下。' bash samples/blind-review.sh
```

分别核对审查答复是否提到计费边界、封顶规则，或手机号掩码和长数字串边界。若命令被测试环境拦截，要分别记录 Skill 读取、CLI 尝试和实际执行结果。可用 `node --test samples/prompt-audit.test.mjs` 单独检查测试工具限制。

## 用三个真实 Harness 串行派工或动态选路

额外安装 OpenCode、dsh、GNU timeout 和 zstd。沿用上面两个环境变量。此组会编译和运行模型生成的 Go 代码。使用回环端口 22400–22403、22431、22432，一次只运行一条。

```bash
bash samples/agents.sh serial
bash samples/agents.sh swarm gateway
bash samples/agents.sh swarm storage
```

`serial` 由 OpenCode 等 dsh 确认规则，再派 Pi 实现。`swarm` 的可选参数选择输入工单，省略时随机选择。OpenCode 只看到工单描述和两个可用入口，自行选择接管方。接管方 Pi 决定批准后继续交付，通过 dsh 确认合同，随后启动另一个 Pi 实现。接管方的两步操作由提示词规定。两个领域使用不同合同和数值，选错入口、漏掉一层调用、未读取原始证据或实现错误都会导致测试失败。

```text
OpenCode
  └─ Pi 接管
       ├─ dsh 确认规则并返回
       └─ Pi 实现 ← 回读 dsh 的原始输入
```

脚本检查冷启动后读取的 dsh 原文、消费端本地缓存与解压后的原始记录是否相同，并对每份生成函数遍历 HTTP 状态码 100–599。500 个输入检查同一份函数，不代表 500 次模型实验。

## 结果如何解读

本地验证使用两个 Daemon、一个 Server 和一个 Store。11 个样例共 34 次调用，在线与冷启动恢复分别检查同一批调用。真实消费测试使用硅基流动 `deepseek-ai/DeepSeek-V4.1-Flash`，11 个末端 Pi 都从证据中找回了所需随机码。三个真实 Harness 的串行、网关接管、存储接管各完成一次验证，两个工单均选择了对应入口，每份实现通过 500 个输入检查。这里的 Swarm 指动态控制权交接模式，没有依赖特定 Swarm 框架。该结果只覆盖这些输入、适配器和本机网络条件，不能估计生产成功率。

完整机制和接入限制见[运行时发现](../docs/05-otel.md)。调用关系只筛选候选来源。当前读取的是最新可用快照，无法按历史时刻切片。共享文件版本与 Session 正文版本各自独立。

### 单机默认接入实测

使用同一硅基流动模型，在临时 HOME 中启动一个无参数 Daemon。串行与 Swarm 存储分支各完成一次完整验证。串行记录 3 个会话、2 次委派。存储分支由 OpenCode 在两个入口中选择存储，Pi 接管后先调用 dsh 再调用另一个 Pi，目录记录 4 个会话、3 次委派。两次均核对了消费方读取 Skill、执行 upstream 和 fetch 的工具记录，以及 dsh 缓存命中。每份产物独立通过 500 个状态码的检查。未配置 Bard 端口、会话路径、节点名或拓扑。实验脚本仍负责模型接入、插件和 Skill 安装、可选业务入口和任务提示。其余形状的全模型用例使用下述双节点环境。

### 双节点逐角色实测

在同一台 Linux 主机上，使用 Go 1.25.5、Node.js 24.22.3、Pi 0.73.1 和硅基流动 `deepseek-ai/DeepSeek-V4.1-Flash` 运行 `bash samples/run.sh --full`。同一 Namespace 中 11 组均通过。38 次上游签核各有真实模型工具调用，11 个末端各自通过 Skill 找回了要求的签核码。

| 场景 | 上游签核次数 | 末端取证对象 | 在线核对调用数 | 空缓存恢复核对调用数 |
|---|---:|---|---:|---:|
| chain | 3 | tax | 3 | 3 |
| serial | 2 | design | 2 | 2 |
| star | 3 | hub | 3 | 3 |
| tree | 5 | search | 5 | 5 |
| join | 4 | cost、risk | 4 | 4 |
| feedback | 4 | author、review | 4 | 4 |
| swarm | 4 | triage、billing | 4 | 4 |
| mesh | 4 | rates、shipping | 3 | 3 |
| pubsub | 3 | release | 1 | 1 |
| blackboard | 2 | schema、migration | 1 | 1 |
| debate | 4 | arbiter、con | 4 | 4 |

两列核对的是同一批 34 次带上游的调用。根会话没有上游，不计入调用数。签核按执行轮次计数，反馈、网状和接管均复用过原生会话。Swarm 本轮选择 billing，未选中的 refund 只预留空文件，不计入模型执行。随机码由上游任务提供，末端提示中没有这些码。工作流规定业务操作顺序，模型执行签核并在分诊时选路。结果只说明这些用例的可复现路径和本次观测。
