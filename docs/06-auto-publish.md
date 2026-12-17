# 6 · 按 Harness 授权新会话，按调用关系找回上游

下文以原有 mTLS 部署为例。[本机模式和可信网络模式](08-trusted.md)使用不同的接入方式。

管理员一次指定会话来源和读者。插件发出 open 后，Daemon 在本机查找对应会话。Server 只接收目录和调用证据。消费端根据当前调用查上游，需要原文时再向源节点、S3 或 HTTP 归档服务 下载。

## 在源节点配置

将下面的字段合并到已有 Daemon 配置。保留节点身份、证书、Server 和监听地址等配置。示例允许 bob 读取 dsh 的可见文本，Pi 和 OpenCode 只允许所属节点读取。按实际运行的 Harness 保留条目，修改路径和归档地址。按[插件说明](05-otel.md)设置同一个本地 OTLP 端口。

```json
{
  "otlpListen": "127.0.0.1:4318",
  "archive": "127.0.0.1:17403",
  "autoPublish": {
    "dsh": {"path": "/srv/job/.dsh/sessions", "readers": ["bob"], "autoArchive": true},
    "pi": {"path": "/srv/job/.pi/agent/sessions", "readers": []},
    "opencode": {"path": "/srv/job/data/opencode/opencode.db", "readers": []}
  }
}
```

- 默认关闭自动发布。显式 sessions 绑定优先。每个 Daemon 最多保留 8192 个显式和自动绑定，自动绑定按最近一次 open 更新，超出容量淘汰最旧的自动绑定。
- dsh 与 Pi 使用绝对目录。Daemon 在目录内匹配原生 ID，校验首条会话记录，拒绝无法唯一定位的文件。OpenCode 使用受信任的 SQLite 文件绝对路径，按会话只读查询消息及部件，跟踪 WAL 变化。数据库结构需与适配器匹配。
- 上述配置默认发布可见文本。单个来源可用 `"mode":"evidence"` 增加筛选后的工具文本。文本仍可能包含敏感内容。`native: true` 可包含完整提示词、工具输出和凭据。dsh 解压后交付，Pi 交付 JSONL，OpenCode 交付单会话 JSON 投影。
- 本地 OTLP 接收端没有调用者认证。能写入它的进程可用已知 ID 触发该策略范围内的发布。应使用隔离的作业目录、数据库、网络命名空间和私有 socket，不要把个人的全部历史暴露给不受信任的任务。插件不能指定文件路径或读者。

## 沙箱销毁前确认最后一份快照

`autoArchive` 支持 [S3 直连与 HTTP 归档](reference.zh-CN.md#daemon-外部存储)。直连时将上例的 `archive` 换成 `storage`，消费端配置相同存储，Server 为该 Namespace 启用 `s3`。Daemon 连续两轮观察到同一版本后在后台上报。正文已确认且只有调用证据变化时，只更新登记。上传失败后等待约 15 秒再重试。Server 下发的上限默认 1 MiB，过期策略和超限快照均阻止上传。

1. 结束写入，等待插件导出。在源端用 `bard local` 核对别名和摘要。
2. 执行 `bard finalize NODE/ALIAS --call TRACE/SPAN`，为每个必需调用重复传入 `--call`。不依赖调用关系的独立快照可以改用 `--snapshot-only`。仅当返回码为 0 且 `confirmed` 为 true 时才允许销毁，保留返回的调用键和摘要。对需要保留的每份会话分别执行。详见[归档确认](reference.zh-CN.md#销毁沙箱前验证)。
3. 在消费端用 `bard upstream` 选择可读的上游，再用 `bard fetch NODE/ALIAS` 下载。原进程消失后，可在原消费节点身份下通过 `BARD_INVOCATION=TRACE/SPAN bard upstream` 查询已保存的调用。

归档保留登记时已知的关联证据。未到达的跨节点事件、被淘汰的观测或登记后才发生的调用可能缺失。会话只保留最近一次成功覆盖的快照。调用关系不授予读取权，也不能还原派发瞬间的正文。撤权时须在源端更新配置并重新上传归档，无法收回已下载的文件。

升级时备份目录和数据库，先统一升级 Server，再启用新版 Daemon。新 Server 可以读取旧的裸元数据记录。写入含 meta 和 evidence 的新记录后，旧版 Server 无法直接读取，回退需恢复备份。内存 Archive 重启会丢失正文，持久化场景使用对象存储。

## 实验与复现

在同一台机器上启动两个 Daemon。OpenCode 1.19.6 按要求先调用 dsh 0.3.0-rc.2，再调用 Pi 0.73.1。三者通过本地鉴权代理使用硅基流动的 `deepseek-ai/DeepSeek-V4.1-Flash`。dsh 收到完整订单网关规则，交接只给出批准状态和业务编号 ORCHID-904。Pi 的任务要求实现函数、引用依据、不得猜测，未指定 Bard、CLI、会话 ID 或文件位置。预装 Skill，未逐条配置会话。

Pi 的工具记录显示它读取了 Skill，执行 upstream 和 fetch。独立 Go 测试遍历 100–599，生成的同一份函数通过全部 500 个输入。429 共尝试 4 次，间隔 173 毫秒。502 共尝试 2 次，间隔 281 毫秒。其余状态码只尝试一次，无等待。

停止两个 Daemon 和 Server，保留内存 Archive，重启 Server 和空缓存消费端。两条调用关系仍可发现，按原调用键找到 dsh，重新下载的正文与解压后的源文件逐字节相同。这是指定分工的功能验证，未测量自主选择工具的成功率、Token 节省或跨机器可靠性。

在隔离测试机上准备 Go、Node.js 22+、OpenSSL 3、jq、Bash 和 GNU 工具，先执行 `(cd plugins && npm ci)`。运行 `sh scripts/automatic-test.sh` 可用 SDK 事件和样本文件检查发布与恢复，无模型开销。

真实模型测试还需要上述三个客户端、zstd 和本机 OpenAI 兼容网关。网关接收占位凭据 local，负责上游认证和模型映射。测试会产生模型费用，并执行生成的 Go 代码。只在一次性隔离环境运行，不向子进程传入真实密钥。以下地址和别名按网关配置修改。

```sh
BARD_TEST_MODEL_URL=http://127.0.0.1:19500/v1 BARD_TEST_MODEL=review bash scripts/live-test.sh
```
