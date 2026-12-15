# Bard · Multi-Agent 上下文管理设计思路

**[简体中文](zh/README.md)**　·　**[English](en/README.md)**

集中调度下，接手的 Agent 怎样找到上游遗漏的证据，又能避免把整份 Session 放进模型窗口？本文从订单重试规则讲起，介绍 Bard 如何利用运行时调用关系定位来源，并用交接、拓扑和大文件实验检验这套设计。

How can an agent recover missing evidence without loading entire sessions into its context window? Starting with a retry decision in an order client, this paper follows the design from causal ordering to the Bard implementation and three experiments.

| 阅读路径 · Reading path | 简体中文 | English |
| --- | --- | --- |
| 01 | [导论与目录](zh/README.md) | [Introduction and contents](en/README.md) |
| 02–05 | [理论](zh/architecture.md) | [Theory](en/architecture.md) |
| 06–09 | [工程实践](zh/directory.md) | [Engineering](en/directory.md) |
| 10–12 | [实验与结论](zh/handoff-study.md) | [Experiments and conclusions](en/handoff-study.md) |
| PDF | [中文 PDF](https://github.com/jobop/bard/blob/main/docs/editions/bard-zh-v3.pdf) | [English PDF](https://github.com/jobop/bard/blob/main/docs/editions/bard-en-v3.pdf) |

**项目仓库 · Repository**　[https://github.com/jobop/bard](https://github.com/jobop/bard)
