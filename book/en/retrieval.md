# 11. Giving agents sessions as external material

[Contents](README.md) · [简体中文](../zh/retrieval.md)

Once a session reaches the local machine, the next question is how an agent should use the data.

The most direct approach is to append the whole session to the model input.

That can cause downstream context to grow rapidly.

Imagine an agent with five upstreams, each producing 1 MiB of execution records.

Even if all five have some relevance to the current task, the downstream model may lack room for the entire collection.

Bard takes a similar approach to the one coding agents use with large codebases.

## 11.1 Separating file retrieval from reading

When a consumer requests a session, the daemon saves the data in the local cache.

The agent initially receives the file location and the necessary metadata.

![Selecting evidence from an upstream session](assets/f19-search.svg)

It can use its existing file-reading and search tools to decide which passages to read.

Even after retrieving several large files, the agent can defer sending their contents to the model.

## 11.2 Guiding retrieval with a skill

Access alone cannot ensure that an agent will make effective use of the material.

Bard provides a skill that guides agents to consult upstream records in the following situations.

- The current task refers to an earlier design or decision.
- The handoff lacks information needed for the next step.
- A conclusion needs checking against its original evidence.
- The current work conflicts with an earlier result.
- An interrupted task needs to resume.

The reading strategy involves the following steps.

- Query the direct upstreams for the current invocation.
- Use role descriptions to select relevant sources.
- Search by business identifier and question.
- Read matching passages with enough surrounding context.
- Stop expanding the search once the evidence is sufficient.

The process reuses the agent’s tool skills and the context management capabilities of its harness whenever possible.

A skill guides behavior. It cannot guarantee that a model will always follow the guidance or replace enforcement of a context budget.

---

[← 10. Discover topology early and retrieve content on demand](transfer.md)　·　[12. Preserving sessions from temporary sandboxes →](recovery.md)
