# 14. Experiment 1 — Summary handoffs and original session retrieval

[Contents](README.md) · [简体中文](../zh/handoff-study.md)

## 14.1 Objective

We examined whether a downstream agent could recover a critical business constraint omitted from an upstream summary by consulting the original session, and whether this could improve the final result.

## 14.2 Design

The task involved developing an order service.

Pi decomposed the task, dsh implemented the server and two independent OpenCode sessions each implemented a client and its integration tests.

All three harnesses used DeepSeek-V4.1-Flash.

The simulated gateway defined these business rules.

- On 502 or 504, the client may retry the same order request once.
- A 503 means the merchant has suspended service. Retries are prohibited.
- Other specified error statuses prohibit retries.

The handoff summary listed the relevant status codes but omitted parts of the retry policy for each code.

The experiment had two groups.

**Group A — Summary handoff**

The downstream agent received the ticket, server code and handoff summary.

**Group B — Summary and original session retrieval**

The downstream agent received the same material, permission to read the original dsh session through Bard and a hint to look for the gateway records.

Both groups completed the client and ran the tests they had written.

An independent acceptance program then evaluated both clients against the same criteria.

## 14.3 Results

| Gateway scenario | Required requests | Group A | Group B |
| --- | --- | --- | --- |
| Initial success, 201 | 1 | 1 | 1 |
| Initial 502 | 2 | 2 | 2 |
| Initial 504 | 2 | 2 | 2 |
| Suspended merchant, 503 | 1 | 3 | 1 |
| Persistent 502 | 2 | 3 | 2 |
| 400 | 1 | 1 | 1 |
| 409 | 1 | 1 | 1 |
| 429 | 1 | 1 | 1 |
| 500 | 1 | 1 | 1 |
| Scenarios passed | 9 total | 7/9 | 9/9 |

Request counts include the first submission.

Both groups passed their own tests. Five independent acceptance runs on each of the two generated implementations gave consistent results.

## 14.4 Findings

Both clients successfully retried after an initial 502 or 504 and obtained the original order ID.

They differed mainly in when they stopped retrying.

Group A sent two extra requests on 503 and one extra request on persistent 502.

Group B found the original retry rules in upstream tool results and passed all nine scenarios.

The original session recovered a business constraint that directly changed downstream behavior in this case.

Each group generated only one implementation, and Group B also received a retrieval hint. The experiment cannot independently estimate the average quality improvement attributable to access to the original session.

---

[← 13. Server availability and local autonomy](availability.md)　·　[15. Experiment 2 — Context discovery across collaboration topologies →](topology-study.md)
