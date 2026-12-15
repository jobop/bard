# 18. Limitations and future research

[Contents](README.md) · [简体中文](../zh/limitations.md)

The current implementation and experiments leave some questions worth pursuing.

## 18.1 Comparing costs for multiple agents and a single agent

Existing experiments show that agents can continue each other’s work through original sessions.

A rigorous controlled comparison has yet to answer the following questions.

With the same model, task and budget, can independent sessions reduce overall context costs?

Can agents improve task quality by reducing interference from unrelated information?

Future work could compare three approaches.

- One agent in a single session.
- Multiple agents handing off summaries.
- Multiple agents using summaries and on-demand access to original records.

The comparison should consistently measure task accuracy, total tokens, peak window usage, tool calls and end-to-end execution time.

## 18.2 Reconstructing causal history more precisely

The system identifies causal relationships between invocations, while session content generally follows a latest-snapshot replacement policy.

Exact reconstruction of historical judgments requires further investigation of session event boundaries, incremental records and retention of historical snapshots.

---

[← 17. Collaboration across harnesses](cross-harness.md)　·　[Conclusion →](conclusion.md)
