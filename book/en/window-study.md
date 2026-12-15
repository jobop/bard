# Pi searched five snapshots within its context budget

[Contents](README.md) · [简体中文](../zh/window-study.md)

Experiment 3 tested large files. Each synthetic dsh session occupied exactly 1 MiB and contained a random approval code among audit records. Trace events established upstream calls. A live model in Pi searched the records.

Each run inserted 60 ordinary commands after the upstream receipt. The consumer used DeepSeek-V4.1-Flash with a 64,000-token window. The prompt gave business clues and omitted session IDs, commands and approval codes.

| Task | Download | Requests | Peak tokens per request | Total tokens |
| --- | --- | --- | --- | --- |
| Inventory, one candidate | 1 MiB | 12 | 8,411 | 64,826 |
| Inventory, five candidates | 1 MiB | 7 | 11,552 | 39,959 |
| All five candidates | 5 MiB | 10 | 18,785 | 83,308 |

*Table 3. One run per condition. Both token counts include input and output. The total counts shared history repeatedly across turns. Only individual requests can be checked against the window.*

All three runs found the required codes without compaction. The inventory search among five candidates downloaded only the inventory file. The aggregate task downloaded all five and peaked at 18,785 tokens in a single request. All runs had searchable business IDs and short role descriptions. The consumer selected files before searching near the approval codes.

## Handoffs across harnesses

OpenCode, dsh and Pi ran one serial task, one gateway takeover and one storage takeover. Each handoff carried only approval status and a business ID. Pi retrieved the original contract and generated a Go function. Each function passed checks for all 500 status codes from 100 through 599. Archive-only retrieval also passed. These checks used a separate contract and cannot be pooled with the nine scenarios in Table 1.

## Conclusion

A central coordinator can retain decision authority while agents retrieve evidence through the relationships of the current invocation. Upstream agents deliver findings and constraints promptly. Recipients select passages as questions arise and use their own harness to manage context. These runs show recovery of omitted information and separate control of download size and model input under the tested conditions. Evaluating the benefits of dividing work requires comparing accuracy, total cost and end-to-end delay for single and multiple sessions under matched tasks and budgets.

## References and reproduction

- [Lamport (1978)](https://doi.org/10.1145/359545.359563)
- [W3C Trace Context](https://www.w3.org/TR/trace-context/)
- [Anthropic on context engineering](https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents)
- [Bard scenarios and records](https://github.com/jobop/bard/tree/e7599174d771c3f3c27899185e55ce32ac5d3cb5/samples)
- [Large sessions](https://github.com/jobop/bard/blob/e7599174d771c3f3c27899185e55ce32ac5d3cb5/docs/07-large-sessions.md)
- [Runtime discovery](https://github.com/jobop/bard/blob/e7599174d771c3f3c27899185e55ce32ac5d3cb5/docs/05-otel.md)

**Project repository**  [https://github.com/jobop/bard](https://github.com/jobop/bard)
