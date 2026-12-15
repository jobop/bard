# 9. Discovering collaboration through runtime traces

[Contents](README.md) · [简体中文](../zh/discovery.md)

The first major challenge for a context management system is determining how separate sessions relate to one another.

In a general-purpose multi-agent system, Bard cannot know the user’s collaboration architecture in advance.

The user might employ a coordinator and workers, a swarm, a tree, dynamic planning or several agents collaborating through a shared environment.

Requiring a full topology up front would restrict the system’s usefulness.

## 9.1 Propagating call context with OpenTelemetry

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

## 9.2 Ordinary tool calls stay out of the central collaboration graph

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

## 9.3 Filtering upstreams with happens-before

OpenTelemetry helps determine who called whom.

Bard also records the order of dispatches and result receipts within a single invocation.

When A calls C, the system examines earlier collaborative calls initiated by A whose results A has already received.

Those sessions are candidate upstreams for C.

An outstanding parallel branch gains no place in the candidate set merely by starting earlier.

This mechanism requires neither synchronized machine clocks nor a fixed waiting period.

## 9.4 Collaboration without a direct call

Some forms of multi-agent collaboration leave no direct chain of calls.

Publish/subscribe, shared files and forwarded messages can all convey information indirectly.

Bard supports explicit source references for these situations.

For example, agent A can include a source identifier when publishing a message.

After consuming the message, agent B can associate the source with the current invocation of its session.

In a shared space, file revision records can preserve the source as well.

Causal relationships can therefore arise through task delegation or actual delivery of information.

This approach depends on communication mechanisms preserving source context. Bard cannot reconstruct relationships in an external system that propagates no identifying information.

---

[← 8. Bard’s overall design](directory.md)　·　[10. Discover topology early and retrieve content on demand →](transfer.md)
