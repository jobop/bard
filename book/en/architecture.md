# 1. Four dimensions of multi-agent collaboration

[Contents](README.md) · [简体中文](../zh/architecture.md)

Before discussing context management, it helps to distinguish several concepts that are easy to conflate.

For example, coordinator–worker architectures, message queues, context summaries and shared memory often appear in the same discussion.

They address questions at different levels.

| Dimension | Central question |
| --- | --- |
| Collaboration architecture | Who decides, who executes and how do agents work together? |
| Communication mechanism | How does information travel? |
| Content | What information do agents need to exchange? |
| Context management | How is information inherited, filtered, compressed, retrieved and invalidated? |

Designers can choose each dimension independently and combine the choices freely.

A centrally coordinated system might dispatch work through a message queue, use shared storage for source material and assemble model context through on-demand retrieval.

Each dimension deserves separate consideration when designing a multi-agent system.

## 1.1 Communication topology

A communication topology describes the paths along which information can travel between agents.

### Chain

![Chain](assets/f01-chain.svg)

Each agent receives the preceding agent’s result, processes it and passes the result downstream.

A chain fits work with clear stages, such as requirements analysis, design, coding and testing.

Its main drawback is the number of intermediaries.

If each node forwards only its own summary, agents farther downstream find it increasingly difficult to recover original information from the early stages.

### Star

![Star](assets/f02-star.svg)

A central agent distributes tasks, collects results and coordinates workers.

A star makes unified decisions easier. When every piece of context has to pass through the center for retelling, the central agent can become a bottleneck.

### Tree

![Tree](assets/f03-tree.svg)

Tasks can be decomposed level by level, with each level responsible for its own subtasks.

As the tree deepens, repeated compression and transmission between levels can compound information loss.

### Mesh

![Mesh](assets/f04-mesh.svg)

Agents can exchange information directly.

Shorter paths bring new challenges in choosing sources, handling duplicates and controlling who can access what.

### Publish/subscribe

![Publish and subscribe](assets/f05-publish-subscribe.svg)

Publishers send information to specific topics. Subscribers receive it according to their needs.

This decouples producers from consumers.

### Blackboard

![Blackboard](assets/f06-blackboard.svg)

Multiple agents collaborate indirectly by reading and writing shared state.

The shared space can be a file, a knowledge base, a database or another persistent environment.

Participants can read and update information at different times. Tracing how a judgment emerged also requires preserving state changes and their origins.

## 1.2 Control

Topology describes only the possible paths of information.

The same topology can support quite different forms of control.

| Control model | Decision mechanism |
| --- | --- |
| Fixed workflow | A predefined process determines the next step. |
| Centralized coordination | A lead agent makes overall decisions. |
| Hierarchical coordination | Agents at each level make local decisions. |
| Peer collaboration | Multiple agents coordinate jointly. |
| Dynamic handoff | Decision authority moves between agents. |

For example, in a coordinator–worker system, A delegates a task to B.

B completes the task and returns the result to A, who decides what happens next.

In a swarm, A can hand the task to B together with authority over subsequent decisions.

B may call C or return control to A.

These forms of collaboration have very different context requirements.

A local delegation usually needs only the information required for the subtask. Transferring control also requires continuity across the whole task, including user goals, existing commitments, open issues and the current execution state.

## 1.3 Execution orchestration

Orchestration determines when tasks run and how dependencies form between them.

Common approaches include the following.

- Sequential execution
- Parallel execution
- Branching and joining
- Feedback loops
- Dynamic task planning
- Debate and adjudication among several participants

A single coordinator–worker architecture can use sequential work, parallel work and feedback loops together.

Even when the connections between agents remain unchanged, different execution orders can require entirely different context.

This distinction becomes particularly important for dynamic topology discovery.

---

[← Context Management for Multi-Agent Systems](README.md)　·　[2. Central coordination allows direct access to evidence →](coordination.md)
