# 结论

[目录](README.md) · [English](../en/conclusion.md)

Multi-Agent 系统通过分工将复杂任务拆解为多个相对独立的执行过程。

这种拆分同时带来了上下文分散的问题。

如果要求所有信息都经过统一的调度者进行理解和转述，那么调度者将承担大量额外的上下文处理工作。随着协作规模扩大，这种方式还可能增加信息遗漏和重复推理的成本。

本文提出的设计思路可以归纳为以下几个原则。

**第一，指令与数据分离。**

协作关系决定任务如何执行，Session 保存执行过程中产生的数据。两者可以采用不同的管理和传递机制。

**第二，集中调度与分布式证据获取可以同时存在。**

主 Agent 保持整体决策权，执行者根据需要直接访问相关的原始材料。

**第三，通过运行时因果关系发现上下文来源。**

利用调用链和 Happens-Before 关系确定当前调用可能依赖的上游，避免要求用户提前定义完整的协作拓扑。

**第四，拓扑提前感知，正文按需获取。**

轻量的关系信息可以提前同步和缓存，大规模的会话内容则在真正需要时获取。

**第五，尽可能复用消费端 Harness 的上下文管理能力。**

将原始会话作为可以检索的外部材料，让最了解当前任务的执行者决定需要读取哪些内容。

Bard 的工程实践和实验结果表明，这些原则能够在多种协作形态和不同 Harness 之间实现有效的上下文发现与工作接续。

从更一般的角度来看，一个 Agent 完成任务所需的信息，远远多于它在某一次模型调用中真正需要处理的信息。

代码库如此，知识库如此，其他 Agent 的执行历史也是如此。

上下文管理的核心，在于让 Agent 在需要的时候，能够找到正确的信息，并以合适的成本将其中必要的部分带入当前的判断。

## 参考资料

- [Leslie Lamport. Time, Clocks, and the Ordering of Events in a Distributed System. 1978.](https://doi.org/10.1145/359545.359563)
- [W3C. Trace Context.](https://www.w3.org/TR/trace-context/)
- [OpenTelemetry. Context Propagation.](https://opentelemetry.io/docs/concepts/context-propagation/)
- [Anthropic. Effective Context Engineering for AI Agents.](https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents)
- [LangChain. Multi-Agent Subagents.](https://docs.langchain.com/oss/python/langchain/multi-agent/subagents)
- [OpenAI. Codex CLI Features.](https://developers.openai.com/codex/cli/features/)
- [Anthropic. How Claude Code Works.](https://code.claude.com/docs/en/how-claude-code-works)

## 工程与实验

- [Bard 开源工程](https://github.com/jobop/bard)
- [11 种协作拓扑实验样例](https://github.com/jobop/bard/tree/e7599174d771c3f3c27899185e55ce32ac5d3cb5/samples)
- [真实模型端到端测试](https://github.com/jobop/bard/tree/e7599174d771c3f3c27899185e55ce32ac5d3cb5/samples/full)
- [大规模 Session 实验](https://github.com/jobop/bard/blob/e7599174d771c3f3c27899185e55ce32ac5d3cb5/docs/07-large-sessions.md)
- [动态拓扑发现设计](https://github.com/jobop/bard/blob/e7599174d771c3f3c27899185e55ce32ac5d3cb5/docs/05-otel.md)

**项目仓库**　[https://github.com/jobop/bard](https://github.com/jobop/bard)
