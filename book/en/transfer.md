# 10. Discover topology early and retrieve content on demand

[Contents](README.md) · [简体中文](../zh/transfer.md)

Collaboration relationships and session content have different data characteristics.

Topology information is usually small and queried frequently.

Session content can be large, and only some downstream agents will read it.

Bard therefore treats the two differently.

## 10.1 Topology caching

The daemon maintains a local cache of the collaboration directory.

It fetches the directory on startup and periodically checks its version during operation.

When the directory is unchanged, the server returns only an acknowledgment.

When it changes, the daemon updates its local view of the visible directory.

An agent querying its upstreams can use the local cache without requesting the entire directory from the central service each time.

If the current invocation is missing from the cache, the daemon can trigger a controlled refresh.

This reduces the load on the directory and lets agents use existing information during brief network disruptions.

Directory updates can lag, so the cache must clearly indicate its freshness.

## 10.2 Session metadata

Harnesses may use different storage formats for their sessions.

The directory retains metadata that helps recipients interpret the material correctly.

| Metadata | Purpose |
| --- | --- |
| Session identifier | Locate a unique session. |
| Harness type | Identify the origin and record format. |
| Agent role description | Estimate relevance. |
| Content hash | Check whether the local cache is valid. |
| Data size | Estimate retrieval cost. |
| Retrieval method | Choose an access path. |
| Retrieval location | Locate the source node or archive. |

Role descriptions are particularly useful to recipients.

An agent with several upstreams can use these descriptions to select the most promising source first.

Suppose an inventory agent and a payments agent both appear in the upstream list.

To check the conditions for inventory approval, the recipient can start with the inventory session.

## 10.3 Direct transfer of session content

Routing every session through the central server would place growing demands on network and storage capacity as collaboration expands.

Bard separates directory operations from content retrieval.

![Directory lookup and direct session transfer](assets/f18-transfer.svg)

Once the consumer has the retrieval location for a session, it requests data directly from the source.

The server maintains discovery information. The provider and consumer handle the content transfer.

## 10.4 Managing the cache with content hashes

When only the latest available content matters, keeping a full historical version for every session change is unnecessary.

Bard uses content hashes to determine whether a cached file is still valid.

If the remote content is unchanged, the consumer reuses its local file.

When content changes, the consumer retrieves a complete snapshot and replaces its cache after verifying the new file.

This simplifies version management and avoids duplicate transfers of identical data.

The tradeoff is that the system can provide only the currently available content. A hash cannot recover overwritten historical state.

---

[← 9. Discovering collaboration through runtime traces](discovery.md)　·　[11. Giving agents sessions as external material →](retrieval.md)
