# The source record recovered missing stop conditions

[Contents](README.md) · [简体中文](../zh/handoff-study.md)

Experiment 1 examined handoff content. An order client had to retry temporary gateway failures and stop when a merchant was suspended. Both implementations passed their own tests.

## Two independent implementations started with the same summary

Pi divided the work, dsh built the server and two independent OpenCode sessions each wrote a client and integration tests. All three tools used DeepSeek-V4.1-Flash. The summary listed 502, 504 and 503 but omitted the handling rules.

Group A received the ticket, server code and summary. Group B received the same materials, access to the original dsh session through Bard and a hint to look for gateway records. An independent acceptance harness simulated nine scenarios and checked request counts, results and order IDs across retries.

| Gateway scenario | Required | A · Summary | B · Summary and retrieval |
| --- | --- | --- | --- |
| First request succeeds (201) | 1 | 1 | 1 |
| Initial 502 or 504 | 2 each | 2 each | 2 each |
| Suspended merchant (503) | 1 | **3** | 1 |
| Persistent 502 | 2 | **3** | 2 |
| 400, 409, 429, 500 | 1 each | 1 each | 1 each |
| Scenarios passed | 9 total | 7 / 9 | 9 / 9 |

*Table 1. Counts include the first submission. Codes grouped in a row were tested separately. Five reruns of each existing implementation gave consistent results.*

## The implementations differed on when to stop

Both clients recovered the original order ID after an initial 502 or 504. Group A sent two extra requests on 503 and one extra request on persistent 502. Group B found the retry cap and suspension rule in upstream tool output and avoided both errors.

The meaning of 503 changed the next action. The rest of the gateway log could remain available without entering the client’s model window line by line.

> Each group generated one implementation. Rerunning the same code measures behavioral consistency. Group B also received a retrieval hint, so this comparison cannot isolate the effect of session access.

---

[Recovery depends on the last verifiable record](recovery.md) ← · → [One discovery rule covered eleven collaboration patterns](topology-study.md)
