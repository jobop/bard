# Conclusion

[Contents](README.md) · [简体中文](../zh/conclusion.md)

Multi-agent systems divide complex tasks into relatively independent execution processes.

This division also scatters context.

If one coordinator must interpret and relay all information, that coordinator takes on a considerable extra context management burden. As collaboration grows, omissions and repeated reasoning can become more costly.

We can summarize the proposed design in five principles.

**First, separate instructions from data.**

Collaboration relationships determine how tasks proceed. Sessions store the data produced during execution. Each can use its own mechanisms for management and delivery.

**Second, central coordination can coexist with distributed access to evidence.**

The lead agent retains overall decision authority, while workers access relevant original material directly as needed.

**Third, discover context sources through runtime causality.**

Call traces and happens-before relationships identify potential upstream dependencies of the current invocation without requiring users to define the whole topology in advance.

**Fourth, discover topology early and retrieve content on demand.**

Lightweight relationship data can be synchronized and cached ahead of time. Large session records can wait until they are needed.

**Fifth, reuse the receiving harness’s context management capabilities whenever possible.**

Keep original sessions available as searchable external material. Let the worker who best understands the current task choose what to read.

The Bard implementation and experiments show that these principles can support context discovery and handoffs across multiple forms of collaboration and different harnesses.

More generally, the information an agent needs over the course of a task far exceeds what it must process in any single model call.

This holds for codebases, knowledge bases and the execution histories of other agents alike.

The core of context management is to help agents find the right information when needed and bring the necessary parts into the current decision at an appropriate cost.

## References

- [Leslie Lamport. Time, Clocks, and the Ordering of Events in a Distributed System. 1978.](https://doi.org/10.1145/359545.359563)
- [W3C. Trace Context.](https://www.w3.org/TR/trace-context/)
- [OpenTelemetry. Context Propagation.](https://opentelemetry.io/docs/concepts/context-propagation/)
- [Anthropic. Effective Context Engineering for AI Agents.](https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents)
- [LangChain. Multi-Agent Subagents.](https://docs.langchain.com/oss/python/langchain/multi-agent/subagents)
- [OpenAI. Codex CLI Features.](https://developers.openai.com/codex/cli/features/)
- [Anthropic. How Claude Code Works.](https://code.claude.com/docs/en/how-claude-code-works)

## Project and experiments

- [Bard open-source project](https://github.com/jobop/bard)
- [11 collaboration topology examples](https://github.com/jobop/bard/tree/e7599174d771c3f3c27899185e55ce32ac5d3cb5/samples)
- [End-to-end tests with live models](https://github.com/jobop/bard/tree/e7599174d771c3f3c27899185e55ce32ac5d3cb5/samples/full)
- [Large-session experiment](https://github.com/jobop/bard/blob/e7599174d771c3f3c27899185e55ce32ac5d3cb5/docs/07-large-sessions.md)
- [Dynamic topology discovery](https://github.com/jobop/bard/blob/e7599174d771c3f3c27899185e55ce32ac5d3cb5/docs/05-otel.md)

**Project repository**　[https://github.com/jobop/bard](https://github.com/jobop/bard)
