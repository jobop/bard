# Server 多副本与故障切换

Bard 借鉴 Polaris 的[实例缓存更新](https://github.com/polarismesh/polaris/blob/df0ce073395eca9f5724f855f3777db73cfb9012/cache/service/instance.go#L147-L190)和[目录版本计算](https://github.com/polarismesh/polaris/blob/df0ce073395eca9f5724f855f3777db73cfb9012/cache/service/service_bucket.go#L140-L160)。Bard 使用自己的发现协议和 etcd v3 租约，不依赖 Polaris 服务或 SDK。

```text
Daemon A ──┬── Server 1 ──┐
           │              ├── etcd 1 / 2 / 3
Daemon B ──┴── Server 2 ──┘
```

每个 Server 都处理注册、续租、归档登记和发现，无需主备切换或会话粘性。正文继续在 Daemon 间直传或走独立 Archive。etcd 存放节点地址、会话元数据、读者名单、归档引用和配置摘要，不保存正文。部署时保护这些元数据。

## 最小部署

1. 准备跨故障域的三个 etcd 成员，开启持久化、认证、TLS 和定期备份。三个成员可容忍一个故障。给 Bard 的 etcd 客户端身份授予对应 /bard/CLUSTER/ 前缀的读写、Watch 与租约所需权限。使用独立的 etcd 客户端证书，服务地址需与其服务端证书匹配。本机测试才允许回环 IP 明文连接。
2. 使用 Go 1.24+ 在仓库根目录运行 `go build -o bard ./cmd/bard`。在两个以上故障域安装二进制。参考 [server.json.example](../deploy/server.json.example)，填写共同的 etcd 地址、cluster 和 generation。每台 Server 用各自的私钥和由 Bard CA 签发、SAN 为 registry.bard 的证书。集群模式要删除 catalog 配置。
3. 运行 `bard server /etc/bard/server.json`。Linux 可用 [systemd 模板](../deploy/bard-server.service)，预先创建 bard 系统用户和组，安装二进制到 /usr/local/bin/bard，确保该账号可读配置和证书。将模板放到 /etc/systemd/system/ 后执行 `systemctl daemon-reload` 和 `systemctl enable --now bard-server`。逐机检查就绪状态。
4. 将 Daemon 的单值 server 替换为以下 servers。每个地址都是 host:port，不能同时填写两个字段。可以在不同节点轮换首选地址以分摊流量。也可保留 server，指向能透传客户端 TLS 的四层负载均衡器。

```json
{"servers":["registry-a.internal:7400","registry-b.internal:7400"]}
```

Daemon 优先使用上一次成功的地址。多地址模式每个地址超时 4 秒。网络失败或 HTTP 5xx 时依次切换，4xx 直接返回，避免向其他副本重复发起已拒绝的请求。所有地址失败时保留内存目录并标为 stale。已知端点仍可复核权限并提供文件。Daemon 冷启动时需要至少一个健康的 Server。

## 注册和一致性

- 注册在 etcd 创建 45 秒租约，任一 Server 都能代为续租。租约到期后由 etcd 删除对应实时目录。归档键无租约，同一 Session 的最后归档会在实时节点退出后重新出现。租约清理依赖多数派，选举期间过期可能延迟。
- 每个副本从一致性快照启动，从下一个 revision 开始 Watch。Watch 中断或历史已被压缩时重建缓存。发现读本机缓存，短时间内不同副本的视图可能不同。写入成功表示共享存储已确认，未保证所有发现请求立即可见。
- 目录版本取决于策略摘要、Topic 和活跃键的修改版本。相同状态在不同副本重启后仍产生相同版本，单纯续租不会触发完整目录同步。Server 每两秒检查一次共享存储的多数派进度，检查失败或同步超过约 8 秒未跟上时停止就绪。Daemon 仍按自身 syncSeconds 周期取得新视图。
- nodes、edges、archives 和上报上限由配置文件提供。相同 generation 的副本必须使用相同策略，包括边的顺序。冲突配置启动失败。修改策略时统一增加 generation 并滚动更新。更高代次生效会阻止旧副本提交写入，旧副本发现变化后退出就绪。切换时可能短暂不可用。回滚也要用更高代次。只更新二进制时保持代次不变，逐个副本替换并等待就绪。

## 探测与迁移

使用受信任的 Bard 客户端证书访问 GET /livez 和 /readyz。前者检查进程存活，后者检查目录能否服务。未就绪返回 503。不要因多数派短暂丢失而反复重启所有进程。以下地址及证书路径按部署替换。

```sh
curl -fsS --connect-to registry.bard:7400:registry-a.internal:7400 \
  --cacert bard-ca.pem --cert probe.pem --key probe.key https://registry.bard:7400/readyz
```

单机模式仍用内存租约和本地 catalog，多个单机实例不能共享同一目录文件。切换集群前备份 catalog 和归档正文。现有文件目录不会自动导入。先在新集群中重新登记或上传需要保留的归档，逐项验证尤其是源节点已销毁的归档，再下线旧服务。没有源文件时，可用原发布者的节点身份按 [登记协议](01-topology.md) 提交旧 catalog 中的 session 和 meta。归档地址、Topic 和所有者必须保持匹配。

Server 高可用不覆盖独立 Archive 进程、S3 或源端 Daemon。需要归档高可用时，多个 Archive 实例应共享同一持久桶，使用固定的四层入口和对应的 archive.TOPIC.bard 证书。内存后端仅供测试。

## 本机故障演练

在隔离的 Linux 测试机上准备 Bash、Go、OpenSSL 3、jq、curl、timeout 和 etcd 3.5.24，确保 etcd 位于 PATH。执行 `bash scripts/cluster-test.sh`。脚本在临时目录启动三个 etcd 成员、两个 Server、两个 Daemon 和一个内存 Archive。使用回环端口 17400–17404、17801–17803、17811–17813。演练包含配置冲突、跨副本续租、首选副本退出、etcd 主节点退出、Server 冷启动、租约过期、失去多数派和恢复。测试会主动终止自己启动的进程。
