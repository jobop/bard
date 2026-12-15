# A central directory can leave records at the source

[Contents](README.md) · [简体中文](../zh/directory.md)

Each agent keeps its native session. Bard maintains discoverable relationships and retrieval locations. The scheduler continues to decide who acts next.

![The server holds metadata. Daemons transfer snapshots directly or through a separate archive.](assets/architecture.png)

*Figure 3. Dashed lines carry directory information. Solid lines show the flow of snapshots. Consumers initiate reads. An archive can preserve records before a source exits.*

## One piece of work can span many sessions

A topic groups related work. A session records execution history. An invocation describes how a particular session participated on one occasion. Several activities may run concurrently within one topic. Recommending every session in the group would expose the recipient to unrelated work.

## Three interfaces answer different questions

| Interface | Question | Bard’s approach |
| --- | --- | --- |
| Registration and discovery | Who participated in this invocation? | Register sessions, harnesses and call evidence. Return candidate upstreams. |
| Publication and retrieval | Where is the original record? | Contact the source or archive and verify version and integrity. |
| Agent interaction | How can an agent use the record? | The CLI returns a file path. A skill guides the search. |

On one machine, a daemon can embed the directory and serve clients over a private local interface. Across machines, a server collects metadata. Session data travels directly from a source or archive, so the consumer needs a route to it. A reachable directory alone cannot guarantee a successful read.

---

[Deliver the result and defer the choice of details](context-cost.md) ← · → [Bard can observe delegation outside the request path](discovery.md)
