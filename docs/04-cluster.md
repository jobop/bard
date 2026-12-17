# Server 多副本与故障切换

下文以原有 mTLS 部署为例。[本机模式和可信网络模式](08-trusted.md)使用不同的接入方式。

Bard 借鉴 Polaris 的[实例缓存更新](https://github.com/polarismesh/polaris/blob/df0ce073395eca9f5724f855f3777db73cfb9012/cache/service/instance.go#L147-L190)和[目录版本计算](https://github.com/polarismesh/polaris/blob/df0ce073395eca9f5724f855f3777db73cfb9012/cache/service/service_bucket.go#L140-L160)。参考其 [MySQL 增量查询](https://github.com/polarismesh/polaris/blob/df0ce073395eca9f5724f855f3777db73cfb9012/store/mysql/instance.go#L490-L506)，Bard 用事务版本号同步变更和删除标记。注册发现使用 Bard 自己的协议。

```text
Daemon A ──┬── Server 1 ──┐
           │              ├── MySQL 可写入口
Daemon B ──┴── Server 2 ──┘
```

每个 Server 都处理注册、续租、归档登记和发现，正常同步期间无需主备切换或会话粘性。正文继续在 Daemon 间直传或走独立 Archive。MySQL 存放节点地址、会话元数据、读者名单、归档引用、相关调用证据和配置摘要，不保存正文。部署时保护这些元数据。

## 最小部署

1. 准备 MySQL 8 的可写入口，生产环境使用跨故障域、能自动切换主库的高可用实例。不要把查询分发到延迟只读副本。Bard 不负责 MySQL 选主、复制或备份。创建独立数据库 bard，使用管理员账号执行 `mysql bard < deploy/mysql.sql`。默认只需两张表的 SELECT、INSERT 和 UPDATE 权限。开启节点删除标记清理时还需要对 bard_directory 授予 DELETE 权限。
2. 使用 Go 1.23+ 在仓库根目录运行 `go build -o bard ./cmd/bard`。在两个以上故障域安装二进制。参考 [server.json.example](../deploy/server.json.example)，填写共同的 mysql.address、database、cluster 和 generation。TCP 连接要求 TLS 且校验证书，ca 可选，省略时使用系统根证书。本机可以用绝对路径 socket 替代 address。passwordEnv 填写提供密码的环境变量名。systemd 模板从 /etc/bard/server.env 加载 BARD_MYSQL_PASSWORD，请用 0600 权限保护。每台 Server 用各自的私钥和由 Bard CA 签发、SAN 为 registry.bard 的证书。集群模式删除 catalog 配置。
3. 运行 `bard server /etc/bard/server.json`。Linux 可用 [systemd 模板](../deploy/bard-server.service)，预先创建 bard 系统用户和组，安装二进制到 /usr/local/bin/bard，确保该账号可读配置和证书。将模板放到 /etc/systemd/system/ 后执行 `systemctl daemon-reload` 和 `systemctl enable --now bard-server`。逐机检查就绪状态。
4. 将 Daemon 的单值 server 替换为以下 servers。每个地址都是 host:port，不能同时填写两个字段。可以在不同节点轮换首选地址以分摊流量。也可保留 server，指向能透传客户端 TLS 的四层负载均衡器。

```json
{"servers":["registry-a.internal:7400","registry-b.internal:7400"]}
```

Daemon 优先使用上一次成功的地址。多地址模式单次尝试最多 4 秒，一次控制请求总预算约 8 秒。网络失败或 HTTP 5xx 时依次切换，4xx 直接返回。全部失败时保留本地视图并标记 `stale`。本地会话扫描和发现事件落盘独立运行。已知端点仍可复核权限并提供文件。

## 本地写入与跨副本恢复

**注册成功表示接收副本已经落盘，其他副本可能还没看到。** 每个 Server 都需要专属的持久化目录。设置 `mysql.stateDir`，默认使用工作目录的 `.bard-registry`。systemd 示例使用 `/var/lib/bard/registry`。使用私有本地卷，限制目录权限为 0700。保留 SQLite 数据库和日志文件，禁止跨进程共享同一文件。文件按集群、数据库入口、监听地址和策略代次隔离。退役后再清理旧代次的文件。

1. 同时到达的本地写入最多 64 个合并一次 SQLite WAL 事务。事务提交后更新内存视图，再逐请求应答。本地接收队列最多等待 128 个请求，队满或磁盘写入失败返回 503。持久队列默认允许 10000 个积压节点，达到 `mysql.maxPending` 门槛后新节点返回 507，仍允许已有活跃节点更新。
2. 后台每 100 毫秒检查一次写队列，积压达到 64 个键时可提前唤醒。按首次积压时间取最多 64 个键，累计约 4 MiB 后停止追加。每秒独立拉取增量，本地与共享端的过期清理也各自独立。失败时各任务单独随机退避，最长 5 秒。MySQL 只读时继续拉取已提交的变化。
3. 租约截止时间由接收副本计算，续租间隔约 15 秒，有效期 45 秒。补写使用原截止时间，已过期的节点不会因重放恢复上线。续租携带原注册修订号，单独批量更新截止时间和 `lease_revision`。正常续租只同步轻量字段，不改目录修订号，也不重传整份注册。会话和调用另按 `retentionSeconds` 到期。归档引用可独立于在线租约继续存在。
4. 同一节点的并发报告按 Daemon 生成的 `stamp` 选择较新的一份。同一份报告只延长租约。每个节点身份同时运行一个发布者，保持时钟同步。这个时间戳只解决注册覆盖顺序，调用因果仍由派工与回执决定。
5. 断库期间返回 `degraded: true`。配置多个明确地址的 Daemon 观察到降级后，还会在后台向其余副本补报当前注册，并约每 15 秒续报。每个目的地仅保留一份待发内容。单一负载均衡地址无法指定后端，建议配置独立地址。分区或补报失败时，各副本可见的节点可能不同。
6. 恢复后按修订号同步。过期事务每批处理最多 512 项，保留删除标记。设置正数 `mysql.tombstoneRevisions` 可在过期事务中另清理至多 512 项窗口外标记。落后超过该窗口时重新全量同步。禁止手动删除线上目录记录。

### 两份 SQLite 如何收敛

每个副本将 MySQL 已提交的目录保存在 `directory`，把尚待提交的变更保存在 `pending`。两表按 Namespace 和节点合并成可见视图。Server 之间无需互传 SQLite 文件。SQLite WAL 的原子性限于单机，跨机采用最终一致性。

- MySQL 事务锁定本集群的版本行，同批变更共享一个目录修订号。拉取方在同一个可重复读快照里读取目录与心跳游标、增量和删除标记。两组游标在本地提交和安装视图成功后才推进。重启后执行全量校准。
- 本地队列合并同一节点的多次更新。MySQL 已有较新注册时，落后的副本采纳较新的内容。提交时碰到下一次注册或续租，回执仅清除已被覆盖的待写状态。全量重建仍保留有效的新写入。
- `mysql.auditSeconds` 默认为 60 秒，支持 1 至 86400 秒。对账比较已提交目录的键、修订号、截止时间和 SHA-256，即使行数相同也能发现内容差异。按键取回差异正文，每批最多 64 个键。对账仍需扫描目录并传输摘要，大集群应观察 MySQL 负载。普通同步与对账均只涉及目录元数据。
- `/syncz` 暴露最后应用的 `directory_revision`、`lease_revision`，以及 `read_only`、`write_failed`、`last_audit`、`repaired_keys`。最后一项包含对账轮次顺带应用的正常增量。判断是否收敛时先等所有副本待写数归零，再比较两个游标和同一身份的可见内容。单个副本返回 200 不能证明全局一致。

**恢复有明确的边界。** 新副本首次启动或更换策略需要连接 MySQL 验证配置并完成首次同步。已完成过同步的副本可以在断库时从同一持久卷重启。已确认的策略冲突会阻止旧副本继续服务。分区期间无法立刻得知其他副本的撤权。若必须立即撤权，应先隔离失联副本。未同步前丢失本地卷可能丢失本机独有的写入，仍在线的 Daemon 可以重新注册。目录保存当前状态，无法恢复过期的租约或完整变更历史。

**归档发布单独确认。** `/publish` 仍需在 MySQL 中提交目录变更并检查全局配额。`/archive-check` 在同步中断时拒绝确认。若归档未确认，请保留源材料并在恢复后重试 `bard finalize`。在线租约仅 45 秒。只保留 SQLite 无法在 Daemon 销毁后找回未上传的原始会话。回收沙箱前，应等待带所需调用标识的 `finalize` 确认，并保证 Archive 使用跨重启持久存储。已有可用归档和直连读取继续工作。

## 策略与升级

**已有集群先迁移表结构。** 停止旧版写入并等待各副本 `pending=0`，备份后由管理员执行一次 `mysql bard < deploy/mysql-lease-upgrade.sql`。新库直接使用 [mysql.sql](../deploy/mysql.sql)。本版策略摘要改变，切换前统一提高 `mysql.generation`，并为新版准备独立的本地文件。需要离线重启能力时，先确认新版每个副本至少完成一次全量同步。

- nodes、archives 和上报上限由配置文件提供。相同 generation 的副本必须使用相同策略。冲突配置启动失败。修改策略时统一增加 generation 并滚动更新。更高代次生效会阻止旧副本提交写入，旧副本发现变化后退出就绪。切换时可能短暂不可用。回滚也要用更高代次。只更新二进制时保持代次不变，逐个副本替换并等待就绪。

从支持手工配置关系的版本升级时，先删除 Server 配置里的 `edges`。先升级 Server 再升级 Daemon。实时调用随节点租约复制，已登记的调用证据随归档引用保存，不参与策略摘要。

## 探测与迁移

用可信的客户端证书检查以下端点。负载均衡器使用 `/readyz`。数据库故障期间保留可用副本。

| GET | 用途 | 异常处理 |
| --- | --- | --- |
| `/livez` | 进程存活 | 检查进程和网络 |
| `/readyz` | 本地目录可用 | 首次同步尚未完成、策略冲突时返回 503 |
| `/syncz` | 最近的同步状态、待写节点数 `pending` 和最近成功时间 `last_success`（Unix 秒） | 同步失败或超过 8 秒没有成功时返回 503。监控积压和磁盘空间，勿用作摘流条件 |

以下地址及证书路径按部署替换。

```sh
curl -fsS --connect-to registry.bard:7400:registry-a.internal:7400 \
  --cacert bard-ca.pem --cert probe.pem --key probe.key https://registry.bard:7400/readyz
```

单机模式仍用内存租约和本地 catalog，多个单机实例不能共享同一目录文件。切换存储前备份旧目录和归档正文。旧集群的 etcd 配置不再接受，历史元数据不会自动迁移。先导出归档元数据，在新集群中重新登记或上传需要保留的归档，逐项验证后再下线旧服务。没有源文件时，可用原发布者的节点身份按 [登记协议](01-topology.md) 提交旧 catalog 中的 session 和 meta。归档地址、Namespace 和所有者必须保持匹配。

Server 高可用不覆盖独立 Archive 进程、S3 或源端 Daemon。需要归档高可用时，多个 Archive 实例应共享同一持久桶，使用固定的四层入口和对应的 archive.NAMESPACE.bard 证书。内存后端仅供测试。

## 本机故障演练

在隔离的 Linux 测试机上准备 Bash、Go、OpenSSL 3、jq、curl、timeout 和 MySQL 8.4 的 mysqld、mysql。将二进制放入 PATH，必要时通过 MYSQL_BASE 指向安装前缀。准备 Node.js 22+，在仓库根目录运行 `(cd plugins && npm ci)`。使用普通用户执行 `bash scripts/cluster-test.sh`。脚本在私有临时目录中初始化仅 Unix socket 可访问的 MySQL，启动两个 Server、两个 Daemon 和一个内存 Archive。回环端口为 18400、18401、18402、18403、18404、18405、18431 和 18432。测试覆盖动态调用跨副本同步和过期、配置冲突、跨副本续租、首选副本退出、冷启动、租约过期、数据库停止与恢复。测试不会连接已安装的数据库实例，也不模拟数据库主从选举。


设置 `BARD_TEST_LONG_OUTAGE=1` 后，测试额外等待 48 秒，检查超过一个租约周期后两个副本仍然能够发现在线 Daemon。测试还覆盖断库注册、离线重启、旧续租冲突、恢复后查询 MySQL 和两个副本、策略代次隔离。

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
- 默认共确认 1,032 条注册。测试不续租，需在 45 秒租约内完成注册和收敛。超过时限请降低轮数。一次只强杀一个副本，MySQL 在该场景中保持运行。

### 双副本压测

在隔离测试机上运行 `bash scripts/server-load.sh`，依赖上述工具及带 sqlite3 的 Python 3。脚本启动独立的临时 MySQL 和两个普通构建的 Server，绑定回环端口 28600、28604。测试结束后强杀两个副本，执行 SQLite 完整性检查，核对两份队列均排空，并逐行比较主库与本地的内容摘要、目录修订号和截止时间。

默认 128 个节点、每节点一份会话、8 和 32 并发，每阶段 6 秒。可用 `WORKERS="8 32" NODES=128 DURATION=6s bash scripts/server-load.sh` 复现。输出每行一个 JSON，延迟统计覆盖成功的客户端往返请求。混合请求约 10% 注册、20% 续租、10% 全量查询、60% 条件查询。每阶段结束后再次检查两个副本的拓扑应答相同、计数匹配最后成功写入的值，记录停止写入至验证完成的时间。

压测阶段可以用 `PHASES=register,delta,renew,full,cached,related,probe,mixed` 选择。`delta` 强制发送条件增量注册，用于测量合并与校验开销。单会话节点的完整注册通常更小，Daemon 对没有历史观测的小报告可直接全量替换。`related` 查询当前节点的关联视图，`probe` 带上该视图的版本。单会话基准不代表复杂关系图，`mean_body_bytes` 只统计响应体。

单测服务端读取开销时，运行 `go test ./internal/server -run '^$' -bench '^BenchmarkTopologyHTTP$' -benchmem -cpu=4 -count=3`。基准预热 128 份 Session，分别测全量读取、版本未变化和包含 64 次委派的全量读取。响应写入计数器，不含网络和消费端 JSON 解码。要比较端到端表现，请在相同环境下分别运行 `GOMAXPROCS=2 WORKERS=32 PHASES=full,cached,mixed bash scripts/server-load.sh`，保留各阶段的吞吐、尾延迟及一致性检查结果。
