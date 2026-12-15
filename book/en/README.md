# Context Management for Multi-Agent Systems

[简体中文](../zh/README.md) · [PDF](https://github.com/jobop/bard/blob/main/docs/editions/bard-en-v4.pdf) · [HTML](https://github.com/jobop/bard/raw/refs/heads/main/docs/editions/bard-en-v4.html)

**Finding and revisiting evidence on demand under centralized coordination**

## Abstract

Multi-agent systems distribute work across agents. They also scatter the knowledge, evidence behind decisions and execution history needed to complete that work across sessions. As collaboration grows, the ability to transfer context effectively while preserving each agent’s independence becomes an important factor in the quality of the system’s work.

This paper examines four dimensions of the problem, covering collaboration architecture, communication mechanisms, the content exchanged and context management. We propose separating collaboration instructions from session data. Each agent maintains its native session. Runtime discovery identifies collaboration relationships so recipients can retrieve upstream evidence for their current tasks and use the context management capabilities of their own harnesses.

We designed and implemented Bard, a prototype based on these principles. We examine its feasibility across collaboration topologies, handoffs between harnesses and retrieval from large sessions, and discuss where the approach applies and where its limits lie.

**Keywords**　Multi-Agent, context management, Session, Happens-Before, OpenTelemetry, Harness

## Introduction

Something interesting happens when using Codex and Claude Code on the same machine.

Suppose Codex runs out of model quota halfway through a task. With permission, Claude Code can locate the session Codex just used, read the work record, compare it with the current workspace and continue the remaining work.

The reverse works too.

In everyday use, the transition often goes quite smoothly.

What makes this interesting is that Codex may have stopped before it had a chance to write any handoff summary.

With the original record and the changes already present in the workspace, the successor has a chance to reconstruct the background, understand earlier judgments and carry on.

This is an observation from everyday use. The tools have no native interoperability, and we have yet to run a rigorous controlled comparison of this form of handoff.

It raises a research question.

If two otherwise independent agents can take over each other’s work simply by reading each other’s sessions, could a purpose-built multi-agent system use that capability to redesign how context travels?

In conventional multi-agent collaboration, an upstream agent typically summarizes its work on completion and passes the necessary information downstream.

This resembles familiar practice in human organizations.

There is, however, an important difference between LLMs and people. An agent’s runtime usually already records its work, including user requirements, judgments made during reasoning, tool calls, execution results and generated artifacts.

Together, these records form a reusable body of context.

If the original records already exist and downstream agents can access them safely, the focus of context management can shift from helping upstream agents retell the entire history to helping downstream agents discover and use that history effectively.

In this paper, an *agent* performs a task. A *harness* assembles model input, manages tool calls and maintains sessions. A *session* is the execution record left by an interaction.

## Part I · Theoretical foundations

- [1. Four dimensions of multi-agent collaboration](architecture.md)
- [2. Central coordination allows direct access to evidence](coordination.md)
- [3. Separating instructions from data](handoff.md)
- [4. Identical call trees can have different causal upstreams](causality.md)
- [5. Context is valuable when it changes a downstream judgment](context-cost.md)
- [6. Independent sessions isolate exploration](isolation.md)
- [7. Reuse the receiving harness’s context management capabilities](harness.md)

## Part II · Engineering practice

- [8. Bard’s overall design](directory.md)
- [9. Discovering collaboration through runtime traces](discovery.md)
- [10. Discover topology early and retrieve content on demand](transfer.md)
- [11. Giving agents sessions as external material](retrieval.md)
- [12. Preserving sessions from temporary sandboxes](recovery.md)
- [13. Server availability and local autonomy](availability.md)

## Part III · Experiments and validation

- [14. Experiment 1 — Summary handoffs and original session retrieval](handoff-study.md)
- [15. Experiment 2 — Context discovery across collaboration topologies](topology-study.md)
- [16. Experiment 3 — Large sessions and the downstream context window](window-study.md)
- [17. Collaboration across harnesses](cross-harness.md)
- [18. Limitations and future research](limitations.md)
- [Conclusion](conclusion.md)

**Project repository**　[https://github.com/jobop/bard](https://github.com/jobop/bard)
