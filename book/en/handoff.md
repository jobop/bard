# 3. Separating instructions from data

[Contents](README.md) · [简体中文](../zh/handoff.md)

Information exchanged during collaboration serves different purposes.

| Content | Primary purpose |
| --- | --- |
| Goal | Specify the desired outcome. |
| Instruction | Define the scope and limits of action. |
| History | Record actions already taken. |
| Knowledge | Supply facts and background. |
| State | Describe current progress. |
| Decision | Preserve a choice and the evidence behind it. |
| Result | Report how the task turned out. |
| Artifact | Supply work products that others can use. |
| Reference | Locate source material. |

These kinds of information differ in how promptly and completely they must be delivered.

Some determine what the agent should do next.

Others help it decide how to do the work.

This distinction gives us two categories.

## 3.1 Instructions

Instructions govern action.

They answer questions such as these.

- Which agent should perform the task?
- What is the current goal?
- Which tasks must finish first?
- Which actions are permitted?
- Which actions are prohibited?
- Has control changed hands?

Together, these define collaboration relationships and execution constraints.

They must reach the relevant agents before those agents act.

## 3.2 Data

Data supports an agent’s judgments.

Examples include the following.

- A complete upstream session.
- Tool calls and their results.
- The course of requirements analysis.
- Interface documentation.
- Test records.
- Evidence behind previous decisions.
- Failed attempts.
- Code and other artifacts already produced.

Agents can retrieve these materials when needed.

Only a few lines in a record hundreds of thousands of characters long may matter to the current task.

## 3.3 Delivery strategies depend on the information

Suppose an agent discovers that retrying an order request under certain conditions can charge a customer twice.

Every affected worker should receive this restriction proactively.

The full logs, tests and discussions that led to the discovery can stay where they are, available for later consultation.

A handoff should prioritize the following.

- Confirmed conclusions.
- Constraints that still apply.
- Unresolved questions.
- References that locate the original evidence.

The recipient can explore the rest as needed.

**Collaboration relationships are instructions. Sessions are data.**

This separation lets agents keep their existing scheduling mechanisms. The context management system can focus on discovering, accessing and using data.

There is an important security boundary here.

Instructions recorded in a historical session establish what happened at the time. A successor must still consult the current task and authorization to decide whether it may act on them.

---

[← 2. Central coordination allows direct access to evidence](coordination.md)　·　[4. Identical call trees can have different causal upstreams →](causality.md)
