# Recovery depends on the last verifiable record

[Contents](README.md) · [简体中文](../zh/recovery.md)

A depleted model quota, a network partition and a destroyed sandbox all look like a silent upstream. Each interrupts a different part of the system.

| Failure | What remains | Recovery path |
| --- | --- | --- |
| Model stops | Native records, workspace and adapter | The daemon serves saved records without asking the model for a summary. |
| Directory unreachable | Local cache and reachable sources | Mark metadata stale, try known locations directly and register and sync on reconnect. |
| Sandbox about to exit | Confirmed upload and call evidence | Verify the snapshot, hash and relationships before shutdown. Read from the archive location in the directory. |
| Directory replica exits | Other replicas and shared MySQL state | Switch replicas, rebuild the view on recovery and resume incremental sync. |

## Directory and content updates follow separate schedules

The server tracks node presence through leases keyed by topic and node. A daemon polls the directory version, keeps its cache on a match and retrieves the full visible view on change. Replicas sync incrementally from the shared database. Directory refreshes leave session files in place.

A separate archive can hold snapshots in memory or object storage. The server sets a default upload limit of 1 MiB. Memory archives disappear on process exit. Directory replication still leaves separate failure modes for the database, archive and source nodes.

## Check discovery, reading and control independently

With mutual TLS, the directory checks membership and sources and archives enforce read permissions. Removing a registration cannot recall delivered copies. In isolated tests with authentication disabled, node names and topics are routing labels. Any reachable client may impersonate a reader.

A successor must verify the workspace revision, pending actions and its authority. If an order was submitted without a receipt, check its actual state first. Resubmitting blindly can turn an interruption into a duplicate order.

> A hash identifies a snapshot. Reconstructing the record at dispatch requires saving the snapshot or its boundary. Bard retains only the latest successful archive replacement for a session.

---

[Narrow the source list before choosing how much to read](retrieval.md) ← · → [The source record recovered missing stop conditions](handoff-study.md)
