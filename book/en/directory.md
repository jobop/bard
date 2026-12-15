# 8. Bard’s overall design

[Contents](README.md) · [简体中文](../zh/directory.md)

Based on the preceding analysis, we designed and implemented a prototype system for multi-agent context management called Bard.

Bard aims to provide consistent session discovery and access across agents while preserving how each harness works.

The current implementation uses Go and supports dsh, OpenCode and Pi.

## 8.1 System architecture

![Directory and session transfer paths in Bard](assets/f16-system.svg)

The system consists of a central directory service and a daemon on each execution node.

### Server

The server maintains information that participants need to coordinate across nodes.

This includes the following.

- Node registration and availability.
- Session metadata.
- Scope of collaboration.
- Dynamic call relationships.
- Locations for retrieving context.
- Access and system policies.

By default, session content stays on the source node.

### Daemon

The daemon manages local sessions and accesses data across nodes.

It recognizes native sessions from different harnesses, maintains a directory cache, answers local queries and obtains material from other nodes.

### Plugin

Plugins use the harness’s existing extension mechanisms to observe collaboration events such as session creation, delegation and the return of results.

### CLI and skill

The CLI gives agents a consistent interface for discovery and retrieval.

The skill guides agents on when to use those capabilities and how to limit the scope of a read.

## 8.2 Three protocols

At the system boundaries, Bard uses three main protocols.

| Protocol | Question addressed |
| --- | --- |
| Session registration and topology discovery | Which sessions are relevant, and how are they related? |
| Session publication and retrieval | Where are sessions kept, and how can a recipient obtain the latest content? |
| Agent interaction | How should agents discover and use this material? |

The protocols can evolve independently.

A new session storage mechanism leaves the agents’ collaboration logic intact.

Adding a harness also leaves the directory design intact.

---

[← 7. Reuse the receiving harness’s context management capabilities](harness.md)　·　[9. Discovering collaboration through runtime traces →](discovery.md)
