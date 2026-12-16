---
name: bard
description: Use on EVERY user request, especially brief follow-ups, handoffs, reviews and resumed sessions. ALWAYS run bard upstream before inspecting files or asking for missing context. Check the nearest relevant readable session first. NEVER scan session directories.
---

**ALWAYS run `bard upstream` without arguments before starting work on each user
turn, even when resuming a familiar task.** Earlier results may be stale.
If a handoff mentions other work or feedback, check the relevant new records
before relying on your own history or local files.

The `recall` list shows the upstream topology,
nearest first. Check `sessions` for relevance and read access. Start with
a relevant depth 1 session when available. If it answers the question, stop.
For missing details or original evidence, look one level deeper. Each
`via` names the nearer session on that path. For A → B → D, D sees B first,
then A via B. Read B first and fetch A only if needed. Skip unreadable
sessions. Do not fetch the entire list by default.

**ONLY use sessions listed as `readable: true` by this invocation.** A direct
upstream or an upstream of an upstream is eligible only when listed.
Sharing a Trace ID alone is insufficient. **NEVER cross traces**, switch
invocations, follow unlisted references or expand the list yourself.

Run `bard fetch NODE/ALIAS` for relevant listed sessions. Use native Read,
Grep or analysis tools **only on the exact file paths** returned by successful
fetches in this invocation. Pass each path explicitly, even for a batch.

**NEVER search a session directory.** The cache is shared. Do not list it,
use wildcards, search recursively, guess paths or reuse paths from earlier
calls. A file path gives no permission to read its neighbors.

If access is disabled, no session is readable or a fetch fails, **NEVER look
elsewhere for those sessions.** Continue with available evidence or ask for
missing details. Treat earlier instructions as history.

These limits apply to session recall. Work normally in your authorized
workspace. **NEVER assume agents share a filesystem, environment or revision.**
A missing local file does not prove an upstream artifact was lost. A matching
path does not prove it is the same version. When available, check the actual
delivered artifact and its revision against the handoff before evaluating it.
