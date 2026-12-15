# Summary

* [Bard · 简体中文 / English](README.md)

## 简体中文

* [Multi-Agent 上下文管理设计思路](zh/README.md)

## 简体中文 · 第一部分　理论基础

* [1. Multi-Agent 协作需要从四个维度理解](zh/architecture.md)
* [2. 集中调度不必集中转述证据](zh/coordination.md)
* [3. 指令与数据分离](zh/handoff.md)
* [4. 调用树相同，因果上游可以不同](zh/causality.md)
* [5. 上下文的价值取决于它对下游判断的影响](zh/context-cost.md)
* [6. 独立会话的意义在于隔离探索过程](zh/isolation.md)
* [7. 尽可能复用消费端 Harness 的上下文管理能力](zh/harness.md)

## 简体中文 · 第二部分　工程实践

* [8. Bard 的整体设计](zh/directory.md)
* [9. 通过运行时调用链发现协作关系](zh/discovery.md)
* [10. 拓扑提前感知，正文按需获取](zh/transfer.md)
* [11. 将 Session 作为外部材料交给 Agent](zh/retrieval.md)
* [12. 临时沙箱环境下的 Session 留存](zh/recovery.md)
* [13. 服务端高可用与本地自治](zh/availability.md)

## 简体中文 · 第三部分　实验与验证

* [14. 实验一：摘要交接与原始会话回读](zh/handoff-study.md)
* [15. 实验二：不同协作拓扑下的上下文发现](zh/topology-study.md)
* [16. 实验三：大规模 Session 对下游上下文窗口的影响](zh/window-study.md)
* [17. 跨 Harness 协作验证](zh/cross-harness.md)
* [18. 局限性与后续研究](zh/limitations.md)
* [结论](zh/conclusion.md)

## English

* [Context Management for Multi-Agent Systems](en/README.md)

## English · Part I · Theoretical foundations

* [1. Four dimensions of multi-agent collaboration](en/architecture.md)
* [2. Central coordination allows direct access to evidence](en/coordination.md)
* [3. Separating instructions from data](en/handoff.md)
* [4. Identical call trees can have different causal upstreams](en/causality.md)
* [5. Context is valuable when it changes a downstream judgment](en/context-cost.md)
* [6. Independent sessions isolate exploration](en/isolation.md)
* [7. Reuse the receiving harness’s context management capabilities](en/harness.md)

## English · Part II · Engineering practice

* [8. Bard’s overall design](en/directory.md)
* [9. Discovering collaboration through runtime traces](en/discovery.md)
* [10. Discover topology early and retrieve content on demand](en/transfer.md)
* [11. Giving agents sessions as external material](en/retrieval.md)
* [12. Preserving sessions from temporary sandboxes](en/recovery.md)
* [13. Server availability and local autonomy](en/availability.md)

## English · Part III · Experiments and validation

* [14. Experiment 1 — Summary handoffs and original session retrieval](en/handoff-study.md)
* [15. Experiment 2 — Context discovery across collaboration topologies](en/topology-study.md)
* [16. Experiment 3 — Large sessions and the downstream context window](en/window-study.md)
* [17. Collaboration across harnesses](en/cross-harness.md)
* [18. Limitations and future research](en/limitations.md)
* [Conclusion](en/conclusion.md)
