# An agent handoff should leave a trail back to the evidence

[简体中文](zh-CN.md)

Two order clients passed their own tests. When a simulated gateway reported that a merchant had suspended service, one client stopped after a single request. The other sent two more.

The agent that built the server had seen the gateway contract. Its handoff mentioned the relevant status codes, but lost a distinction the next agent needed. In this particular gateway, 502 and 504 allowed one retry with the same request. A 503 meant stop.

That missing detail is why I built [Bard](https://github.com/jobop/bard). I wanted an agent to be able to check the evidence behind a handoff, even when no one knew at handoff time which detail would matter.

## A handoff nobody had time to write

I first noticed this while running Codex and Claude Code on the same machine. If one hit its usage limit, I could sometimes authorize the other to inspect the earlier session, compare it with the current workspace and carry on. The first agent hadn't prepared a summary. The files showed what had changed. A failed test or a tool result in the session often explained why.

That was a personal observation. The tools didn't have native interoperability, and I didn't run a controlled trial of that workflow. It gave me a question worth testing. How would an agent find the right evidence when a project had dozens of independent sessions?

## Where a summary earns its keep

In the order experiment, Pi split the work, dsh implemented the server, and two independent OpenCode sessions each built a client and its tests. All three harnesses used DeepSeek-V4.1-Flash. Each client got the ticket, the server code and the same summary. One also had access to the dsh session through Bard and a hint to look for the gateway record.

An independent acceptance program checked nine scenarios. The clients agreed on seven. Here are the two that separated them, counting the first request.

| Gateway response | Contract | Summary only | Lookup plus hint |
|---|---:|---:|---:|
| 503, merchant suspended | 1 | 3 | 1 |
| Persistent 502 | 2 | 3 | 2 |

The second worker recovered the contract from the upstream tool output. Its implementation passed all nine checks. We repeated the acceptance checks five times on the same two implementations. We generated one client per condition, and the hint was an additional intervention. The result identifies a concrete failure mode. It cannot tell us the average effect of giving agents access to history.

If I already knew that the 503 rule mattered, I would put it directly in the task. **Send known constraints with the assignment. Keep a route back to the evidence for the question nobody has thought to ask yet.**

## The same call tree can describe two different histories

Suppose A delegates research to B and a review to C. If A receives B’s findings before dispatching C, those findings could have shaped the review. C may want to consult B. If A dispatches both jobs before either result comes back, B’s earlier start alone gives us no reason to list it as an upstream source for C.

![How receipt order changes the candidate sources for C](../../book/en/assets/causality.png)

The call tree is identical. The difference is the receipt of a result.

Bard uses OpenTelemetry context to associate work across independent sessions. It then applies a small part of Lamport’s happens-before relation. Within an execution flow, did A receive the result before dispatching the next job? An explicit source reference can also carry provenance through a message or a shared artifact. If no such signal survives, the system cannot recover that route by looking at timestamps.

The directory records candidates for each invocation. It makes no claim that A adopted B’s recommendation. The consumer decides what to check, subject to read permissions. That distinction matters in a review loop. The same author session can discover a review on its second invocation that didn't exist on the first.

There is also a difference between identifying a source and reconstructing its past contents. A source normally serves the latest available snapshot. A hash detects change. Exact historical replay requires a retained snapshot or a record boundary.

## Five files on disk, a few lines in the window

Agents already work on codebases too large to fit into one request. They search for a symbol, inspect a file and read nearby lines. A session can be treated the same way.

![Directory, source daemon and optional archive](../../book/en/assets/architecture.png)

A supervisor can keep deciding who does what. Bard's directory stores session descriptions, invocation relationships and retrieval locations. A daemon caches the directory and fetches selected files from the source or an independent archive. A short skill guides the receiving agent through local search. A historical instruction in a transcript remains evidence of a past request. Current authorization determines what the agent may do now.

In another experiment, we put a random approval code among audit entries in each of five synthetic dsh sessions, exactly 1 MiB apiece. An SDK supplied upstream events. A real Pi agent used DeepSeek-V4.1-Flash with a configured 64,000-token window.

Asked for inventory approval alone, it downloaded one file. Asked for all approvals, it downloaded all five. That run made ten model requests. The largest used **18,785 tokens** including input and output. The sum was **83,308 tokens**, counting repeated history across requests. No compaction occurred.

The peak helps answer a capacity question. The sum matters for cost. Each condition ran once with short role descriptions and searchable identifiers. A vague request to reconcile five long narratives could behave very differently. We haven't established a token advantage over a single session.

## Could the receiving agents actually find anything?

In a separate model-backed run on one Linux host, we assigned random approval codes to roles across eleven collaboration patterns. The final Pi agent in each case knew which roles to check. It received neither the session IDs nor the lookup commands. All eleven recovered the required codes. The scenario tools implemented the workflows, with the model performing approvals and some routing. These results show that discovery worked in those setups. They leave the harder question of judging ambiguous evidence open.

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

The author kept its session. The second assignment gained a source. That's the behavior I most wanted to preserve when agents work independently.

[Source](https://github.com/jobop/bard) · [Full paper and experiments](https://github.com/jobop/bard/blob/main/book/en/README.md) · [Runnable scenarios](https://github.com/jobop/bard/tree/main/samples)
