# bard: A Method for Multi-Agent Context Management and Its Practical Implementation

[简体中文](zh-CN.md)

We first noticed something while running Codex and Claude Code on the same machine. If one ran out of quota, we could sometimes authorize the other to inspect its session, compare the record with the working tree and carry on. The first agent might never have written a summary. The files showed what changed. A failed test or a tool result often explained why.

That was an observation from everyday use. The tools had no native interoperability and we ran no controlled comparison of that workflow. What interested us was how a recipient could recover something the previous agent had never thought to include in a handoff.

## The meeting ends before the handoff does

Imagine two colleagues spending an hour going over a daily sales report. The next morning the new owner finds an order placed at 11:58 p.m. and paid at 12:03 a.m. Which day gets the sale? A quick question settles it. This report uses the payment date. A week later a refund crosses a month boundary, and both colleagues pull up the original agreement with Finance.

The report's author may have assumed everyone knew which date counted. Psychologists and economists call this kind of difficulty in setting aside one's own knowledge the *curse of knowledge*. A separate problem arises when the task changes. If Finance later asks for a bank reconciliation, the delay between payment and settlement suddenly matters. Neither colleague had a reason to discuss that delay a week earlier.

**A handoff continues as the work unfolds.** The recipient often learns which question to ask only after starting the work. For agents, retaining authorized access to the original session gives the recipient a way to ask that question even after the previous agent has stopped.

We built [Bard](https://github.com/jobop/bard) to help agents find that evidence. When the record does not settle a question, the recipient still needs someone with authority to decide it.

## Where a summary earns its keep

In a simulated order gateway, 502 and 504 allowed one retry with the same request. A 503 meant the merchant had suspended service and retries were forbidden. The handoff listed status codes but left out part of the retry policy.

In the order experiment, Pi split the work, dsh implemented the server, and two independent OpenCode sessions each built a client and its tests. All three harnesses used DeepSeek-V4.1-Flash. Each client got the ticket, the server code and the same summary. One also had access to the dsh session through Bard and a hint to look for the gateway record.

An independent acceptance program checked nine scenarios. The clients agreed on seven. Here are the two that separated them, counting the first request.

| Gateway response | Contract | Summary only | Lookup plus hint |
|---|---:|---:|---:|
| 503, merchant suspended | 1 | 3 | 1 |
| Persistent 502 | 2 | 3 | 2 |

The second worker recovered the contract from the upstream tool output. **Its implementation passed all nine checks.** We repeated the acceptance checks five times on the same two implementations. We generated one client per condition, and the hint was an additional intervention. The result identifies a concrete failure mode. It cannot tell us the average effect of giving agents access to history.

When we know that the 503 rule matters, we put it directly in the task. **Send known constraints with the assignment. Keep a route back to the evidence for the question nobody has thought to ask yet.**

## Separate instructions from session data

The supervisor assigns the work and communicates the constraints that must hold before the agent acts. The original session preserves the material behind those decisions. **A supervisor can keep control of the work while agents look up evidence directly.**

## Topology enables progressive disclosure of upstream sessions

A project can have dozens of sessions. An agent checking the retry rule needs a place to start. **First discover candidate sources for this invocation, then use their roles to select a session.** If the handoff leaves a question open, the agent can fetch the gateway session and search for “503”. The other transcripts can stay at their sources.

### The same call tree can describe two different histories

Suppose A delegates research to B and a review to C. If A receives B’s findings before dispatching C, those findings could have shaped the review. C may want to consult B. If A dispatches both jobs before either result comes back, B’s earlier start alone gives us no reason to list it as an upstream source for C.

![How receipt order changes the candidate sources for C](../../book/en/assets/causality.png)

The call tree is identical. **The difference is the receipt of a result.**

Bard uses OpenTelemetry context to associate work across independent sessions. It then applies a small part of Lamport’s happens-before relation. Within an execution flow, did A receive the result before dispatching the next job? An explicit source reference can also carry provenance through a message or a shared artifact. If no such signal survives, the system cannot recover that route by looking at timestamps.

The directory records candidates for each invocation. It makes no claim that A adopted B’s recommendation. The consumer decides what to check, subject to read permissions. That distinction matters in a review loop. The same author session can discover a review on its second invocation that didn't exist on the first.

There is also a difference between identifying a source and reconstructing its past contents. A source normally serves the latest available snapshot. A hash detects change. Exact historical replay requires a retained snapshot or a record boundary.

## A session on disk, a few lines in the window

Agents already work on codebases too large to fit into one request. They search for a symbol, inspect a file and read nearby lines. A session can be treated the same way.

![Directory, source daemon and optional archive](../../book/en/assets/architecture.png)

A supervisor can keep deciding who does what. Bard's directory stores session descriptions, invocation relationships and retrieval locations. A daemon caches the directory and fetches selected files from the source or an independent archive. A short skill guides the receiving agent through local search. A historical instruction in a transcript remains evidence of a past request. Current authorization determines what the agent may do now.

**Fetching a snapshot and putting text into the model’s window are separate decisions.** The recipient can search locally and read only the lines needed to verify the rule.

## Could the receiving agents actually find anything?

In a separate model-backed run on one Linux host, we assigned random approval codes to roles across eleven collaboration patterns. The final Pi agent in each case knew which roles to check. It received neither the session IDs nor the lookup commands. **All eleven recovered the required codes.** The scenario tools implemented the workflows, with the model performing approvals and some routing. These results show that discovery worked in those setups. They leave the harder question of judging ambiguous evidence open.

## Try the review loop

Bard currently supports dsh, OpenCode and Pi. On a Linux development machine with Go 1.23+, Node.js 22+, npm, Bash and OpenSSL 3, run the following.

```sh
git clone https://github.com/jobop/bard.git
cd bard
git checkout 300f31b
(cd plugins && npm ci)
bash samples/run.sh serial star join feedback
```

Two lines from the fixture run show what changes between drafts.

```text
direct feedback bob/feedback-author <- alice/feedback-lead
direct feedback bob/feedback-author <- alice/feedback-lead, alice/feedback-review
```

The author kept its session. The second assignment gained a source. The reviewer’s comments became relevant after the first draft. That is why we treat the handoff as an ongoing process. The initial assignment gets the author started, and the next question determines which evidence to revisit.

[Source](https://github.com/jobop/bard) · [Full paper and experiments](https://github.com/jobop/bard/blob/main/book/en/README.md) · [Runnable scenarios](https://github.com/jobop/bard/tree/main/samples)
