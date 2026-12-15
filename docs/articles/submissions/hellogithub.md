# Bard，让接手的 Agent 找回交接摘要遗漏的依据

https://github.com/jobop/bard

多个 Agent 分工时，一条关键的业务规则可能只出现在上游的工具输出里。Bard 根据派工和回执，找出与本轮任务相关的会话。**接手者先看候选上游的职责，再选取相关会话，像查文件一样搜索原始记录。** 项目用 Go 编写，已适配 dsh、OpenCode 和 Pi。

**推荐体验循环复核样例。** 同一个作者会话，初稿阶段只能找到负责人，第二轮改稿时还能找到复核意见。样例使用本地临时服务和固定会话，便于核对发现结果。

[中文说明](https://github.com/jobop/bard/blob/main/README.zh-CN.md) · [协作样例](https://github.com/jobop/bard/tree/main/samples) · [示意图](https://raw.githubusercontent.com/jobop/bard/main/book/zh/assets/causality.png)
