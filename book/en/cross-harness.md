# 17. Collaboration across harnesses

[Contents](README.md) · [简体中文](../zh/cross-harness.md)

We also ran live end-to-end tests with OpenCode, dsh and Pi to examine collaboration across different agent runtimes.

## 17.1 Sequential collaboration

![Sequential delegation from OpenCode to dsh and Pi](assets/f22-serial-harness.svg)

dsh received the full business contract.

The handoff back to OpenCode contained only the approval status and contract ID.

Pi had to find the missing business rules on its own after receiving the implementation task.

Through Bard, Pi discovered and read the original dsh session, obtained the contract requirements and implemented the code in Go.

## 17.2 Dynamic transfer of control

![Pi takes control and delegates further work](assets/f23-swarm-harness.svg)

OpenCode selected the relevant business entry point based on the ticket.

The successor took control of subsequent work and continued assigning tasks.

We tested gateway and storage operations separately.

The two domains used different contracts and parameters to check whether the model could select the right entry point and original evidence.

## 17.3 Results

| Scenario | Live model collaboration | Independent code checks | Archive recovery |
| --- | --- | --- | --- |
| Sequential collaboration | Pass | 500/500 | Pass |
| Gateway takeover | Pass | 500/500 | Pass |
| Storage takeover | Pass | 500/500 | Pass |

Each generated implementation passed an exhaustive check of HTTP status codes from 100 through 599.

The 500 status codes represent separate test inputs for the same implementation. They do not represent 500 independent model generations.

This experiment used different business contracts from Experiment 1. The results are reported separately.

---

[← 16. Experiment 3 — Large sessions and the downstream context window](window-study.md)　·　[18. Limitations and future research →](limitations.md)
