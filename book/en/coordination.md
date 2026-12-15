# 2. Central coordination allows direct access to evidence

[Contents](README.md) · [简体中文](../zh/coordination.md)

Consider a typical coordinator–worker system.

Lead agent A manages a software development project.

The other agents divide the work as follows.

- B analyzes requirements.
- C designs the system.
- D implements the code.
- E tests and verifies the result.

A conventional context handoff often follows this path.

![Results relayed through the lead agent](assets/f07-relay.svg)

Each agent returns its result to A after completing its task.

A interprets and organizes the results, then passes relevant information to the next agent.

This arrangement gives A two responsibilities.

First, A schedules the work of the entire project.

Second, A interprets, filters and relays all the context.

As more agents participate, the lead must process a growing volume of details that belong to other workers.

For example, the testing agent might encounter an anomaly and need the precise wording of a rule in the original requirements.

If all information flows through the lead, the tester may have to ask the lead, who searches its own context and, if necessary, asks the requirements agent again.

The path can be shorter.

![Central assignments and direct access to evidence](assets/f08-direct-evidence.svg)

The lead still decides how to split the task, who should do the work and whether the final result meets the requirements.

Authorized workers can read the original records produced by other agents directly.

This leads to an important design principle.

**Design the path for assignments and the path for evidence separately.**

A centralized control architecture can work with distributed context retrieval.

---

[← 1. Four dimensions of multi-agent collaboration](architecture.md)　·　[3. Separating instructions from data →](handoff.md)
