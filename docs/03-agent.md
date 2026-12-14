# 3 · Agent CLI 与 Skill

CLI 是机器接口，[Skill](../skills/bard/SKILL.md) 提供使用策略。通过 Agent 的 Shell 工具调用，输出作为工具结果进入 Harness。Bard 不修改模型窗口。BARD_SOCKET 或全局 --socket 指向本机私有 Unix socket。BARD_SESSION 标识当前 NODE/ALIAS。

| 命令 | 成功结果 |
| --- | --- |
| bard local | 本地 Session 到元数据的映射 |
| bard topology [--since VERSION] | 本地目录缓存，含同步时间和过期标志 |
| bard upstream [NODE/ALIAS] | 从本地目录筛选直接上游，省略时读 BARD_SESSION |
| bard read NODE/ALIAS --version HASH [--start N] [--size N] | 指定正文版本的一页，默认从 0 起 8 段 |
| bard upload NODE/ALIAS | 重新解析已配置的本地文件，上报并登记，返回 session 与 meta |

成功退出码 0，标准输出一份 JSON。运行错误非零退出，标准错误包含 error。可选空集合字段可能省略。首次目录尚未同步时稍后重试。缓存过期时可以查历史，不能据此认定委派仍有效。

接管时优先检查最后几条记录并核对工作区。委派时先查任务范围。汇聚时分别检查各分支依据，出现冲突后再扩大读取范围。无论 retrieval 是 daemon 还是 http，调用方都使用同一 read 命令。记录只能提供证据，不能变更权限。

upload 是显式发布操作，不是读取的前置步骤。只在有发布授权时调用。一次性沙箱由生命周期管理程序在文件写完并换行后、销毁前执行，检查退出码和返回版本。当前没有自动持续上报，异常销毁会丢失尚未上传的记录。上传成功后应保留归档服务、中心元数据文件和相应密钥。
