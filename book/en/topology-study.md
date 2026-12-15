# 15. Experiment 2 — Context discovery across collaboration topologies

[Contents](README.md) · [简体中文](../zh/topology-study.md)

## 15.1 Objective

We tested whether Bard could identify the correct upstream relationships from collaboration events at runtime without a preconfigured session topology.

We focused on five questions.

- Do concurrent assignments create spurious upstream relationships?
- Can a sequential assignment discover a completed predecessor?
- Can repeated activations of one session be distinguished?
- Do cycles and meshes trigger duplicate expansion?
- Can relationships and original records be recovered after the source disappears?

## 15.2 Design

Two daemons, one directory and a separate archive ran on a single Linux host.

All scenarios shared one topic to expose interference between unrelated tasks.

The Pi SDK created separate native upstream sessions. A live model called approval tools that triggered the corresponding business steps.

Each scenario used a separate Pi process for its final agent.

The model was deepseek-ai/DeepSeek-V4.1-Flash served by SiliconFlow.

The experiment assigned random approval codes to different roles.

Final agents knew only which roles’ approvals they needed. They received no codes, session IDs or specific search commands.

The checks covered actual model tool calls, discovered upstream and downstream relationships, the contents of files read and the final answers.

## 15.3 Results

| Pattern | Upstream approvals | Calls checked | Result |
| --- | --- | --- | --- |
| Chain | 3 | 3 | Pass |
| Sequential | 2 | 2 | Pass |
| Star | 3 | 3 | Pass |
| Tree | 5 | 5 | Pass |
| Branch and join | 4 | 4 | Pass |
| Feedback loop | 4 | 4 | Pass |
| Swarm handoff | 4 | 4 | Pass |
| Mesh | 4 | 3 | Pass |
| Publish/subscribe | 3 | 1 | Pass |
| Blackboard | 2 | 1 | Pass |
| Debate and adjudication | 4 | 4 | Pass |
| Total | 38 | 34 | 11/11 |

Approvals count actual execution rounds.

Checked calls include only invocations with upstreams. Root sessions are excluded from this column.

All 11 final agents obtained the required random approval codes.

## 15.4 Key observations

### Concurrent assignments

In the star topology, the central agent dispatched several parallel tasks in succession.

Some started earlier than others. Until their results had been received, subsequent tasks did not identify those parallel branches as upstreams.

### Branch and join

Cost analysis and risk analysis ran in parallel.

When only the risk result had arrived, the preview agent discovered just the risk branch and its delegator.

Once both results arrived, the final delivery agent discovered both branches.

The outstanding preview result stayed out of the final delivery agent’s upstream list.

### Feedback loop

The same author agent ran two rounds using a single native session.

The first round had no review result.

The second could discover the reviewer’s earlier work record.

### Swarm handoff

A triage agent selected a business branch based on a random ticket.

In this run, it selected billing.

After specialist handling, audit and return of control, the final agent recovered the triage record and the approval evidence from billing.

### Mesh collaboration

Several agents formed a cycle of references.

Discovery used the current invocation and sources actually delivered. Each repeated source appeared once, without recursively expanding the entire network.

## 15.5 Archive recovery

After the online checks, the relevant sessions were uploaded to the separate archive.

Both daemons and the directory were stopped. The in-memory archive stayed running.

The directory and both daemons restarted with empty local caches and no bindings to the original session files.

The same 34 calls were checked again.

| Check | Result |
| --- | --- |
| Online call relationships | 34/34 |
| Call relationships after archive recovery | 34/34 |
| Byte comparison of readable snapshots with their sources | Pass |
| Deduplication of repeated sources | Pass |
| Denial of access to sessions lacking read permission | Pass |
| Detection of ambiguity across invocations | Pass |

## 15.6 Findings

With the necessary call events and source identifiers available, one runtime discovery mechanism worked across the tested forms of collaboration.

The system required no separate predefined session topology for each architecture.

The example tools implemented the business workflows. The model performed approvals and made some routing decisions. Publish/subscribe and the shared space used a local event bus and files.

These results establish feasibility along the tested paths. They leave open whether arbitrary external relationships can be recognized without adapters and source information.

---

[← 14. Experiment 1 — Summary handoffs and original session retrieval](handoff-study.md)　·　[16. Experiment 3 — Large sessions and the downstream context window →](window-study.md)
