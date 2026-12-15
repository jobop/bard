# Which sibling runs should a subagent be able to look up?

We’ve been working on [Bard](https://github.com/jobop/bard), a Go prototype for finding evidence across independent agent sessions. We’d like feedback on one design choice from people building supervisors and subgraphs.

Imagine a supervisor dispatching a cost analysis and a risk assessment in parallel. The risk assessment comes back first. The supervisor asks a third agent for a preview. A moment later the cost analysis arrives, and the supervisor asks a fourth agent for a final report. The preview is still running.

In our test, these are the sources each new agent can discover in one hop.

| Invocation | Candidate sources |
|---|---|
| Preview | Supervisor, risk |
| Final report | Supervisor, risk, cost |

**The preview starts before the final report. It is still absent from the second row.** The supervisor hasn't received its result, and the scenario has no other delivery path.

## Why we care about the distinction

We like the isolation that [subagents](https://docs.langchain.com/oss/python/langchain/multi-agent/subagents) give you. We also want a worker to be able to challenge a short handoff. In one experiment, a summary mentioned HTTP 503 but lost a gateway-specific rule that it meant “merchant suspended, do not retry.” The worker that looked up the original tool output recovered the rule. The worker that only saw the summary made three requests. Both implementations passed their own tests.

There was only one generated implementation per condition, and the lookup group got a search hint. This illustrates a failure mode. It doesn't estimate the average benefit of retrieval.

## A lookup boundary per invocation

**The topology supports progressive disclosure of upstream sessions.** The preview agent can see who supplied the risk assessment and check the relevant lines if a claim needs verification.

Bard uses propagated OpenTelemetry context to link dispatches to sessions. Within a supervisor invocation, it uses local event order to check which results the supervisor had received before each dispatch. An explicit source reference can capture another delivery path, such as a message passed through a queue.

**We treat those upstream sessions as candidates.** The worker still decides whether the evidence matters, and read permissions apply separately. When the same author session is invoked again after a review, the second invocation can discover the review. The first one keeps its original candidate set.

The worker sees a directory with descriptions. It can fetch a selected snapshot from its source or archive, search it locally and bring a few lines into its own context. The directory service doesn't have to relay the transcript. The current adapters are dsh, OpenCode and Pi. This is an external prototype. We haven't tested a LangGraph integration.

There’s a wrinkle. The candidate set is tied to a dispatch, while the source normally serves the latest snapshot. If a worker appends ten messages after returning, a later reader can see them. For exact replay we'd need to pin a snapshot or a record boundary at handoff.

## Reproduce the two rows

On a Linux development machine with Go 1.23+, Node.js 22+, npm, Bash and OpenSSL 3, run the following in a fresh directory.

```sh
git clone https://github.com/jobop/bard.git
cd bard
git checkout 300f31b
(cd plugins && npm ci)
bash samples/run.sh serial star join feedback
```

Look for `join-preview` and `join-consumer`. This fast test uses fixture sessions and SDK events. It checks discovery and retrieval both online and after restarting the directory and daemons with empty caches while keeping the archive alive. The [scenarios](https://github.com/jobop/bard/blob/main/samples/cases.mjs) and [separate model experiments](https://github.com/jobop/bard/blob/main/book/en/README.md) are available for inspection.

**If you were implementing this in LangGraph, where would you record delivery?** A child can finish before its update becomes visible to the next node. Would you attach an evidence reference to the state update, record the checkpoint the receiving node actually read, or use another boundary? We’re especially interested in cases where a worker streams a useful partial result before its run completes.
