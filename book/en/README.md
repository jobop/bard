# bard: A Method for Multi-Agent Context Management and Its Practical Implementation

[简体中文](../zh/README.md) · [PDF](https://github.com/jobop/bard/blob/main/docs/editions/bard-en-v9.pdf) · [HTML](https://github.com/jobop/bard/raw/refs/heads/main/docs/editions/bard-en-v9.html)

**Finding and revisiting evidence on demand under centralized coordination**

## Abstract

Multi-agent systems distribute work across agents. They also scatter the knowledge, evidence behind decisions and execution history needed to complete that work across sessions. As collaboration grows, the ability to transfer context effectively while preserving each agent’s independence becomes an important factor in the quality of the system’s work.

**We treat a handoff as an ongoing process.** The upstream agent passes on known conclusions and constraints. As new questions arise, the recipient can revisit the original evidence.

This paper examines four dimensions of the problem, covering collaboration architecture, communication mechanisms, the content exchanged and context management. We propose separating collaboration instructions from session data. Each agent maintains its native session. Runtime discovery identifies collaboration relationships so recipients can retrieve upstream evidence for their current tasks and use the context management capabilities of their own harnesses.

We built Bard and studied it in two experiments. In the first, product, development and QA used three harnesses to build a game over six turns. We checked which upstream records reached the model and measured how much upstream content each agent read on its return. The second tests whether Bard can identify the expected upstream sessions across different collaboration topologies.

**Keywords**　Multi-Agent, context management, Session, Happens-Before, OpenTelemetry, Harness

## Introduction

Something interesting happens when using Codex and Claude Code on the same machine.

Suppose Codex runs out of model quota halfway through a task. With permission, Claude Code can locate the session Codex just used, read the work record, compare it with the current workspace and continue the remaining work.

The reverse works too.

In everyday use, the transition often goes quite smoothly.

What makes this interesting is that Codex may have stopped before it had a chance to write any handoff summary.

With the original record and the changes already present in the workspace, the successor has a chance to reconstruct the background, understand earlier judgments and carry on.

This is an observation from everyday use. The tools have no native interoperability, and we have yet to run a rigorous controlled comparison of this form of handoff.

It raises a research question.

If two otherwise independent agents can take over each other’s work simply by reading each other’s sessions, could a purpose-built multi-agent system use that capability to redesign how context travels?

### Handoffs continue as the work unfolds

Some multi-agent systems have an upstream agent summarize its work when it finishes. The next agent then works from that summary. If the summary is the only record available, the design assumes that the author can already tell which details the recipient will need.

Consider two colleagues handing over a daily sales report. A spends an hour explaining data sources, the reporting schedule and common failures. The next day B encounters an order placed just before midnight and paid just after it. Which day gets the sale? B asks A and learns that the report uses the payment date. Later, a refund crosses a month boundary. This time they look up the original agreement with Finance.

**The meeting has ended, but the handoff continues.** As work proceeds, the recipient discovers gaps, asks questions or consults records, and uses the answers to make decisions.

A summary can omit a detail for at least two reasons.

First, the author may overestimate what the recipient knows. A has used the payment date for years and may assume that B knows the convention. In human communication, the curse of knowledge offers one possible explanation for this judgment (Camerer et al., 1989).

Second, the downstream use case may emerge later. If Finance subsequently asks B to reconcile the report with bank statements, the delay between payment and settlement may become critical. Even colleagues who understand the original task equally well may have little reason to anticipate that request.

We use the example as a design analogy. Our experiments did not test whether models exhibit the same cognitive bias. For agent systems, **the task and knowledge that guide selection at handoff can differ from those that determine relevance at the point of use**.

A harness often records user requirements, tool calls, results and artifacts. Preserving these records and their provenance under appropriate access controls lets the recipient revisit a question even after the upstream agent has stopped.

If the original records already exist and downstream agents can access them safely, the focus of context management can shift from helping upstream agents retell the entire history to helping downstream agents discover and use that history effectively.

In this paper, an *agent* performs a task. A *harness* assembles model input, manages tool calls and maintains sessions. A *session* is the execution record left by an interaction.

## Part I · Theoretical foundations

### 1. Four dimensions of multi-agent collaboration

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

#### 1.1 Communication topology

A communication topology describes the paths along which information can travel between agents.

##### Chain

![Chain](assets/f01-chain.svg)

Each agent receives the preceding agent’s result, processes it and passes the result downstream.

A chain fits work with clear stages, such as requirements analysis, design, coding and testing.

Its main drawback is the number of intermediaries.

If each node forwards only its own summary, agents farther downstream find it increasingly difficult to recover original information from the early stages.

##### Star

![Star](assets/f02-star.svg)

A central agent distributes tasks, collects results and coordinates workers.

A star makes unified decisions easier. When every piece of context has to pass through the center for retelling, the central agent can become a bottleneck.

##### Tree

![Tree](assets/f03-tree.svg)

Tasks can be decomposed level by level, with each level responsible for its own subtasks.

As the tree deepens, repeated compression and transmission between levels can compound information loss.

##### Mesh

![Mesh](assets/f04-mesh.svg)

Agents can exchange information directly.

Shorter paths bring new challenges in choosing sources, handling duplicates and controlling who can access what.

##### Publish/subscribe

![Publish and subscribe](assets/f05-publish-subscribe.svg)

Publishers send information to specific topics. Subscribers receive it according to their needs.

This decouples producers from consumers.

##### Blackboard

![Blackboard](assets/f06-blackboard.svg)

Multiple agents collaborate indirectly by reading and writing shared state.

The shared space can be a file, a knowledge base, a database or another persistent environment.

Participants can read and update information at different times. Tracing how a judgment emerged also requires preserving state changes and their origins.

#### 1.2 Control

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

#### 1.3 Execution orchestration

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

### 2. Central coordination allows direct access to evidence

Consider a typical coordinator–worker system.

Lead agent A manages a software development project.

The other agents divide the work as follows.

- B analyzes requirements.
- C designs the system.
- D implements the code.
- E tests and verifies the result.

A conventional context handoff often follows this path.

![Results relayed through the lead agent](assets/f07-relay.svg)

Each agent returns its result to A after completing its task.

A interprets and organizes the results, then passes relevant information to the next agent.

This arrangement gives A two responsibilities.

First, A schedules the work of the entire project.

Second, A interprets, filters and relays all the context.

As more agents participate, the lead must process a growing volume of details that belong to other workers.

For example, the testing agent might encounter an anomaly and need the precise wording of a rule in the original requirements.

If all information flows through the lead, the tester may have to ask the lead, who searches its own context and, if necessary, asks the requirements agent again.

The path can be shorter.

![Central assignments and direct access to evidence](assets/f08-direct-evidence.svg)

The lead still decides how to split the task, who should do the work and whether the final result meets the requirements.

Authorized workers can read the original records produced by other agents directly.

This leads to an important design principle.

**Design the path for assignments and the path for evidence separately.**

A centralized control architecture can work with distributed context retrieval.

### 3. Separating instructions from data

Information exchanged during collaboration serves different purposes.

| Content | Primary purpose |
| --- | --- |
| Goal | Specify the desired outcome. |
| Instruction | Define the scope and limits of action. |
| History | Record actions already taken. |
| Knowledge | Supply facts and background. |
| State | Describe current progress. |
| Decision | Preserve a choice and the evidence behind it. |
| Result | Report how the task turned out. |
| Artifact | Supply work products that others can use. |
| Reference | Locate source material. |

These kinds of information differ in how promptly and completely they must be delivered.

Some determine what the agent should do next.

Others help it decide how to do the work.

This distinction gives us two categories.

#### 3.1 Instructions

Instructions govern action.

They answer questions such as these.

- Which agent should perform the task?
- What is the current goal?
- Which tasks must finish first?
- Which actions are permitted?
- Which actions are prohibited?
- Has control changed hands?

Together, these define collaboration relationships and execution constraints.

They must reach the relevant agents before those agents act.

#### 3.2 Data

Data supports an agent’s judgments.

Examples include the following.

- A complete upstream session.
- Tool calls and their results.
- The course of requirements analysis.
- Interface documentation.
- Test records.
- Evidence behind previous decisions.
- Failed attempts.
- Code and other artifacts already produced.

Agents can retrieve these materials when needed.

Only a few lines in a record hundreds of thousands of characters long may matter to the current task.

#### 3.3 Delivery strategies depend on the information

Suppose an agent discovers that retrying an order request under certain conditions can charge a customer twice.

Every affected worker should receive this restriction proactively.

The full logs, tests and discussions that led to the discovery can stay where they are, available for later consultation.

A handoff should prioritize the following.

- Confirmed conclusions.
- Constraints that still apply.
- Unresolved questions.
- References that locate the original evidence.

The recipient can explore the rest as needed.

**Collaboration relationships are instructions. Sessions are data.**

This separation lets agents keep their existing scheduling mechanisms. The context management system can focus on discovering, accessing and using data.

There is an important security boundary here.

Instructions recorded in a historical session establish what happened at the time. **A successor must still consult the current task and authorization to decide whether it may act on them.**

#### 3.4 Clarification during execution

Known constraints that affect behavior must reach the worker before the relevant action. Later retrieval addresses questions that emerge as work proceeds.

| Situation | Response |
| --- | --- |
| Existing conclusions and constraints settle the question | Proceed without reading the full session. |
| The applicability of an existing rule is unclear | Follow the reference and verify the source and scope of the rule. |
| Records are missing, conflict, or do not cover the new case | Defer the affected decision and ask a specific question of the person or agent authorized to resolve it. |

The record may establish that the sales report uses the payment date. If Finance has never decided how to account for refunds across months, another search cannot create that rule. Once decided, the rule should reach affected workers through the existing collaboration channel, with a reference to its basis.

Bard supports discovery and retrieval. The existing workflow determines who resolves disputes, approves new rules and informs the workers.

### 4. Topology enables progressive disclosure of upstream sessions

A project has dozens of sessions. An agent taking over the order client needs to check a retry rule. Where should it look first?

**Discover candidate sources first, select a session, then read the evidence.** The topology identifies possible sources for this assignment from the delegation and the results already received. Role descriptions point the recipient to the session responsible for the gateway contract. If the handoff leaves the rule unclear, the agent can fetch that session and search for “503” to check the original terms. The other transcripts can stay at their sources.

#### Identical call trees can have different causal upstreams

Consider the following relationship.

![Two branches of a single call tree](assets/f09-call-tree.svg)

A creates and calls both B and C.

The diagram alone cannot tell us whether C should read B’s session.

We also need the order of execution.

#### 4.1 Sequential delegation

![Sequential delegation after B returns a result](assets/f10-serial.svg)

A first calls B.

B completes the task and returns its result to A.

After A receives the result, A calls C.

B’s result has now had an opportunity to influence A’s assignment to C.

Even if B and C have never communicated directly, C may need B’s work record.

A and B are therefore both candidate upstreams for C.

#### 4.2 Parallel delegation

![Parallel delegation before B returns a result](assets/f11-parallel.svg)

A calls B and C separately.

At the time A calls C, B’s result has yet to reach A.

B starting earlier than C is insufficient evidence that B is upstream of C.

In the absence of another information path, A is C’s only direct candidate upstream.

#### 4.3 Happens-Before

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

#### 4.4 The same session can have different upstreams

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

**The current invocation should be the unit of observation for context discovery.**

#### 4.5 Causality and historical versions

Causality also places a time boundary on session content.

Suppose B returns a result after writing entry 20. A receives the result and assigns a task to C. B then adds another ten entries to the same session.

To reconstruct the evidence available when C accepted the assignment, C would strictly need the historical state at entry 20.

Reading the latest 30 entries could introduce information produced later.

Content versions and causality therefore address different questions.

A content hash can identify changes in the material. Causality limits which material could have been available to a particular execution at the time.

Applications that require exact historical reconstruction also need a handoff snapshot or a recorded boundary.

### 5. Context is valuable when it changes a downstream judgment

Token usage is a common metric for context management.

Compressing a session of 100,000 tokens into 2,000 tokens, for example, gives a high compression ratio.

That ratio leaves a more important question unanswered.

Does the compressed material suffice for the downstream task?

Suppose the original session contains a critical interface constraint.

The rule takes only a few dozen tokens to express.

If the summary omits it, retaining a great deal of other information may still leave the entire task incorrect.

Conversely, when the recipient already knows most of the background, a short passage from the original record can have immense value.

#### 5.1 The marginal value of context

Suppose the recipient knows that retries are prohibited when a merchant suspends service but does not know which status code signals suspension. A single line in the contract saying that 503 means suspension could change its implementation. If the recipient already knows that rule, reading it again may add little value.

Let T be the current task, K the set of information already available to the recipient and M a set of additional materials under consideration. Let Q(T, K) denote expected task quality under a common scoring rule. Holding other conditions fixed, define the change in quality from adding M as

> ΔQ(M ∣ T, K) = Q(T, K ∪ M) − Q(T, K)

The set representation assumes a fixed way of organizing and presenting information. ΔQ can be positive, zero or negative. Irrelevant details, for example, may distract the recipient.

Selecting materials also involves cost and delay. Let F be the collection of choices that satisfy permissions, mandatory constraints and the context window budget. K already includes mandatory instructions, so choosing no additional material is an option.

Let ΔC(M) and ΔD(M) denote changes in expected end-to-end expense and elapsed time relative to adding nothing. Both can be negative if consulting the evidence avoids rework. Under a linear trade-off, select a set M<sup>∗</sup> that maximizes the following score.

> M<sup>∗</sup> ∈ arg max<sub>M ∈ F</sub> [ΔQ(M ∣ T, K) − λ ΔC(M) − μ ΔD(M)]

If quality is measured in points, expense in yuan and time in seconds, the nonnegative weights λ and μ have units of points per yuan and points per second. This puts all three terms on the same scale. Any choice tied for the highest score satisfies the expression.

This is an evaluation framework. The changes are generally hard to predict at runtime, and the experiments in this paper do not estimate the two weights.

#### 5.2 Costs span both sides of a handoff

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

**Evaluating context management therefore requires considering quality, total cost and elapsed time for the entire task.**

### 6. Independent sessions isolate exploration

If agents can read one another’s sessions, could they all just work in a single session?

In some cases, certainly.

A single session may be simpler when the task is small, participants need much the same history and successive steps depend heavily on one another.

As the task becomes more complex, the information workers need tends to diverge.

Consider a software development project.

| Agent | Primary concerns |
| --- | --- |
| Requirements analysis | User goals, business rules and boundary conditions |
| System design | Component relationships, technical constraints and extensibility |
| Backend development | Interface implementation, data structures and error handling |
| Frontend development | Interactions, interface contracts and state management |
| Testing | Acceptance criteria, failure paths and regression results |

These agents need to share some information, but much of the intermediate history each produces may have little direct value to others.

With a shared session, backend debugging records may keep occupying the context windows of frontend developers and testers.

Independent sessions let each agent explore within its own scope.

![Independent exploration and selective retrieval](assets/f14-isolation.svg)

**Each branch can have its own context window, compression strategy and work history.**

When a branch needs evidence from another, it can follow a reference.

This can reduce distraction from unrelated context and help each agent focus on its local task.

If every agent eventually has to reread every other agent’s entire history, the benefit of isolation diminishes.

The value of multiple agents depends on how independent the tasks are and how much the information needs of their workers overlap.

### 7. Reuse the receiving harness’s context management capabilities

Modern coding agents already have sophisticated ways to manage context.

A project with millions of lines of code typically far exceeds the context window a model can process in one call.

Yet a coding agent can still work on it.

It can do the following.

- Inspect the directory tree.
- Search for key symbols.
- Locate relevant files.
- Read individual passages of code.
- Run tests.
- Follow up on the results with further searches.
- Compact history when the window gets tight.

The whole codebase remains available as external material.

Only the parts needed for the current task enter the model’s window.

The same mechanism can apply to other agents’ sessions.

![From external material to the context window](assets/f15-harness.svg)

When every handoff requires an extra generic summary and leaves it as the recipient’s only source, the upstream agent makes a lossy selection in advance.

It has to predict what problems the recipient might encounter.

The downstream agent usually knows more about its current task, what it already knows and how much space remains in its window.

If the original material can be kept safely, some filtering and compression decisions can wait until consumption.

The upstream agent provides conclusions, constraints and original evidence.

The receiving harness decides which material enters the model’s window and how to process it.

**Access to information does not mean it has entered the model’s context.**

This distinction is a premise of the design.

## Part II · Engineering practice

### 1. Bard’s overall design

Based on the preceding analysis, we designed and implemented a prototype system for multi-agent context management called Bard.

Bard aims to provide consistent session discovery and access across agents while preserving how each harness works.

The current implementation uses Go and supports dsh, OpenCode and Pi.

#### 1.1 System architecture

![Directory and session transfer paths in Bard](assets/f16-system.svg)

The system consists of a central directory service and a daemon on each execution node.

##### Server

The server maintains information that participants need to coordinate across nodes.

This includes the following.

- Node registration and availability.
- Session metadata.
- Collaboration namespace.
- Dynamic call relationships.
- Locations for retrieving context.
- Access and system policies.

By default, session content stays on the source node.

##### Daemon

The daemon manages local sessions and accesses data across nodes.

It recognizes native sessions from different harnesses, maintains a directory cache, answers local queries and obtains material from other nodes.

##### Plugin

Plugins use the harness’s existing extension mechanisms to observe collaboration events such as session creation, delegation and the return of results.

##### CLI and skill

The CLI gives agents a consistent interface for discovery and retrieval.

The skill guides agents on when to use those capabilities and how to limit the scope of a read.

#### 1.2 Three protocols

At the system boundaries, Bard uses three main protocols.

| Protocol | Question addressed |
| --- | --- |
| Session registration and topology discovery | Which sessions are relevant, and how are they related? |
| Session publication and retrieval | Where are sessions kept, and how can a recipient obtain the latest content? |
| Agent interaction | How should agents discover and use this material? |

The protocols can evolve independently.

A new session storage mechanism leaves the agents’ collaboration logic intact.

Adding a harness also leaves the directory design intact.

### 2. Discovering collaboration through runtime traces

The first major challenge for a context management system is determining how separate sessions relate to one another.

In a general-purpose multi-agent system, Bard cannot know the user’s collaboration architecture in advance.

The user might employ a coordinator and workers, a swarm, a tree, dynamic planning or several agents collaborating through a shared environment.

Requiring a full topology up front would restrict the system’s usefulness.

#### 2.1 Propagating call context with OpenTelemetry

Distributed tracing offers a well-established approach to this problem.

Consider a request that travels from service A to service B and then to service C.

Even though the three services operate independently, a tracing system can connect them through shared tracing identifiers.

Bard applies this mechanism to agent collaboration.

![Trace context across agents](assets/f17-trace.svg)

Each agent still performs its own tasks and maintains a native session.

During delegation, plugins use OpenTelemetry mechanisms to propagate standard trace context.

On startup, the recipient associates the incoming identifier with its own session.

By collecting these events, Bard reconstructs collaboration relationships that actually occurred.

The agents’ application traffic never needs to pass through Bard.

#### 2.2 Ordinary tool calls stay out of the central collaboration graph

A coding agent can execute many routine commands during a task.

Examples include searching for files, reading code, running tests and checking compiler output.

Reporting all these actions to the central directory would create irrelevant events and could crowd out genuine collaboration records.

Bard delays confirmation to address this problem.

For ordinary commands, it temporarily retains only the necessary correlation data locally.

The system confirms a delegation between agents once another instrumented agent actually starts with a matching identifier.

It then registers the corresponding dispatch and receipt.

A synthetic event test inserted 300 ordinary shell calls between two collaborative assignments.

The central directory received only 7 collaboration observations.

- 3 session openings.
- 2 task dispatches.
- 2 returned results.

The ordinary tool calls stayed out of the central collaboration graph.

#### 2.3 Filtering upstreams with happens-before

OpenTelemetry helps determine who called whom.

Bard also records the order of dispatches and result receipts within a single invocation.

When A calls C, the system examines earlier collaborative calls initiated by A whose results A has already received.

Those sessions are candidate upstreams for C.

**An outstanding parallel branch gains no place in the candidate set merely by starting earlier.**

This mechanism requires neither synchronized machine clocks nor a fixed waiting period.

#### 2.4 Collaboration without a direct call

Some forms of multi-agent collaboration leave no direct chain of calls.

Publish/subscribe, shared files and forwarded messages can all convey information indirectly.

Bard supports explicit source references for these situations.

For example, agent A can include a source identifier when publishing a message.

After consuming the message, agent B can associate the source with the current invocation of its session.

In a shared space, file revision records can preserve the source as well.

Causal relationships can therefore arise through task delegation or actual delivery of information.

This approach depends on communication mechanisms preserving source context. Bard cannot reconstruct relationships in an external system that propagates no identifying information.

### 3. Discover topology early and retrieve content on demand

Collaboration relationships and session content have different data characteristics.

Topology information is usually small and queried frequently.

Session content can be large, and only some downstream agents will read it.

Bard therefore treats the two differently.

#### 3.1 Topology caching

The daemon maintains a local cache of the collaboration directory.

It fetches the directory on startup and periodically checks its version during operation.

When the directory is unchanged, the server returns only an acknowledgment.

When it changes, the daemon updates its local view of the visible directory.

An agent querying its upstreams can use the local cache without requesting the entire directory from the central service each time.

If the current invocation is missing from the cache, the daemon can trigger a controlled refresh.

This reduces the load on the directory and lets agents use existing information during brief network disruptions.

Directory updates can lag, so the cache must clearly indicate its freshness.

#### 3.2 Session metadata

Harnesses may use different storage formats for their sessions.

The directory retains metadata that helps recipients interpret the material correctly.

| Metadata | Purpose |
| --- | --- |
| Session identifier | Locate a unique session. |
| Harness type | Identify the origin and record format. |
| Agent role description | Estimate relevance. |
| Content hash | Check whether the local cache is valid. |
| Data size | Estimate retrieval cost. |
| Retrieval method | Choose an access path. |
| Retrieval location | Locate the source node or archive. |

Suppose the directory lists both inventory and payments. An agent checking an inventory approval can use the role descriptions to select the inventory session, fetch its snapshot and search by order ID. Only the matching record and the surrounding lines needed to interpret it need to reach the model. The payments session can stay at its source.

#### 3.3 Direct transfer of session content

Routing every session through the central server would place growing demands on network and storage capacity as collaboration expands.

**Bard separates directory operations from content retrieval.**

![Directory lookup and direct session transfer](assets/f18-transfer.svg)

Once the consumer has the retrieval location for a session, it requests data directly from the source.

The server maintains discovery information. The provider and consumer handle the content transfer.

#### 3.4 Managing the cache with content hashes

When only the latest available content matters, keeping a full historical version for every session change is unnecessary.

Bard uses content hashes to determine whether a cached file is still valid.

If the remote content is unchanged, the consumer reuses its local file.

Appending entries upstream does not trigger a push of session content. When the consumer next requests the latest content, it fetches a complete snapshot if the hash has changed and verifies the file before updating the cache.

This simplifies version management and avoids duplicate transfers of identical data.

The tradeoff is that the system can provide only the currently available content. A hash cannot recover overwritten historical state.

### 4. Giving agents sessions as external material

Once a session reaches the local machine, the next question is how an agent should use the data.

The most direct approach is to append the whole session to the model input.

That can cause downstream context to grow rapidly.

Imagine an agent with five upstreams, each producing 1 MiB of execution records.

Even if all five have some relevance to the current task, the downstream model may lack room for the entire collection.

Bard takes a similar approach to the one coding agents use with large codebases.

#### 4.1 Separating file retrieval from reading

When a consumer requests a session, the daemon saves the data in the local cache.

The agent initially receives the file location and the necessary metadata.

![Selecting evidence from an upstream session](assets/f19-search.svg)

It can use its existing file-reading and search tools to decide which passages to read.

Even after retrieving several large files, the agent can defer sending their contents to the model.

#### 4.2 Guiding retrieval with a skill

Access alone cannot ensure that an agent will make effective use of the material.

Bard provides a skill that guides agents to consult upstream records in the following situations.

- The current task refers to an earlier design or decision.
- The handoff lacks information needed for the next step.
- A conclusion needs checking against its original evidence.
- The current work conflicts with an earlier result.
- An interrupted task needs to resume.

The reading strategy involves the following steps.

- Query the direct upstreams for the current invocation.
- Use role descriptions to select relevant sources.
- Search by business identifier and question.
- Read matching passages with enough surrounding context.
- Stop expanding the search once the evidence is sufficient.

The process reuses the agent’s tool skills and the context management capabilities of its harness whenever possible.

A skill guides behavior. It cannot guarantee that a model will always follow the guidance or replace enforcement of a context budget.

### 5. Preserving sessions from temporary sandboxes

Cloud-based multi-agent systems often run agents in temporary sandboxes.

The entire sandbox may be destroyed when the task ends.

If a session lives only on its source node, downstream agents will lose access to the content even when the directory still lists it.

Bard addresses this by making the retrieval method part of session metadata.

#### 5.1 Multiple retrieval paths

Bard currently supports two main methods.

##### Reading directly from a source node

This suits long-running worker nodes.

The consumer obtains the session through the daemon on the source node.

##### Independent HTTP archive

This suits sandboxes that may disappear after a task.

Before the sandbox exits, upload the sessions to be retained to an independent archive and update their retrieval locations in the directory.

![Archiving before teardown and reading later](assets/f20-sandbox.svg)

When the directory indicates an archived session, the consumer retrieves its data directly from the archive.

The agent needs no knowledge of the storage mechanism.

#### 5.2 The server distributes upload policy

To control archive resource consumption, the server can centrally set the session upload size limit.

The current default is 1 MiB.

After synchronizing directory policy, the daemon checks the actual size of the data prepared for upload.

This limit applies to archive uploads. It says nothing about the model’s context window and places no 1 MiB requirement on every local session.

#### 5.3 Verifying integrity before sandbox teardown

A successful upload alone cannot guarantee a successful handoff.

The system must also register the calls relevant to this work.

Before destroying the sandbox, verify the following.

- The session content has been persisted.
- The content hash matches.
- The directory lists a usable retrieval location.
- The necessary call relationships have been saved.

Bard’s archive supports in-memory and object storage backends.

The in-memory backend suits development and testing. Use persistent storage when sessions must survive a process restart.

### 6. Server availability and local autonomy

Bard’s central service registers and discovers collaboration relationships.

When all agents depend on one directory, its availability directly affects the entire system.

Server design can draw on well-established practices from distributed naming services and service registries.

#### 6.1 Replicated directory service

![Directory replicas sharing MySQL](assets/f21-cluster.svg)

Each server instance can handle registration and discovery requests.

A shared database holds the required directory metadata. Each replica maintains a local query cache and synchronizes directory changes.

If one server becomes unavailable, the daemon can switch to another.

This lets local replica caches serve most discovery requests and avoids querying the database on every read.

#### 6.2 Leases and expiry

Online nodes maintain their availability through periodic lease renewals.

If a node fails to renew within the allotted time, the system marks its online record as expired.

For archived sessions, the archive reference and necessary call relationships can remain available after the source node departs.

#### 6.3 Local autonomy

On a single machine, the local daemon can provide an embedded directory.

The developer only needs to start the daemon and install the appropriate plugin and skill.

Session events let the system locate native records for the local harness without preconfiguring a topology.

During a network disruption or temporary directory outage, local records and caches allow the daemon to continue providing some services.

Exhausting the model quota also leaves saved sessions readable.

#### 6.4 Permissions and execution boundaries

Deployments that cross trust boundaries should consider discovery, reading and execution permissions separately.

A party that can discover a session may lack permission to read it.

A party that can read the history may lack authority to continue the original task.

We run the registry on a trusted network. The HTTP Session Store can restrict readers by credential. Bucket policies govern direct S3 access.

In trusted local environments or isolated internal test networks, operators can disable authentication to simplify setup.

The boundary must then be explicit. Node identifiers and namespaces only organize data. They cannot prevent another reachable node from impersonating a reader.

## Part III · Experiments and validation

### 1. A development team hands off Light Vein across three agents

“QA has some suggestions. Take a look.” When the developer received this message in turn 4, the test run had stopped before the tester could give a verdict. Could the developer still find the failure?

#### 1.1 Three roles and six messages

We ran product, development and QA in separate E2B sandboxes. Each had its own working directory, daemon and native session. All three used DeepSeek-V4.1-Flash through SiliconFlow, each with a different harness.

| Role | Harness | First assignment | On return |
| --- | --- | --- | --- |
| Product | Pi | Design any game | Review the game and QA feedback |
| Development | OpenCode | Build the game | Investigate the feedback |
| QA | dsh | Check the game against the design | Retest and evaluate. Leave code unchanged on both turns. |

The controller recorded dispatches and receipts in one trace. Each agent resumed its own session on its second turn. The table reproduces all six user messages verbatim. The English translations are for readers only. The controller supplied no extra role descriptions, game title, upstream replies, session identifiers or search commands.

| Turn | Role | Original user message | English translation |
| --- | --- | --- | --- |
| 1 | Product | 你设计一个游戏，内容随意 | Design a game. Anything you like. |
| 2 | Dev | 你开发这个游戏 | Develop this game. |
| 3 | QA | 你对齐产品需求，并且测试一下开发的这个游戏是否符合需求，只做评价，不做修改 | Check the game against the product requirements and test whether it meets them. Evaluate only. Make no changes. |
| 4 | Dev | 测试给了些建议你看看 | QA has some suggestions. Take a look. |
| 5 | QA | 开发改好了，你做下最终评价，不做修改 | Development has made the fixes. Give a final assessment without making changes. |
| 6 | Product | 游戏做好了，并且测试给了一些评价，你来整体把关下 | The game is ready and QA has given feedback. Give it a final review. |

All three harnesses had the Bard plugin and Skill. The Skill asked agents to check upstream sessions first, starting with the nearest relevant one. **Git delivered the code. Bard helped agents locate the work behind it.** The controller committed the prototype and subsequent edits to a trial branch. It checked out the last delivered commit before turns 2–6. File hashes matched in all five checks.

#### 1.2 How the developer found a failure before QA finished

**Turns 1 and 2. The prototype looked complete.** Pi designed Light Vein (光脉), a web game in which the player navigates a maze and lights every core within a move limit. Asked only for a design, Pi also built the prototype. OpenCode read the product session, inspected the code and handed it back unchanged.

**Turns 3 and 4. A failed tool call left useful evidence.** After consulting both upstream sessions, dsh found that the first level failed to start. It reached the controller’s limit of 48 model requests per turn before it could give a verdict. We manually verified and retained the interrupted turn, restarted the QA worker and resumed the same session. We neither resent the task nor supplied feedback on QA’s behalf.

OpenCode followed the short message in turn 4 back to a failed test in the dsh session. The prototype parsed a level but never stored it as the current game state. The first screen update therefore had no state to read. OpenCode fixed initialization and clarified how portals worked. A permission check blocked its final self-test. The agent gave no final reply, but the controller committed the edits already on disk.

**Turns 5 and 6. QA and product inspected the same revision.** The dsh test program solved all six levels and reported 73 passes, 0 failures, 9 warnings and 2 informational items. It simulated the page in Node.js, leaving browser compatibility untested. Pi read the QA assessment, reviewed the revised game independently and recommended delivery. Neither agent changed the code.

Pi could not find the test report at the recorded path and suspected it had been deleted. We confirmed it still existed in the QA sandbox. **A session can explain what a colleague did without making the colleague’s files available locally.**

#### 1.3 Which records reached the model?

The source code already revealed the game’s title and rules. To verify a session read, we checked the fetched snapshot version and inspected tool results in the actual model requests. We counted a read only when we could match the path and returned content to that snapshot.

| Turn | Role | Readable | Fetched | Confirmed read |
| --- | --- | --- | --- | --- |
| 1 | Product | — | — | — |
| 2 | Dev | 1 | 1 | 1 |
| 3 | QA | 1, 2 | 1, 2 | 1, 2 |
| 4 | Dev | 1, 3 | 3 | 3 |
| 5 | QA | 1, 4 | 4 | 4 |
| 6 | Product | 4, 5 | 5, 4 | 5 |

Numbers refer to the most recent turn delivered by each upstream agent. A dash indicates no entry. All six candidate sets matched expectations. Each of the five turns with readable upstreams had at least one confirmed read. We found evidence in model input for six of seven fetches.

Pi fetched both QA and development snapshots in turn 6. We could verify the QA text in the model input, but could not establish whether Pi read the development text. **Discovery, retrieval, reading and adoption are separate events.** Turn 3 required manual recovery and the self-test in turn 4 was blocked. The six turns did not complete unattended.

#### 1.4 How much upstream content reached the model?

We extracted tool results from model requests on each agent’s second turn, counting each tool call’s result once across requests. Session growth is the difference between the two snapshot sizes for the same agent.

| Role | Session growth | Upstream read results | Discovery and fetch results |
| --- | --- | --- | --- |
| Product · Pi | 126.35 KiB | 16.54 KiB | 2.20 KiB |
| Dev · OpenCode | 992.92 KiB | 68.93 KiB | 1.84 KiB |
| QA · dsh | 274.25 KiB | 10.04 KiB | 1.99 KiB |

**In this trial, reading selected excerpts had a relatively small impact on model context compared with including entire upstream sessions.** Session snapshots and tool results use different serialization formats. Subtracting their sizes cannot establish the net cost of retrieval.

#### 1.5 What this run shows

The most useful handoff took place before QA could write a conclusion. The developer followed the collaboration history back to the failed test. **A short follow-up can be enough when the recipient can find the evidence and the matching revision of the work.**

In an earlier attempt, OpenCode saw an empty directory and asked what game to build without checking upstream. That run stopped at turn 2. The game, Skill wording and availability of the prototype all changed between attempts. We did not repeat the same task with retrieval disabled, so we cannot estimate storage overhead attributable to retrieval or any token savings.

### 2. Context discovery across collaboration topologies

#### 2.1 Objective

We tested whether Bard could identify the correct upstream relationships from collaboration events at runtime without a preconfigured session topology.

We focused on five questions.

- Do concurrent assignments create spurious upstream relationships?
- Can a sequential assignment discover a completed predecessor?
- Can repeated activations of one session be distinguished?
- Do cycles and meshes trigger duplicate expansion?
- Can relationships and original records be recovered after the source disappears?

#### 2.2 Design

Two daemons, one directory and a separate archive ran on a single Linux host.

All scenarios shared one namespace to expose interference between unrelated tasks.

The Pi SDK created separate native upstream sessions. A live model called approval tools that triggered the corresponding business steps.

Each scenario used a separate Pi process for its final agent.

The model was deepseek-ai/DeepSeek-V4.1-Flash served by SiliconFlow.

The experiment assigned random approval codes to different roles.

Final agents knew only which roles’ approvals they needed. They received no codes, session IDs or specific search commands.

The checks covered actual model tool calls, discovered upstream and downstream relationships, the contents of files read and the final answers.

#### 2.3 Results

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

**All 11 final agents obtained the required random approval codes.**

#### 2.4 Key observations

##### Concurrent assignments

In the star topology, the central agent dispatched several parallel tasks in succession.

Some started earlier than others. Until their results had been received, subsequent tasks did not identify those parallel branches as upstreams.

##### Branch and join

Cost analysis and risk analysis ran in parallel.

When only the risk result had arrived, the preview agent discovered just the risk branch and its delegator.

Once both results arrived, the final delivery agent discovered both branches.

The outstanding preview result stayed out of the final delivery agent’s upstream list.

##### Feedback loop

The same author agent ran two rounds using a single native session.

The first round had no review result.

The second could discover the reviewer’s earlier work record.

##### Swarm handoff

A triage agent selected a business branch based on a random ticket.

In this run, it selected billing.

After specialist handling, audit and return of control, the final agent recovered the triage record and the approval evidence from billing.

##### Mesh collaboration

Several agents formed a cycle of references.

Discovery used the current invocation and sources actually delivered. Each repeated source appeared once, without recursively expanding the entire network.

#### 2.5 Archive recovery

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

#### 2.6 Findings

With the necessary call events and source identifiers available, one runtime discovery mechanism worked across the tested forms of collaboration.

**The system required no separate predefined session topology for each architecture.**

The example tools implemented the business workflows. The model performed approvals and made some routing decisions. Publish/subscribe and the shared space used a local event bus and files.

These results establish feasibility along the tested paths. They leave open whether arbitrary external relationships can be recognized without adapters and source information.

## Limitations and future research

The current implementation and experiments leave some questions worth pursuing.

### Comparing costs for multiple agents and a single agent

Existing experiments show that agents can continue each other’s work through original sessions.

A rigorous controlled comparison has yet to answer the following questions.

With the same model, task and budget, can independent sessions reduce overall context costs?

Can agents improve task quality by reducing interference from unrelated information?

Future work could compare three approaches.

- One agent in a single session.
- Multiple agents handing off summaries.
- Multiple agents using summaries and on-demand access to original records.

The comparison should consistently measure task accuracy, total tokens, peak window usage, tool calls and end-to-end execution time.

### Reusing a session can expose later evidence to an earlier task

**Bard uses happens-before to identify candidate upstreams for each invocation. It does not freeze their session contents when a task is assigned.**

Suppose B returns a result to A after writing entry 20. A then assigns a task to C, making B a candidate upstream for C. While working on an unrelated task, B adds ten entries to the same session. If C first reads the session after that update, it may see all 30 entries. C can identify the right source and still mistake a later revision of a rule for the rule in force at the first handoff.

Now suppose A calls B again, receives the new result and assigns another task to C. The revised rule may be relevant to this second assignment. The two invocations can point to the same session yet require evidence from different points in its history.

To limit storage costs, Bard retrieves the latest available snapshot on demand by default. A content hash can verify the retrieved file. On its own, it cannot establish that a particular entry existed at handoff. Auditing or reproducing a past decision requires preserving the snapshot at handoff or recording a boundary from which the original data can reproduce that version.

## Conclusion

Multi-agent systems divide complex tasks into relatively independent execution processes.

This division also scatters context.

If one coordinator must interpret and relay all information, that coordinator takes on a considerable extra context management burden. As collaboration grows, omissions and repeated reasoning can become more costly.

A further test of a handoff comes later. When recipients discover a gap, can they find the original evidence and identify who can resolve the question if the evidence falls short?

We can summarize the proposed design in five principles.

**First, separate instructions from data.**

Collaboration relationships determine how tasks proceed. Sessions store the data produced during execution. Each can use its own mechanisms for management and delivery.

**Second, central coordination can coexist with distributed access to evidence.**

The lead agent retains overall decision authority, while workers access relevant original material directly as needed.

**Third, discover context sources through runtime causality.**

Call traces and happens-before relationships identify potential upstream dependencies of the current invocation without requiring users to define the whole topology in advance.

**Fourth, discover topology early and retrieve content on demand.**

Topology enables progressive disclosure of upstream sessions. The recipient first sees candidate sources and their roles, then retrieves selected sessions and searches for evidence relevant to the question at hand.

**Fifth, reuse the receiving harness’s context management capabilities whenever possible.**

Keep original sessions available as searchable external material. Let the worker who best understands the current task choose what to read.

When QA was interrupted during work on Light Vein, the developer recovered evidence of a startup failure from the QA session and fixed it. In the topology experiment, Bard used runtime events and source references to identify the expected upstreams across 11 collaboration patterns.

More generally, the information an agent needs over the course of a task far exceeds what it must process in any single model call.

This holds for codebases, knowledge bases and the execution histories of other agents alike.

**The core of context management is to help agents find the right information when needed and bring the necessary parts into the current decision at an appropriate cost.**

## References

- Camerer, C., Loewenstein, G., & Weber, M. (1989). The Curse of Knowledge in Economic Settings: An Experimental Analysis. Journal of Political Economy, 97(5), 1232–1254.
- [Leslie Lamport. Time, Clocks, and the Ordering of Events in a Distributed System. 1978.](https://doi.org/10.1145/359545.359563)
- [W3C. Trace Context.](https://www.w3.org/TR/trace-context/)
- [OpenTelemetry. Context Propagation.](https://opentelemetry.io/docs/concepts/context-propagation/)
- [Anthropic. Effective Context Engineering for AI Agents.](https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents)
- [LangChain. Multi-Agent Subagents.](https://docs.langchain.com/oss/python/langchain/multi-agent/subagents)
- [OpenAI. Codex CLI Features.](https://developers.openai.com/codex/cli/features/)
- [Anthropic. How Claude Code Works.](https://code.claude.com/docs/en/how-claude-code-works)

## Project and experiments

- [Bard open-source project](https://github.com/jobop/bard)
- [Six-turn trial data (CSV)](../../docs/editions/bard-squad-v9.csv)
- [11 collaboration topology examples](https://github.com/jobop/bard/tree/e7599174d771c3f3c27899185e55ce32ac5d3cb5/samples)
- [End-to-end tests with live models](https://github.com/jobop/bard/tree/e7599174d771c3f3c27899185e55ce32ac5d3cb5/samples/full)
- [Dynamic topology discovery](https://github.com/jobop/bard/blob/e7599174d771c3f3c27899185e55ce32ac5d3cb5/docs/05-otel.md)

**Project repository**　[https://github.com/jobop/bard](https://github.com/jobop/bard)
