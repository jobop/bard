# 5. Context is valuable when it changes a downstream judgment

[Contents](README.md) · [简体中文](../zh/context-cost.md)

Token usage is a common metric for context management.

Compressing a session of 100,000 tokens into 2,000 tokens, for example, gives a high compression ratio.

That ratio leaves a more important question unanswered.

Does the compressed material suffice for the downstream task?

Suppose the original session contains a critical interface constraint.

The rule takes only a few dozen tokens to express.

If the summary omits it, retaining a great deal of other information may still leave the entire task incorrect.

Conversely, when the recipient already knows most of the background, a short passage from the original record can have immense value.

## 5.1 The marginal value of context

Let the following symbols describe the decision.

- T denotes the current task.
- K denotes context the recipient already has.
- M denotes new candidate material.
- Q denotes expected task quality.

We can express the value of the new material as

> ΔQ(M ∣ T,K) = Q(T,K ∪ M) − Q(T,K)

The same material can have very different values for different agents, tasks and stages of execution.

Now consider the costs of acquiring and using context.

Let C(M) be the end-to-end cost and D(M) the additional delay.

Subject to permissions, mandatory constraints and the context window budget, the selection objective can be written as

> max<sub>M</sub> [ΔQ(M ∣ T,K) − λ C(M) − μ D(M)]

The weights depend on the system’s requirements for quality, cost and latency.

This expression provides a framework for evaluating designs. In practice, it is rarely possible to predict each source’s contribution to quality accurately at runtime.

## 5.2 Costs span both sides of a handoff

A handoff can involve several costs.

- Upstream inference to generate a summary.
- Interpretation and retelling by intermediate nodes.
- Session storage and network transfer.
- Downstream retrieval of original material.
- Downstream inference to interpret the material again.
- Rework caused by omissions.

At completion, the upstream agent already knows which conclusions hold, which constraints remain active and which questions are unresolved. It should deliver these with the assignment and include references to the original evidence.

Asking the upstream agent to compress its entire session into a universal summary requires it to predict which details might matter later. Recipients still need to filter that summary for their own tasks.

Bard defers this selection until a concrete question arises.

For example, if retries are prohibited when a merchant suspends service, tell the implementer immediately. When the implementer needs to establish whether 503 means a suspension, it can use its own harness to search the original contract by status code and compact the relevant context.

If several recipients all need exactly the same information, it may be cheaper for the upstream agent to distill it once.

Evaluating context management therefore requires considering quality, total cost and elapsed time for the entire task.

---

[← 4. Identical call trees can have different causal upstreams](causality.md)　·　[6. Independent sessions isolate exploration →](isolation.md)
