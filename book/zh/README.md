# Multi-Agent 上下文管理设计思路

[English](../en/README.md) · [PDF](https://github.com/jobop/bard/blob/main/docs/editions/bard-zh-v4.pdf) · [HTML](https://github.com/jobop/bard/raw/refs/heads/main/docs/editions/bard-zh-v4.html)

**集中调度下的证据发现与按需回读**

## 摘要

多智能体系统将工作分配给不同的执行者，同时也将完成任务所需的知识、决策依据和执行历史分散在不同的会话中。随着协作规模扩大，如何在保持各个 Agent 独立性的同时，实现上下文的有效传递，成为影响系统运行质量的重要问题。

本文从协作架构、通信实现、传递内容和上下文管理四个维度分析这一问题，提出将协作指令与会话数据分离的设计思路。通过运行时发现协作关系，让各个 Agent 独立维护原生会话，由消费方根据当前任务按需获取上游证据，并复用自身 Harness 的上下文管理能力。

基于这一思路，本文设计并实现了 Bard 原型系统，通过多种协作拓扑、跨 Harness 接续及大上下文读取实验，验证该方案的可行性，并讨论其适用范围与局限性。

**关键词**　Multi-Agent、上下文管理、Session、Happens-Before、OpenTelemetry、Harness

## 引言

在同一台机器上同时使用 Codex 和 Claude Code 时，有一个很有意思的现象。

当 Codex 执行任务到一半，模型额度耗尽，可以让 Claude Code 在获得授权后找到 Codex 刚才的 Session，读取之前的工作记录，对照当前工作区的状态，继续完成剩余任务。

反过来也一样。

在实际使用中，这种方式往往能够比较顺利地完成工作接续。

值得注意的是，Codex 停止工作时，甚至可能没有来得及生成任何交接摘要。

接手方仅凭之前的原始记录，以及工作区中已经发生的变化，就有机会恢复任务背景、理解此前的判断，并继续工作。

这是日常使用中的经验观察。两款工具本身没有原生互通能力，这种接续方式也尚未经过严格的对照实验。

但它引出了一个值得研究的问题。

如果两个原本相互独立的 Agent，仅仅通过读取彼此的 Session 就能够完成工作接续，那么在一个经过专门设计的 Multi-Agent 系统中，是否可以利用这种能力重新设计上下文的传递方式？

传统的 Multi-Agent 协作通常要求上游 Agent 在完成任务后，对自己的工作进行总结，将必要的信息传递给下游 Agent。

这种方式符合人类组织中的协作习惯。

然而，LLM 与人类之间存在一个重要差异。Agent 的工作过程通常已经被运行环境记录下来，其中包含用户要求、推理过程中形成的判断、工具调用、执行结果以及生成的产物。

这些信息本身就构成了一份可以再次利用的上下文。

如果原始记录已经存在，并且能够被下游 Agent 安全地访问，那么上下文管理的重点就可以从如何让上游完整地转述历史，转向如何让下游有效地发现和利用历史。

本文将执行任务的智能体称为 Agent，将负责组织模型输入、管理工具调用和维护会话的运行环境称为 Harness，将一次会话留下的执行记录称为 Session。

## 第一部分　理论基础

- [1. Multi-Agent 协作需要从四个维度理解](architecture.md)
- [2. 集中调度不必集中转述证据](coordination.md)
- [3. 指令与数据分离](handoff.md)
- [4. 调用树相同，因果上游可以不同](causality.md)
- [5. 上下文的价值取决于它对下游判断的影响](context-cost.md)
- [6. 独立会话的意义在于隔离探索过程](isolation.md)
- [7. 尽可能复用消费端 Harness 的上下文管理能力](harness.md)

## 第二部分　工程实践

- [8. Bard 的整体设计](directory.md)
- [9. 通过运行时调用链发现协作关系](discovery.md)
- [10. 拓扑提前感知，正文按需获取](transfer.md)
- [11. 将 Session 作为外部材料交给 Agent](retrieval.md)
- [12. 临时沙箱环境下的 Session 留存](recovery.md)
- [13. 服务端高可用与本地自治](availability.md)

## 第三部分　实验与验证

- [14. 实验一：摘要交接与原始会话回读](handoff-study.md)
- [15. 实验二：不同协作拓扑下的上下文发现](topology-study.md)
- [16. 实验三：大规模 Session 对下游上下文窗口的影响](window-study.md)
- [17. 跨 Harness 协作验证](cross-harness.md)
- [18. 局限性与后续研究](limitations.md)
- [结论](conclusion.md)

**项目仓库**　[https://github.com/jobop/bard](https://github.com/jobop/bard)
