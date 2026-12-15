# Server 多副本与故障切换

下文以原有 mTLS 部署为例。[本机模式和可信网络模式](08-trusted.md)使用不同的接入方式。

Bard 借鉴 Polaris 的[实例缓存更新](https://github.com/polarismesh/polaris/blob/df0ce073395eca9f5724f855f3777db73cfb9012/cache/service/instance.go#L147-L190)和[目录版本计算](https://github.com/polarismesh/polaris/blob/df0ce073395eca9f5724f855f3777db73cfb9012/cache/service/service_bucket.go#L140-L160)。参考其 [MySQL 增量查询](https://github.com/polarismesh/polaris/blob/df0ce073395eca9f5724f855f3777db73cfb9012/store/mysql/instance.go#L490-L506)，Bard 用事务版本号同步变更和删除标记。注册发现使用 Bard 自己的协议。

```text
Daemon A ──┬── Server 1 ──┐
           │              ├── MySQL 可写入口
Daemon B ──┴── Server 2 ──┘
```

每个 Server 都处理注册、续租、归档登记和发现，无需主备切换或会话粘性。正文继续在 Daemon 间直传或走独立 Archive。MySQL 存放节点地址、会话元数据、读者名单、归档引用、相关调用证据和配置摘要，不保存正文。部署时保护这些元数据。

## 最小部署

1. 准备 MySQL 8 的可写入口，生产环境使用跨故障域、能自动切换主库的高可用实例。不要把查询分发到延迟只读副本。Bard 不负责 MySQL 选主、复制或备份。创建独立数据库 bard，使用管理员账号执行 `mysql bard < deploy/mysql.sql`。应用用户只需两张表的 SELECT、INSERT 和 UPDATE 权限。
2. 使用 Go 1.23+ 在仓库根目录运行 `go build -o bard ./cmd/bard`。在两个以上故障域安装二进制。参考 [server.json.example](../deploy/server.json.example)，填写共同的 mysql.address、database、cluster 和 generation。TCP 连接要求 TLS 且校验证书，ca 可选，省略时使用系统根证书。本机可以用绝对路径 socket 替代 address。passwordEnv 填写提供密码的环境变量名。systemd 模板从 /etc/bard/server.env 加载 BARD_MYSQL_PASSWORD，请用 0600 权限保护。每台 Server 用各自的私钥和由 Bard CA 签发、SAN 为 registry.bard 的证书。集群模式删除 catalog 配置。
3. 运行 `bard server /etc/bard/server.json`。Linux 可用 [systemd 模板](../deploy/bard-server.service)，预先创建 bard 系统用户和组，安装二进制到 /usr/local/bin/bard，确保该账号可读配置和证书。将模板放到 /etc/systemd/system/ 后执行 `systemctl daemon-reload` 和 `systemctl enable --now bard-server`。逐机检查就绪状态。
4. 将 Daemon 的单值 server 替换为以下 servers。每个地址都是 host:port，不能同时填写两个字段。可以在不同节点轮换首选地址以分摊流量。也可保留 server，指向能透传客户端 TLS 的四层负载均衡器。

```json
{"servers":["registry-a.internal:7400","registry-b.internal:7400"]}
```

Daemon 优先使用上一次成功的地址。多地址模式每个地址超时 4 秒。网络失败或 HTTP 5xx 时依次切换，4xx 直接返回，避免向其他副本重复发起已拒绝的请求。所有地址失败时保留内存目录并标为 stale。已知端点仍可复核权限并提供文件。Daemon 冷启动时需要至少一个健康的 Server。

## 注册和一致性

- 注册和续租按数据库 UTC 时间设置 45 秒有效期。续租只改 expires_at。每个副本每秒检查一次到期记录，在事务中按条件清除到期的实时注册信息并保留删除标记，每批最多 512 条。并发续租或清理以数据库条件为准。归档引用无租约，最后归档可在实时记录到期后重新出现。
- 注册、归档和过期处理锁定同一 cluster 的版本行，按提交顺序分配版本。每个副本启动或故障恢复时全量构建目录，此后用一致性快照查询新增版本，包含删除标记。发现请求只查本地缓存，副本之间可能短暂不同步。过期标记每个节点保留一行，重新注册会复用该行。不要直接删除在线集群的目录记录。
- 目录版本由配置摘要、Topic 和活跃键的修改版本计算。数据库只读、查询失败或同步停滞会令副本退出就绪状态，Daemon 保留缓存并标记过期。数据库恢复后自动重建目录。客户端仍按 syncSeconds 周期拉取视图。单个数据库故障时所有依赖它的 Server 都会受影响。
- nodes、archives 和上报上限由配置文件提供。相同 generation 的副本必须使用相同策略。冲突配置启动失败。修改策略时统一增加 generation 并滚动更新。更高代次生效会阻止旧副本提交写入，旧副本发现变化后退出就绪。切换时可能短暂不可用。回滚也要用更高代次。只更新二进制时保持代次不变，逐个副本替换并等待就绪。

从支持手工配置关系的版本升级时，先删除 Server 配置里的 `edges`。集群策略摘要的计算已改变，本次升级需统一增加 MySQL 的 `generation`，即使原先没有配置任何关系。实时调用随节点租约复制，已登记的调用证据随归档引用保存，不参与策略摘要。

## 探测与迁移

使用受信任的 Bard 客户端证书访问 GET /livez 和 /readyz。前者检查进程存活，后者检查目录能否服务。未就绪返回 503。不要因数据库短暂不可用而反复重启所有进程。以下地址及证书路径按部署替换。

```sh
curl -fsS --connect-to registry.bard:7400:registry-a.internal:7400 \
  --cacert bard-ca.pem --cert probe.pem --key probe.key https://registry.bard:7400/readyz
```

单机模式仍用内存租约和本地 catalog，多个单机实例不能共享同一目录文件。切换存储前备份旧目录和归档正文。旧集群的 etcd 配置不再接受，历史元数据不会自动迁移。先导出归档元数据，在新集群中重新登记或上传需要保留的归档，逐项验证后再下线旧服务。没有源文件时，可用原发布者的节点身份按 [登记协议](01-topology.md) 提交旧 catalog 中的 session 和 meta。归档地址、Topic 和所有者必须保持匹配。

Server 高可用不覆盖独立 Archive 进程、S3 或源端 Daemon。需要归档高可用时，多个 Archive 实例应共享同一持久桶，使用固定的四层入口和对应的 archive.TOPIC.bard 证书。内存后端仅供测试。

## 本机故障演练

在隔离的 Linux 测试机上准备 Bash、Go、OpenSSL 3、jq、curl、timeout 和 MySQL 8.4 的 mysqld、mysql。将二进制放入 PATH，必要时通过 MYSQL_BASE 指向安装前缀。准备 Node.js 22+，在仓库根目录运行 `(cd plugins && npm ci)`。使用普通用户执行 `bash scripts/cluster-test.sh`。脚本在私有临时目录中初始化仅 Unix socket 可访问的 MySQL，启动两个 Server、两个 Daemon 和一个内存 Archive。回环端口为 18400、18401、18402、18403、18404、18405、18431 和 18432。测试覆盖动态调用跨副本同步和过期、配置冲突、跨副本续租、首选副本退出、冷启动、租约过期、数据库停止与恢复。测试不会连接已安装的数据库实例，也不模拟数据库主从选举。
