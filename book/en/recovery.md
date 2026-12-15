# 12. Preserving sessions from temporary sandboxes

[Contents](README.md) · [简体中文](../zh/recovery.md)

Cloud-based multi-agent systems often run agents in temporary sandboxes.

The entire sandbox may be destroyed when the task ends.

If a session lives only on its source node, downstream agents will lose access to the content even when the directory still lists it.

Bard addresses this by making the retrieval method part of session metadata.

## 12.1 Multiple retrieval paths

Bard currently supports two main methods.

### Reading directly from a source node

This suits long-running worker nodes.

The consumer obtains the session through the daemon on the source node.

### Independent HTTP archive

This suits sandboxes that may disappear after a task.

Before the sandbox exits, upload the sessions to be retained to an independent archive and update their retrieval locations in the directory.

![Archiving before teardown and reading later](assets/f20-sandbox.svg)

When the directory indicates an archived session, the consumer retrieves its data directly from the archive.

The agent needs no knowledge of the storage mechanism.

## 12.2 The server distributes upload policy

To control archive resource consumption, the server can centrally set the session upload size limit.

The current default is 1 MiB.

After synchronizing directory policy, the daemon checks the actual size of the data prepared for upload.

This limit applies to archive uploads. It says nothing about the model’s context window and places no 1 MiB requirement on every local session.

## 12.3 Verifying integrity before sandbox teardown

A successful upload alone cannot guarantee a successful handoff.

The system must also register the calls relevant to this work.

Before destroying the sandbox, verify the following.

- The session content has been persisted.
- The content hash matches.
- The directory lists a usable retrieval location.
- The necessary call relationships have been saved.

Bard’s archive supports in-memory and object storage backends.

The in-memory backend suits development and testing. Use persistent storage when sessions must survive a process restart.

---

[← 11. Giving agents sessions as external material](retrieval.md)　·　[13. Server availability and local autonomy →](availability.md)
