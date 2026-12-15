# Send constraints early and retrieve details on demand

[Contents](README.md) · [简体中文](../zh/handoff.md)

The upstream agent knows what it has confirmed. The recipient knows which facts the next decision still requires. A handoff should preserve both judgments.

Assignments, transfers of control and stop requests are instructions. A session stores data, including earlier instructions, tool results and decisions that someone has since withdrawn. An old command establishes what was requested at the time. Current authorization determines whether it can run now.

## A handoff depends on the responsibility being transferred

| Material | Distinctions to preserve | Delivery |
| --- | --- | --- |
| Goals and instructions | Overall goal, local acceptance criteria, prohibitions and advice | Confirm before acting. |
| State and decisions | Known state, open issues, rationale and expiry conditions | Send with the task and notify on change. |
| Results and artifacts | Verified findings, generated files and dependency versions | Send conclusions and locations. |
| History and knowledge | Actions taken, failed attempts, facts and hypotheses | Search for missing details. |
| References | Source, version and validity period | Send with conclusions and verify on read. |

When a lead delegates one component, the implementer needs its interface and acceptance criteria. The lead retains the larger goal. A successor who takes control also inherits commitments to the user, ongoing operations and the job of reassessing earlier decisions.

## The cost of omission determines urgency

If a suspended merchant must never be retried, send that rule with the assignment. A reference can suffice for the full gateway log. If the merchant changes the rule mid-task, affected agents must check it before their next submission. An update in the shared directory alone may leave the old rule in effect.

A message reaching a harness, a file entering a cache and a passage reaching the model are separate events. The scheduler or runtime must check mandatory conditions before action. A chance to read a notification offers a weaker guarantee.

> A usable handoff carries confirmed findings, active constraints, open questions and references back to the relevant versions of the evidence.

---

[Central coordination allows direct access to evidence](architecture.md) ← · → [Identical call trees can have different upstreams](causality.md)
