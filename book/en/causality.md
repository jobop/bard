# 4. Identical call trees can have different causal upstreams

[Contents](README.md) · [简体中文](../zh/causality.md)

Consider the following relationship.

![Two branches of a single call tree](assets/f09-call-tree.svg)

A creates and calls both B and C.

The diagram alone cannot tell us whether C should read B’s session.

We also need the order of execution.

## 4.1 Sequential delegation

![Sequential delegation after B returns a result](assets/f10-serial.svg)

A first calls B.

B completes the task and returns its result to A.

After A receives the result, A calls C.

B’s result has now had an opportunity to influence A’s assignment to C.

Even if B and C have never communicated directly, C may need B’s work record.

A and B are therefore both candidate upstreams for C.

## 4.2 Parallel delegation

![Parallel delegation before B returns a result](assets/f11-parallel.svg)

A calls B and C separately.

At the time A calls C, B’s result has yet to reach A.

B starting earlier than C is insufficient evidence that B is upstream of C.

In the absence of another information path, A is C’s only direct candidate upstream.

## 4.3 Happens-Before

The happens-before relation from distributed systems helps describe this problem.

In 1978, Leslie Lamport proposed a way to describe the ordering of distributed events.

We write

> a → b

to mean that event a happens before event b.

The basic rules are as follows.

- Events in one execution stream have a local order.
- Sending a message precedes its corresponding receipt.
- The relation is transitive.

If

> a → b and b → c

then

> a → c

Apply this relation to collaboration among agents.

![Causal order from B’s result to C’s assignment](assets/f12-happens-before.svg)

The event in which B returns its result belongs to the causal history of C receiving its task.

C can therefore treat B’s session as a candidate source of context.

The system need not decide whether A actually adopted B’s conclusion.

C can judge its relevance to the current task.

## 4.4 The same session can have different upstreams

Suppose A later calls B again.

![Two invocations of the same session](assets/f13-reinvocation.svg)

On B’s first invocation, C has yet to run.

By B’s second invocation, C has completed its task and returned a result.

Both calls use the same session for B, but their causal histories differ.

A static graph of session relationships could mistakenly bring information from the second round into the first.

A working system therefore needs to distinguish three concepts.

- Agent identity.
- Session identity.
- A particular invocation of a session.

The current invocation should be the unit of observation for context discovery.

## 4.5 Causality and historical versions

Causality also places a time boundary on session content.

Suppose B returns a result after writing entry 20 and later adds another 10 entries.

To reconstruct the evidence available when C accepted the assignment, C would strictly need the historical state at entry 20.

Reading the latest 30 entries could introduce information produced later.

Content versions and causality therefore address different questions.

A content hash can identify changes in the material. Causality limits which material could have been available to a particular execution at the time.

Applications that require exact historical reconstruction also need a handoff snapshot or a recorded boundary.

---

[← 3. Separating instructions from data](handoff.md)　·　[5. Context is valuable when it changes a downstream judgment →](context-cost.md)
