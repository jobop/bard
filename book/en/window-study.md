# 16. Experiment 3 — Large sessions and the downstream context window

[Contents](README.md) · [简体中文](../zh/window-study.md)

## 16.1 Objective

We tested whether a recipient could complete a task through selective retrieval when upstream sessions contained substantially more data than the downstream model’s context window could hold.

## 16.2 Design

We constructed several sessions in dsh format, each exactly 1 MiB.

Each session contained a random approval code buried among many irrelevant audit records.

The OpenTelemetry SDK generated the upstream call relationships.

We inserted 60 ordinary shell calls after receipt of the upstream result to check whether those operations interfered with genuine collaboration relationships.

The downstream environment used a live Pi agent with the Bard plugin and skill.

The model was DeepSeek-V4.1-Flash, configured with a 64,000-token window.

We ran three conditions.

- One candidate session, with a request for the inventory approval code.
- Five candidates, with a request for the inventory approval code only.
- Five candidates, with a request to collect every approval code.

## 16.3 Results

| Metric | One of one | One of five | All five |
| --- | --- | --- | --- |
| Candidate sessions | 1 | 5 | 5 |
| Downloaded | 1 MiB | 1 MiB | 5 MiB |
| Model requests | 12 | 7 | 10 |
| Peak tokens per request | 8,411 | 11,552 | 18,785 |
| Total tokens across turns | 64,826 | 39,959 | 83,308 |
| Context compactions | 0 | 0 | 0 |
| Task result | Correct | Correct | Correct |

Token counts came from actual usage reported in model responses and include input and output.

Totals across turns count shared history repeatedly. They cannot determine whether a single request exceeded the window.

## 16.4 Findings

When asked about inventory alone among five candidate sessions, the consumer downloaded just the relevant file.

When asked for all approvals, it downloaded all five files.

Despite a total download of 5 MiB, the largest single model request used 18,785 tokens and triggered no context compaction.

This shows that session transfer and model window usage can be managed separately.

It also demonstrates that agents can search and use other agents’ sessions as external material, much like files in a large codebase.

We ran each condition once, with searchable business IDs and brief role descriptions.

The window can still overflow if the agent lacks useful search clues, repeatedly reads large amounts of material or starts with its context already close to the limit.

---

[← 15. Experiment 2 — Context discovery across collaboration topologies](topology-study.md)　·　[17. Collaboration across harnesses →](cross-harness.md)
