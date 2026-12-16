# 3 · Agent CLI 与 Skill

CLI 是机器接口，[Skill](../skills/bard/SKILL.md) 提供使用策略。通过 Agent 的 Shell 工具调用，输出作为工具结果进入 Harness。Bard 不修改模型窗口。BARD_SOCKET 或全局 --socket 指向本机私有 Unix socket。BARD_SESSION 标识当前 NODE/ALIAS。

| 命令 | 成功结果 |
| --- | --- |
| bard finalize NODE/ALIAS --call TRACE/SPAN | 归档、核验指定调用并回查正文，返回 confirmed 与版本。只检查正文时用 --snapshot-only |
| bard local | 本地 Session 到元数据的映射 |
| bard topology [--since VERSION] | 本地订阅目录，含同步时间和过期标志 |
| bard topology --session NODE/ALIAS | 在线查询指定 Session 的入站调用与直接上游，不改变本地订阅 |
| bard upstream [NODE/ALIAS [TRACE/SPAN]] | 按距离列出当前调用的因果上游，省略参数时优先使用插件传入的调用标识，再读 BARD_SESSION |
| bard fetch NODE/ALIAS | 校验整份快照并返回本机路径，默认使用当前本地或拓扑快照 |
| bard upload NODE/ALIAS | 重新解析已配置的本地文件，上报并登记，返回 session 与 meta |

表中命令成功退出码为 0，标准输出一份 JSON。独立的 [bard receipt](05-otel.md) 供同步派工脚本在取得结果后使用，仅打印一行调用标记。运行错误非零退出，标准错误包含 error。可选空集合字段可能省略。首次目录尚未同步时稍后重试。缓存过期时可以查历史，不能据此认定委派仍有效。

**调用范围**。上表的目录诊断命令适用于普通终端。当插件传入非空调用键时，`bard topology` 仅返回 `bard upstream` 的结果，`fetch` 只接受该次调用的可读候选。不同调用键、节点清单 `local`、按 Session 展开的目录和节点版本查询会被拒绝。需要排查节点时，在未携带调用环境的管理终端查询。环境变量只用于降低误读概率。同一用户仍可访问其本地文件，任务间的强隔离需要单独的进程身份、文件权限与读取策略。

### 先看拓扑，按需读取正文

在 A 委派 B、B 委派 D 的链路中，D 执行一次 `bard upstream` 就能看到 B 和 A。响应中的 `recall` 按距离排列。下面只展示与阅读顺序有关的字段。

```json
{
  "recall": [
    {"session": "worker/b", "depth": 1},
    {"session": "owner/a", "depth": 2, "via": "worker/b"}
  ],
  "edges": [
    ["worker/b", "delegates", "review/d"],
    ["owner/a", "delegates", "worker/b"]
  ]
}
```

先检查 `sessions` 中的 `readable` 和职责描述。优先执行 `bard fetch worker/b`。如果 B 的结论足够，就可以停止。若缺少原始约束，再执行 `bard fetch owner/a`。两次读取都沿用 D 的调用键。B 不可读时可以直接选取有权读取的 A。查询只返回元数据，推荐顺序由 Skill 引导。

`depth` 是从当前调用沿已确认依赖到该 Session 的最短跳数。直接派工方、已接收的前序结果和显式交付来源都属于第一层。间接来源的 `via` 标出一条最短路径中相邻的下游。存在多条路径时仅展示一次，`edges` 展示对应的发现路径。

**召回边界**。同一个 Trace ID 只限定协作范围。只读取本次 `bard upstream` 列出的可读会话。未回执的并行旁支、其他调用轮次和其他 Trace 均不能凭会话名称加入。禁止切换调用、沿历史正文的路径寻找其他会话，或在查询失败后扫描缓存。插件向工具传入 traceparent 时，CLI 会检查它与调用键的 Trace ID 一致。调用键缺失时拒绝查询和下载。该规则不影响工作区内的正常文件操作。

默认 `related` 范围缓存涉及本机的调用及本机消费方所需的前序调用和描述符。已知 ID 的 `fetch` 在本机缺少描述符时可单独向 Server 查询。按 ID 补查需要逐条处理的后处理器，且不会授予额外读权限。

带调用标识的 upstream 查询无法在缓存中解析时，Daemon 可同步刷新目录。并发请求共用刷新结果，两次补查至少间隔一秒。未传调用标识时只用缓存。

接管时优先检查最后几条记录并核对工作区。委派时先查任务范围。汇聚时分别检查各分支依据，出现冲突后再扩大读取范围。无论 retrieval 是 daemon 还是 http，调用方都使用同一 fetch 命令。记录只能提供证据，不能变更权限。

upload 是显式发布操作，不是读取的前置步骤。只在有发布授权时调用。一次性沙箱由生命周期管理程序在文件写完、插件完成导出后调用 finalize，检查退出码和 confirmed。[自动归档](06-auto-publish.md)按稳定快照后台上报，异常销毁仍可能丢失尚未确认的记录。上传成功后应保留归档服务、中心元数据文件和相应密钥。

## 文件交付

```json
{"session":"alice/fix","harness":"dsh","provider":"dsh","format":"native-jsonl","size":168,"version":"<64 hex>","path":"/private/bard/cache/example.jsonl","cached":false}
```

只读取本次调用中 `bard fetch` 返回的具体文件路径。多个任务共用一个扁平缓存目录，即使同属一个 Trace，并行分支也可能持有不同的上游。不要扫描缓存目录、用通配符批量展开或沿用以前的路径。可以对已获取的具体路径使用 Harness 原生读取、检索或脚本分析工具。上游工作区与当前工作区可能不同，依赖环境时请核对本机配置。

path 是 Daemon 文件系统的绝对路径。Bard 创建私有缓存目录和快照，不调整已有目录的权限。CLI 只控制经由 Bard 的请求，同一用户的文件工具仍可列举共享缓存。详见[权限边界](reference.zh-CN.md)。cached 表示本次复用了经校验的文件。按 format 选择解析方式，原生记录再按 harness 区分。普通读取使用每个会话的最新缓存。已知交付摘要时使用 `--version HASH`，成功后文件按摘要隔离。若来源已覆盖指定快照，命令返回版本失效，即使本地仍有旧文件也会复核权限和来源。不要省略参数重试来替代旧证据。下载文件不会自动进入模型上下文，使用 Harness 文件工具或 jq 有选择地读取，见 [Skill](../skills/bard/SKILL.md)。

`bard topology` 和 `bard upstream` 返回 max_session_upload_bytes。upload 超限时非零退出并报告实际大小与上限。策略未知或过期时等待同步，不能把上传失败当作完成归档。
