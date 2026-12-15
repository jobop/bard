# Narrow the source list before choosing how much to read

[Contents](README.md) · [简体中文](../zh/retrieval.md)

Downloading a large file and sending it to the model incur separate costs. By keeping these steps separate, Bard lets a recipient search records much as it would search a codebase.

## Start with the missing decision

Suppose the handoff says only that the order contract has been approved. Should the client retry a 503? The recipient checks the caller, relevant branches that have returned and explicitly delivered sources. A role description points to the session that owns the gateway contract. With five candidates, four files can stay at their sources.

Read-only adapters interpret native records from dsh, OpenCode and Pi. The harness identifies the format. The publisher’s role description hints at relevance but establishes neither a fact nor a permission.

| Stage | What the recipient has | How to limit the next cost |
| --- | --- | --- |
| Discovery | Session IDs, roles, availability and versions | Start with direct upstreams. Avoid traversing the whole graph. |
| Retrieval | A verified local snapshot | Fetch selected records and reuse unchanged files. |
| Search | Passages near a contract ID or status code | Locate the match before expanding its surroundings. |
| Model input | Tool results submitted by the harness | Cap output and stop once evidence is sufficient. |

## Let the recipient compress with the current task in mind

The CLI returns a local path. A skill guides the agent to search by identifier, inspect one source at a time and return only the passages needed. The harness can trim, compact or reload material as its remaining window allows. Upstream agents need no separate summary for each possible future task.

Bard transfers whole snapshots. A matching content hash permits reuse of a verified file. Changed content triggers a fresh transfer and replacement. Recheck references if versions change between reads to avoid combining evidence from different revisions.

Historical tool calls require care. A request may have been sent without a confirmed outcome. Report failed reads separately. Missing evidence leaves a business rule unconfirmed.

> Caching determines whether to download again. Search determines what to read. The skill guides retrieval, and the recipient’s harness assembles the model input for this turn.

---

[Bard can observe delegation outside the request path](discovery.md) ← · → [Recovery depends on the last verifiable record](recovery.md)
