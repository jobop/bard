# 7. Reuse the receiving harness’s context management capabilities

[Contents](README.md) · [简体中文](../zh/harness.md)

Modern coding agents already have sophisticated ways to manage context.

A project with millions of lines of code typically far exceeds the context window a model can process in one call.

Yet a coding agent can still work on it.

It can do the following.

- Inspect the directory tree.
- Search for key symbols.
- Locate relevant files.
- Read individual passages of code.
- Run tests.
- Follow up on the results with further searches.
- Compact history when the window gets tight.

The whole codebase remains available as external material.

Only the parts needed for the current task enter the model’s window.

The same mechanism can apply to other agents’ sessions.

![From external material to the context window](assets/f15-harness.svg)

When every handoff requires an extra generic summary and leaves it as the recipient’s only source, the upstream agent makes a lossy selection in advance.

It has to predict what problems the recipient might encounter.

The downstream agent usually knows more about its current task, what it already knows and how much space remains in its window.

If the original material can be kept safely, some filtering and compression decisions can wait until consumption.

The upstream agent provides conclusions, constraints and original evidence.

The receiving harness decides which material enters the model’s window and how to process it.

**Access to information does not mean it has entered the model’s context.**

This distinction is a premise of the design.

---

[← 6. Independent sessions isolate exploration](isolation.md)　·　[8. Bard’s overall design →](directory.md)
