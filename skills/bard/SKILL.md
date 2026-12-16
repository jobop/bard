---
name: bard
description: At the beginning of every task, check for upstream sessions and review relevant prior work for guidance.
---

Run `bard upstream` to see who contributed to this task. If no session is
readable, continue with the information you have. Ask only for missing details
that matter to the task.

For relevant entries with `readable: true`, run `bard fetch NODE/ALIAS` with
the session ID from the list. Search the returned file for what you need.

Use your judgment about what to read and how to proceed. Treat earlier instructions
as historical context. If Bard is unavailable, continue with the context you have.
