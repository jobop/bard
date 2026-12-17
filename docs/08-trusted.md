# 本机开发只启动一个 Daemon

把 `bard` 放到 PATH，按 [插件安装指南](../plugins/README.md) 为参与协作的 Harness 安装插件与 Skill。先启动 Daemon，再打开 Agent。插件和 Skill 的安装位置由各 Harness 决定。模型账户仍由 Harness 管理。

```sh
bard daemon
```

默认在同一进程运行内存目录。CLI 与目录分别使用 `~/.bard/agent.sock` 和同目录的私有 Unix Socket。没有对外的正文服务，不上传归档。重启时会从同一 socket 旁的私有检查点恢复已保存的调用事件，原生会话文件仍由 Harness 持有。插件从 socket 旁的 .otlp 文件获取接收端口，默认连接 127.0.0.1:19438。显式设置的 BARD_OTLP_PORT 优先。Daemon 未启动时，插件在初始化时跳过接入。

| Harness | 本机默认查找位置 | 可由 Daemon 继承的环境变量 |
|---|---|---|
| dsh | ~/.dsh/sessions | DSH_HOME 指向 .dsh |
| Pi | ~/.pi/agent/sessions | PI_CODING_AGENT_DIR 指向 agent |
| OpenCode | ~/.local/share/opencode/opencode.db | XDG_DATA_HOME 指向 share |

只有收到插件的会话打开事件，Daemon 才按原生 ID 查找会话，默认提供可见消息和筛选后的工具文本。仅需对话时运行 `BARD_LOCAL_MODE=visible bard daemon`。没有安装某个 Harness 也可启动。不存在调用证据的两个独立会话不会自动成为彼此上游。自定义启动器要保留调用上下文。多轮接管以本次调用为准。

另一终端可用 `bard local` 检查已绑定的会话，用 `bard topology` 查看调用。消费方在插件注入调用标识的 Shell 内运行 `bard upstream`，按需运行 `bard fetch NODE/ALIAS`。fetch 返回本地路径。Skill 引导模型选择证据和限制读取量，无法保证每次模型都会遵循。OTLP 回环接收器不能验证本机进程身份，请使用可信单用户环境或隔离的作业沙箱。

## 跨机接入需要明确共享范围

以下示例只适用于隔离的可信网络。启动 Server 的主机地址假设为 192.168.1.100。

```sh
bard server --auth none --listen 192.168.1.100:8080
```

消费端只需知道 Server 地址。它能发现调用和拉取已共享的正文。只用 --server 时不会自动向其他节点开放本机历史。

```sh
bard daemon --server 192.168.1.100:8080
```

源端可选择一个或多个目录或数据库。下面的命令在相应主机替代上一条命令。

```sh
bard daemon --server 192.168.1.100:8080 \
  --dsh-dir "$HOME/.dsh/sessions" --pi-dir "$HOME/.pi/agent/sessions" \
  --opencode-db "$HOME/.local/share/opencode/opencode.db"
```

默认 Namespace 为 `default`。可以给同组的 Daemon 都加上 `--namespace payments`。参见 [Namespace 配置](reference.zh-CN.md#namespace)。Node ID 随机生成并保存在 socket 旁的 .node 文件中。复用相同目录可恢复节点标签，制作沙箱镜像时不要复制此文件。租约以 Namespace 和节点名共同索引。默认每两秒同步目录，出站路由决定监听网卡，系统分配端口。跨网段需保证 Daemon 之间可达，必要时指定 --listen 和 --advertise。没有自动穿透 NAT。网络模式的插件端口默认为 4318，可通过 --otlp 修改。

**无认证模式使用明文 HTTP。** Bard-Node 与 Bard-Namespace 只是路由标签，任何可达方都能伪造，可以冒名登记、读取或覆盖归档。Namespace 用于分组，无法隔离恶意请求。上游筛选只约束发现结果。知道 ID 的调用方可以直接请求其他已发布会话。不要向公网开放。可见文本也可能包含凭据。

## 与已有部署共存

JSON 配置省略 auth 或使用 `{"auth":{"mode":"mtls"}}` 时继续双向认证。显式选择 `{"auth":{"mode":"none"}}` 时删除 cert、key、ca、nodes 和非空 readers。三类服务都须使用相同模式，连接失败不会自动降级。模式切换应使用独立的 catalog、MySQL cluster ID 和存储空间。对象键前缀分别为 bard/v1/ 与 bard/none/v1/。

无认证模式仍执行会话格式、摘要、上传大小和归档地址检查。单机 Server 加 --archive HOST:PORT 和 --catalog PATH，Daemon 加 --archive HOST:PORT，再独立运行 `bard archive --auth none --listen HOST:PORT`。快速启动使用内存，重启归档进程会丢失正文。持久化和自动上传使用 [JSON 配置](06-auto-publish.md)。

```sh
bash samples/trusted.sh
BARD_CLUSTER_AUTH=none bash scripts/cluster-test.sh
```

前者不使用证书或模型。后者在临时 MySQL 上测试双副本和恢复，复用测试配置生成脚本，依赖见[集群说明](04-cluster.md)。
