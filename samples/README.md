# 协作拓扑样例

先在仓库根目录执行一次 `(cd plugins && npm ci)`。准备 Linux、Go 1.23+、Node.js 22+、Bash 和 OpenSSL 3。所有命令均在本机临时目录中启动服务和生成测试证书。不要在生产节点上运行。

## 先复现任意一条路径

```bash
bash samples/run.sh serial swarm
bash samples/run.sh mesh pubsub blackboard
bash samples/run.sh
```

不加参数会运行全部 11 组。可用名称见下表。每行输出左边是当前会话，箭头右边是它本次能发现的直接上游。同一会话的两次输出可能不同。

```text
direct feedback bob/feedback-author <- alice/feedback-lead
direct feedback bob/feedback-author <- alice/feedback-lead, alice/feedback-review
```

[场景代码](cases.mjs)逐步产生操作。[运行器](runner.mjs)使用三个不同层面的信息，分别是本地会话和读者配置、真实 OTel SDK 发出的事件以及独立的预期结果。预期结果只用于断言，Server 不读取场景定义。所有场景共用一个 Topic，以检测无关工作之间的串扰。

| 样例 | 运行路径 | 应验证的边界 |
|---|---|---|
| `chain` | 订单 → 定价 → 税务 → 交付 | 末端直接看到税务，不自动展开所有祖先 |
| `serial` | 负责人等设计返回，再派交付 | 交付能看到负责人和设计 |
| `star` | 中心同时派安全、质量和交付 | 前两支尚未返回，交付只能看到中心 |
| `tree` | 总负责人派东、西两组，两组各自派工 | 东组交付只看到东组负责人和搜索分支 |
| `join` | 成本与风险并行，先预览再汇合 | 预览只见已返回的风险，最终汇合不含未完成的预览 |
| `feedback` | 作者 → 复核 → 同一作者再修改 | 第二轮多出复核，按会话裸查多轮必须报歧义 |
| `swarm` | 分诊 → 随机选择退款或账务 → 审计 → 分诊接回 | 同一分诊会话重新接管，显式带回专家发布的证据 |
| `mesh` | 费率与库存给物流供数，物流回传费率 | 形成环时按本次来源展开一跳，重复引用只返回一次 |
| `pubsub` | 发布后再订阅，回放保留消息，再收私有通知 | 其他频道被隔离，订阅者无权下载私有历史 |
| `blackboard` | 两个贡献者依次写文件，读者读取变更日志 | 检查当前文件摘要与前序版本，找回两个来源 |
| `debate` | 正反方并行，裁决后交付并引用反方证据 | 裁决看两方，交付只看到裁决者和显式引用的反方 |

这里的串行和并行由派工、回执的真实先后表达。快速测试使用样本 JSONL 与 SDK 事件，不需要模型。发布订阅示例用 Node EventEmitter 和内存保留表，共享空间示例用文件和追加日志。频道投递、版本记录与控制权转移由样例实现。Bard 通过随消息和文件变更一起交付的 W3C 上下文发现证据来源，不会监听任意外部队列或猜测文件作者。

每个样例都经历两次验证。先用在线源节点直连，再上传快照，关掉两个 Daemon 和 Server，保留独立的内存 Archive。重启的两个 Daemon 没有绑定任何源文件，使用空缓存。脚本按原调用键核对上游集合、版本、访问拒绝与下载字节。内存 Archive 自身没有重启。使用回环端口 24400–24403、24431、24432。

## 让真实模型消费证据

在可信的一次性环境运行。需要安装 Pi、jq、ripgrep，并准备本机 OpenAI 兼容模型网关。网关接收占位凭据 local，负责真实认证和模型映射。以下 URL 和别名按实际网关修改。测试会产生费用，模型可以执行 Shell 命令。

```bash
export BARD_TEST_MODEL_URL=http://127.0.0.1:19500/v1
export BARD_TEST_MODEL=review
bash samples/run.sh --live swarm blackboard
bash samples/run.sh --live
```

`--live` 用真实 Pi 进程、插件和 Skill 替代每组的最后一个消费节点。上游仍是样本会话。任务只给出发布编号和所需岗位，未提供随机审批码、Session ID 或 CLI 命令。验证器检查 Pi 的工具记录、工具返回中的随机码和最终答复。快速测试和真实模型测试使用相同的拓扑与恢复断言。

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

本地验证使用两个 Daemon 和一个 Server。11 个样例共 34 次调用，直连和归档恢复分别检查同一批调用。真实消费测试使用硅基流动 `deepseek-ai/DeepSeek-V4.1-Flash`，11 个末端 Pi 都从证据中找回了所需随机码。三个真实 Harness 的串行、网关接管、存储接管各完成一次验证，两个工单均选择了对应入口，每份实现通过 500 个输入检查。这里的 Swarm 指动态控制权交接模式，没有依赖特定 Swarm 框架。该结果只覆盖这些输入、适配器和本机网络条件，不能估计生产成功率。

完整机制和接入限制见[运行时发现](../docs/05-otel.md)。调用关系只筛选候选来源。当前读取的是最新可用快照，无法按历史时刻切片。共享文件版本与 Session 正文版本各自独立。
