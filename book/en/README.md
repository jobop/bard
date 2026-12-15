# Context Management for Multi-Agent Systems

[简体中文](../zh/README.md) · [PDF](https://github.com/jobop/bard/blob/main/docs/editions/bard-en-v3.pdf) · [HTML](https://github.com/jobop/bard/raw/refs/heads/main/docs/editions/bard-en-v3.html)

**Finding evidence on demand under centralized coordination**

**Abstract.** Splitting work among agents scatters the evidence behind their decisions across sessions. We propose separating collaboration instructions from session data. The coordinator sends goals, active constraints and open questions. Each recipient uses the current invocation to locate potential sources and chooses what to read within its own context budget. Bard reconstructs these relationships from runtime events and retrieves session data over a separate path. We examine omissions in handoffs, concurrent assignments and retrieval from large files.

## An interrupted session exposed a gap in summaries

On one machine, Codex ran out of quota halfway through a task. With permission to read the session, Claude Code could check the record against changes in the workspace and continue. We observed the reverse as well. An interruption can leave the first tool no time to write a handoff, yet the next tool can still recover the reasoning behind a decision.

This observation comes from everyday use. The tools had no native integration, and we ran no controlled comparison. Two conditions mattered. The earlier record remained readable, and the workspace provided an independent way to check it.

An agent performs the work. Its harness assembles model inputs, invokes tools and manages sessions. A session is the persistent record of an interaction. Only some of that record enters the model’s context window on any given turn.

Consider an order client. An upstream agent has confirmed that some gateway failures permit retries and has listed several status codes. Only when the implementer reaches the 503 branch does a missing distinction become apparent. Does 503 signal a temporary outage or a suspended merchant? The two interpretations lead to different code.

The person writing a summary can rarely anticipate every later decision. A retrievable record lets the next agent answer one narrow question while keeping the rest of the history outside its window.

## Theory

- [02 · Central coordination allows direct access to evidence](architecture.md)
- [03 · Send constraints early and retrieve details on demand](handoff.md)
- [04 · Identical call trees can have different upstreams](causality.md)
- [05 · Deliver the result and defer the choice of details](context-cost.md)

## Engineering

- [06 · A central directory can leave records at the source](directory.md)
- [07 · Bard can observe delegation outside the request path](discovery.md)
- [08 · Narrow the source list before choosing how much to read](retrieval.md)
- [09 · Recovery depends on the last verifiable record](recovery.md)

## Experiments and conclusions

- [10 · The source record recovered missing stop conditions](handoff-study.md)
- [11 · One discovery rule covered eleven collaboration patterns](topology-study.md)
- [12 · Pi searched five snapshots within its context budget](window-study.md)

**Project repository**  [https://github.com/jobop/bard](https://github.com/jobop/bard)
