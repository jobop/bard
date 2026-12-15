# 五份会话可以下载到本机，再按需检索

[目录](README.md) · [English](../en/window-study.md)

实验三考察大文件读取。每份合成的 dsh 会话恰好 1 MiB，随机审批码埋在大量审计记录中。上游用追踪事件构造调用关系，末端由真实 Pi 模型完成查找。

各组在上游回执之后插入 60 次普通命令。消费端配置 64,000 Token 的窗口，使用DeepSeek-V4.1-Flash。提示提供业务线索，未指定会话、命令或审批码。

| 任务 | 下载量 | 请求数 | 单次最高 Token | 多轮合计 Token |
| --- | --- | --- | --- | --- |
| 一份候选，查库存 | 1 MiB | 12 | 8,411 | 64,826 |
| 五份候选，查库存 | 1 MiB | 7 | 11,552 | 39,959 |
| 五份候选，汇总全部 | 5 MiB | 10 | 18,785 | 83,308 |

*表 3　每组运行一次。单次与合计均包含输入和输出。合计会重复计算多轮共享历史，不能用来判断单次请求是否超过窗口。*

三组都找到了所需审批码，均未触发压缩。五选一只下载库存记录。汇总组下载了五份文件，单次请求最高为 18,785 Token。三组均提供了可检索的业务编号和简短的职责说明。消费端先选取文件，再从中检索审批码附近的记录。

## 跨工具接续验证

用 OpenCode、dsh 和 Pi 运行串行协作、网关接管、存储接管各一次。每组只交接批准状态和业务编号，Pi 回读原始契约后生成 Go 函数。三份产物各通过 100 至 599 共 500 个状态码检查，均通过仅从归档读取的验证。这里使用独立契约，不能把这些检查与表 1 的九项验收合并。

## 结论

集中调度可以保留统一的决策权，让执行者按本轮关系直接找回证据。上游及时交付结论与约束，接手方根据具体问题选择原文，复用自身 Harness 的上下文管理能力。现有结果支持在这些条件下恢复遗漏信息，并把下载量与模型输入量分开管理。评估分工是否划算，还应在相同任务和预算下，对比单会话与多会话的正确率、总成本和端到端延迟。

## 参考与复现

- [Lamport，事件排序（1978）](https://doi.org/10.1145/359545.359563)
- [W3C Trace Context](https://www.w3.org/TR/trace-context/)
- [Anthropic，上下文工程](https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents)
- [Bard 协作样例及记录](https://github.com/jobop/bard/tree/e7599174d771c3f3c27899185e55ce32ac5d3cb5/samples)
- [大文件实验](https://github.com/jobop/bard/blob/e7599174d771c3f3c27899185e55ce32ac5d3cb5/docs/07-large-sessions.md)
- [运行时发现与适用边界](https://github.com/jobop/bard/blob/e7599174d771c3f3c27899185e55ce32ac5d3cb5/docs/05-otel.md)

**项目仓库**  [https://github.com/jobop/bard](https://github.com/jobop/bard)
