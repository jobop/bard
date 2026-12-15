# 13. Server availability and local autonomy

[Contents](README.md) · [简体中文](../zh/availability.md)

Bard’s central service registers and discovers collaboration relationships.

When all agents depend on one directory, its availability directly affects the entire system.

Server design can draw on well-established practices from distributed naming services and service registries.

## 13.1 Replicated directory service

![Directory replicas sharing MySQL](assets/f21-cluster.svg)

Each server instance can handle registration and discovery requests.

A shared database holds the required directory metadata. Each replica maintains a local query cache and synchronizes directory changes.

If one server becomes unavailable, the daemon can switch to another.

This lets local replica caches serve most discovery requests and avoids querying the database on every read.

## 13.2 Leases and expiry

Online nodes maintain their availability through periodic lease renewals.

If a node fails to renew within the allotted time, the system marks its online record as expired.

For archived sessions, the archive reference and necessary call relationships can remain available after the source node departs.

## 13.3 Local autonomy

On a single machine, the local daemon can provide an embedded directory.

The developer only needs to start the daemon and install the appropriate plugin and skill.

Session events let the system locate native records for the local harness without preconfiguring a topology.

During a network disruption or temporary directory outage, local records and caches allow the daemon to continue providing some services.

Exhausting the model quota also leaves saved sessions readable.

## 13.4 Permissions and execution boundaries

Deployments that cross trust boundaries should consider discovery, reading and execution permissions separately.

A party that can discover a session may lack permission to read it.

A party that can read the history may lack authority to continue the original task.

Bard supports mutual authentication and read policies.

In trusted local environments or isolated internal test networks, operators can disable authentication to simplify setup.

The boundary must then be explicit. Node identifiers and topics only organize data. They cannot prevent another reachable node from impersonating a reader.

---

[← 12. Preserving sessions from temporary sandboxes](recovery.md)　·　[14. Experiment 1 — Summary handoffs and original session retrieval →](handoff-study.md)
