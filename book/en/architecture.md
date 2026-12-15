# Central coordination allows direct access to evidence

[Contents](README.md) · [简体中文](../zh/architecture.md)

One agent can choose who builds the order client while letting that implementer read the gateway owner’s original notes. Decision authority stays with the coordinator. Evidence can travel a shorter route.

## Four independent design choices

A star topology, a message queue and a summary can all be part of the same system. Each answers a different design question.

| Dimension | Design question | Order client example |
| --- | --- | --- |
| Architecture | Who can communicate, who decides and in what order does work proceed? | A lead assigns parallel work and decides after results arrive. |
| Communication | How does information travel? | A tool dispatches work. References locate records. |
| Content | What does the recipient receive? | Retry decisions, conditions and the original contract. |
| Context management | When should agents inherit, sync, search, compress or invalidate context? | Read the relevant clause and check it again after a change. |

## Topology describes possible paths

![Chain, star, tree, mesh, publish/subscribe and shared space](assets/topologies.png)

*Figure 1. Six patterns of reachability. A line alone tells us little about final decision authority.*

A chain can lose details at every retelling. Stars and trees simplify coordination but can force evidence to queue at a central node. A mesh shortens paths while leaving recipients to filter messages. Publish/subscribe narrows distribution. A shared space lets readers arrive after writers leave.

A star can dispatch sequentially or in parallel. Its hub can keep control or hand it over. A swarm describes dynamic handoffs, while debate describes how participants form and adjudicate views. Both can run over several topologies.

> Draw the paths of assignments and evidence separately. The first reveals who must decide. The second shows what can reach the implementer directly.

---

[Context Management for Multi-Agent Systems](README.md) ← · → [Send constraints early and retrieve details on demand](handoff.md)
