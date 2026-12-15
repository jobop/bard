# Deliver the result and defer the choice of details

[Contents](README.md) · [简体中文](../zh/context-cost.md)

At completion, an upstream agent knows which conclusions hold and which constraints apply. The value of a particular debugging trace often emerges only when a recipient encounters a specific problem.

## 5.1 Evaluate new material against the task and prior knowledge

A gateway owner studies individual failures, an implementer needs retry limits and a reviewer compares the contract with tests. They can share confirmed rules and keep their investigations separate. When everyone repeatedly reads the same history and edits the same state, one session may be simpler.

Let T be the task, K the context already available, M the candidate material and Q expected task quality. The marginal value of M depends on how much it can change the current decision.

`ΔQ(M | T, K) = Q(T, K ∪ M) − Q(T, K)`

Compare ΔQ − λC − μD within the bounds of authorization, hard constraints and window size.

C captures end-to-end cost and D additional delay. The weights λ and μ reflect business priorities. This expression helps compare designs. Predicting the gain from each passage at runtime is difficult.

## 5.2 The timing of compression affects total cost

A handoff should convey conclusions, active constraints, open questions and evidence references. Producing a universal summary of the entire session requires anticipating every recipient’s future problems. Each recipient would still have to filter the summary for its own task.

Bard defers that selection until a concrete question arises. Tell the implementer immediately that suspended merchants must never be retried. When the meaning of 503 becomes relevant, the implementer can use its own harness to search by status code, trim the result and compact context as needed.

If several agents repeatedly look up the same rule, extract it once and keep the source reference. The provider must still filter or redact anything it cannot share.

> Deferring selection can recover omitted evidence and avoid generating a generic handoff summary. Whether total cost falls depends on inference at both ends, storage, transfer, search and rework.

---

[Identical call trees can have different upstreams](causality.md) ← · → [A central directory can leave records at the source](directory.md)
