# 6. Independent sessions isolate exploration

[Contents](README.md) · [简体中文](../zh/isolation.md)

If agents can read one another’s sessions, could they all just work in a single session?

In some cases, certainly.

A single session may be simpler when the task is small, participants need much the same history and successive steps depend heavily on one another.

As the task becomes more complex, the information workers need tends to diverge.

Consider a software development project.

| Agent | Primary concerns |
| --- | --- |
| Requirements analysis | User goals, business rules and boundary conditions |
| System design | Component relationships, technical constraints and extensibility |
| Backend development | Interface implementation, data structures and error handling |
| Frontend development | Interactions, interface contracts and state management |
| Testing | Acceptance criteria, failure paths and regression results |

These agents need to share some information, but much of the intermediate history each produces may have little direct value to others.

With a shared session, backend debugging records may keep occupying the context windows of frontend developers and testers.

Independent sessions let each agent explore within its own scope.

![Independent exploration and selective retrieval](assets/f14-isolation.svg)

Each branch can have its own context window, compression strategy and work history.

When a branch needs evidence from another, it can follow a reference.

This can reduce distraction from unrelated context and help each agent focus on its local task.

If every agent eventually has to reread every other agent’s entire history, the benefit of isolation diminishes.

The value of multiple agents depends on how independent the tasks are and how much the information needs of their workers overlap.

---

[← 5. Context is valuable when it changes a downstream judgment](context-cost.md)　·　[7. Reuse the receiving harness’s context management capabilities →](harness.md)
