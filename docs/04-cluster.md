# Server 多副本与故障切换

下文以原有 mTLS 部署为例。[本机模式和可信网络模式](08-trusted.md)使用不同的接入方式。

Bard 借鉴 Polaris 的[实例缓存更新](https://github.com/polarismesh/polaris/blob/df0ce073395eca9f5724f855f3777db73cfb9012/cache/service/instance.go#L147-L190)和[目录版本计算](https://github.com/polarismesh/polaris/blob/df0ce073395eca9f5724f855f3777db73cfb9012/cache/service/service_bucket.go#L140-L160)。参考其 [MySQL 增量查询](https://github.com/polarismesh/polaris/blob/df0ce073395eca9f5724f855f3777db73cfb9012/store/mysql/instance.go#L490-L506)，Bard 用事务版本号同步变更和删除标记。注册发现使用 Bard 自己的协议。

```text
Daemon A ──┬── Server 1 ──┐
           │              ├── MySQL 可写入口
Daemon B ──┴── Server 2 ──┘
```

每个 Server 处理观测、单条 Session 登记和发现。MySQL 保存发布引用、权限、关联证据和配置摘要。正文由 Session Store 或 S3 保存。

## 最小部署

使用 [Server YAML](reference.zh-CN.md#server-yaml) 时，将下述注册中心字段放在 `registry` 段，启动命令改为 `bard server /etc/bard/server.yaml`。可以单独部署 Web 和 Session Store。下文的 systemd 模板使用 JSON。

1. 准备 MySQL 8 的可写入口，生产环境使用跨故障域、能自动切换主库的高可用实例。不要把查询分发到延迟只读副本。Bard 不负责 MySQL 选主、复制或备份。创建独立数据库 bard，使用管理员账号执行 `mysql bard < deploy/mysql.sql`。默认只需两张表的 SELECT、INSERT 和 UPDATE 权限。开启节点删除标记清理时还需要对 bard_directory 授予 DELETE 权限。
2. 使用 Go 1.23+ 在仓库根目录运行 `go build -o bard ./cmd/bard`。在两个以上故障域安装二进制。参考 [server.json.example](../deploy/server.json.example)，填写共同的 mysql.address、database、cluster 和 generation。TCP 默认启用 TLS 并校验证书。省略 `mysql.ca` 时使用系统根证书。可信内网的明文 MySQL 可在 `mysql` 对象中设置 `"tls": false`，此时忽略 `ca`。本机可以用绝对路径 socket 替代 address。passwordEnv 填写提供密码的环境变量名。systemd 模板从 /etc/bard/server.env 加载 BARD_MYSQL_PASSWORD，请用 0600 权限保护。每台 Server 用各自的私钥和由 Bard CA 签发、SAN 为 registry.bard 的证书。集群模式删除 catalog 配置。
3. 运行 `bard server /etc/bard/server.json`。Linux 可用 [systemd 模板](../deploy/bard-server.service)，预先创建 bard 系统用户和组，安装二进制到 /usr/local/bin/bard，确保该账号可读配置和证书。将模板放到 /etc/systemd/system/ 后执行 `systemctl daemon-reload` 和 `systemctl enable --now bard-server`。逐机检查就绪状态。
4. 将 Daemon 的单值 server 替换为以下 servers。每个地址都是 host:port，不能同时填写两个字段。可以在不同节点轮换首选地址以分摊流量。也可保留 server，指向能透传客户端 TLS 的四层负载均衡器。

```json
{"servers":["registry-a.internal:7400","registry-b.internal:7400"]}
```

Daemon 优先使用上一次成功的地址。多地址模式单次尝试最多 4 秒，一次控制请求总预算约 8 秒。网络失败或 HTTP 5xx 时依次切换，4xx 直接返回。全部失败时保留本地视图并标记 `stale`。本地会话扫描和发现事件落盘独立运行。已知端点仍可复核权限并提供文件。

## 本地写入与跨副本恢复

**注册成功表示接收副本已经落盘，其他副本可能还没看到。** 每个 Server 都需要专属的持久化目录。设置 `mysql.stateDir`，默认使用工作目录的 `.bard-registry`。systemd 示例使用 `/var/lib/bard/registry`。使用私有本地卷，限制目录权限为 0700。保留 SQLite 数据库和日志文件，禁止跨进程共享同一文件。文件按集群、数据库入口、监听地址和策略代次隔离。退役后再清理旧代次的文件。

1. 同时到达的本地写入最多 64 个合并一次 SQLite WAL 事务。事务提交后更新内存视图，再逐请求应答。本地接收队列最多等待 128 个请求，队满或磁盘写入失败返回 503。持久队列默认允许 16385 个积压键。每份注册描述和每条独立埋点各占一个键。若整份上报无法装入 `mysql.maxPending`，整份返回 507，不会只写入部分事件。已在排队的键仍可更新。按单次最大上报量及断库期间的新增量配置容量。
2. 后台每 100 毫秒检查一次写队列，积压达到 64 个键时可提前唤醒。按首次积压时间取最多 64 个键，累计约 4 MiB 后停止追加。每秒独立拉取增量，本地与共享端的过期清理也各自独立。失败时各任务单独随机退避，最长 5 秒。MySQL 只读时继续拉取已提交的变化。
3. Server 分别按 callTTLSeconds 和 sessionTTLSeconds 计算截止时间，默认各三天。读写按截止时间过滤，业务请求触发后台清理。补写沿用原截止时间。
4. 注册描述按 stamp 更新，Session 按来源 revision 更新。调用事件独立保存，拓扑由本地视图中的事件关联生成。派工与回执在同一调用方激活内使用本地序号。数据库修订号只供同步用。
5. 断库期间返回 `degraded: true`。配置多个地址的 Daemon 在降级时补发当前事件报告，发布快照时也尝试向其他副本登记。相同的事件和快照沿用原截止时间。未收到补报的副本可能暂时缺少这段历史，数据库恢复后通过修订记录收敛。

### 两份 SQLite 如何收敛

每个副本将 MySQL 已提交的目录保存在 `directory`，把尚待提交的变更保存在 `pending`。两表按目录键合并成可见视图。Server 之间无需互传 SQLite 文件。SQLite WAL 的原子性限于单机，跨机采用最终一致性。

- MySQL 事务锁定本集群的版本行，同批变更共享一个目录修订号。拉取方在同一个可重复读快照里读取目录与历史兼容游标、增量和删除标记。两组游标在本地提交和安装视图成功后才推进。重启后执行全量校准。
- `nodes/<namespace>/<publisher>/e-<digest>` 保存单条事件。摘要包含 Trace、Span、父 Span、会话、序号和关联信息等，排除记录时间。重复事件保留最早的截止时间。同一 Span 出现矛盾内容时保留冲突证据，构图时排除歧义。Daemon 的有序上报副本只用于本机增量校验。缺少增量基线时，Daemon 回退到完整上报。
- 本地队列合并同一注册描述的多次更新。MySQL 已有较新注册时，落后的副本采纳较新的内容。提交时碰到下一次上报，回执仅清除已被覆盖的待写状态。全量重建仍保留有效的新写入。
- `mysql.auditSeconds` 默认为 60 秒，支持 1 至 86400 秒。对账比较已提交目录的键、修订号、截止时间和 SHA-256，即使行数相同也能发现内容差异。按键取回差异正文，每批最多 64 个键。对账仍需扫描目录并传输摘要，大集群应观察 MySQL 负载。普通同步与对账均只涉及目录元数据。
- `/syncz` 暴露最后应用的 `directory_revision`、`lease_revision`，以及 `read_only`、`write_failed`、`last_audit`、`repaired_keys`。最后一项包含对账轮次顺带应用的正常增量。判断是否收敛时先等所有副本待写数归零，再比较两个游标和同一身份的可见内容。单个副本返回 200 不能证明全局一致。

**恢复有明确的边界。** 新副本首次启动或更换策略需要连接 MySQL 验证配置并完成首次同步。已完成过同步的副本可以在断库时从同一持久卷重启。已确认的策略冲突会阻止旧副本继续服务。分区期间无法立刻得知其他副本的撤权。若必须立即撤权，应先隔离失联副本。未同步前丢失本地卷可能丢失本机独有的写入，仍在线的 Daemon 可以重新注册。目录保存当前状态，无法恢复过期的租约或完整变更历史。

**单条发布的确认边界**。普通写入在本机 SQLite 提交后即可响应，之后异步同步 MySQL。若显式启用全局会话数量上限，新增键须同步争取配额，断库时可能失败。/archive-check 需要副本同步完成。

## 策略与升级

- nodes、可选的 archives 白名单和上报上限由配置文件提供。相同 generation 的副本必须使用相同策略。冲突配置启动失败。修改策略时统一增加 generation 并滚动更新。更高代次生效会阻止旧副本提交写入，旧副本发现变化后退出就绪。切换时可能短暂不可用。回滚也要用更高代次。从 v0.1.4 切换到独立埋点协议属于策略变更。先停写并等待各副本同步正常、积压归零，再提高代次，同时升级直连 SDK。策略不变、只更新二进制时保持代次不变，逐个副本替换并等待就绪。

从支持手工配置关系的版本升级时，先删除 Server 配置里的 `edges`。先升级 Server 再升级 Daemon。调用事件按独立观测流复制，已登记的调用证据随归档引用保存，不参与策略摘要。

## 探测与迁移

用可信的客户端证书检查以下端点。负载均衡器使用 `/readyz`。数据库故障期间保留可用副本。

| GET | 用途 | 异常处理 |
| --- | --- | --- |
| `/livez` | 进程存活 | 检查进程和网络 |
| `/readyz` | 本地目录可用 | 首次同步尚未完成、策略冲突时返回 503 |
| `/syncz` | 最近的同步状态、待写键数 `pending` 和最近成功时间 `last_success`（Unix 秒） | 同步失败或超过 8 秒没有成功时返回 503。监控积压和磁盘空间，勿用作摘流条件 |

以下地址及证书路径按部署替换。

```sh
curl -fsS --connect-to registry.bard:7400:registry-a.internal:7400 \
  --cacert bard-ca.pem --cert probe.pem --key probe.key https://registry.bard:7400/readyz
```

单机模式仍用内存观测流和本地 catalog，多个单机实例不能共享同一目录文件。切换存储前备份旧目录和归档正文。旧集群的 etcd 配置不再接受，历史元数据不会自动迁移。先导出归档元数据，在新集群中重新登记或上传需要保留的归档，逐项验证后再下线旧服务。没有源文件时，可用原发布者的节点身份按 [登记协议](01-topology.md) 提交旧 catalog 中的 session 和 meta。归档地址、Namespace 和所有者必须保持匹配。

Server 高可用不覆盖独立 Archive 进程、S3。需要归档高可用时，多个 Archive 实例应共享同一持久桶，使用固定的四层入口和对应的 archive.NAMESPACE.bard 证书。内存后端仅供测试。

## 本机故障演练

在隔离的 Linux 测试机上准备 Bash、Go、OpenSSL 3、jq、curl、timeout 和 MySQL 8.4 的 mysqld、mysql。将二进制放入 PATH，必要时通过 MYSQL_BASE 指向安装前缀。准备 Node.js 22+，在仓库根目录运行 `(cd plugins && npm ci)`。使用普通用户执行 `bash scripts/cluster-test.sh`。脚本在私有临时目录中初始化仅 Unix socket 可访问的 MySQL，启动两个 Server、两个 Daemon 和一个内存 Archive。回环端口为 18400、18401、18402、18403、18404、18405、18431 和 18432。测试覆盖动态调用跨副本同步和过期、配置冲突、跨副本事件同步、首选副本退出、冷启动、记录到期、数据库停止与恢复。测试不会连接已安装的数据库实例，也不模拟数据库主从选举。


设置 `BARD_TEST_LONG_OUTAGE=1` 后，测试额外等待 48 秒，检查持续断库后两个副本仍然能够发现在线 Daemon。测试还覆盖断库注册、离线重启、旧报告冲突、恢复后查询 MySQL 和两个副本、策略代次隔离。

在隔离测试机上运行 `bash scripts/regression-test.sh --mysql` 会依次覆盖普通回归、可信网络长时间断库、mTLS 集群和并发注册期间随机强杀。可信网络用例还会把 MySQL 设为只读，向单副本注册 130 个不同节点，恢复写入后检查数据库中共有 130 条记录、3 个批次修订号，并从另一副本查询最后一个节点。该数量用于跨越两个批次边界，不代表吞吐上限。

### 并发注册期间随机强杀

在隔离的 Linux 测试机上准备上述 MySQL 工具和带 sqlite3 的 Python 3.9+，从仓库根目录执行。脚本在本机启动临时 MySQL 和两个无认证的 Server，仅监听回环地址。与双副本压测共用 28600、28604 端口，需串行运行。

```bash
bash scripts/server-load.sh --chaos
WORKERS=64 CHAOS_ROUNDS=20 CHAOS_SEED=71329 bash scripts/server-load.sh --chaos
```

默认 32 个并发工作线程，执行 8 轮。每轮并发提交 `4 × WORKERS` 个独立节点的注册。控制器随机选择目标副本和触发强杀的成功回执数，并保证两个副本都会被选中。目标副本仍有在途注册时，控制器向该测试子进程发送 SIGKILL。仅对目标副本断连且未拿到回执的请求，在存活副本上按原时间戳和原请求体重试一次。重启前额外向存活副本提交一条新注册。已确认的注册不会再次提交，以免掩盖数据丢失。

脚本打印随机种子、每轮强杀端口、强杀前的回执数、在途数、断连重试数和累计确认数。固定种子能复现目标和触发阈值，实际并发时序仍由系统调度决定。每轮复用原数据目录重启被杀副本。全部轮次结束后，验收条件如下。

- 两端在 20 秒内恢复同步，待上传队列为空，拓扑一致，每条会话的标识、版本和计数均与回执对应。
- 最后同时停止两个副本，检查两份 SQLite 的完整性和待同步队列，逐行核对 MySQL 和 SQLite 中的内容摘要、修订号及到期时间，再与注册清单核对。
- 默认共确认 1,032 条发布。每条先在独立 Session Store 写入并回读，再向目录提交 /publish。最终逐条检查两个副本及 MySQL 中的元数据。

### 双副本压测

在隔离测试机上运行 `bash scripts/server-load.sh`，依赖上述工具及带 sqlite3 的 Python 3。脚本启动独立的临时 MySQL 和两个普通构建的 Server，绑定回环端口 28600、28604。测试结束后强杀两个副本，执行 SQLite 完整性检查，核对两份队列均排空，并逐行比较主库与本地的内容摘要、目录修订号和截止时间。

默认 128 个节点、每节点一份会话、8 和 32 并发，每阶段 6 秒。可用 `WORKERS="8 32" NODES=128 DURATION=6s bash scripts/server-load.sh` 复现。输出每行一个 JSON，延迟统计覆盖成功的客户端往返请求。混合请求约 10% 注册、10% 增量、10% 关联探测、10% 全量查询、60% 条件查询。每阶段结束后再次检查两个副本的拓扑应答相同、计数匹配最后成功写入的值，记录停止写入至验证完成的时间。

压测阶段可以用 `PHASES=register,delta,full,cached,related,probe,mixed` 选择。`delta` 强制发送条件增量注册，用于测量合并与校验开销。单会话节点的完整注册通常更小，Daemon 对没有历史观测的小报告可直接全量替换。`related` 查询当前节点的关联视图，`probe` 带上该视图的版本。单会话基准不代表复杂关系图，`mean_body_bytes` 只统计响应体。

单测服务端读取开销时，运行 `go test ./internal/server -run '^$' -bench '^BenchmarkTopologyHTTP$' -benchmem -cpu=4 -count=3`。基准预热 128 份 Session，分别测全量读取、版本未变化和包含 64 次委派的全量读取。响应写入计数器，不含网络和消费端 JSON 解码。要比较端到端表现，请在相同环境下分别运行 `GOMAXPROCS=2 WORKERS=32 PHASES=full,cached,mixed bash scripts/server-load.sh`，保留各阶段的吞吐、尾延迟及一致性检查结果。
