# Identical call trees can have different upstreams

[Contents](README.md) · [简体中文](../zh/causality.md)

A asks B to inspect the gateway and then asks C to build the client. Both assignments come from A. Whether C should see B depends on when A received B’s result.

![B is a candidate only if A receives its result before assigning C on this path](assets/causality.png)

*Figure 2. Events as observed by A, from left to right. B and C exchange no other messages or synchronization signals in either case.*

## Event order bounds the candidate set

Lamport’s happens-before relation starts with local order within one execution stream and the order from sending a message to receiving it. The relation is transitive. In the serial case, B sends a result, A receives it, A dispatches C and C accepts the task. These events form a continuous path.

In the parallel case, B may start earlier or even finish earlier on another machine. If A has yet to receive B’s result when dispatching C, this path gives C no basis to include B. A separate delivery of B’s evidence to C over a channel would provide another path.

## Organize history by invocation

Suppose A asks B for a review after C delivers. B may reuse the original session. C’s implementation existed for the review but was absent during B’s first inspection. A permanent edge between sessions would leak evidence from the second round into the first.

Event order also limits historical reconstruction. If B returns a result at entry 20 of an append-only log and then adds 10 entries, reproducing what C could see requires the earlier cutoff. A shared log may also contain concurrent writes that must be filtered by dependency.

Receipt means B could have influenced A’s later assignment. Whether A used the result remains unknown. C can decide whether the record matters to its task.

> With partial observations, a missing path leaves a relationship unconfirmed. Inferring edges from start times, registration order or a fixed delay confuses timing with causality.

---

[Send constraints early and retrieve details on demand](handoff.md) ← · → [Deliver the result and defer the choice of details](context-cost.md)
