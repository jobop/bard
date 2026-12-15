# Bard can observe delegation outside the request path

[Contents](README.md) · [简体中文](../zh/discovery.md)

Events alongside an application call can reveal a delegation when the caller’s identifier reaches the recipient and matches a session-open event.

## Plugins connect calls to native sessions

When A makes a call, its harness plugin records the current invocation and a dispatch identifier. W3C trace context travels along the actual call path. On startup, B’s plugin associates the incoming identifier with its native session. Both plugins report events through OpenTelemetry, allowing Bard to connect the independent sessions.

Identifiers pair events. The caller’s logical sequence orders them. The server compares dispatches and receipts only within a single invocation. Clock skew between machines and late registration by B leave this recorded order intact.

| Observation | How Bard handles it |
| --- | --- |
| Dozens of ordinary commands in a turn | Keep correlation data locally. Register a dispatch and receipt centrally once a child session matches. |
| A remote child appears first | Directory sync returns the unmatched parent ID to the caller. Local records supply the missing events in their original logical order. |
| A session is invoked repeatedly | Query by invocation. Require disambiguation when the session name matches multiple rounds. |
| A channel or shared file carries evidence | Attach source references to a publication or revision. The reader links the references it received and expands each source once. |

In a synthetic test, 300 ordinary commands ran between two assignments. The directory recorded just 7 collaboration events, comprising 3 session openings, 2 dispatches and 2 receipts.

## Record relationships supported by evidence

Two sessions that open together and discuss the same contract could be independent reviews. Bard looks for a matching dispatch identifier or a reference actually delivered to the recipient. Similar topics and start times may warrant investigation.

> Bard reports who delegated to whom, which results returned and which sources were explicitly delivered. Agents and schedulers judge completion and business acceptance.

---

[A central directory can leave records at the source](directory.md) ← · → [Narrow the source list before choosing how much to read](retrieval.md)
